package auth

import (
	"embed"
	"html/template"
	"net/http"
)

//go:embed templates/*.html
var templateFS embed.FS

var pages = template.Must(template.ParseFS(templateFS, "templates/*.html"))

// deniedData feeds the refusal page. html/template escapes every field.
type deniedData struct {
	Reason       string
	DashboardURL string
}

// RenderDenied writes the 403 page a browser sees when a login is refused. It is HTML because the
// browser arrived here by redirect, so problem+json would be shown as raw text.
func RenderDenied(w http.ResponseWriter, reason, dashboardURL string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusForbidden)
	_ = pages.ExecuteTemplate(w, "denied.html", deniedData{Reason: reason, DashboardURL: dashboardURL})
}
