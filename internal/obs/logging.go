// Package obs provides logging, metrics and health endpoints (spec section 14).
package obs

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/oklog/ulid/v2"
)

// NewLogger builds a slog logger for the configured level and format.
func NewLogger(level, format string, w io.Writer) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	if format == "text" {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

type ridKey struct{}

// maxRequestID bounds what a client may put in a log line and a response header.
const maxRequestID = 128

// RequestID propagates X-Request-Id or mints a ULID, and echoes it in the response.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if !usableRequestID(id) {
			id = ulid.Make().String()
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ridKey{}, id)))
	})
}

// usableRequestID accepts a client id that is short and printable. The id is echoed to the client
// and written to every log line for the request, so anything else is replaced with a fresh ULID
// rather than trusted. Ids from other systems are not necessarily ULIDs, so the shape is not checked.
func usableRequestID(id string) bool {
	if id == "" || len(id) > maxRequestID {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x20 || id[i] > 0x7e {
			return false
		}
	}
	return true
}

// RequestIDFrom returns the request id or "".
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(ridKey{}).(string)
	return id
}

// problem is an RFC 9457 body. internal/api owns the shared helpers, but obs sits below it, so the
// one document obs has to write is spelled out here.
type problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
	Instance string `json:"instance,omitempty"`
}

// Recover turns panics into a 500 problem+json and logs them with the request id.
func Recover(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rw := &recoverWriter{ResponseWriter: w}
			defer func() {
				rec := recover()
				if rec == nil {
					return
				}
				if rec == http.ErrAbortHandler {
					panic(rec) // the server's own signal to drop the connection quietly
				}
				log.Error("panic", "request_id", RequestIDFrom(r.Context()), "panic", rec,
					"method", r.Method, "path", r.URL.Path, "stack", string(debug.Stack()))
				if rw.started {
					// The status and part of the body are already on the wire, so a problem
					// document would only be appended to them. Abort instead, which closes the
					// connection and lets the client see the response as incomplete.
					panic(http.ErrAbortHandler)
				}
				body, _ := json.Marshal(problem{
					Type:     "about:blank",
					Title:    "Internal Server Error",
					Status:   http.StatusInternalServerError,
					Detail:   "the server encountered an unexpected condition",
					Instance: r.URL.Path,
				})
				// The panicking handler may have declared headers for the body it never wrote.
				rw.Header().Del("Content-Length")
				rw.Header().Set("Content-Type", "application/problem+json")
				rw.Header().Set("X-Content-Type-Options", "nosniff")
				rw.WriteHeader(http.StatusInternalServerError)
				_, _ = rw.Write(body)
			}()
			next.ServeHTTP(rw, r)
		})
	}
}

// recoverWriter records whether anything reached the client, so Recover knows if a problem
// document can still be written.
type recoverWriter struct {
	http.ResponseWriter
	started bool
}

func (rw *recoverWriter) WriteHeader(code int) {
	rw.started = true
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *recoverWriter) Write(b []byte) (int, error) {
	rw.started = true
	return rw.ResponseWriter.Write(b)
}

func (rw *recoverWriter) Unwrap() http.ResponseWriter { return rw.ResponseWriter }
