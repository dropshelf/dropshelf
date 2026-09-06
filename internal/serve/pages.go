package serve

import (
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

func RenderPublishing(w http.ResponseWriter, slug string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Retry-After", "2")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = pages.ExecuteTemplate(w, "publishing.html", struct{ Slug string }{slug})
}
