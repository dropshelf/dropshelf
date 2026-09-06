// Package serve is the site host handler (spec section 9.2) and its caches.
package serve

import "context"

type slugKey struct{}

// WithSlug records the slug the router extracted from the Host header.
func WithSlug(ctx context.Context, slug string) context.Context {
	return context.WithValue(ctx, slugKey{}, slug)
}

// SlugFromContext returns the slug set by the router, or "".
func SlugFromContext(ctx context.Context) string {
	s, _ := ctx.Value(slugKey{}).(string)
	return s
}
