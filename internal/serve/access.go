package serve

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/dropshelf/dropshelf/internal/access"
	"github.com/dropshelf/dropshelf/internal/auth"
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

type adminEntry struct {
	admin bool
	at    time.Time
}

// StoreAccess answers over the store. Grants are read fresh on every call, which is what makes a
// removal immediate; only the admin flag is cached, and only for adminTTL.
type StoreAccess struct {
	users  store.UserRepo
	grants store.GrantRepo
	now    func() time.Time

	mu     sync.Mutex
	admins map[string]adminEntry
}

func NewStoreAccess(st store.Store, now func() time.Time) *StoreAccess {
	return &StoreAccess{users: st.Users(), grants: st.Grants(), now: now, admins: map[string]adminEntry{}}
}

// principal is the visitor as internal/access wants it: the id and the admin flag. A user row that
// is gone is not an admin; a store that does not answer is an error the caller turns into a 503.
func (a *StoreAccess) principal(ctx context.Context, userID string) (auth.Principal, error) {
	now := a.now()
	a.mu.Lock()
	e, ok := a.admins[userID]
	a.mu.Unlock()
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
		a.mu.Lock()
		a.admins[userID] = e
		a.mu.Unlock()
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
	p, err := a.principal(ctx, userID)
	if err != nil {
		return false, err
	}
	return access.CanManage(p, site), nil
}

// isOwner is the one fast path both answers share, and it is the same claim internal/access makes:
// nobody owns a site, so an empty id matches no owner and an empty owner is matched by no id.
func isOwner(userID string, site *store.Site) bool {
	return userID != "" && userID == site.OwnerID
}
