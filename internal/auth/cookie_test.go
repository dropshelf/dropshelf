package auth

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var secrets = []string{"0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"}

// sealWithVersion is Seal with the wire version byte chosen by the caller, which is the shape a
// second wire format would take: the byte on the front of the envelope and the same byte inside the
// associated data. Nothing but this helper can produce one, because Seal only ever writes the
// version this build implements.
func sealWithVersion(t *testing.T, c *Codec, kind CookieKind, version byte, v any) string {
	t.Helper()
	plain, err := json.Marshal(v)
	require.NoError(t, err)
	a := c.aeads[0]
	nonce := make([]byte, a.NonceSize())
	_, err = rand.Read(nonce)
	require.NoError(t, err)
	out := append([]byte{version}, nonce...)
	return base64.RawURLEncoding.EncodeToString(a.Seal(out, nonce, plain, aad(kind, version)))
}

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
	require.Equal(t, "dropshelf_auth", http_.Name(CookieAuthState))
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

// TestOpenRefusesAnUnsupportedVersion covers the guard that makes a second wire format safe to
// introduce. The envelope below is well formed in every other way, so only the version check can
// refuse it, and the control assertion underneath proves the helper builds a value this build does
// open when the version is the one it implements.
func TestOpenRefusesAnUnsupportedVersion(t *testing.T) {
	c, err := NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	in := SessionClaims{UserID: "U1", IssuedAt: 100, ExpiresAt: 200}
	var out SessionClaims

	require.NoError(t, c.Open(CookieSession, sealWithVersion(t, c, CookieSession, wireVersion, in), &out),
		"the helper builds a real envelope, so the refusal below is the version and not the helper")
	require.Equal(t, in, out)

	future := sealWithVersion(t, c, CookieSession, wireVersion+1, in)
	require.ErrorIs(t, c.Open(CookieSession, future, &out), ErrBadCookie,
		"a version this build does not implement fails closed")

	// The version byte is inside the associated data, so it is authenticated rather than merely
	// inspected: rewriting the prefix of a value sealed under another version does not make it open
	// as this one. Without that binding the byte would be free to rewrite, which is what would make
	// a second format dangerous rather than merely unknown.
	raw, err := base64.RawURLEncoding.DecodeString(future)
	require.NoError(t, err)
	raw[0] = wireVersion
	require.ErrorIs(t, c.Open(CookieSession, base64.RawURLEncoding.EncodeToString(raw), &out), ErrBadCookie,
		"the version byte is authenticated, so downgrading it does not open the value")

	// And the same the other way round: a value this build sealed cannot be promoted to a version it
	// does not implement, so the byte cannot be used to steer Open at all.
	ours, err := c.Seal(CookieSession, in)
	require.NoError(t, err)
	raw, err = base64.RawURLEncoding.DecodeString(ours)
	require.NoError(t, err)
	raw[0] = wireVersion + 1
	require.ErrorIs(t, c.Open(CookieSession, base64.RawURLEncoding.EncodeToString(raw), &out), ErrBadCookie)
}

// TestOpenRefusesATruncatedEnvelope covers the length guard. A value shorter than the version byte,
// the nonce and the tag cannot be opened, and without the check the slicing in Open would run off
// the end of the buffer rather than answer ErrBadCookie.
func TestOpenRefusesATruncatedEnvelope(t *testing.T) {
	c, err := NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	var out SessionClaims

	// One byte shy of the shortest value the format can produce, which is the boundary case.
	require.ErrorIs(t, c.Open(CookieSession, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{wireVersion}, sealedMinLen-1)), &out), ErrBadCookie)
	// Nothing but the version byte: non-empty, so the empty-string case above does not cover it.
	require.ErrorIs(t, c.Open(CookieSession, base64.RawURLEncoding.EncodeToString([]byte{wireVersion}), &out), ErrBadCookie)
	// A real value with its tail cut off, which is what a browser truncating a cookie would send.
	sealed, err := c.Seal(CookieSession, SessionClaims{UserID: "U1"})
	require.NoError(t, err)
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	require.NoError(t, err)
	require.ErrorIs(t, c.Open(CookieSession, base64.RawURLEncoding.EncodeToString(raw[:sealedMinLen-1]), &out), ErrBadCookie)
	// The whole value still opens, so the refusals above are the truncation and not the fixture.
	require.NoError(t, c.Open(CookieSession, sealed, &out))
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
	require.Equal(t, "drop.example.com", v.Domain, "the visitor cookie spans the drop hosts")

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

// A drop host can plant a cookie with the session cookie's name (over http, where there is no __Host-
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
