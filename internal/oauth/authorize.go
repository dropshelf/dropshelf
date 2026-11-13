package oauth

import (
	"bytes"
	"embed"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/pagetheme"
)

//go:embed templates/*.html
var templateFS embed.FS

// pages are the sign-in pages, with the theme and brand they share with the CLI's loopback page.
var pages = func() *template.Template {
	t := template.Must(template.ParseFS(templateFS, "templates/*.html"))
	template.Must(t.New("theme").Parse(pagetheme.Style))
	template.Must(t.New("brand").Parse(pagetheme.Brand))
	return t
}()

// authRequest is the consent form's validated request, sealed into the form so the POST needs no
// server-side state. It is bound to the member it was rendered for.
type authRequest struct {
	UserID      string `json:"u"`
	ClientID    string `json:"c"`
	ClientName  string `json:"n"`
	RedirectURI string `json:"r"`
	State       string `json:"s"`
	Challenge   string `json:"p"`
	Resource    string `json:"x"`
	Exp         int64  `json:"e"`
}

// authCode is the authorization code. Its JTI becomes the grant's id, which is what makes it
// single-use (design section 5.6).
type authCode struct {
	JTI         string `json:"j"`
	UserID      string `json:"u"`
	ClientID    string `json:"c"`
	ClientName  string `json:"n"`
	RedirectURI string `json:"r"`
	Challenge   string `json:"p"`
	Resource    string `json:"x"`
	Exp         int64  `json:"e"`
}

type consentData struct {
	ClientName   string
	ClientHost   string
	Email        string
	Loopback     bool
	RedirectHost string
	Request      string
	DashboardURL string
}

type errorData struct {
	Title        string
	Reason       string
	DashboardURL string
}

// authorize is GET /oauth/authorize, in the order of design section 5.5. Nothing before the redirect
// URI has been matched against the client's own list may redirect, which is what keeps this from
// being an open redirect: those failures are a page in the member's browser.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID, redirectURI := q.Get("client_id"), q.Get("redirect_uri")
	if clientID == "" || redirectURI == "" {
		s.errorPage(w, r, http.StatusBadRequest, "authorize", "invalid_request", "This sign-in link is incomplete. Start the sign-in again from your app.")
		return
	}
	client, err := s.client(r.Context(), clientID)
	switch {
	case errors.Is(err, errClientNotAllowed):
		s.errorPage(w, r, http.StatusBadRequest, "authorize", "unauthorized_client",
			"This app is not allowed to sign in to dropshelf here. An dropshelf admin can add it to auth.oauth.clients.")
		return
	case err != nil:
		s.errorPage(w, r, http.StatusBadGateway, "authorize", "client_unavailable",
			"dropshelf could not read this app's details from "+hostOf(clientID)+". Try again in a moment.")
		return
	}
	if !redirectAllowed(client.RedirectURIs, redirectURI) {
		s.errorPage(w, r, http.StatusBadRequest, "authorize", "invalid_redirect_uri",
			"The app asked to be sent somewhere it has not registered, so this sign-in was stopped.")
		return
	}

	state := q.Get("state")
	if q.Get("response_type") != "code" {
		s.redirectError(w, r, redirectURI, state, "unsupported_response_type", "only the authorization code flow is supported")
		return
	}
	challenge := q.Get("code_challenge")
	if q.Get("code_challenge_method") != "S256" || !validChallenge(challenge) {
		s.redirectError(w, r, redirectURI, state, "invalid_request", "PKCE with code_challenge_method=S256 is required")
		return
	}
	resource := q.Get("resource")
	if resource != "" && !s.resourceAllowed(clientID, resource) {
		s.redirectError(w, r, redirectURI, state, "invalid_target", "this server issues tokens for "+s.resource+" only")
		return
	}

	p, err := s.cfg.Sessions.Authenticate(r)
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthenticated) {
			s.cfg.Log.Error("oauth authorize: session check failed", "error", err)
			s.errorPage(w, r, http.StatusServiceUnavailable, "authorize", "unavailable", "Your sign-in could not be checked. Try again in a moment.")
			return
		}
		// Signed out: sign in through the identity provider and come back to this very request.
		// ValidReturnTo admits any URL on the control host, and this is one.
		s.metrics.OAuthRequest("authorize", "login")
		http.Redirect(w, r, s.issuer+"/auth/login?return_to="+url.QueryEscape(s.issuer+r.URL.RequestURI()), http.StatusSeeOther)
		return
	}
	sealed, err := s.cfg.Codec.Seal(auth.SealOAuthRequest, authRequest{UserID: p.UserID, ClientID: client.ID, ClientName: client.Name,
		RedirectURI: redirectURI, State: state, Challenge: challenge, Resource: resource, Exp: s.cfg.Now().Add(requestTTL).Unix()})
	if err != nil {
		s.cfg.Log.Error("oauth authorize: seal request", "error", err)
		s.errorPage(w, r, http.StatusInternalServerError, "authorize", "server_error", "This sign-in could not be started.")
		return
	}
	s.render(w, r, http.StatusOK, "consent.html", consentData{ClientName: client.Name, ClientHost: hostOf(client.ID), Email: p.Email,
		Loopback: loopbackRedirect(redirectURI), RedirectHost: hostOf(redirectURI), Request: sealed, DashboardURL: s.issuer + "/"})
	s.metrics.OAuthRequest("authorize", "ok")
}

// consent is POST /oauth/authorize: the member's answer on the consent page.
func (s *Server) consent(w http.ResponseWriter, r *http.Request) {
	// The consent form is the dashboard's own page, so it is held to the Origin rule logout is.
	if !auth.FormFromPublicOrigin(r, s.issuer) {
		s.errorPage(w, r, http.StatusForbidden, "consent", "origin", "This approval did not come from dropshelf's own page.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		s.errorPage(w, r, http.StatusBadRequest, "consent", "invalid_request", "This approval could not be read. Start the sign-in again from your app.")
		return
	}
	var req authRequest
	now := s.cfg.Now()
	if s.cfg.Codec.Open(auth.SealOAuthRequest, r.PostForm.Get("request"), &req) != nil || now.Unix() >= req.Exp {
		s.errorPage(w, r, http.StatusBadRequest, "consent", "expired", "This approval page expired. Start the sign-in again from your app.")
		return
	}
	// The member answering must be the one the page was rendered for: a page left open across a
	// sign-out and someone else's sign-in must not approve for the second person.
	p, err := s.cfg.Sessions.Authenticate(r)
	if err != nil || p.UserID != req.UserID {
		s.errorPage(w, r, http.StatusForbidden, "consent", "session", "You are no longer signed in as the person this page was for. Start the sign-in again from your app.")
		return
	}
	if r.PostForm.Get("decision") != "approve" {
		s.redirectError(w, r, req.RedirectURI, req.State, "access_denied", "the member declined")
		return
	}
	code, err := s.cfg.Codec.Seal(auth.SealOAuthCode, authCode{JTI: ulid.Make().String(), UserID: req.UserID, ClientID: req.ClientID,
		ClientName: req.ClientName, RedirectURI: req.RedirectURI, Challenge: req.Challenge, Resource: req.Resource, Exp: now.Add(codeTTL).Unix()})
	if err != nil {
		s.cfg.Log.Error("oauth consent: seal code", "error", err)
		s.errorPage(w, r, http.StatusInternalServerError, "consent", "server_error", "This sign-in could not be completed.")
		return
	}
	s.metrics.OAuthRequest("consent", "ok")
	s.redirectTo(w, r, req.RedirectURI, url.Values{"code": {code}, "state": {req.State}})
}

// redirectError sends an OAuth error to a redirect URI that has already been matched.
func (s *Server) redirectError(w http.ResponseWriter, r *http.Request, redirectURI, state, code, desc string) {
	s.metrics.OAuthRequest("authorize", code)
	s.redirectTo(w, r, redirectURI, url.Values{"error": {code}, "error_description": {desc}, "state": {state}})
}

// redirectTo answers with a 303 to redirectURI carrying v and the issuer (RFC 9207), which the
// matched URI has no query of its own to collide with.
func (s *Server) redirectTo(w http.ResponseWriter, r *http.Request, redirectURI string, v url.Values) {
	u, _ := url.Parse(redirectURI) // matched, so it parses
	if v.Get("state") == "" {
		v.Del("state")
	}
	v.Set("iss", s.issuer)
	u.RawQuery = v.Encode()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *Server) errorPage(w http.ResponseWriter, r *http.Request, status int, endpoint, outcome, reason string) {
	s.metrics.OAuthRequest(endpoint, outcome)
	s.render(w, r, status, "error.html", errorData{Title: "Sign-in stopped", Reason: reason, DashboardURL: s.issuer + "/"})
}

// render executes a page into a buffer before committing the status, as auth.RenderDenied does, so a
// template failure still has a whole response to answer with.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	var buf bytes.Buffer
	if err := pages.ExecuteTemplate(&buf, name, data); err != nil {
		s.cfg.Log.Error("oauth: render page", "page", name, "error", err)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("This sign-in page could not be shown.\n"))
		return
	}
	pageHeaders(w)
	w.WriteHeader(status)
	if _, err := w.Write(buf.Bytes()); err != nil {
		s.cfg.Log.Debug("oauth: write page", "page", name, "error", err, "path", r.URL.Path)
	}
}

// validChallenge accepts what an S256 challenge is: the base64url SHA-256 of the verifier, 43
// characters without padding.
func validChallenge(c string) bool {
	if len(c) != 43 {
		return false
	}
	for _, ch := range c {
		if !alnum(ch) && ch != '-' && ch != '_' {
			return false
		}
	}
	return true
}

func alnum(c rune) bool { return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host
}

// timeOf is a sealed value's Unix expiry as a time, for comparisons that read as times.
func timeOf(unix int64) time.Time { return time.Unix(unix, 0) }
