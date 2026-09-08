package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/serve"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		host string
		cls  Class
		slug string
	}{
		{"drop.example.com", ClassControl, ""},
		{"drop.example.com:8080", ClassControl, ""},
		{"DROP.example.com", ClassControl, ""},
		{"foo.drop.example.com", ClassSite, "foo"},
		{"foo.drop.example.com:443", ClassSite, "foo"},
		{"a.b.drop.example.com", ClassNone, ""},
		{"example.com", ClassNone, ""},
		{"10.0.0.7:8080", ClassNone, ""},
		{"", ClassNone, ""},
		{"drop.example.com.", ClassControl, ""},
		{"Foo.Drop.Example.Com.:8080", ClassSite, "foo"},
		{"notdrop.example.com", ClassNone, ""},
		{".drop.example.com", ClassNone, ""},
		{"[::1]:8080", ClassNone, ""},
	}
	for _, c := range cases {
		cls, slug := Classify(c.host, "drop.example.com")
		require.Equal(t, c.cls, cls, c.host)
		require.Equal(t, c.slug, slug, c.host)
	}
}

func TestClassifyEmptyBaseDomainMatchesNothing(t *testing.T) {
	cls, slug := Classify("drop.example.com", "")
	require.Equal(t, ClassNone, cls)
	require.Equal(t, "", slug)
}

func tag(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Handled-By", name)
		w.Header().Set("X-Slug", serve.SlugFromContext(r.Context()))
		w.WriteHeader(200)
	})
}

func TestRouterOrder(t *testing.T) {
	r := NewRouter("drop.example.com", tag("ops"), tag("control"), tag("site"))
	get := func(host, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "http://"+host+path, nil)
		req.Host = host
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		return rr
	}
	rr := get("10.0.0.7:8080", "/healthz")
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "ops", rr.Header().Get("X-Handled-By"), "probes answer on any host")
	rr = get("foo.drop.example.com", "/readyz")
	require.Equal(t, "ops", rr.Header().Get("X-Handled-By"))

	rr = get("drop.example.com", "/api/v1/me")
	require.Equal(t, "control", rr.Header().Get("X-Handled-By"))
	rr = get("foo.drop.example.com:8080", "/index.html")
	require.Equal(t, "site", rr.Header().Get("X-Handled-By"))
	require.Equal(t, "foo", rr.Header().Get("X-Slug"))

	rr = get("other.example.com", "/")
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	rr = get("drop.example.com", "/metrics")
	require.Equal(t, "control", rr.Header().Get("X-Handled-By"), "metrics is not an ops path on the main listener")
}

func TestNewHTTPServerTimeouts(t *testing.T) {
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewHTTPServer(base, ":8080", tag("control"), 5*time.Second, 60*time.Second)
	require.Equal(t, ":8080", s.Addr)
	require.Equal(t, 5*time.Second, s.ReadHeaderTimeout)
	require.Equal(t, 60*time.Second, s.IdleTimeout)
	require.Zero(t, s.ReadTimeout, "handlers set read deadlines per request")
	require.Zero(t, s.WriteTimeout, "handlers set write deadlines per request")

	// Every request context descends from base, so cancelling it is what a forced drain uses to tell
	// the handlers still running to stop.
	require.NotNil(t, s.BaseContext, "without a BaseContext a forced drain has nothing to cancel")
	reqCtx := s.BaseContext(nil)
	require.NoError(t, reqCtx.Err())
	cancel()
	require.ErrorIs(t, reqCtx.Err(), context.Canceled)
}
