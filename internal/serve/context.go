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

type previewVersionKey struct{}

// WithPreviewVersion records the version the router read from a version's own preview host. It is
// set only for "v<n>--<slug>.<baseDomain>" and never for a site's own address, which is what makes
// the site address unable to serve anything but the live version.
func WithPreviewVersion(ctx context.Context, version int) context.Context {
	return context.WithValue(ctx, previewVersionKey{}, version)
}

// PreviewVersionFromContext returns the version set by the router, or 0.
func PreviewVersionFromContext(ctx context.Context) int {
	v, _ := ctx.Value(previewVersionKey{}).(int)
	return v
}
