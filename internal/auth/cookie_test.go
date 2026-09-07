package auth

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var secrets = []string{"0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"}

func TestCookieNamesFollowTheScheme(t *testing.T) {
	https, err := NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	require.Equal(t, "__Host-dropshelf_session", https.Name(CookieSession))
	require.Equal(t, "__Secure-dropshelf_visitor", https.Name(CookieVisitor))
	require.Equal(t, "__Host-dropshelf_auth", https.Name(CookieAuthState))

	http_, err := NewCodec(secrets, false, "drop.localhost")
	require.NoError(t, err)
	require.Equal(t, "dropshelf_session", http_.Name(CookieSession), "no prefixes over plain http")
	require.Equal(t, "dropshelf_visitor", http_.Name(CookieVisitor))
}

func TestSealOpenRoundTripAndKindBinding(t *testing.T) {
	c, err := NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	in := SessionClaims{UserID: "U1", IssuedAt: 100, ExpiresAt: 200}
	sealed, err := c.Seal(CookieSession, in)
	require.NoError(t, err)
	var out SessionClaims
	require.NoError(t, c.Open(CookieSession, sealed, &out))
	require.Equal(t, in, out)

	// The kind is associated data: a visitor cookie can never verify as a session cookie.
	require.ErrorIs(t, c.Open(CookieVisitor, sealed, &out), ErrBadCookie)

	// Tamper on the decoded bytes rather than on the base64 text. Overwriting the trailing base64
	// characters is not a reliable edit: the last character of this value carries only four
	// significant bits, so a fixed substitution leaves roughly one seal in a thousand byte-identical
	// and the assertion then fails for no reason. Flipping one bit of the authentication tag is what
	// Poly1305 rejects every time.
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	require.NoError(t, err)
	raw[len(raw)-1] ^= 0x01
	require.ErrorIs(t, c.Open(CookieSession, base64.RawURLEncoding.EncodeToString(raw), &out), ErrBadCookie, "tampered")

	require.ErrorIs(t, c.Open(CookieSession, "not base64!", &out), ErrBadCookie)
	require.ErrorIs(t, c.Open(CookieSession, "", &out), ErrBadCookie)
}

func TestRotationOpensOldCookies(t *testing.T) {
	old, err := NewCodec([]string{secrets[1]}, true, "d")
	require.NoError(t, err)
	sealed, err := old.Seal(CookieSession, SessionClaims{UserID: "U"})
	require.NoError(t, err)

	rotated, err := NewCodec(secrets, true, "d") // new secret first, old one still listed
	require.NoError(t, err)
	var out SessionClaims
	require.NoError(t, rotated.Open(CookieSession, sealed, &out), "old cookie still verifies")
	require.Equal(t, "U", out.UserID)

	fresh, err := rotated.Seal(CookieSession, SessionClaims{UserID: "V"})
	require.NoError(t, err)
	require.ErrorIs(t, old.Open(CookieSession, fresh, &out), ErrBadCookie, "the old codec cannot open a cookie sealed with the new key")
}

func TestSetClearAndFlags(t *testing.T) {
	c, err := NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	rr := httptest.NewRecorder()
	c.Set(rr, CookieSession, "v", time.Hour)
	c.Set(rr, CookieVisitor, "w", time.Hour)
	cookies := rr.Result().Cookies()
	require.Len(t, cookies, 2)
	byName := map[string]*http.Cookie{}
	for _, ck := range cookies {
		byName[ck.Name] = ck
	}
	s := byName["__Host-dropshelf_session"]
	require.True(t, s.HttpOnly)
	require.True(t, s.Secure)
	require.Equal(t, "/", s.Path)
	require.Empty(t, s.Domain, "__Host- forbids a Domain")
	require.Equal(t, http.SameSiteLaxMode, s.SameSite)
	require.Equal(t, 3600, s.MaxAge)
	v := byName["__Secure-dropshelf_visitor"]
	require.Equal(t, "drop.example.com", v.Domain, "the visitor cookie spans the site hosts")

	rr = httptest.NewRecorder()
	c.Clear(rr, CookieSession)
	cleared := rr.Result().Cookies()[0]
	require.Equal(t, -1, cleared.MaxAge)
	require.Empty(t, cleared.Value)

	plain, err := NewCodec(secrets, false, "drop.localhost")
	require.NoError(t, err)
	rr = httptest.NewRecorder()
	plain.Set(rr, CookieSession, "v", time.Hour)
	require.False(t, rr.Result().Cookies()[0].Secure, "http development drops Secure")
}

// A site host can plant a cookie with the session cookie's name (over http, where there is no __Host-
// protection). Read tries every candidate, so the planted one cannot cause a login loop.
func TestReadTriesEveryCookieOfTheName(t *testing.T) {
	c, err := NewCodec(secrets, false, "drop.localhost")
	require.NoError(t, err)
	good, err := c.Seal(CookieSession, SessionClaims{UserID: "REAL"})
	require.NoError(t, err)
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: c.Name(CookieSession), Value: "planted-garbage"})
	req.AddCookie(&http.Cookie{Name: c.Name(CookieSession), Value: good})
	var out SessionClaims
	require.NoError(t, c.Read(req, CookieSession, &out))
	require.Equal(t, "REAL", out.UserID)

	none := httptest.NewRequest("GET", "/", nil)
	require.ErrorIs(t, c.Read(none, CookieSession, &out), ErrBadCookie)
}

func TestNeedsRenewal(t *testing.T) {
	c := SessionClaims{IssuedAt: 1000, ExpiresAt: 1000 + 3600}
	ttl := time.Hour
	require.False(t, c.NeedsRenewal(time.Unix(1000+1799, 0), ttl))
	require.True(t, c.NeedsRenewal(time.Unix(1000+1801, 0), ttl))
}

func TestNewCodecRejectsShortSecrets(t *testing.T) {
	_, err := NewCodec([]string{"short"}, true, "d")
	require.Error(t, err)
	_, err = NewCodec(nil, true, "d")
	require.Error(t, err)
}
