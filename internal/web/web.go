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
	// in it, and no-cache would only make it revalidate rather than refuse to store it. It is also what
	// an error response out of this handler carries, whichever branch produced it.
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
// writes the 404, the 405 and whatever http.ServeContent fails with, a bad Range above all, which are
// the control plane's error bodies and not this package's business.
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
						http.ServeContent(mediated(w, r, problem), r, st.Name(), st.ModTime(), f)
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
		http.ServeContent(mediated(w, r, problem), r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}

// mediated wraps w so that a failure http.ServeContent generates is answered with a problem
// document. See problemWriter for what it rewrites and why.
func mediated(w http.ResponseWriter, r *http.Request, problem ProblemFunc) http.ResponseWriter {
	return &problemWriter{ResponseWriter: w, r: r, problem: problem}
}

// problemWriter routes an error http.ServeContent generates through the control plane's problem
// writer. Nothing here parses a Range header: ServeContent's range handling is subtle and already
// correct, so the handler hands it this writer and rewrites only what it emits when it fails.
//
// A status below 400 passes straight through, headers and body, which is why a 200, a 206 and a 304
// are byte for byte what net/http wrote. ServeContent sets Content-Type, Accept-Ranges,
// Content-Range and Content-Length directly on the embedded writer's header map, and on those paths
// this type touches none of them.
//
// At 400 and above net/http has already called serveError (net/http/fs.go), which deletes
// Cache-Control, Etag, Last-Modified and Content-Encoding and then hands off to http.Error, which
// deletes Content-Length, sets a text/plain Content-Type and writes a plain-text line. The status
// arrives here before that line does, so the writer restores the cache directive, writes the problem
// document, and swallows the plain text that follows.
//
// It implements no optional interface beyond http.ResponseWriter, and it lives only for the duration
// of one ServeContent call, so nothing else ever sees it. Losing the io.ReaderFrom the real writer
// offers costs nothing here: that fast path reaches sendfile only for an *os.File, and both content
// sources in this package are in memory.
type problemWriter struct {
	http.ResponseWriter
	r       *http.Request
	problem ProblemFunc
	// failed records that the status was 400 or above, which is what makes Write discard the body
	// net/http was going to write.
	failed bool
	// wrote records that a status has reached the real writer, whether ServeContent sent it
	// explicitly or a first Write implied it. Once a body has begun there is no status left to
	// rewrite, so interception is off after that.
	wrote bool
}

func (p *problemWriter) WriteHeader(status int) {
	if p.wrote {
		// A repeat is net/http's own superfluous-WriteHeader case; the first one stands.
		return
	}
	p.wrote = true
	if status < http.StatusBadRequest {
		p.ResponseWriter.WriteHeader(status)
		return
	}
	p.failed = true
	// Header is not shadowed, so this is the real writer's map, the one serveError has just edited.
	h := p.Header()
	// http.Error has already dropped Content-Length; this is only in case a future status reaches
	// here without going through it, since the problem body is not the length that was announced.
	h.Del("Content-Length")
	// Content-Range survives: on an unsatisfiable range it is "bytes */size", which is what RFC 9110
	// section 14.4 wants a 416 to carry. Cache-Control is set back to the control plane's default
	// rather than to whatever this handler had chosen for the successful response, because an error
	// is never cacheable and an immutable directive on a 416 would let a shared cache store it and
	// replay it for a later plain GET of that asset.
	h.Set("Cache-Control", docCache)
	title, detail := serveContentProblem(status)
	p.problem(p.ResponseWriter, p.r, status, title, detail)
}

func (p *problemWriter) Write(b []byte) (int, error) {
	if p.failed {
		// The problem document is already on the wire. Report the write as done so net/http's error
		// path finishes quietly rather than logging a short write it cannot act on.
		return len(b), nil
	}
	p.wrote = true
	return p.ResponseWriter.Write(b)
}

// serveContentProblem is the title and detail for the statuses http.ServeContent produces besides
// 200, 206 and 304. Its own message is thrown away, so nothing from inside net/http reaches a
// client. A malformed or unsatisfiable Range is the only one reachable in practice: a precondition
// failure needs an If-Match or If-Unmodified-Since against a resource this handler gives no
// validator to beat, and the two 500s are a seek failure on an in-memory reader.
func serveContentProblem(status int) (title, detail string) {
	switch status {
	case http.StatusRequestedRangeNotSatisfiable:
		return "Range not satisfiable", "The Range header is malformed or asks for bytes this resource does not have."
	case http.StatusPreconditionFailed:
		return "Precondition failed", "A conditional request header did not match this resource."
	default:
		return http.StatusText(status), ""
	}
}
