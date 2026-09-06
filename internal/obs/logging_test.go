package obs

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewLoggerLevelAndFormat(t *testing.T) {
	var buf bytes.Buffer
	log := NewLogger("warn", "json", &buf)
	log.Info("dropped")
	require.Empty(t, buf.String(), "info is below the configured level")
	log.Warn("kept", "k", "v")
	var rec map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &rec))
	require.Equal(t, "kept", rec["msg"])
	require.Equal(t, "v", rec["k"])

	buf.Reset()
	NewLogger("debug", "text", &buf).Debug("hello")
	require.Contains(t, buf.String(), "msg=hello")
}

func TestRequestIDMintsAndPropagates(t *testing.T) {
	var seen string
	h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = RequestIDFrom(r.Context())
	}))

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
	require.Len(t, seen, 26, "a minted id is a 26 character ULID")
	require.Equal(t, seen, rr.Header().Get("X-Request-Id"))

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Request-Id", "01ARZ3NDEKTSV4RRFFQ69G5FAV")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	require.Equal(t, "01ARZ3NDEKTSV4RRFFQ69G5FAV", seen)
	require.Equal(t, "01ARZ3NDEKTSV4RRFFQ69G5FAV", rr.Header().Get("X-Request-Id"))

	req = httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Request-Id", strings.Repeat("x", 129))
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	require.Len(t, seen, 26, "an oversized client id is replaced")
}

func TestRequestIDFromEmptyContext(t *testing.T) {
	require.Equal(t, "", RequestIDFrom(t.Context()))
}

func TestRecoverWritesProblemJSON(t *testing.T) {
	var buf bytes.Buffer
	log := NewLogger("info", "json", &buf)
	h := RequestID(Recover(log)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", "99")
		panic("boom")
	})))

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/sites", nil))
	require.Equal(t, 500, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.Empty(t, rr.Header().Get("Content-Length"), "a stale length from the panicking handler would truncate the body")

	var p map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &p))
	require.Equal(t, "about:blank", p["type"])
	require.Equal(t, float64(500), p["status"])
	require.Equal(t, "/api/v1/sites", p["instance"])
	require.NotContains(t, rr.Body.String(), "boom", "the panic value never reaches the client")

	var rec map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &rec))
	require.Equal(t, "boom", rec["panic"])
	require.Len(t, rec["request_id"], 26)
	require.NotEmpty(t, rec["stack"])
}

func TestRecoverAbortsWhenTheResponseHasStarted(t *testing.T) {
	var buf bytes.Buffer
	h := Recover(NewLogger("info", "json", &buf))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte("half a page"))
		panic("boom")
	}))

	rr := httptest.NewRecorder()
	require.PanicsWithValue(t, http.ErrAbortHandler, func() {
		h.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
	}, "a partial response cannot be replaced, so the connection is aborted")
	require.Equal(t, "half a page", rr.Body.String(), "no problem body is appended to the partial one")
	require.Contains(t, buf.String(), "boom")
}

func TestRecoverPassesAbortHandlerThrough(t *testing.T) {
	h := Recover(NewLogger("info", "json", io.Discard))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	rr := httptest.NewRecorder()
	require.PanicsWithValue(t, http.ErrAbortHandler, func() {
		h.ServeHTTP(rr, httptest.NewRequest("GET", "/", nil))
	})
	require.Zero(t, rr.Body.Len(), "an aborted handler writes nothing")
}
