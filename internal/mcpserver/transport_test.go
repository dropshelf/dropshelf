package mcpserver

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

// How the server is reached: through a public host name on a local address, and by a client that
// hangs up mid-call.

func TestServerAnswersAPublicHostOnALocalAddress(t *testing.T) {
	h := newHarness(t)
	hc := &http.Client{Transport: hostTransport{host: "drop.example.com", next: headerTransport{name: "alice", next: http.DefaultTransport}}}
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: h.srv.URL, HTTPClient: hc}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	res := call(t, s, "list_drops", map[string]any{})
	require.False(t, res.IsError, text(res))
}

type hostTransport struct {
	host string
	next http.RoundTripper
}

func (h hostTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = h.host
	return h.next.RoundTrip(r)
}

// overriding answers the requests pattern (a ServeMux pattern) matches with answer and hands every
// other request to the API, for a harness whose API has one bad route.
func overriding(pattern string, answer http.HandlerFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		mux := http.NewServeMux()
		mux.Handle("/", next)
		mux.HandleFunc(pattern, answer)
		return mux
	}
}

func writeBody(w http.ResponseWriter, status int, contentType, body string) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

type hangUpTransport struct {
	hangUp context.Context
	next   http.RoundTripper
}

func (h hangUpTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return h.next.RoundTrip(r.WithContext(h.hangUp))
}

// An agent that hangs up while write_drop_files waits cancels the API request the tool is making, so the
// poll and the work behind it stop rather than run on for a caller who is gone.
func TestAClientThatHangsUpCancelsTheInProcessAPIRequest(t *testing.T) {
	reached, cancelled := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h := newHarnessWrapped(t, overriding("GET /api/v1/deploys/{id}", func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(reached) })
		select {
		case <-r.Context().Done():
			close(cancelled)
		case <-time.After(10 * time.Second):
		}
	}))
	hangUpCtx, hangUp := context.WithCancel(context.Background())
	hc := &http.Client{Transport: hangUpTransport{hangUp: hangUpCtx, next: headerTransport{name: "alice", next: http.DefaultTransport}}}
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: h.srv.URL, HTTPClient: hc, MaxRetries: -1}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	errc := make(chan error, 1)
	go func() {
		_, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "write_drop_files",
			Arguments: map[string]any{"slug": "hangup", "type": "site", "note": "First", "files": []map[string]any{{"path": "index.html", "content": "h"}}}})
		errc <- err
	}()
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the tool never polled the deploy")
	}
	hangUp()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("the in-process API request was not cancelled when the agent hung up")
	}
	require.Error(t, <-errc)
}
