package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/admin"
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind"
	"github.com/dropshelf/dropshelf/internal/store"
)

// A member's connections to the sources that sign each member in (design 2026-11-21 sections 4.2,
// 5.2 and 5.3). A token goes in and never comes out: a connection says only whether it works.

// connectCookie holds a sign-in between its start and the member's return from the source's own
// sign-in page. It is sealed, so the browser carries it and cannot read it.
const connectCookie = "dropshelf_connect"

const connectionsPage = "/connections"

func init() {
	RegisterRoutes(
		Route{Method: "GET", Path: "/api/v1/connections", OperationID: "listConnections", Handler: func(d Deps) http.HandlerFunc { return (&handlers{Deps: d}).listConnections }},
		Route{Method: "POST", Path: "/api/v1/connections/{source}/connect", OperationID: "connectSource", Handler: func(d Deps) http.HandlerFunc { return (&handlers{Deps: d}).connectSource }},
		Route{Method: "GET", Path: "/api/v1/connections/callback", OperationID: "connectCallback", Handler: func(d Deps) http.HandlerFunc { return (&handlers{Deps: d}).connectCallback }},
		Route{Method: "DELETE", Path: "/api/v1/connections/{source}", OperationID: "disconnectSource", Handler: func(d Deps) http.HandlerFunc { return (&handlers{Deps: d}).disconnectSource }},
	)
}

// ConnectionRepr is one source as a member sees it on their Connections page.
type ConnectionRepr struct {
	Source string `json:"source"`
	URL    string `json:"url"`
	// Auth is how the source signs a member in: oauth or token.
	Auth string `json:"auth"`
	// State is connected, needs_reauth, or empty when the member has no connection.
	State       string     `json:"state"`
	LastError   string     `json:"lastError,omitempty"`
	ConnectedAt *time.Time `json:"connectedAt,omitempty"`
}

func (h *handlers) listConnections(w http.ResponseWriter, r *http.Request) {
	if !h.connectorsOn(w, r) {
		return
	}
	list, err := h.Admin.Connections(r.Context(), principal(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out := make([]ConnectionRepr, len(list))
	for i, c := range list {
		out[i] = ConnectionRepr{Source: c.Source, URL: c.URL, Auth: c.Auth, State: c.State, LastError: c.LastError, ConnectedAt: c.ConnectedAt}
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": out})
}

// localPath reports whether p is a path on this host and nothing else: where a member may be sent
// back to once connected.
func localPath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n\t") {
		return false
	}
	u, err := url.Parse(p)
	return err == nil && u.Host == "" && u.Scheme == ""
}

func (h *handlers) callbackURL() string { return h.PublicOrigin + "/api/v1/connections/callback" }

// connectErr answers what connecting can fail with.
func (h *handlers) connectErr(w http.ResponseWriter, r *http.Request, err error) {
	var ie *admin.InputError
	if errors.As(err, &ie) {
		WriteProblem(w, r, http.StatusBadRequest, "Could not connect", ie.Msg)
		return
	}
	writeErr(w, r, err)
}

// connectSource connects the caller to a source: with the token in the body for a source that takes
// one, or by answering where to send them for one that signs in with OAuth.
func (h *handlers) connectSource(w http.ResponseWriter, r *http.Request) {
	if !h.connectorsOn(w, r) {
		return
	}
	var body struct {
		Token    string `json:"token"`
		ReturnTo string `json:"returnTo"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid body", `Expected {"token": "..."} for a source that takes a token, or {"returnTo": "/a/path"} or {} for one that signs in.`)
		return
	}
	if body.ReturnTo != "" && !localPath(body.ReturnTo) {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid returnTo", "returnTo is a path on this instance, such as /connections.")
		return
	}
	name := r.PathValue("source")
	if body.Token != "" {
		if err := h.Admin.ConnectWithToken(r.Context(), h.actorOf(r), name, body.Token); err != nil {
			h.connectErr(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// A sign-in ends in the browser that began it, which holds the cookie: a token cannot begin one.
	if !requireSession(w, r) {
		return
	}
	authURL, pending, err := h.Admin.BeginConnect(r.Context(), h.actorOf(r), name, h.callbackURL(), body.ReturnTo)
	if err != nil {
		h.connectErr(w, r, err)
		return
	}
	sealed, err := h.Admin.Connectors.Sealer().SealSignIn(pending)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: connectCookie, Value: sealed, Path: "/api/v1/connections", MaxAge: int(mcpkind.PendingFor.Seconds()),
		HttpOnly: true, Secure: strings.HasPrefix(h.PublicOrigin, "https://"), SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]any{"authorizeUrl": authURL})
}

// connectCallback is where a source's sign-in page sends the member back. It answers with a
// redirect whatever happened, once the browser is known to be signed in: to where the sign-in began from, or to the Connections page with what
// went wrong.
func (h *handlers) connectCallback(w http.ResponseWriter, r *http.Request) {
	if !h.connectorsOn(w, r) {
		return
	}
	// Used or not, the sign-in is over.
	http.SetCookie(w, &http.Cookie{Name: connectCookie, Value: "", Path: "/api/v1/connections", MaxAge: -1,
		HttpOnly: true, Secure: strings.HasPrefix(h.PublicOrigin, "https://"), SameSite: http.SameSiteLaxMode})
	fail := func(msg string) {
		http.Redirect(w, r, connectionsPage+"?error="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	if principal(r).Kind != auth.KindSession {
		fail("Finish the sign-in in the browser it was started from.")
		return
	}
	c, err := r.Cookie(connectCookie)
	if err != nil {
		fail("The sign-in was not started from this browser, or it took too long. Start it again.")
		return
	}
	var pending mcpkind.Pending
	if err := h.Admin.Connectors.Sealer().OpenSignIn(c.Value, &pending); err != nil {
		fail("The sign-in could not be read. Start it again.")
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		if len(e) > 100 {
			e = e[:100]
		}
		fail("The source did not sign you in: " + e)
		return
	}
	source, err := h.Admin.FinishConnect(r.Context(), h.actorOf(r), pending, h.callbackURL(), q.Get("state"), q.Get("code"))
	if err != nil {
		var ie *admin.InputError
		msg := "The sign-in did not finish. Start it again."
		if errors.As(err, &ie) {
			msg = ie.Msg
		}
		fail(msg)
		return
	}
	to := pending.ReturnTo
	if to == "" || !localPath(to) {
		to = connectionsPage + "?connected=" + url.QueryEscape(source)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (h *handlers) disconnectSource(w http.ResponseWriter, r *http.Request) {
	if !h.connectorsOn(w, r) {
		return
	}
	err := h.Admin.Disconnect(r.Context(), h.actorOf(r), r.PathValue("source"))
	if errors.Is(err, store.ErrNotFound) {
		WriteProblem(w, r, http.StatusNotFound, "Not connected", "You have no connection to that source.")
		return
	}
	if err != nil {
		h.connectErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
