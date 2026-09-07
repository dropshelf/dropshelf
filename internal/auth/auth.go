// Package auth holds the request principal, the authenticator contract, the none driver and CSRF middleware.
package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
)

// logOr is the logger to report an operational failure through. An authenticator with no logger of its
// own still reports one rather than dropping it, because a swallowed store failure at this boundary is
// indistinguishable from a rejected credential.
func logOr(l *slog.Logger) *slog.Logger {
	if l == nil {
		return slog.Default()
	}
	return l
}

type Kind string

const (
	KindSession Kind = "session"
	KindToken   Kind = "token"
	KindNone    Kind = "none"
)

// Principal is the authenticated caller for one request.
type Principal struct {
	UserID string
	Email  string
	Name   string
	Admin  bool
	Kind   Kind
}

type ctxKey struct{}

// WithPrincipal returns a context carrying p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the principal stored by WithPrincipal, if any.
func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(*Principal)
	return p, ok && p != nil
}

// ErrUnauthenticated means no valid credential was presented.
var ErrUnauthenticated = errors.New("auth: unauthenticated")

// Authenticator resolves a request to a principal.
type Authenticator interface {
	Authenticate(r *http.Request) (*Principal, error)
}

// HasBearer reports whether the request carries an Authorization: Bearer header.
// The scheme is matched case-insensitively, as RFC 9110 requires.
func HasBearer(r *http.Request) bool {
	return strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer ")
}
