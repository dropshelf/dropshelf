package auth

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth/authtest"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

var T0 = time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)

func openStore(t *testing.T) store.Store {
	db := lifecycletest.Postgres(t)
	return db
}

func identity(sub, email string, verified bool) *Identity {
	return &Identity{Subject: "https://iss|" + sub, Email: email, EmailVerified: verified, Name: "N " + sub, Claims: map[string]any{}}
}

// cookieNames indexes a response's cookies by name, so a test can assert that one was never set.
func cookieNames(rr *httptest.ResponseRecorder) map[string]*http.Cookie {
	m := map[string]*http.Cookie{}
	for _, c := range rr.Result().Cookies() {
		m[c.Name] = c
	}
	return m
}

func TestResolveUserCreatesLinksAndRefuses(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	admins := config.AdminsConfig{Emails: []string{"boss@example.com"}}

	// Somebody shares a restricted drop with an address that has no account yet, which is the case
	// the login path has to close: the grant is stored unresolved and only a login can fill in the
	// user id. The store is empty at this point, so the sharer is created here to own the drop.
	sharer := &store.User{ID: "SHARER", Email: "sharer@example.com", CreatedAt: T0, LastLoginAt: T0}
	require.NoError(t, st.Users().Create(ctx, sharer))
	granted := &store.Drop{Type: store.TypeSite, ID: "S-granted", Slug: "granted", OwnerID: sharer.ID, Visibility: store.VisibilityRestricted, CreatedAt: T0, UpdatedAt: T0}
	require.NoError(t, st.Drops().Create(ctx, granted))
	require.NoError(t, st.Grants().Add(ctx, &store.Grant{DropID: granted.ID, Email: "A@Example.com", AddedBy: sharer.ID, AddedAt: T0}))

	// First login creates the user and the identity.
	u, err := ResolveUser(ctx, st, identity("a", "a@example.com", true), admins, T0)
	require.NoError(t, err)
	role, err := st.Grants().Role(ctx, granted.ID, u.ID)
	require.NoError(t, err)
	require.Equal(t, store.RoleViewer, role, "a grant made before the first login resolves on it")
	require.Equal(t, "a@example.com", u.Email)
	require.False(t, u.IsAdmin)
	ident, err := st.Identities().Get(ctx, "https://iss|a")
	require.NoError(t, err)
	require.Equal(t, u.ID, ident.UserID)

	// A second connection with the same verified email attaches to the existing user (Auth0 issues
	// one subject per connection).
	u2, err := ResolveUser(ctx, st, identity("a-google", "a@example.com", true), admins, T0.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, u.ID, u2.ID, "linked by verified email")
	require.True(t, u2.LastLoginAt.Equal(T0.Add(time.Hour)))

	// An unverified email may not attach to an existing account.
	_, err = ResolveUser(ctx, st, identity("a-unverified", "a@example.com", false), admins, T0)
	require.ErrorIs(t, err, ErrEmailConflict)

	// The admin flag is recomputed on every login from config.
	boss, err := ResolveUser(ctx, st, identity("b", "boss@example.com", true), admins, T0)
	require.NoError(t, err)
	require.True(t, boss.IsAdmin)
	demoted, err := ResolveUser(ctx, st, identity("b", "boss@example.com", true), config.AdminsConfig{}, T0)
	require.NoError(t, err)
	require.False(t, demoted.IsAdmin, "no longer listed, no longer admin")

	// A disabled user is refused, and the row is not touched. The row is read first to pin what
	// last_login_at holds going in, so the assertion after the refused login below is a comparison
	// against a known value rather than against whatever the disable happened to leave.
	fresh, err := st.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.True(t, fresh.LastLoginAt.Equal(T0.Add(time.Hour)))
	dis := T0.Add(time.Minute)
	require.NoError(t, st.Users().SetDisabled(ctx, u.ID, &dis))
	disabled, err := st.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.NotNil(t, disabled.DisabledAt, "the user really is disabled going into the login below")
	_, err = ResolveUser(ctx, st, identity("a", "a@example.com", true), admins, T0.Add(2*time.Hour))
	require.ErrorIs(t, err, ErrUserDisabled)
	again, err := st.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.True(t, again.LastLoginAt.Equal(T0.Add(time.Hour)), "refused logins leave last_login_at alone")
	againIdent, err := st.Identities().Get(ctx, "https://iss|a")
	require.NoError(t, err)
	require.True(t, againIdent.LastLoginAt.Equal(T0), "and leave the identity row alone")

	// Nor may a brand new subject attach to that disabled account: a second connection at the IdP
	// must not be a way around disabling.
	_, err = ResolveUser(ctx, st, identity("a-new-connection", "a@example.com", true), admins, T0.Add(3*time.Hour))
	require.ErrorIs(t, err, ErrUserDisabled)
	_, err = st.Identities().Get(ctx, "https://iss|a-new-connection")
	require.ErrorIs(t, err, store.ErrNotFound, "and no identity row is left behind")
}

// disableAfterRead disables the user row immediately after ResolveUser has read it, through the
// login's own transaction so a single-writer driver cannot deadlock on it. From the login's point of
// view the result is what a Postgres READ COMMITTED interleaving produces: the user value it is
// holding says enabled, the row says disabled, and its write is still to come.
type disableAfterRead struct {
	store.Store
	at time.Time
}

func (d *disableAfterRead) Tx(ctx context.Context, fn func(store.Store) error) error {
	return d.Store.Tx(ctx, func(tx store.Store) error {
		return fn(&disableAfterReadTx{Store: tx, at: d.at})
	})
}

type disableAfterReadTx struct {
	store.Store
	at   time.Time
	once sync.Once
	err  error
}

func (d *disableAfterReadTx) Users() store.UserRepo {
	return &disableAfterReadUsers{UserRepo: d.Store.Users(), tx: d}
}

type disableAfterReadUsers struct {
	store.UserRepo
	tx *disableAfterReadTx
}

func (u *disableAfterReadUsers) Get(ctx context.Context, id string) (*store.User, error) {
	got, err := u.UserRepo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	u.tx.once.Do(func() { u.tx.err = u.SetDisabled(ctx, id, &u.tx.at) })
	if u.tx.err != nil {
		return nil, u.tx.err
	}
	return got, nil
}

// A disable that lands between the login's user read and the login's write has to stand. The login
// holds a user value from before the disable, so a whole-row write would carry its stale nil
// disabled_at back to the database and re-enable the account for good: dropping the cached copy
// cannot repair a persisted NULL, and every later request would authenticate a departed person.
// This is why ResolveUser writes with UpdateProfile, which owns the profile columns and not
// disabled_at. The gate above makes the interleaving deterministic.
func TestResolveUserCannotUndoAConcurrentDisable(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	u, err := ResolveUser(ctx, st, identity("a", "a@example.com", true), config.AdminsConfig{}, T0)
	require.NoError(t, err)
	require.False(t, u.IsAdmin)

	dis := T0.Add(time.Minute)
	admins := config.AdminsConfig{Emails: []string{"a@example.com"}}
	got, err := ResolveUser(ctx, &disableAfterRead{Store: st, at: dis}, identity("a", "a@example.com", true), admins, T0.Add(time.Hour))
	require.NoError(t, err, "the login read an enabled row, so it runs to completion")
	require.Equal(t, u.ID, got.ID)

	after, err := st.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.NotNil(t, after.DisabledAt, "the disable must survive the login's write")
	require.True(t, after.DisabledAt.Equal(dis))
	// The login's own columns still land: the fix narrows what it writes, it does not drop the write.
	require.True(t, after.IsAdmin)
	require.True(t, after.LastLoginAt.Equal(T0.Add(time.Hour)))

	// And the next login is refused, which is the point of disabling.
	_, err = ResolveUser(ctx, st, identity("a", "a@example.com", true), admins, T0.Add(2*time.Hour))
	require.ErrorIs(t, err, ErrUserDisabled)
}

func TestResolveUserEmailChangeFailsClosedOnCollision(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	a, err := ResolveUser(ctx, st, identity("a", "a@example.com", true), config.AdminsConfig{}, T0)
	require.NoError(t, err)
	_, err = ResolveUser(ctx, st, identity("b", "b@example.com", true), config.AdminsConfig{}, T0)
	require.NoError(t, err)

	// Subject a's email changed at the IdP to one another user already has: fail closed.
	_, err = ResolveUser(ctx, st, identity("a", "b@example.com", true), config.AdminsConfig{}, T0)
	require.ErrorIs(t, err, ErrEmailConflict)
	unchanged, err := st.Users().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "a@example.com", unchanged.Email, "the refused login rolled back")

	// Changed to a free address: the row follows.
	moved, err := ResolveUser(ctx, st, identity("a", "a2@example.com", true), config.AdminsConfig{}, T0)
	require.NoError(t, err)
	require.Equal(t, a.ID, moved.ID)
	require.Equal(t, "a2@example.com", moved.Email)
}

// TestResolveUserCanonicalizesEmail pins the one address form the auth layer uses. The store compares
// emails byte for byte and its unique index does the same, so a case variant that is not canonicalised
// here is a different address to the database: it would neither link to nor be blocked by the account
// that already holds the address.
func TestResolveUserCanonicalizesEmail(t *testing.T) {
	t.Run("a new account is stored canonically", func(t *testing.T) {
		st := openStore(t)
		ctx := context.Background()
		admins := config.AdminsConfig{Emails: []string{"boss@example.com"}}
		u, err := ResolveUser(ctx, st, identity("boss", " BOSS@Example.com ", true), admins, T0)
		require.NoError(t, err)
		require.Equal(t, "boss@example.com", u.Email, "trimmed and lowercased before it is written")
		require.True(t, u.IsAdmin, "and the admin list is applied to the same canonical address")
		got, err := st.Users().GetByEmail(ctx, "boss@example.com")
		require.NoError(t, err)
		require.Equal(t, u.ID, got.ID)
	})

	t.Run("a mixed-case variant links to the existing account", func(t *testing.T) {
		st := openStore(t)
		ctx := context.Background()
		u, err := ResolveUser(ctx, st, identity("a", "a@example.com", true), config.AdminsConfig{}, T0)
		require.NoError(t, err)
		linked, err := ResolveUser(ctx, st, identity("a-upper", "A@Example.com", true), config.AdminsConfig{}, T0.Add(time.Hour))
		require.NoError(t, err)
		require.Equal(t, u.ID, linked.ID, "the same address in another case is the same address")
		require.Equal(t, "a@example.com", linked.Email)
		// No second row under the variant: the address resolves to the one account that holds it,
		// whichever case it is asked for. Both halves matter, because the store now compares
		// case-insensitively too: a row created under the variant would have a different id here.
		byVariant, err := st.Users().GetByEmail(ctx, "A@Example.com")
		require.NoError(t, err)
		require.Equal(t, u.ID, byVariant.ID)
		require.Equal(t, "a@example.com", byVariant.Email, "and the stored form is still the canonical one")
	})

	// The email-change branch writes the canonical address, and this is the only case that reaches
	// that write: the collision subtest below fails closed before it, and the move in
	// TestResolveUserEmailChangeFailsClosedOnCollision uses an address that is already lowercase, so
	// a write of the raw claim would be indistinguishable there.
	t.Run("a move to a free mixed-case address is stored canonically", func(t *testing.T) {
		st := openStore(t)
		ctx := context.Background()
		a, err := ResolveUser(ctx, st, identity("a", "a@example.com", true), config.AdminsConfig{}, T0)
		require.NoError(t, err)

		// Subject a's address changed at the IdP to one nobody holds, sent padded and in mixed case.
		moved, err := ResolveUser(ctx, st, identity("a", " A2@Example.COM ", true), config.AdminsConfig{}, T0.Add(time.Hour))
		require.NoError(t, err)
		require.Equal(t, a.ID, moved.ID, "the same subject, so the same account")
		require.Equal(t, "a2@example.com", moved.Email)

		stored, err := st.Users().Get(ctx, a.ID)
		require.NoError(t, err)
		require.Equal(t, "a2@example.com", stored.Email, "the row holds the canonical form, not the claim")
		_, err = st.Users().GetByEmail(ctx, "a2@example.com")
		require.NoError(t, err, "and the canonical address is what finds it")

		// The old address is free again, so it is a new account rather than a second row for this one.
		other, err := ResolveUser(ctx, st, identity("b", "a@example.com", true), config.AdminsConfig{}, T0.Add(2*time.Hour))
		require.NoError(t, err)
		require.NotEqual(t, a.ID, other.ID)
	})

	t.Run("a mixed-case collision fails closed", func(t *testing.T) {
		st := openStore(t)
		ctx := context.Background()
		a, err := ResolveUser(ctx, st, identity("a", "a@example.com", true), config.AdminsConfig{}, T0)
		require.NoError(t, err)
		b, err := ResolveUser(ctx, st, identity("b", "b@example.com", true), config.AdminsConfig{}, T0)
		require.NoError(t, err)

		// Subject b's address changed at the IdP to a case variant of a's. Byte-exact, the unique index
		// would take it and the instance would hold one address twice.
		_, err = ResolveUser(ctx, st, identity("b", "A@EXAMPLE.COM", true), config.AdminsConfig{}, T0.Add(time.Hour))
		require.ErrorIs(t, err, ErrEmailConflict)
		unchangedB, err := st.Users().Get(ctx, b.ID)
		require.NoError(t, err)
		require.Equal(t, "b@example.com", unchangedB.Email, "the refused login rolled back")
		unchangedA, err := st.Users().Get(ctx, a.ID)
		require.NoError(t, err)
		require.Equal(t, "a@example.com", unchangedA.Email, "and left the address's owner alone")
	})

	t.Run("a disabled account cannot be replaced through a case variant", func(t *testing.T) {
		st := openStore(t)
		ctx := context.Background()
		admins := config.AdminsConfig{Emails: []string{"a@example.com"}}
		u, err := ResolveUser(ctx, st, identity("a", "a@example.com", true), admins, T0)
		require.NoError(t, err)
		dis := T0.Add(time.Minute)
		require.NoError(t, st.Users().SetDisabled(ctx, u.ID, &dis))
		disabled, err := st.Users().Get(ctx, u.ID)
		require.NoError(t, err)
		require.NotNil(t, disabled.DisabledAt, "the account really is disabled going into the login below")

		_, err = ResolveUser(ctx, st, identity("a-upper", "A@Example.com", true), admins, T0.Add(time.Hour))
		require.ErrorIs(t, err, ErrUserDisabled, "disabled means disabled, whatever case the provider sends")
		// The variant still resolves to the one disabled account, so there is no enabled replacement
		// beside it and no way to carry the configured admin flag back through one.
		still, err := st.Users().GetByEmail(ctx, "A@Example.com")
		require.NoError(t, err)
		require.Equal(t, u.ID, still.ID, "no replacement account was created under the variant")
		require.NotNil(t, still.DisabledAt, "and the one that holds the address is still disabled")
		_, err = st.Identities().Get(ctx, "https://iss|a-upper")
		require.ErrorIs(t, err, store.ErrNotFound, "and no identity row left behind")
	})
}

func TestResolveUserRefusesAnIdentityWithoutAnEmail(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	first, err := ResolveUser(ctx, st, identity("no-email", "", true), config.AdminsConfig{}, T0)
	require.Error(t, err, "an identity with no email address cannot become a user row")
	require.Nil(t, first)
	_, err = st.Users().GetByEmail(ctx, "")
	require.ErrorIs(t, err, store.ErrNotFound, "and leaves no empty address behind for a later login to match")

	// And a second one is not linked to the first: an empty address must never be a match.
	_, err = ResolveUser(ctx, st, identity("no-email-2", "", true), config.AdminsConfig{}, T0)
	require.Error(t, err)
	_, err = st.Identities().Get(ctx, "https://iss|no-email-2")
	require.ErrorIs(t, err, store.ErrNotFound)

	// An address of nothing but space is the same case once it is canonicalised.
	_, err = ResolveUser(ctx, st, identity("blank-email", "   ", true), config.AdminsConfig{}, T0)
	require.Error(t, err)
	_, err = st.Identities().Get(ctx, "https://iss|blank-email")
	require.ErrorIs(t, err, store.ErrNotFound)
}

func TestIsAdminFromClaim(t *testing.T) {
	admins := config.AdminsConfig{Claim: config.ClaimConfig{Name: "https://drop.example.com/roles", Values: []string{"dropshelf-admin"}}}
	id := identity("x", "x@example.com", true)
	require.False(t, IsAdmin(id, admins))
	id.Claims["https://drop.example.com/roles"] = []any{"viewer", "dropshelf-admin"}
	require.True(t, IsAdmin(id, admins), "list claim")
	id.Claims["https://drop.example.com/roles"] = "dropshelf-admin"
	require.True(t, IsAdmin(id, admins), "string claim")
	id.Claims["https://drop.example.com/roles"] = "viewer"
	require.False(t, IsAdmin(id, admins), "a claim carrying no configured value is not admin")
	require.True(t, IsAdmin(identity("y", "BOSS@Example.com", true), config.AdminsConfig{Emails: []string{"boss@example.com"}}), "emails compare case-insensitively")
}

func TestValidReturnTo(t *testing.T) {
	pub, base := "https://drop.example.com", "drop.example.com"
	require.Equal(t, "https://drop.example.com/x", ValidReturnTo("https://drop.example.com/x", pub, base))
	require.Equal(t, "https://lunch.drop.example.com/a?b=1", ValidReturnTo("https://lunch.drop.example.com/a?b=1", pub, base))
	require.Empty(t, ValidReturnTo("http://drop.example.com/x", pub, base), "wrong scheme")
	require.Empty(t, ValidReturnTo("https://evil.example.com/", pub, base))
	require.Empty(t, ValidReturnTo("https://drop.example.com.evil.com/", pub, base))
	require.Empty(t, ValidReturnTo("https://a.b.drop.example.com/", pub, base), "one label only")
	require.Empty(t, ValidReturnTo("//drop.example.com/x", pub, base))
	require.Empty(t, ValidReturnTo("", pub, base))
	require.Empty(t, ValidReturnTo("https://user:pw@drop.example.com/x", pub, base), "no credentials in the URL")
	require.Empty(t, ValidReturnTo("https://drop.example.com:8443/x", pub, base), "wrong port")
	require.Equal(t, "http://x.drop.localhost:8080/", ValidReturnTo("http://x.drop.localhost:8080/", "http://drop.localhost:8080", "drop.localhost"), "dev over http with a port")

	// A version's own preview address is one label under the base domain, so it is a valid place to
	// come back to after signing in. That is what lets a signed-out manager follow a preview link
	// and land on the version rather than on the dashboard. It passes today only because the rule is
	// "one label" rather than "a slug", so it is pinned here: tightening this check to slug.Validate
	// would otherwise break every signed-out preview without a test saying so.
	const preview = "https://v7--lunch.drop.example.com/a?b=1"
	require.Equal(t, preview, ValidReturnTo(preview, pub, base))
}

func TestPublicOriginTakesTheHeaderForm(t *testing.T) {
	require.Equal(t, "https://drop.example.com", publicOrigin("https://drop.example.com:443/"), "a default port is never in the header")
	require.Equal(t, "https://drop.example.com", publicOrigin("HTTPS://Drop.Example.COM"))
	require.Equal(t, "http://drop.localhost:8080", publicOrigin("http://drop.localhost:8080"))
	require.Empty(t, publicOrigin("nonsense"))
	// The API's CSRF check compares the value config computes, and logout must accept the same one.
	require.Equal(t, config.ServerConfig{PublicBaseURL: "https://drop.example.com"}.PublicOrigin(),
		publicOrigin("https://drop.example.com"))
}

// loginFixture wires Login against the fake issuer with a real store and codec.
type loginFixture struct {
	iss   *authtest.Issuer
	login *Login
	mux   *http.ServeMux
	codec *Codec
	st    store.Store
	now   time.Time
}

func newLoginFixture(t *testing.T, admins config.AdminsConfig) *loginFixture {
	iss := authtest.New(t)
	iss.Sub = "auth0|arman"
	iss.Claims = map[string]any{"email": "arman@example.com", "email_verified": true, "name": "Arman"}
	ctx := oidc.ClientContext(context.Background(), iss.Client())
	p, err := NewOIDC(ctx, iss.Config(), "https://drop.example.com/auth/callback")
	require.NoError(t, err)
	codec, err := NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	st := openStore(t)
	f := &loginFixture{iss: iss, codec: codec, st: st, now: T0}
	// The driver stamps AuthState.IssuedAt from its own clock, and the callback measures authStateTTL
	// against Login.Now. Both read the fixture's clock, so the round trip takes no wall-clock time and
	// the test neither expires by accident nor depends on the hour it runs at.
	p.now = func() time.Time { return f.now }
	f.login = &Login{Provider: p, Codec: codec, Store: st, Admins: admins,
		PublicBaseURL: "https://drop.example.com", BaseDomain: "drop.example.com", SessionTTL: 24 * time.Hour,
		Now: func() time.Time { return f.now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	f.mux = http.NewServeMux()
	f.login.Routes(f.mux)
	return f
}

// beginLogin drives the first half of a browser login: GET /auth/login, then the issuer's immediate
// approval. It returns the login-state cookie and the callback URL the browser is sent back to.
func (f *loginFixture) beginLogin(t *testing.T, returnTo string) (*http.Cookie, string) {
	t.Helper()
	target := "https://drop.example.com/auth/login"
	if returnTo != "" {
		target += "?return_to=" + url.QueryEscape(returnTo)
	}
	rr := httptest.NewRecorder()
	f.mux.ServeHTTP(rr, httptest.NewRequest("GET", target, nil))
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	stateCookie := rr.Result().Cookies()
	require.Len(t, stateCookie, 1)
	require.Equal(t, "__Host-dropshelf_auth", stateCookie[0].Name)

	// A copy of the issuer's client, so the redirect policy set here never leaks into the OIDC driver's
	// own calls to the token endpoint, which share the original through oidc.ClientContext.
	client := *f.iss.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(rr.Header().Get("Location"))
	require.NoError(t, err)
	resp.Body.Close()
	return stateCookie[0], resp.Header.Get("Location")
}

// serveCallback replays the issuer's callback against the mux with the login-state cookie attached.
func (f *loginFixture) serveCallback(t *testing.T, state *http.Cookie, callbackURL string) *httptest.ResponseRecorder {
	t.Helper()
	cb := httptest.NewRequest("GET", callbackURL, nil)
	cb.AddCookie(state)
	rr := httptest.NewRecorder()
	f.mux.ServeHTTP(rr, cb)
	return rr
}

// completeBrowserLogin follows the whole redirect chain and returns the callback response.
func (f *loginFixture) completeBrowserLogin(t *testing.T, returnTo string) *httptest.ResponseRecorder {
	t.Helper()
	state, callbackURL := f.beginLogin(t, returnTo)
	return f.serveCallback(t, state, callbackURL)
}

func TestLoginSetsBothCookiesAndRedirects(t *testing.T) {
	f := newLoginFixture(t, config.AdminsConfig{Emails: []string{"arman@example.com"}})
	rr := f.completeBrowserLogin(t, "https://lunch.drop.example.com/menu")
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	require.Equal(t, "https://lunch.drop.example.com/menu", rr.Header().Get("Location"))

	names := cookieNames(rr)
	require.Contains(t, names, "__Host-dropshelf_session")
	require.Contains(t, names, "__Secure-dropshelf_visitor")
	require.Equal(t, -1, names["__Host-dropshelf_auth"].MaxAge, "state cookie cleared")

	var claims SessionClaims
	require.NoError(t, f.codec.Open(CookieSession, names["__Host-dropshelf_session"].Value, &claims))
	u, err := f.st.Users().Get(context.Background(), claims.UserID)
	require.NoError(t, err)
	require.Equal(t, "arman@example.com", u.Email)
	require.True(t, u.IsAdmin)
	require.Equal(t, T0.Unix(), claims.IssuedAt)
	require.Equal(t, T0.Add(24*time.Hour).Unix(), claims.ExpiresAt)

	var visitor SessionClaims
	require.NoError(t, f.codec.Open(CookieVisitor, names["__Secure-dropshelf_visitor"].Value, &visitor))
	require.Equal(t, claims.UserID, visitor.UserID)
	require.ErrorIs(t, f.codec.Open(CookieSession, names["__Secure-dropshelf_visitor"].Value, &visitor), ErrBadCookie, "kinds are bound")
}

// Spec 9.3 step 3 says every address in this step is canonicalised before it is looked up or stored,
// and the gate on allowedEmailDomains is part of the step: it split the raw claim on the "@" and
// compared the remainder, so a padded address was measured against a domain the configured list
// cannot match while ResolveUser went on to trim it. The mismatch refused the login rather than
// admitting one, but the two halves of the step must read the same string.
func TestLoginCanonicalisesTheAddressBeforeEveryGate(t *testing.T) {
	f := newLoginFixture(t, config.AdminsConfig{Emails: []string{"arman@example.com"}})
	f.login.AllowedEmailDomains = []string{"example.com"}
	f.iss.Claims["email"] = "  Arman@Example.COM  "

	rr := f.completeBrowserLogin(t, "")
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	names := cookieNames(rr)
	require.Contains(t, names, "__Host-dropshelf_session")

	var claims SessionClaims
	require.NoError(t, f.codec.Open(CookieSession, names["__Host-dropshelf_session"].Value, &claims))
	u, err := f.st.Users().Get(context.Background(), claims.UserID)
	require.NoError(t, err)
	require.Equal(t, "arman@example.com", u.Email, "stored canonically")
	require.True(t, u.IsAdmin, "and matched against the admin list in the same form")
}

// A login is the only path that rewrites is_admin, recomputing it from auth.admins on every sign-in,
// and the control plane trusts a cached user row for 30 seconds. Spec 9.3 step 6 and SECURITY.md both
// say a change to the flag takes effect at once on the replica that made it, so the login has to
// invalidate the way PATCH /admin/users does. Plan 2 closed this race for the admin endpoint and did
// not reach here, which left the case that reasoning was about: a demoted admin keeping the privilege
// for half a minute after their own login. The clock stands still in both halves below, so the cache
// is the only thing that can answer and the invalidation is the only difference between them.
func TestLoginInvalidatesTheUserCacheSoADemotionIsImmediate(t *testing.T) {
	ctx := context.Background()
	// signIn drives a whole browser login and returns the user id out of the session cookie it issued.
	signIn := func(t *testing.T, f *loginFixture) string {
		t.Helper()
		rr := f.completeBrowserLogin(t, "")
		require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
		sealed := cookieNames(rr)["__Host-dropshelf_session"]
		require.NotNil(t, sealed, "the login issued a session")
		var claims SessionClaims
		require.NoError(t, f.codec.Open(CookieSession, sealed.Value, &claims))
		return claims.UserID
	}
	// isAdmin asks the control-plane authenticator what this user is now, which is the read the cache
	// answers and the read every authorization decision is made from.
	isAdmin := func(t *testing.T, f *loginFixture, s *SessionAuth, id string) bool {
		t.Helper()
		claims := SessionClaims{UserID: id, IssuedAt: f.now.Unix(), ExpiresAt: f.now.Add(time.Hour).Unix()}
		p, err := s.Authenticate(withSession(t, f.codec, claims))
		require.NoError(t, err)
		return p.Admin
	}
	sessionsFor := func(f *loginFixture) *SessionAuth {
		return &SessionAuth{Codec: f.codec, Store: f.st, TTL: time.Hour, Now: func() time.Time { return f.now }}
	}

	t.Run("uninvalidated, the cached row keeps the privilege for the whole window", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{Emails: []string{"arman@example.com"}})
		s := sessionsFor(f)
		id := signIn(t, f)
		require.True(t, isAdmin(t, f, s, id), "the row says admin, and this read caches it")

		// The operator takes the address out of auth.admins, and the user signs in again.
		f.login.Admins = config.AdminsConfig{}
		require.Equal(t, id, signIn(t, f), "the same subject, so the same account")
		u, err := f.st.Users().Get(ctx, id)
		require.NoError(t, err)
		require.False(t, u.IsAdmin, "the login wrote the demotion, so the cache is what answers below")
		require.True(t, isAdmin(t, f, s, id), "and it answers admin: this is the defect")

		f.now = f.now.Add(31 * time.Second)
		require.False(t, isAdmin(t, f, s, id), "nothing but the 30 second window ended it")
	})

	t.Run("invalidated, the request after the login is not an admin", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{Emails: []string{"arman@example.com"}})
		s := sessionsFor(f)
		// Reading the row from inside the hook is what pins the order: ResolveUser's transaction has
		// committed before the cache is told, so a read racing the invalidation cannot seed it with the
		// row this login replaced.
		var committed []bool
		f.login.OnUserChange = func(userID string) {
			u, err := f.st.Users().Get(ctx, userID)
			require.NoError(t, err)
			committed = append(committed, u.IsAdmin)
			s.Invalidate(userID)
		}
		id := signIn(t, f)
		require.True(t, isAdmin(t, f, s, id), "still an admin, and cached as one")

		f.login.Admins = config.AdminsConfig{}
		require.Equal(t, id, signIn(t, f))
		require.Equal(t, []bool{true, false}, committed, "each invalidation saw the login's own write")
		require.False(t, isAdmin(t, f, s, id), "the demotion is immediate")
		require.Equal(t, T0, f.now, "with the clock where it started, so no window was waited out")
	})
}

func TestLoginDropsForeignReturnURL(t *testing.T) {
	f := newLoginFixture(t, config.AdminsConfig{})
	rr := f.completeBrowserLogin(t, "https://evil.example.com/steal")
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Equal(t, "https://drop.example.com/", rr.Header().Get("Location"), "falls back to the dashboard")
}

func TestLoginDeniedPages(t *testing.T) {
	// noSession asserts that a refused login issued neither of the two credentials.
	noSession := func(t *testing.T, rr *httptest.ResponseRecorder) {
		t.Helper()
		names := cookieNames(rr)
		require.NotContains(t, names, "__Host-dropshelf_session", "no session issued")
		require.NotContains(t, names, "__Secure-dropshelf_visitor", "no visitor cookie issued")
	}
	t.Run("unverified email", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{})
		f.iss.Claims["email_verified"] = false
		rr := f.completeBrowserLogin(t, "")
		require.Equal(t, http.StatusForbidden, rr.Code)
		require.Contains(t, rr.Body.String(), "Your address isn’t verified at your organization’s sign-in.")
		noSession(t, rr)
	})
	t.Run("domain not allowed", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{})
		f.login.AllowedEmailDomains = []string{"other.example"}
		rr := f.completeBrowserLogin(t, "")
		require.Equal(t, http.StatusForbidden, rr.Code)
		require.Contains(t, rr.Body.String(), "arman@example.com can’t sign in here. Use your other.example address.")
		require.NotContains(t, rr.Body.String(), "auth:", "the error's own text never reaches the page")
		noSession(t, rr)
	})
	t.Run("disabled user", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{})
		require.Equal(t, http.StatusSeeOther, f.completeBrowserLogin(t, "").Code)
		u, err := f.st.Users().GetByEmail(context.Background(), "arman@example.com")
		require.NoError(t, err)
		dis := T0
		require.NoError(t, f.st.Users().SetDisabled(context.Background(), u.ID, &dis))
		disabled, err := f.st.Users().Get(context.Background(), u.ID)
		require.NoError(t, err)
		require.NotNil(t, disabled.DisabledAt, "the account really is disabled going into the login below")
		rr := f.completeBrowserLogin(t, "")
		require.Equal(t, http.StatusForbidden, rr.Code)
		require.Contains(t, rr.Body.String(), "Your account has been turned off. Ask a dropshelf admin to turn it back on.")
		noSession(t, rr)
	})
	t.Run("provider denied", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{})
		f.iss.Deny = true
		rr := f.completeBrowserLogin(t, "")
		require.Equal(t, http.StatusForbidden, rr.Code)
		require.Contains(t, rr.Body.String(), "Your organization’s sign-in said no.", "the refusal is named, not a generic failure")
		noSession(t, rr)
	})
	t.Run("missing state cookie", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{})
		rr := httptest.NewRecorder()
		f.mux.ServeHTTP(rr, httptest.NewRequest("GET", "https://drop.example.com/auth/callback?code=x&state=y", nil))
		require.Equal(t, http.StatusForbidden, rr.Code)
		require.Contains(t, rr.Body.String(), "Sign-in took too long and was stopped. Sign in again.")
		noSession(t, rr)
	})
	t.Run("login state older than its TTL", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{})
		state, callbackURL := f.beginLogin(t, "")
		// The cookie itself still verifies, so only the TTL check can refuse this callback.
		f.now = T0.Add(authStateTTL + time.Minute)
		rr := f.serveCallback(t, state, callbackURL)
		require.Equal(t, http.StatusForbidden, rr.Code)
		require.Contains(t, rr.Body.String(), "Sign-in took too long and was stopped. Sign in again.")
		noSession(t, rr)
	})
	t.Run("forged callback state", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{})
		state, callbackURL := f.beginLogin(t, "")
		u, err := url.Parse(callbackURL)
		require.NoError(t, err)
		q := u.Query()
		q.Set("state", "not-the-state-we-issued")
		u.RawQuery = q.Encode()
		rr := f.serveCallback(t, state, u.String())
		require.Equal(t, http.StatusForbidden, rr.Code)
		require.Contains(t, rr.Body.String(), "Sign-in didn’t finish. Sign in again.")
		noSession(t, rr)
	})
	t.Run("escapes values", func(t *testing.T) {
		f := newLoginFixture(t, config.AdminsConfig{})
		f.login.AllowedEmailDomains = []string{"<b>x</b>"}
		rr := f.completeBrowserLogin(t, "")
		require.NotContains(t, rr.Body.String(), "<b>x</b>")
		require.Contains(t, rr.Body.String(), "&lt;b&gt;x&lt;/b&gt;")
	})
}

// requireProblem asserts an RFC 9457 refusal. The HTML denial page is the exception for a login the
// browser was redirected to; logout is a state-changing POST and owes the global error format.
func requireProblem(t *testing.T, rr *httptest.ResponseRecorder, status int, instance string) {
	t.Helper()
	require.Equal(t, status, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.NotContains(t, rr.Body.String(), "<html", "not the HTML denial page")
	var p struct {
		Type     string `json:"type"`
		Title    string `json:"title"`
		Status   int    `json:"status"`
		Detail   string `json:"detail"`
		Instance string `json:"instance"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &p), rr.Body.String())
	require.Equal(t, "about:blank", p.Type)
	require.Equal(t, "Forbidden", p.Title)
	require.Equal(t, status, p.Status)
	require.NotEmpty(t, p.Detail)
	require.Equal(t, instance, p.Instance)
}

func TestLogoutClearsCookiesAndNeedsSameOrigin(t *testing.T) {
	f := newLoginFixture(t, config.AdminsConfig{})
	rr := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil)
	req.Header.Set("Origin", "https://drop.example.com")
	f.mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.True(t, strings.HasPrefix(rr.Header().Get("Location"), f.iss.URL()+"/logout?"), "RP-initiated logout at the issuer")
	cleared := 0
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge == -1 {
			cleared++
		}
	}
	require.Equal(t, 3, cleared, "the session, visitor and link cookies cleared")

	// The dashboard's sign-out is a plain HTML form: a form content type is accepted here.
	rr = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://drop.example.com/auth/logout", strings.NewReader("x=1"))
	req.Header.Set("Origin", "https://drop.example.com")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	f.mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusSeeOther, rr.Code, "logout applies the Origin rule only")

	// An absent Origin passes only on Sec-Fetch-Site, the same fallback the API applies.
	rr = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	f.mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusSeeOther, rr.Code)

	rr = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil)
	req.Header.Set("Origin", "https://evil.drop.example.com")
	f.mux.ServeHTTP(rr, req)
	requireProblem(t, rr, http.StatusForbidden, "/auth/logout")
	require.Empty(t, rr.Result().Cookies(), "a drop host cannot log the user out")

	// A present Origin is authoritative: fetch metadata cannot forgive a mismatch.
	rr = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil)
	req.Header.Set("Origin", "https://evil.drop.example.com")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	f.mux.ServeHTTP(rr, req)
	requireProblem(t, rr, http.StatusForbidden, "/auth/logout")

	rr = httptest.NewRecorder()
	f.mux.ServeHTTP(rr, httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil))
	requireProblem(t, rr, http.StatusForbidden, "/auth/logout")
	require.Empty(t, rr.Result().Cookies(), "no Origin and no fetch metadata never passes")
}

// failingWriter takes headers and a status but refuses the body, which is what a client that went away
// mid-response looks like to a handler.
type failingWriter struct {
	header http.Header
	status int
}

func (f *failingWriter) Header() http.Header {
	if f.header == nil {
		f.header = http.Header{}
	}
	return f.header
}

func (f *failingWriter) Write([]byte) (int, error) { return 0, errors.New("connection reset by peer") }

func (f *failingWriter) WriteHeader(status int) { f.status = status }

func TestRenderDeniedCommitsAWholePageOrReportsWhyNot(t *testing.T) {
	t.Run("the page is whole", func(t *testing.T) {
		rr := httptest.NewRecorder()
		require.NoError(t, RenderDenied(rr, "Your account has been disabled.", "https://drop.example.com/"))
		require.Equal(t, http.StatusForbidden, rr.Code)
		require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
		require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
		require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
		require.Contains(t, rr.Body.String(), "Your account has been disabled.")
		require.Contains(t, rr.Body.String(), `<h1>Sign in to dropshelf</h1>`, "one heading, the screen's own")
		require.Contains(t, rr.Body.String(), `href="https://drop.example.com/auth/login"`, "Sign in again starts a new sign-in on the same server")
		require.Contains(t, rr.Body.String(), `<p class="host">drop.example.com</p>`, "the instance's address at the foot")
		require.Contains(t, rr.Body.String(), "prefers-color-scheme: dark", "the page has a dark theme of its own")
		require.NotContains(t, rr.Body.String(), "an dropshelf admin")
		require.True(t, strings.HasSuffix(strings.TrimSpace(rr.Body.String()), "</html>"),
			"rendered before the status was committed, so the visitor gets the whole page")
	})

	t.Run("a template failure answers minimally rather than with half a page", func(t *testing.T) {
		original := pages
		t.Cleanup(func() { pages = original })
		pages = template.Must(template.New("denied.html").Parse(`<p>{{.Reason.Nope}}</p>`))
		rr := httptest.NewRecorder()
		err := RenderDenied(rr, "Your account has been disabled.", "https://drop.example.com/")
		require.Error(t, err, "the execution failure is reported, not discarded")
		require.Contains(t, err.Error(), "render denied page")
		require.Equal(t, http.StatusForbidden, rr.Code, "the refusal still stands")
		require.Equal(t, "text/plain; charset=utf-8", rr.Header().Get("Content-Type"))
		require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
		require.Equal(t, "Sign-in refused.\n", rr.Body.String(), "a sentence, not a truncated document")
	})

	t.Run("a write failure is reported", func(t *testing.T) {
		w := &failingWriter{}
		err := RenderDenied(w, "Your account has been disabled.", "https://drop.example.com/")
		require.ErrorContains(t, err, "write denied page")
		require.ErrorContains(t, err, "connection reset by peer")
		require.Equal(t, http.StatusForbidden, w.status)
	})
}

// TestRefusalWriteFailuresReachTheLog pins the other half of finding 3: a failure that cannot be
// answered, because the status is already on the wire, must still leave a trace.
func TestRefusalWriteFailuresReachTheLog(t *testing.T) {
	var logged strings.Builder
	l := &Login{PublicBaseURL: "https://drop.example.com", Log: slog.New(slog.NewTextHandler(&logged, nil))}

	w := &failingWriter{}
	l.deny(w, ErrUserDisabled)
	require.Equal(t, http.StatusForbidden, w.status)
	require.Contains(t, logged.String(), "render sign-in refusal")
	require.Contains(t, logged.String(), "connection reset by peer")

	// The logout refusal writes problem+json through the same discipline.
	logged.Reset()
	h := l.sameOriginPost(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("a cross-origin logout must not reach the handler")
	}))
	w = &failingWriter{}
	h.ServeHTTP(w, httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil))
	require.Equal(t, http.StatusForbidden, w.status)
	require.Contains(t, logged.String(), "write logout refusal")
	require.Contains(t, logged.String(), "connection reset by peer")
}

func TestNoneModeLoginRedirectsWithoutCookies(t *testing.T) {
	st := openStore(t)
	l := &Login{Provider: NoneProvider{}, Store: st, PublicBaseURL: "http://drop.localhost:8080", BaseDomain: "drop.localhost",
		SessionTTL: time.Hour, Now: func() time.Time { return T0 }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	mux := http.NewServeMux()
	l.Routes(mux)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "http://drop.localhost:8080/auth/login?return_to=http://x.drop.localhost:8080/", nil))
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Equal(t, "http://x.drop.localhost:8080/", rr.Header().Get("Location"))
	require.Empty(t, rr.Result().Cookies(), "no codec, no cookies")
	_, err := st.Identities().Get(context.Background(), LocalSubject)
	require.ErrorIs(t, err, store.ErrNotFound, "none mode never touches user rows from the login handler")

	// A foreign return URL is dropped here too, and logout without a codec still ends at the dashboard.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "http://drop.localhost:8080/auth/login?return_to=https://evil.example.com/", nil))
	require.Equal(t, "http://drop.localhost:8080/", rr.Header().Get("Location"))

	// A bookmarked callback URL in none mode has no cookie to read and no codec to read it with. It
	// must refuse rather than dereference the nil codec.
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "http://drop.localhost:8080/auth/callback?code=x&state=y", nil))
	require.Equal(t, http.StatusForbidden, rr.Code)

	rr = httptest.NewRecorder()
	req := httptest.NewRequest("POST", "http://drop.localhost:8080/auth/logout", nil)
	req.Header.Set("Origin", "http://drop.localhost:8080")
	mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Equal(t, "http://drop.localhost:8080/", rr.Header().Get("Location"), "no upstream session to end")
	require.Empty(t, rr.Result().Cookies())
}

func TestLogoutRecordsTheSignOutAndInvalidates(t *testing.T) {
	f := newLoginFixture(t, config.AdminsConfig{})
	var invalidated []string
	f.login.OnUserChange = func(id string) { invalidated = append(invalidated, id) }
	ctx := context.Background()
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	sealed, err := f.codec.Seal(CookieSession, SessionClaims{UserID: "U", IssuedAt: f.now.Unix(), ExpiresAt: f.now.Add(time.Hour).Unix()})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil)
	req.Header.Set("Origin", "https://drop.example.com")
	req.AddCookie(&http.Cookie{Name: f.codec.Name(CookieSession), Value: sealed})
	rr := httptest.NewRecorder()
	f.mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	got, err := f.st.Users().Get(ctx, "U")
	require.NoError(t, err)
	require.NotNil(t, got.SessionsValidAfter, "logout records the instant")
	require.True(t, got.SessionsValidAfter.Equal(f.now))
	require.Equal(t, []string{"U"}, invalidated, "and drops this replica's cached row so the refusal is immediate")
	cleared := 0
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge == -1 {
			cleared++
		}
	}
	require.Equal(t, 3, cleared, "all three cookies are still cleared in this browser")

	// Without a session cookie there is nothing to record and nothing to invalidate.
	rr = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil)
	req.Header.Set("Origin", "https://drop.example.com")
	f.mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Len(t, invalidated, 1)
}

// The column is millisecond precision and a cookie's IssuedAt is seconds, so the second the sign-out
// falls in is ambiguous: a cookie stamped with it may have been minted just before the sign-out as well
// as just after. The whole second is refused, since a renewal minted in it from a copied cookie must
// not outlive the sign-out; a member signing straight back in is stamped past it instead, below.
func TestSignedOutRefusesTheWholeSignOutSecond(t *testing.T) {
	at := time.Date(2026, 9, 7, 12, 0, 0, 600_000_000, time.UTC)
	require.True(t, SignedOut(at.Add(-time.Second).Unix(), &at), "issued in the second before")
	require.True(t, SignedOut(at.Unix(), &at), "issued in the same second, before or after the instant")
	require.False(t, SignedOut(at.Add(time.Second).Unix(), &at), "issued in the next second")
	require.False(t, SignedOut(0, nil), "never signed out")
	exact := time.Date(2026, 9, 7, 12, 0, 1, 0, time.UTC)
	require.True(t, SignedOut(exact.Unix(), &exact), "a sign-out on a second boundary refuses that second")
	require.False(t, SignedOut(exact.Unix()+1, &exact))
}

// A member who signs out and signs straight back in within one second gets cookies stamped with the
// next second, which the sign-out does not reach, rather than cookies it refuses.
func TestLoginInTheSignOutSecondIsStampedPastIt(t *testing.T) {
	f := newLoginFixture(t, config.AdminsConfig{})
	rr := f.completeBrowserLogin(t, "")
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	first := cookieNames(rr)["__Host-dropshelf_session"]
	require.NotNil(t, first)

	f.now = T0.Add(500 * time.Millisecond)
	req := httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil)
	req.Header.Set("Origin", "https://drop.example.com")
	req.AddCookie(first)
	out := httptest.NewRecorder()
	f.mux.ServeHTTP(out, req)
	require.Equal(t, http.StatusSeeOther, out.Code)

	f.now = T0.Add(700 * time.Millisecond)
	rr = f.completeBrowserLogin(t, "")
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	names := cookieNames(rr)
	for _, kind := range []CookieKind{CookieSession, CookieVisitor} {
		var claims SessionClaims
		require.NoError(t, f.codec.Open(kind, names[f.codec.Name(kind)].Value, &claims))
		require.Equal(t, T0.Unix()+1, claims.IssuedAt, "stamped with the second after the sign-out")
		require.Equal(t, T0.Unix()+1+int64((24*time.Hour).Seconds()), claims.ExpiresAt, "and its lifetime counts from that stamp")
	}

	s := &SessionAuth{Codec: f.codec, Store: f.st, TTL: 24 * time.Hour, Now: func() time.Time { return f.now }}
	r := httptest.NewRequest("GET", "https://drop.example.com/api/v1/me", nil)
	r.AddCookie(names["__Host-dropshelf_session"])
	_, err := s.Authenticate(r)
	require.NoError(t, err, "the new session is good")
	r = httptest.NewRequest("GET", "https://drop.example.com/api/v1/me", nil)
	r.AddCookie(first)
	_, err = s.Authenticate(r)
	require.ErrorIs(t, err, ErrUnauthenticated, "and the old one, from the same second, is not")
}

// An expired session cookie still unseals, but it no longer speaks for the member: a logout carrying
// one clears this browser's cookies and signs nobody out everywhere. Otherwise any old copy of a
// session cookie could sign its member out of every device, as often as it liked.
func TestLogoutWithAnExpiredSessionRecordsNothing(t *testing.T) {
	f := newLoginFixture(t, config.AdminsConfig{})
	var invalidated []string
	f.login.OnUserChange = func(id string) { invalidated = append(invalidated, id) }
	ctx := context.Background()
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	sealed, err := f.codec.Seal(CookieSession, SessionClaims{UserID: "U", IssuedAt: f.now.Add(-2 * time.Hour).Unix(), ExpiresAt: f.now.Add(-time.Hour).Unix()})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "https://drop.example.com/auth/logout", nil)
	req.Header.Set("Origin", "https://drop.example.com")
	req.AddCookie(&http.Cookie{Name: f.codec.Name(CookieSession), Value: sealed})
	rr := httptest.NewRecorder()
	f.mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	got, err := f.st.Users().Get(ctx, "U")
	require.NoError(t, err)
	require.Nil(t, got.SessionsValidAfter, "an expired cookie records no sign-out")
	require.Empty(t, invalidated)
	cleared := 0
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge == -1 {
			cleared++
		}
	}
	require.Equal(t, 3, cleared, "this browser's three cookies are still cleared")
}

func TestALoginReplacesGroups(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	id := identity("g", "g@example.com", true)
	id.Groups = []string{"a"}
	u, err := ResolveUser(ctx, st, id, config.AdminsConfig{}, T0)
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, u.Groups)
	stored, err := st.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"a"}, stored.Groups)

	id.Groups = []string{"b"}
	_, err = ResolveUser(ctx, st, id, config.AdminsConfig{}, T0.Add(time.Hour))
	require.NoError(t, err)
	stored, err = st.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"b"}, stored.Groups)
}

func TestOrListReadsAsASentence(t *testing.T) {
	require.Equal(t, "", orList(nil))
	require.Equal(t, "example.com", orList([]string{"example.com"}))
	require.Equal(t, "a.example or b.example", orList([]string{"a.example", "b.example"}))
	require.Equal(t, "a.example, b.example or c.example", orList([]string{"a.example", "b.example", "c.example"}))
}

func TestDomainErrorKeepsItsLogWordingAndItsSentinel(t *testing.T) {
	err := error(&domainError{email: "kari@gmail.com", domains: []string{"example.com"}})
	require.ErrorIs(t, err, ErrEmailNotAllowed)
	require.Equal(t, "auth: email domain is not allowed: kari@gmail.com is not in example.com", err.Error())
}
