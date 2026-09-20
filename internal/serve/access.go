package serve

import (
	"context"
	"errors"
	"time"

	"github.com/dropshelf/dropshelf/internal/access"
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/lru"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Access is what the site host asks about a visitor and a site. The visitor principal on this host
// carries a user id and nothing else, so both decisions need the user row for the admin flag, which
// is why this is an interface over the store rather than a call into internal/access directly.
//
// OwnerName is on the same interface for the same reason: it is another question about a user row,
// and the one page that asks it is written by this host. It answers the owner's display name, which
// may be empty when the row holds none or when nobody owns the site, and an error only when the
// store did not answer. It is deliberately the name alone: the page it feeds must carry no address
// and no id.
type Access interface {
	CanView(ctx context.Context, userID string, site *store.Site) (bool, error)
	CanManage(ctx context.Context, userID string, site *store.Site) (bool, error)
	OwnerName(ctx context.Context, site *store.Site) (string, error)
}

// userTTL is how long a user row is trusted here before it is re-read. It is the control plane's
// userCacheTTL (auth/session.go), so a demoted admin loses sight of private sites within the same
// window they lose the dashboard's admin view, and a renamed owner is named as they are now within
// the same window too.
const userTTL = 30 * time.Second

// userCacheMax is how many users a row is remembered for, in the style of slugCacheMax next door and
// for the same reason: the TTL bounds how stale an entry may be, and nothing bounds how many entries
// a long-lived process accumulates. Every user id a site host has ever been shown is one of them,
// ghosts and the empty id included, and none of them expire out of a plain map. The entries are small,
// so the cap is about the map not growing without end rather than about memory.
const userCacheMax = 10000

// userEntry is what a site host keeps of a user row: the admin flag both decisions turn on, and the
// display name the restricted page shows. Nothing else is kept, and the address in particular is not,
// so there is no copy of it here for a page to reach.
type userEntry struct {
	admin bool
	name  string
	at    time.Time
}

// StoreAccess answers over the store. Grants are read fresh on every call, which is what makes a
// removal immediate; only the user row is cached, and only for userTTL.
//
// The cache is the same LRU the slug cache uses, with every entry counting as one, so it needs no
// lock of its own and a flood of unknown ids evicts the coldest entries rather than growing.
type StoreAccess struct {
	users  store.UserRepo
	grants store.GrantRepo
	now    func() time.Time
	cached *lru.LRU[userEntry]
}

func NewStoreAccess(st store.Store, now func() time.Time) *StoreAccess {
	return &StoreAccess{users: st.Users(), grants: st.Grants(), now: now, cached: newUserCache()}
}

// newUserCache is the one place the bound is applied, so every StoreAccess is bounded and the test
// that proves it is looking at the cache production builds rather than a copy of it.
func newUserCache() *lru.LRU[userEntry] {
	return lru.New(userCacheMax, func(userEntry) int64 { return 1 })
}

// user is the one read of a user row this type makes, and every answer that needs one goes through
// it, so the admin flag and the owner's name are one cached row rather than two reads of the same
// table. A row that is gone is an entry with nothing in it, which is not an admin and has no name; a
// store that did not answer is an error, and is not cached.
func (a *StoreAccess) user(ctx context.Context, userID string) (userEntry, error) {
	now := a.now()
	if e, ok := a.cached.Get(userID); ok && now.Sub(e.at) < userTTL {
		return e, nil
	}
	var e userEntry
	u, err := a.users.Get(ctx, userID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		e = userEntry{at: now}
	case err != nil:
		return userEntry{}, err
	case u == nil:
		// A nil user with a nil error breaks UserRepo's contract. Reading the flag off the nil
		// would panic and assuming one would hand a stranger an admin's sight of every private
		// site, so it is a fault the caller answers 503 to, like errNoPrincipal in handler.go.
		return userEntry{}, errors.New("serve: user repository answered with no user and no error")
	default:
		e = userEntry{admin: u.IsAdmin, name: u.Name, at: now}
	}
	a.cached.Add(userID, e)
	return e, nil
}

// principal is the visitor as internal/access wants it: the id and the admin flag. A user row that
// is gone is not an admin; a store that does not answer is an error the caller turns into a 503.
func (a *StoreAccess) principal(ctx context.Context, userID string) (auth.Principal, error) {
	e, err := a.user(ctx, userID)
	if err != nil {
		return auth.Principal{}, err
	}
	return auth.Principal{UserID: userID, Admin: e.admin, Kind: auth.KindSession}, nil
}

// OwnerName answers the display name of the site's owner, for the page a signed-in visitor who may
// not view the site is given. A site with no owner is answered without a store read, the same guard
// the two decisions carry, and an owner whose row is gone has no name rather than being a failure:
// the page says who to ask when it can, and stands on its own when it cannot.
func (a *StoreAccess) OwnerName(ctx context.Context, site *store.Site) (string, error) {
	if site.OwnerID == "" {
		return "", nil
	}
	e, err := a.user(ctx, site.OwnerID)
	if err != nil {
		return "", err
	}
	return e.name, nil
}

func (a *StoreAccess) CanView(ctx context.Context, userID string, site *store.Site) (bool, error) {
	// The two answers the row settles alone are given without a store read. They agree with the
	// table in internal/access, which is still what decides the rest.
	//
	// The owner test carries internal/access's guard on the empty id rather than a bare equality:
	// an anonymous visitor arrives here with no user id, a Site literal or an older row can carry
	// no owner, and the two empties matching would open a private site to everyone.
	if isOwner(userID, site) || site.Visibility == store.VisibilityPublic || site.Visibility == "" {
		return true, nil
	}
	if userID == "" {
		return false, nil
	}
	p, err := a.principal(ctx, userID)
	if err != nil {
		return false, err
	}
	return access.CanView(ctx, a.grants, p, site)
}

func (a *StoreAccess) CanManage(ctx context.Context, userID string, site *store.Site) (bool, error) {
	if isOwner(userID, site) {
		return true, nil
	}
	if userID == "" {
		return false, nil
	}
	p, err := a.principal(ctx, userID)
	if err != nil {
		return false, err
	}
	return access.CanManage(p, site), nil
}

// The empty id is nobody, which internal/access settles without a lookup too, and settling it here
// keeps a store read off the path of a visitor who has no chance of being an admin. It matters most
// on a version's own host: those addresses are guessable, so an anonymous request to one would
// otherwise make that visitor's answer depend on the user table, where the same request to the
// site's own address depends on nothing. The answer is unchanged either way, since users.Get("") is
// a miss and a miss is not an admin; what changes is that a store that is down cannot turn the
// refusal into a 503, and that a stranger cannot put load on the user table by guessing hosts.
//
// isOwner is the one fast path both answers share, and it is the same claim internal/access makes:
// nobody owns a site, so an empty id matches no owner and an empty owner is matched by no id.
func isOwner(userID string, site *store.Site) bool {
	return userID != "" && userID == site.OwnerID
}
