package auth

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
)

//go:embed templates/*.html
var templateFS embed.FS

var pages = template.Must(template.ParseFS(templateFS, "templates/*.html"))

// deniedData feeds the refusal page. html/template escapes every field. SignInURL starts a new
// sign-in on the same server, and Host names the instance at the foot of the page, as the dashboard's
// own sign-in screen does.
type deniedData struct {
	Reason    string
	SignInURL string
	Host      string
}

// deniedDataFor derives the page's links from the dashboard's address. An address that does not parse
// still gets a working link, relative to wherever the browser is, and no host line.
func deniedDataFor(reason, dashboardURL string) deniedData {
	d := deniedData{Reason: reason, SignInURL: strings.TrimSuffix(dashboardURL, "/") + "/auth/login"}
	if u, err := url.Parse(dashboardURL); err == nil {
		d.Host = u.Host
	}
	return d
}

// RenderDenied writes the 403 page a browser sees when a login is refused. It is HTML because the
// browser arrived here by redirect, so problem+json would be shown as raw text. The page is rendered
// into a buffer before the status is committed: a template failure then still has a whole response to
// answer with, rather than leaving a truncated page behind a 403 nobody can take back. The returned
// error is the caller's to log, because once the status is on the wire a write failure cannot be
// answered, only reported.
func RenderDenied(w http.ResponseWriter, reason, dashboardURL string) error {
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, "denied.html", deniedDataFor(reason, dashboardURL)); err != nil {
		// Nothing has been committed yet, so the refusal itself can still be honest: the same status
		// and the same headers, with a sentence instead of the page.
		deniedHeaders(w, "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		if _, werr := w.Write([]byte("Sign-in refused.\n")); werr != nil {
			return fmt.Errorf("render denied page: %w (and writing the plain refusal failed: %v)", err, werr)
		}
		return fmt.Errorf("render denied page: %w", err)
	}
	deniedHeaders(w, "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	if _, err := w.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("write denied page: %w", err)
	}
	return nil
}

func deniedHeaders(w http.ResponseWriter, contentType string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

// problem is an RFC 9457 body. internal/api owns WriteProblem, but internal/api imports this package,
// so calling it from here would be an import cycle. The comment at the top of internal/api/problem.go
// records the same duplication for obs.Recover's 500 and the router's unknown-host 404, and calls it
// deliberate; this is the third copy, kept field for field identical to those.
type problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
}

// writeProblem answers with problem+json. Like RenderDenied it marshals before committing the status,
// and returns a write failure for the caller to log.
func writeProblem(w http.ResponseWriter, r *http.Request, status int, title, detail string) error {
	body, err := json.Marshal(problem{Type: "about:blank", Title: title, Status: status, Detail: detail, Instance: r.URL.Path})
	if err != nil {
		// Unreachable: every field is a string or an int. Reported rather than dropped, and the client
		// still gets the status it was owed.
		w.WriteHeader(status)
		return fmt.Errorf("marshal problem document: %w", err)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		return fmt.Errorf("write problem document: %w", err)
	}
	return nil
}
