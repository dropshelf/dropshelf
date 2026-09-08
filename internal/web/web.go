// Package web serves the embedded dashboard build (spec section 11).
package web

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// dist is filled by make web (Vite writes into internal/web/dist). A Go-only checkout has .gitkeep
// alone, and the all: prefix is what lets the pattern match a directory holding nothing but a
// dotfile, so go build never needs Node.
//
//go:embed all:dist
var dist embed.FS

//go:embed placeholder/index.html
var placeholder []byte

const (
	// docCache is the control-plane default api.SecurityHeaders sets, repeated here because the index
	// document is the one dashboard response the server mounts inside session renewal, so it can carry
	// a fresh cookie pair. RFC 9111 section 7.3 lets a shared cache store a response with a Set-Cookie
	// in it, and no-cache would only make it revalidate rather than refuse to store it.
	docCache = "private, no-store"
	// fileCache is for the unhashed files a build puts at the root, a favicon or a robots.txt: their
	// names do not change between builds, so a cache has to revalidate them. Only the exact root is
	// mounted inside renewal, so nothing served through here carries a credential.
	fileCache = "no-cache"
	// assetCache is for /assets/, where every name carries the build hash and so never changes meaning.
	assetCache = "public, max-age=31536000, immutable"
	// allowedMethods is the Allow header of a read-only handler, and the set it admits.
	allowedMethods = "GET, HEAD"
)

// ProblemFunc writes one RFC 9457 error body. internal/api owns the writer the control plane answers
// with, and this package takes it as a parameter rather than keeping a copy of its own, which is also
// what keeps this package from importing internal/api for one struct; internal/server passes
// api.WriteProblem. It must not be nil.
type ProblemFunc func(w http.ResponseWriter, r *http.Request, status int, title, detail string)

// distFS is the embedded build rooted at its own directory.
func distFS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		// Unreachable: dist is embedded and "dist" is a constant, so fs.Sub can only reject a name.
		panic("web: embedded dist: " + err.Error())
	}
	return sub
}

// hasIndex reports whether fsys carries a build rather than an empty directory.
func hasIndex(fsys fs.FS) bool {
	_, err := fs.Stat(fsys, "index.html")
	return err == nil
}

// haveBuild reports whether this binary carries a dashboard build. The package's own tests skip what
// only a real build can show.
func haveBuild() bool { return hasIndex(distFS()) }

// Handler serves the built dashboard from the embedded dist directory. Hashed assets under /assets/
// are immutable; index.html is served uncacheable for the root and for every path without a file
// extension, so client-side routes survive a reload. A path with an extension that is not in the
// build is a 404. When dist holds no build (a Go-only checkout), a one-page placeholder is served that
// says how to build the dashboard.
//
// Uncacheable means the control plane's own private, no-store rather than a bare no-cache: the index
// is the one response the server mounts inside session renewal, so it can carry a credential. problem
// writes the 404 and the 405, which are the control plane's error bodies and not this package's
// business.
func Handler(problem ProblemFunc) http.Handler { return handler(distFS(), problem) }

// handler is Handler over any build tree, which is what lets the tests pin every branch in a
// checkout where nobody has run the web build.
func handler(fsys fs.FS, problem ProblemFunc) http.Handler {
	files := http.FS(fsys)
	index := placeholder
	if hasIndex(fsys) {
		if b, err := fs.ReadFile(fsys, "index.html"); err == nil {
			index = b
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", allowedMethods)
			problem(w, r, http.StatusMethodNotAllowed, "Method not allowed", "The dashboard is read-only.")
			return
		}
		// Clean resolves the ".." an asset URL may arrive with, so nothing below reaches outside the
		// build tree.
		p := path.Clean("/" + r.URL.Path)
		if path.Ext(p) != "" {
			// A dotfile is never part of a build: .gitkeep is committed only so the embed pattern
			// always has a directory to match.
			if !strings.HasPrefix(path.Base(p), ".") {
				if f, err := files.Open(p); err == nil {
					defer func() { _ = f.Close() }()
					if st, err := f.Stat(); err == nil && !st.IsDir() {
						if strings.HasPrefix(p, "/assets/") {
							w.Header().Set("Cache-Control", assetCache)
						} else {
							w.Header().Set("Cache-Control", fileCache)
						}
						http.ServeContent(w, r, st.Name(), st.ModTime(), f)
						return
					}
				}
			}
			// A file name that is not in the build is not a route: the client router cannot help.
			problem(w, r, http.StatusNotFound, "Not found", "")
			return
		}
		// Everything else is a client route, including the root, and gets the shell. ServeContent is
		// what gives it a Content-Length and answers a HEAD with headers alone; the modification time
		// is left zero so no cache can revalidate a shell a redeploy has replaced.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", docCache)
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}
