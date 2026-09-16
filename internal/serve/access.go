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
// carries a user id and nothing else, so both answers need the user row for the admin flag, which
// is why this is an interface over the store rather than a call into internal/access directly.
type Access interface {
	CanView(ctx context.Context, userID string, site *store.Site) (bool, error)
	CanManage(ctx context.Context, userID string, site *store.Site) (bool, error)
}

// adminTTL is how long a user's admin flag is trusted here before the row is re-read. It is the
// control plane's userCacheTTL (auth/session.go), so a demoted admin loses sight of private sites
// within the same window they lose the dashboard's admin view.
const adminTTL = 30 * time.Second

// adminCacheMax is how many visitors the admin flag is remembered for, in the style of slugCacheMax
// next door and for the same reason: the TTL bounds how stale an entry may be, and nothing bounds how
// many entries a long-lived process accumulates. Every user id a site host has ever been shown is one
// of them, ghosts and the empty id included, and none of them expire out of a plain map. The entries
// are two words each, so the cap is about the map not growing without end rather than about memory.
const adminCacheMax = 10000

type adminEntry struct {
	admin bool
	at    time.Time
}

// StoreAccess answers over the store. Grants are read fresh on every call, which is what makes a
// removal immediate; only the admin flag is cached, and only for adminTTL.
//
// The cache is the same LRU the slug cache uses, with every entry counting as one, so it needs no
// lock of its own and a flood of unknown ids evicts the coldest entries rather than growing.
type StoreAccess struct {
	users  store.UserRepo
	grants store.GrantRepo
	now    func() time.Time
	admins *lru.LRU[adminEntry]
}

func NewStoreAccess(st store.Store, now func() time.Time) *StoreAccess {
	return &StoreAccess{users: st.Users(), grants: st.Grants(), now: now, admins: newAdminCache()}
}

// newAdminCache is the one place the bound is applied, so every StoreAccess is bounded and the test
// that proves it is looking at the cache production builds rather than a copy of it.
func newAdminCache() *lru.LRU[adminEntry] {
	return lru.New(adminCacheMax, func(adminEntry) int64 { return 1 })
}

// principal is the visitor as internal/access wants it: the id and the admin flag. A user row that
// is gone is not an admin; a store that does not answer is an error the caller turns into a 503.
func (a *StoreAccess) principal(ctx context.Context, userID string) (auth.Principal, error) {
	now := a.now()
	e, ok := a.admins.Get(userID)
	if !ok || now.Sub(e.at) >= adminTTL {
		u, err := a.users.Get(ctx, userID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			e = adminEntry{admin: false, at: now}
		case err != nil:
			return auth.Principal{}, err
		case u == nil:
			// A nil user with a nil error breaks UserRepo's contract. Reading the flag off the nil
			// would panic and assuming one would hand a stranger an admin's sight of every private
			// site, so it is a fault the caller answers 503 to, like errNoPrincipal in handler.go.
			return auth.Principal{}, errors.New("serve: user repository answered with no user and no error")
		default:
			e = adminEntry{admin: u.IsAdmin, at: now}
		}
		a.admins.Add(userID, e)
	}
	return auth.Principal{UserID: userID, Admin: e.admin, Kind: auth.KindSession}, nil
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
// on the preview cookie: a planted cookie carried by an anonymous visitor to a public site would
// otherwise make that visitor's answer depend on the user table, where the same request without the
// cookie depends on nothing. The answer is unchanged either way, since users.Get("") is a miss and a
// miss is not an admin; what changes is that a store that is down cannot turn the refusal into a 503.
//
// isOwner is the one fast path both answers share, and it is the same claim internal/access makes:
// nobody owns a site, so an empty id matches no owner and an empty owner is matched by no id.
func isOwner(userID string, site *store.Site) bool {
	return userID != "" && userID == site.OwnerID
}
