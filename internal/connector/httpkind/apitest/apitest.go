// Package apitest is a small JSON API for the tests of sources that call one: it answers a few
// fixed paths, can be made to fail in the ways an API fails, and keeps every request it got.
package apitest

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Rule lets a test reach the API where it listens, on this machine. The product's own rule refuses
// loopback with no switch, so a test hands the client this one in its place.
type Rule struct{}

// Allowed allows every address.
func (Rule) Allowed(netip.Addr, bool) error { return nil }

// Request is one request the API got.
type Request struct {
	Method, Path, RawPath, RawQuery string
	Header                          http.Header
	Body                            string
}

// API is the test API. URL is where it listens.
type API struct {
	URL    string
	Server *httptest.Server
	mu     sync.Mutex
	got    []Request
	// Items is what /items answers; a test may replace it.
	Items any
}

// Issues are the three objects /items answers with.
var Issues = []map[string]any{
	{"id": 1, "title": "first", "web_url": "https://example.com/1", "body": "long text one"},
	{"id": 2, "title": "second", "web_url": "https://example.com/2", "body": "long text two"},
	{"id": 3, "title": "third", "web_url": "https://example.com/3", "body": "long text three"},
}

// New starts the API and stops it with the test.
func New(t testing.TB) *API {
	t.Helper()
	a := &API{Items: Issues}
	a.Server = httptest.NewServer(a.handler())
	a.URL = a.Server.URL
	t.Cleanup(a.Server.Close)
	return a
}

// NewTLS starts the API under TLS, with a certificate only its own authority vouches for.
func NewTLS(t testing.TB) *API {
	t.Helper()
	a := &API{Items: Issues}
	a.Server = httptest.NewTLSServer(a.handler())
	a.URL = a.Server.URL
	t.Cleanup(a.Server.Close)
	return a
}

// Requests are the requests the API got, in order.
func (a *API) Requests() []Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Request(nil), a.got...)
}

// Count is how many requests the API got.
func (a *API) Count() int { return len(a.Requests()) }

// Last is the last request the API got.
func (a *API) Last() Request {
	got := a.Requests()
	if len(got) == 0 {
		return Request{}
	}
	return got[len(got)-1]
}

func (a *API) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		a.got = append(a.got, Request{Method: r.Method, Path: r.URL.Path, RawPath: r.URL.EscapedPath(), RawQuery: r.URL.RawQuery, Header: r.Header.Clone(), Body: string(body)})
		items := a.Items
		a.mu.Unlock()
		path := r.URL.Path
		if i := strings.Index(path, "/v1/"); i > 0 {
			path = path[i+3:] // a base path in front of the fixed ones
		}
		js := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		switch {
		case path == "/items" || strings.HasSuffix(path, "/issues"):
			js(items)
		case path == "/wrapped":
			js(map[string]any{"data": map[string]any{"items": items}, "total": 3})
		case path == "/echo" || strings.HasPrefix(path, "/echo/"):
			js(map[string]any{"method": r.Method, "path": r.URL.EscapedPath(), "query": r.URL.Query(), "headers": r.Header, "body": string(body)})
		case strings.HasPrefix(path, "/status/"):
			code, _ := strconv.Atoi(strings.TrimPrefix(path, "/status/"))
			if code == http.StatusTooManyRequests {
				w.Header().Set("Retry-After", "7")
			}
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `{"message":"the api says no: `+strings.Repeat("detail ", 80)+`"}`)
		case path == "/slow":
			select {
			case <-time.After(5 * time.Second):
			case <-r.Context().Done():
			}
			js("late")
		case strings.HasPrefix(path, "/large/"):
			n, _ := strconv.Atoi(strings.TrimPrefix(path, "/large/"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `"`+strings.Repeat("x", n)+`"`)
		case strings.HasPrefix(path, "/gzip/"):
			n, _ := strconv.Atoi(strings.TrimPrefix(path, "/gzip/"))
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "gzip")
			zw := gzip.NewWriter(w)
			_, _ = io.WriteString(zw, `"`+strings.Repeat("x", n)+`"`)
			_ = zw.Close()
		case strings.HasPrefix(path, "/reflect/"):
			code, _ := strconv.Atoi(strings.TrimPrefix(path, "/reflect/"))
			w.WriteHeader(code)
			_, _ = io.WriteString(w, "bad request: you sent Authorization: "+r.Header.Get("Authorization")+" and "+r.Header.Get("Private-Token"))
		case strings.HasPrefix(path, "/escaped/"):
			// Echoes the sign-in header inside JSON, every character that may be escaped escaped:
			// a slash as \/, and anything that is not a letter or a digit as \uXXXX.
			code, _ := strconv.Atoi(strings.TrimPrefix(path, "/escaped/"))
			var b strings.Builder
			for _, r := range r.Header.Get("Authorization") {
				switch {
				case r == '/':
					b.WriteString(`\/`)
				case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
					b.WriteRune(r)
				default:
					fmt.Fprintf(&b, `\u%04x`, r)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `{"error":"bad header","sent":"`+b.String()+`"}`)
		case path == "/upgrade":
			// Switches protocols and then says nothing: the connection is the caller's to read.
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", http.StatusInternalServerError)
				return
			}
			conn, buf, err := hj.Hijack()
			if err != nil {
				return
			}
			_, _ = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
			_ = buf.Flush()
			go func() {
				time.Sleep(10 * time.Second)
				_ = conn.Close()
			}()
		case path == "/trailing":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"a":1}} garbage!`)
		case path == "/bom":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "\ufeff"+`{"a":1}`)
		case path == "/badgzip":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = io.WriteString(w, "this is not gzip at all")
		case strings.HasPrefix(path, "/redirect/"):
			code, _ := strconv.Atoi(strings.TrimPrefix(path, "/redirect/"))
			http.Redirect(w, r, "/items", code)
		case path == "/redirect":
			http.Redirect(w, r, "/items", http.StatusFound)
		case path == "/redirect-away":
			http.Redirect(w, r, "https://elsewhere.example.com/items", http.StatusFound)
		case path == "/text":
			_, _ = io.WriteString(w, "plain words, not json")
		case path == "/empty":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
}
