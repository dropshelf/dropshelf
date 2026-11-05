package serve

import (
	"context"
	"errors"
	"time"

	"github.com/dropshelf/dropshelf/internal/access"
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/usercache"
)

// Access is what the drop host asks about a visitor and a drop. The visitor principal on this host
// carries a user id and nothing else, so both decisions need the user row for the admin flag, which
// is why this is an interface over the store rather than a call into internal/access directly.
//
// OwnerName is on the same interface for the same reason: it is another question about a user row,
// and the one page that asks it is written by this host. It answers the owner's display name, which
// may be empty when the row holds none or when nobody owns the drop, and an error only when the
// store did not answer. It is deliberately the name alone: the page it feeds must carry no address
// and no id.
type Access interface {
	CanView(ctx context.Context, userID string, drop *store.Drop) (bool, error)
	CanEdit(ctx context.Context, userID string, drop *store.Drop) (bool, error)
	OwnerName(ctx context.Context, drop *store.Drop) (string, error)
}

// userEntry is what a drop host takes from a user row: the admin flag both decisions turn on, the
// display name the restricted page shows, and the credential state every visitor cookie is checked
// against. Nothing else is read off the row, and the address in particular is not, so there is no
// path from here to it for a page to reach.
type userEntry struct {
	admin      bool
	name       string
	missing    bool
	disabled   bool
	validAfter *time.Time
}

// StoreAccess answers over the store. Grants are read fresh on every call, which is what makes a
// removal immediate; only the user row is cached, in the replica's user cache (internal/usercache),
// which the control plane's session check reads through as well. So a demoted admin loses sight of
// restricted drops within the same window they lose the dashboard's admin view, and one Invalidate
// reaches both, with the same guard against a read already in flight putting the old row back.
type StoreAccess struct {
	users  *usercache.Cache
	grants store.GrantRepo
}

// NewStoreAccess builds a StoreAccess with a user cache of its own. The server builds one with
// NewStoreAccessWith instead, over the cache the session check shares.
func NewStoreAccess(st store.Store, now func() time.Time) *StoreAccess {
	return NewStoreAccessWith(usercache.New(st.Users(), now), st.Grants())
}

func NewStoreAccessWith(users *usercache.Cache, grants store.GrantRepo) *StoreAccess {
	return &StoreAccess{users: users, grants: grants}
}

// Cache is the user cache this StoreAccess reads through, for the session check to share.
func (a *StoreAccess) Cache() *usercache.Cache { return a.users }

// user is the one read of a user row this type makes, and every answer that needs one goes through
// it, so the admin flag and the owner's name are one cached row rather than two reads of the same
// table. A row that is gone is an entry with nothing in it, which is not an admin and has no name; a
// store that did not answer is an error.
func (a *StoreAccess) user(ctx context.Context, userID string) (userEntry, error) {
	return entryOf(a.users.Get(ctx, userID))
}

func entryOf(u *store.User, err error) (userEntry, error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return userEntry{missing: true}, nil
	case err != nil:
		return userEntry{}, err
	}
	return userEntry{admin: u.IsAdmin, name: u.Name, disabled: u.DisabledAt != nil, validAfter: u.SessionsValidAfter}, nil
}

// principal is the visitor as internal/access wants it: the id and the admin flag. A user row that
// is gone is not an admin; a store that does not answer is an error the caller turns into a 503.
func (a *StoreAccess) principal(ctx context.Context, userID string) (auth.Principal, error) {
	e, err := a.user(ctx, userID)
	if err != nil {
		return auth.Principal{}, err
	}
	// A disabled admin loses sight of restricted drops within the window too.
	return auth.Principal{UserID: userID, Admin: e.admin && !e.disabled, Kind: auth.KindSession}, nil
}

// UserState is what a credential check needs from a user row: whether the row is there, whether
// the member is disabled, and the sign-out instant. It is read through the same cached row the
// admin flag and the owner's name come from, so a drop host costs one user read per 30 seconds
// per member whatever it asks (design section 3.2).
type UserState struct {
	Missing            bool
	Disabled           bool
	SessionsValidAfter *time.Time
}

// UserGate answers UserState; *StoreAccess is the one implementation the server wires. UserState may
// be up to the cache window old. FreshUserState is the row as it is now, for the one decision a stale
// answer would make permanent: renewing a cookie, whose new stamp would fall after a sign-out the
// cache has not seen yet and so outlive it.
type UserGate interface {
	UserState(ctx context.Context, userID string) (UserState, error)
	FreshUserState(ctx context.Context, userID string) (UserState, error)
}

func (a *StoreAccess) UserState(ctx context.Context, userID string) (UserState, error) {
	e, err := a.user(ctx, userID)
	if err != nil {
		return UserState{}, err
	}
	return e.state(), nil
}

func (a *StoreAccess) FreshUserState(ctx context.Context, userID string) (UserState, error) {
	e, err := entryOf(a.users.Fresh(ctx, userID))
	if err != nil {
		return UserState{}, err
	}
	return e.state(), nil
}

// Invalidate drops a user's cached row, so this replica's next answer about them is read fresh. The
// cache is shared with the session check, so this is the same call SessionAuth.Invalidate makes.
func (a *StoreAccess) Invalidate(userID string) {
	a.users.Invalidate(userID)
}

func (e userEntry) state() UserState {
	return UserState{Missing: e.missing, Disabled: e.disabled, SessionsValidAfter: e.validAfter}
}

// OwnerName answers the display name of the drop's owner, for the page a signed-in visitor who may
// not view the drop is given. A drop with no owner is answered without a store read, the same guard
// the two decisions carry, and an owner whose row is gone has no name rather than being a failure:
// the page says who to ask when it can, and stands on its own when it cannot.
func (a *StoreAccess) OwnerName(ctx context.Context, drop *store.Drop) (string, error) {
	if drop.OwnerID == "" {
		return "", nil
	}
	e, err := a.user(ctx, drop.OwnerID)
	if err != nil {
		return "", err
	}
	return e.name, nil
}

func (a *StoreAccess) CanView(ctx context.Context, userID string, drop *store.Drop) (bool, error) {
	// The two answers the row settles alone are given without a store read. They agree with the
	// table in internal/access, which is still what decides the rest.
	//
	// The owner test carries internal/access's guard on the empty id rather than a bare equality:
	// an anonymous visitor arrives here with no user id, a Drop literal or an older row can carry
	// no owner, and the two empties matching would open a restricted drop to everyone.
	if isOwner(userID, drop) || drop.Visibility == store.VisibilityPublic || drop.Visibility == "" {
		return true, nil
	}
	if userID == "" {
		return false, nil
	}
	p, err := a.principal(ctx, userID)
	if err != nil {
		return false, err
	}
	return access.CanView(ctx, a.grants, p, drop)
}

func (a *StoreAccess) CanEdit(ctx context.Context, userID string, drop *store.Drop) (bool, error) {
	if isOwner(userID, drop) {
		return true, nil
	}
	if userID == "" {
		return false, nil
	}
	p, err := a.principal(ctx, userID)
	if err != nil {
		return false, err
	}
	return access.CanEdit(ctx, a.grants, p, drop)
}

// The empty id is nobody, which internal/access settles without a lookup too, and settling it here
// keeps a store read off the path of a visitor who has no chance of being an admin. It matters most
// on a version's own host: those addresses are guessable, so an anonymous request to one would
// otherwise make that visitor's answer depend on the user table, where the same request to the
// drop's own address depends on nothing. The answer is unchanged either way, since users.Get("") is
// a miss and a miss is not an admin; what changes is that a store that is down cannot turn the
// refusal into a 503, and that a stranger cannot put load on the user table by guessing hosts.
//
// isOwner is the one fast path both answers share, and it is the same claim internal/access makes:
// nobody owns a drop, so an empty id matches no owner and an empty owner is matched by no id.
func isOwner(userID string, drop *store.Drop) bool {
	return userID != "" && userID == drop.OwnerID
}
