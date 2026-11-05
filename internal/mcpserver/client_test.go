package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/obs"
)

func discardLog() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestClientDeliversTheRequestToTheHandlerWithTheHeadersTheAPINeeds(t *testing.T) {
	var got *http.Request
	var gotBody string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	c := newClient(h, "https://drop.example.com", "1.2.3", discardLog())

	res, err := c.do(context.Background(), nil, "Bearer odp_x", "POST", "/api/v1/drops?slug=a", strings.NewReader("zipbytes"), "application/zip")
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	require.Equal(t, 201, res.StatusCode)
	body, _ := io.ReadAll(res.Body)
	require.JSONEq(t, `{"ok":true}`, string(body))

	require.Equal(t, "drop.example.com", got.Host, "the control-plane host, so the router classifies it as the control plane")
	require.Equal(t, "/api/v1/drops", got.URL.Path)
	require.Equal(t, "slug=a", got.URL.RawQuery)
	require.Equal(t, "Bearer odp_x", got.Header.Get("Authorization"))
	require.Equal(t, "mcp/1.2.3", got.Header.Get(api.ClientHeader))
	require.Equal(t, "application/zip", got.Header.Get("Content-Type"))
	require.Equal(t, "application/json", got.Header.Get("Accept"))
	require.Equal(t, "zipbytes", gotBody)
	require.Equal(t, int64(8), got.ContentLength, "the API's upload path reads ContentLength")
	require.Empty(t, got.Header.Get("Origin"), "a bearer request is exempt from the CSRF rule and must not pretend otherwise")
	require.Empty(t, got.RemoteAddr, "the request came from no network peer, so the event line names none")
}

func TestClientCarriesTheAgentsUserAgentAndRequestID(t *testing.T) {
	var got *http.Request
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.WriteHeader(204)
	})
	c := newClient(h, "https://drop.example.com", "1.2.3", discardLog())
	outer := http.Header{}
	outer.Set("User-Agent", "agent/9")
	outer.Set("X-Request-Id", "rid-outer")
	outer.Set("Authorization", "Bearer from-outer")
	outer.Set("Cookie", "od_session=s")
	outer.Set("Origin", "https://evil.example")

	res, err := c.do(context.Background(), outer, "Bearer odp_x", "GET", "/api/v1/me", nil, "")
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	require.Equal(t, "agent/9", got.UserAgent())
	require.Equal(t, "rid-outer", got.Header.Get("X-Request-Id"))
	require.Equal(t, "Bearer odp_x", got.Header.Get("Authorization"), "the token argument, not the outer header")
	require.Empty(t, got.Header.Get("Cookie"), "only the two tracing headers are copied")
	require.Empty(t, got.Header.Get("Origin"))
	require.Empty(t, got.Header.Get("Content-Type"))
}

func TestClientPrefersTheOuterRequestsIDFromTheContext(t *testing.T) {
	var got *http.Request
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.WriteHeader(204)
	})
	c := newClient(h, "https://drop.example.com", "1.2.3", discardLog())

	// obs.RequestID replaces an unusable client id with one it minted and keeps that one in the
	// context, so the context's id is the one the outer request's own log lines carry.
	var ctx context.Context
	obs.RequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { ctx = r.Context() })).
		ServeHTTP(nopWriter{}, mustRequest(t, strings.Repeat("x", 200)))
	minted := obs.RequestIDFrom(ctx)
	require.NotEmpty(t, minted)

	outer := http.Header{}
	outer.Set("X-Request-Id", strings.Repeat("x", 200))
	res, err := c.do(ctx, outer, "Bearer odp_x", "GET", "/api/v1/me", nil, "")
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	require.Equal(t, minted, got.Header.Get("X-Request-Id"))
}

func TestClientHonoursContextCancellation(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		w.WriteHeader(499)
	})
	c := newClient(h, "https://drop.example.com", "t", discardLog())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := c.do(ctx, nil, "Bearer x", "GET", "/api/v1/me", nil, "")
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	require.Equal(t, 499, res.StatusCode)
}

func TestClientTurnsAHandlerPanicIntoAProblem500(t *testing.T) {
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })
	c := newClient(h, "https://drop.example.com", "t", discardLog())

	res, err := c.do(context.Background(), nil, "Bearer x", "GET", "/api/v1/me", nil, "")
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	require.Equal(t, http.StatusInternalServerError, res.StatusCode)
	require.Equal(t, "application/problem+json", res.Header.Get("Content-Type"))
	var p struct {
		Status int `json:"status"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&p))
	require.Equal(t, 500, p.Status)
}

func TestClientReportsAPanicAfterTheResponseStartedAsAnError(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"par`))
		panic("boom")
	})
	c := newClient(h, "https://drop.example.com", "t", discardLog())

	res, err := c.do(context.Background(), nil, "Bearer x", "GET", "/api/v1/me", nil, "")
	require.ErrorIs(t, err, errAborted)
	require.Nil(t, res)
}

type nopWriter struct{}

func (nopWriter) Header() http.Header         { return http.Header{} }
func (nopWriter) Write(b []byte) (int, error) { return len(b), nil }
func (nopWriter) WriteHeader(int)             {}

func mustRequest(t *testing.T, requestID string) *http.Request {
	t.Helper()
	r, err := http.NewRequest("GET", "https://drop.example.com/mcp", nil)
	require.NoError(t, err)
	r.Header.Set("X-Request-Id", requestID)
	return r
}
