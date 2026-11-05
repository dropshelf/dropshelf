package server

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// readAll answers 200 with the body's length once it has all of it, and 400 when reading fails.
var readAll = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	_, _ = fmt.Fprint(w, len(b))
})

// rawRequest writes head and body on a fresh connection and returns the status line the server
// answers within wait, or "" when it answers nothing.
func rawRequest(t *testing.T, addr, head, body string, wait time.Duration) string {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = io.WriteString(conn, head+"\r\n"+body)
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(wait)))
	line, _ := bufio.NewReader(conn).ReadString('\n')
	return strings.TrimSpace(line)
}

// A body that stops arriving is cut off by the deadline rather than holding the handler and the
// connection for as long as the client likes. The handler reads to EOF, as every JSON route does.
func TestBodyDeadlineCutsOffATrickledBody(t *testing.T) {
	srv := httptest.NewServer(BodyDeadline(200*time.Millisecond, readAll))
	defer srv.Close()
	head := "POST / HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 100\r\n"
	got := rawRequest(t, srv.Listener.Addr().String(), head, `{"a":`, 5*time.Second)
	require.Equal(t, "HTTP/1.1 400 Bad Request", got, "the read failed at the deadline and the handler answered")
}

// The deadline is the body's alone. Once the body is in, a handler may take as long as its own
// budget allows: a long poll, a stream or a deploy that runs past the body deadline is not cut off,
// which is what would happen if the read deadline were left on the connection, where net/http's
// background read would trip it and cancel the request.
func TestBodyDeadlineEndsWithTheBody(t *testing.T) {
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		select {
		case <-time.After(500 * time.Millisecond):
		case <-r.Context().Done():
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = fmt.Fprint(w, len(b))
	})
	srv := httptest.NewServer(BodyDeadline(100*time.Millisecond, slow))
	defer srv.Close()

	res, err := http.Post(srv.URL, "application/json", strings.NewReader(`{"a":1}`))
	require.NoError(t, err)
	_ = res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode, "a handler outlasting the body deadline after the body is in")

	res, err = http.Get(srv.URL)
	require.NoError(t, err)
	_ = res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode, "a request with no body gets no deadline at all")
}
