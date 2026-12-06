package serve

import (
	"embed"
	"net/http"
	"strconv"
	"strings"
)

// FontsPrefix is where the drop host serves the design system's two faces, Instrument Sans and
// Geist Mono, so the pages it writes itself (not found, error, publishing) are drawn in the same type
// as the dashboard. The dashboard's own copies live on another origin, and these pages carry no
// script, so the drop host holds its own.
//
// The files are the Latin subsets of the variable fonts the dashboard bundles (fontsource 5.3.0),
// which cover everything these pages say: their own copy and a drop's address. Both are under the
// SIL Open Font License 1.1, whose text sits beside each file in fonts/. The version is in each
// name, so a new release is a new address and the year-long immutable cache can never serve an old
// file under it.
const FontsPrefix = PlatformPrefix + "fonts/"

const (
	fontSans = "instrument-sans-latin-wght-5.3.0.woff2"
	fontMono = "geist-mono-latin-wght-5.3.0.woff2"
)

//go:embed fonts
var fontFiles embed.FS

// serveFont answers FontsPrefix. It runs before the visitor is authenticated, as the pin script does:
// the sign-in page asks for the fonts too, and they are public files. Only the two fonts are served,
// not the licences beside them, and only on GET and HEAD.
func (h *Handler) serveFont(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		WriteProblem(w, r, http.StatusMethodNotAllowed, "Method not allowed", "Fonts answer GET and HEAD requests only.")
		return
	}
	name := strings.TrimPrefix(r.URL.Path, FontsPrefix)
	if name != fontSans && name != fontMono {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "")
		return
	}
	b, err := fontFiles.ReadFile("fonts/" + name)
	if err != nil {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "")
		return
	}
	w.Header().Set("Content-Type", "font/woff2")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(b)
}
