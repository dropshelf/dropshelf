package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeAuth struct{ p *Principal }

func (f fakeAuth) Authenticate(r *http.Request) (*Principal, error) {
	if f.p == nil {
		return nil, ErrUnauthenticated
	}
	return f.p, nil
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := FromContext(r.Context()); ok {
			w.Header().Set("X-User", p.UserID)
		}
		w.WriteHeader(200)
	})
}

// recorder is the failure callback of Require, keeping the error it was handed. Which status that
// error deserves is the mounting boundary's decision, not this middleware's.
type recorder struct{ err error }

func (rec *recorder) onFail(w http.ResponseWriter, r *http.Request, err error) {
	rec.err = err
	w.WriteHeader(401)
}

func TestRequireSetsPrincipalOrFails(t *testing.T) {
	var rec recorder
	h := Require(fakeAuth{p: &Principal{UserID: "u1"}}, rec.onFail)(okHandler())
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "u1", rr.Header().Get("X-User"))
	require.NoError(t, rec.err)

	h = Require(fakeAuth{}, rec.onFail)(okHandler())
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, 401, rr.Code)
	require.ErrorIs(t, rec.err, ErrUnauthenticated)
}

// TestRequirePassesTheErrorOn is the reason the callback takes an error at all. An authenticator
// whose store did not answer reports that error as itself, and dropping it here left the only
// failure path answering "the credential is invalid" for an outage, with nothing logged anywhere.
func TestRequirePassesTheErrorOn(t *testing.T) {
	outage := errors.New("dial tcp: connection refused")
	var rec recorder
	h := Require(errAuth{err: outage}, rec.onFail)(okHandler())
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, 401, rr.Code, "the stub above chose this status; Require chooses none")
	require.ErrorIs(t, rec.err, outage)
	require.NotErrorIs(t, rec.err, ErrUnauthenticated, "an outage must be distinguishable from a refusal")
}

type errAuth struct{ err error }

func (e errAuth) Authenticate(*http.Request) (*Principal, error) { return nil, e.err }

func TestSameOrigin(t *testing.T) {
	var reason string
	onFail := func(w http.ResponseWriter, r *http.Request, why string) { reason = why; w.WriteHeader(403) }
	h := SameOrigin("https://drop.example.com", onFail)(okHandler())

	do := func(method string, hdr map[string]string) int {
		reason = ""
		req := httptest.NewRequest(method, "https://drop.example.com/api/v1/drops", nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code
	}

	require.Equal(t, 200, do("GET", nil), "safe methods pass without Origin")
	require.Equal(t, 403, do("POST", map[string]string{"Content-Type": "application/json"}), "absent Origin is rejected")
	require.Equal(t, "origin", reason)
	require.Equal(t, 403, do("POST", map[string]string{"Origin": "https://evil.drop.example.com", "Content-Type": "application/json"}), "sibling subdomain is rejected")
	require.Equal(t, 200, do("POST", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "application/json"}))
	require.Equal(t, 200, do("POST", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "application/zip"}))
	require.Equal(t, 200, do("POST", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "application/x-ndjson"}), "an import body, which no form can send")
	require.Equal(t, 200, do("PUT", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "application/octet-stream"}), "one file of a plan, which no form can send")
	require.Equal(t, 200, do("POST", map[string]string{"Sec-Fetch-Site": "same-origin", "Content-Type": "application/json; charset=utf-8"}))
	require.Equal(t, 403, do("POST", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "application/x-www-form-urlencoded"}), "form posts are rejected")
	require.Equal(t, "content-type", reason)
	require.Equal(t, 403, do("POST", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "text/plain"}))
	require.Equal(t, 200, do("DELETE", map[string]string{"Origin": "https://drop.example.com"}), "bodiless DELETE needs only Origin")
	require.Equal(t, 403, do("DELETE", nil))
	require.Equal(t, 200, do("POST", map[string]string{"Authorization": "Bearer odp_x", "Content-Type": "text/plain"}), "bearer requests skip both checks")
	require.Equal(t, 403, do("PATCH", map[string]string{"Origin": "https://drop.example.com"}), "PATCH needs a JSON content type")
	require.Equal(t, 200, do("PUT", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "application/json"}))
	require.Equal(t, 403, do("PUT", map[string]string{"Origin": "https://drop.example.com"}), "PUT needs a JSON content type")
	require.Equal(t, "content-type", reason)
	require.Equal(t, 403, do("POST", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "multipart/form-data; boundary=x"}), "multipart uploads are rejected")
	require.Equal(t, "content-type", reason)

	// The avatar upload sends the image as the body, so the three raster types pass. SVG does not,
	// and the reason it does not is that it is a script container: a member who could store one under
	// their own name would have an XSS primitive on whatever origin served it back. It is asserted
	// here rather than only at the handler, because this is the gate that decides which media types
	// the API will read a body of at all.
	for _, ct := range []string{"image/png", "image/jpeg", "image/webp", "image/png; charset=binary"} {
		require.Equal(t, 200, do("PUT", map[string]string{"Origin": "https://drop.example.com", "Content-Type": ct}), ct+" is an avatar upload")
	}
	require.Equal(t, 403, do("PUT", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "image/svg+xml"}), "svg is a script container and is refused")
	require.Equal(t, "content-type", reason)
	require.Equal(t, 403, do("PUT", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "image/gif"}), "only the three types the avatar takes")
	require.Equal(t, "content-type", reason)
	require.Equal(t, 403, do("PUT", map[string]string{"Origin": "https://drop.example.com", "Content-Type": "multipart/form-data; boundary=x"}),
		"multipart stays refused on PUT: it is what an HTML form can send without a preflight")
	require.Equal(t, "content-type", reason)

	// Origin is authoritative whenever it is present, so nothing about Sec-Fetch-Site rescues a mismatch.
	require.Equal(t, 403, do("POST", map[string]string{"Origin": "https://evil.example.com", "Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"}))
	require.Equal(t, "origin", reason)
	require.Equal(t, 403, do("POST", map[string]string{"Origin": "https://evil.example.com", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"}),
		"a forged or rebound same-origin hint never forgives a mismatched Origin")
	require.Equal(t, "origin", reason)
	require.Equal(t, 403, do("POST", map[string]string{"Origin": "http://drop.example.com", "Content-Type": "application/json"}), "scheme must match")
	require.Equal(t, "origin", reason)
	require.Equal(t, 403, do("POST", map[string]string{"Origin": "https://drop.example.com:8443", "Content-Type": "application/json"}), "port must match")
	require.Equal(t, "origin", reason)
	require.Equal(t, 403, do("POST", map[string]string{"Origin": "null", "Content-Type": "application/json"}), "an opaque origin is not publicOrigin")
	require.Equal(t, "origin", reason)
}

// An authenticator that breaks its contract by returning no principal and no error must not reach the
// handler. The callback is handed an error naming the breach rather than a nil one, so a boundary
// that switches on the error has something to switch on, and ErrUnauthenticated is not claimed on a
// broken authenticator's behalf: no credential was rejected here.
func TestRequireFailsOnNilPrincipalWithoutError(t *testing.T) {
	var rec recorder
	h := Require(nilAuth{}, rec.onFail)(okHandler())
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
	require.Equal(t, 401, rr.Code)
	require.Empty(t, rr.Header().Get("X-User"))
	require.Error(t, rec.err)
	require.NotErrorIs(t, rec.err, ErrUnauthenticated)
}

type nilAuth struct{}

func (nilAuth) Authenticate(r *http.Request) (*Principal, error) { return nil, nil }

// An empty publicOrigin must not make every Origin-less request look same-origin.
func TestSameOriginEmptyPublicOriginRejects(t *testing.T) {
	var reason string
	onFail := func(w http.ResponseWriter, r *http.Request, why string) { reason = why; w.WriteHeader(403) }
	h := SameOrigin("", onFail)(okHandler())
	rr := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/drops", nil)
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rr, req)
	require.Equal(t, 403, rr.Code)
	require.Equal(t, "origin", reason)
}

func TestErrUnauthenticatedIsSentinel(t *testing.T) {
	require.True(t, errors.Is(ErrUnauthenticated, ErrUnauthenticated))
}

func TestHasBearer(t *testing.T) {
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"Bearer odp_x", true},
		{"bearer odp_x", true},
		{"BEARER odp_x", true},
		{"BeArEr odp_x", true},
		{"Bearer", false},
		{"Basic dXNlcjpwYXNz", false},
		{"Bearerodp_x", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/", nil)
		if c.header != "" {
			r.Header.Set("Authorization", c.header)
		}
		require.Equal(t, c.want, HasBearer(r), "Authorization: %q", c.header)
	}
}
