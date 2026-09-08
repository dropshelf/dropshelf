package serve

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
)

//go:embed templates/*.html
var templateFS embed.FS

var pages = template.Must(template.ParseFS(templateFS, "templates/*.html"))

// NotFoundData feeds the branded 404 page. Every field is HTML-escaped by html/template.
type NotFoundData struct {
	Slug         string
	Reason       string // unknown, expired, deleted, path
	When         string
	DashboardURL string
}

func RenderNotFound(w http.ResponseWriter, status int, d NotFoundData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = pages.ExecuteTemplate(w, "notfound.html", d)
}

// ErrorData feeds the branded error page for the answers a site host gives that are neither a file
// nor a 404: the 405, every 503, and the 401 an authenticator with nowhere to send the visitor
// gives. Every field is escaped by html/template.
type ErrorData struct {
	Status       int
	Title        string
	Detail       string
	DashboardURL string
}

// RenderError writes the page with Cache-Control: no-store. The caller sets any status-specific
// header (Allow on a 405, Retry-After on a 503) before calling.
//
// The page is built in a buffer before the status is committed, the order auth.RenderDenied
// established: a template failure then still has a whole response to answer with, rather than
// leaving a truncated page behind a status nobody can take back.
func RenderError(w http.ResponseWriter, d ErrorData) {
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, "error.html", d); err != nil {
		// Unreachable with the embedded template, whose every field is a string or an int. Nothing has
		// been committed yet, so the answer can still be the status it was owed, with a sentence
		// instead of the page.
		title := d.Title
		if title == "" {
			title = http.StatusText(d.Status)
		}
		errorHeaders(w, "text/plain; charset=utf-8")
		w.WriteHeader(d.Status)
		_, _ = w.Write([]byte(title + "\n"))
		return
	}
	errorHeaders(w, "text/html; charset=utf-8")
	w.WriteHeader(d.Status)
	// The status is on the wire, so a write that fails here cannot be answered. Unlike
	// auth.RenderDenied it is not returned either: the one caller is a site host that has already
	// logged why it is answering, and a second line per request saying the visitor hung up while
	// reading the explanation is the duplication Plan 2 took out of this boundary.
	_, _ = w.Write(buf.Bytes())
}

func errorHeaders(w http.ResponseWriter, contentType string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func RenderPublishing(w http.ResponseWriter, slug string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Retry-After", "2")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = pages.ExecuteTemplate(w, "publishing.html", struct{ Slug string }{slug})
}
