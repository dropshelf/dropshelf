package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// From the branch review of drop-cli.

// A plan carries up to 5 MB of content inline, which on a slow link takes longer than the default
// body deadline: the plan route gives its body the upload's time, as the send routes do.
func TestAPlanBodyHasTheUploadsTime(t *testing.T) {
	f := newFixture(t)
	// The server's default body deadline, short.
	short := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		f.h.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(short)
	t.Cleanup(srv.Close)
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte(`{"type":"site","slug":"slowplan","note":"Slow","changes":{"index.html":{"content":"<h1>`))
		time.Sleep(600 * time.Millisecond)
		_, _ = pw.Write([]byte(`hi</h1>"}}}`))
		_ = pw.Close()
	}()
	req, err := http.NewRequest("POST", srv.URL+"/api/v1/drops", pr)
	require.NoError(t, err)
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Client().Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	require.Equal(t, http.StatusCreated, res.StatusCode, string(out))
}
