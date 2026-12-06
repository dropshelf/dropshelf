package api

import (
	"net/http"
	"slices"

	"github.com/dropshelf/dropshelf/internal/admin"
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The API's extension points. A package adds operations to the API by registering them from init,
// before New runs; the connector routes in connectors.go are mounted this way. A registered route is
// mounted, described in the OpenAPI document and walked by the route-table tests like any other.

// Operation is a registered route's entry in the OpenAPI document, in the document's own shape.
// A route whose operation is already described in operations() leaves this zero.
type Operation struct {
	Summary     string
	Description string
	Params      []map[string]any
	RequestBody map[string]any
	Responses   map[string]any
	Security    []map[string]any
}

// Route is one registered operation. Handler is called once, by New, with the API's dependencies;
// it is also called with zero Deps to build the OpenAPI document, so it only captures them.
type Route struct {
	Method, Path, OperationID string
	Handler                   func(Deps) http.HandlerFunc
	Operation                 Operation
}

var registered []Route

// RegisterRoutes adds operations to the API. A method and path, or an operation id, already taken
// panics here, at registration, rather than later inside the mux.
func RegisterRoutes(rs ...Route) {
	taken := map[string]bool{}
	for _, rt := range (&handlers{}).routes() {
		taken[rt.method+" "+rt.path], taken["#"+rt.operationID] = true, true
	}
	for _, rt := range rs {
		if taken[rt.Method+" "+rt.Path] || taken["#"+rt.OperationID] {
			panic("api: route " + rt.Method + " " + rt.Path + " (" + rt.OperationID + ") is already registered")
		}
		taken[rt.Method+" "+rt.Path], taken["#"+rt.OperationID] = true, true
		registered = append(registered, rt)
	}
}

// registeredRoutes is the registered operations as entries of the route table.
func (h *handlers) registeredRoutes() []route {
	out := make([]route, 0, len(registered))
	for _, rt := range registered {
		out = append(out, route{rt.Method, rt.Path, rt.OperationID, rt.Handler(h.Deps)})
	}
	return out
}

// registeredOperations adds the operations registered routes describe themselves to ops.
func registeredOperations(ops map[string]operation) {
	for _, rt := range registered {
		o := rt.Operation
		if o.Responses == nil {
			continue
		}
		ps := make([]object, len(o.Params))
		copy(ps, o.Params)
		sec := make([]object, len(o.Security))
		copy(sec, o.Security)
		// Every route sits behind auth.Require, so every one answers the same 401 and 503 the built-in
		// operations describe; a registered operation that leaves them out gets them.
		responses := object{}
		for k, v := range o.Responses {
			responses[k] = v
		}
		if _, ok := responses["401"]; !ok {
			responses["401"] = problem("No session cookie or bearer token, or the credential is expired or revoked.")
		}
		if _, ok := responses["503"]; !ok {
			responses["503"] = problem("The credential could not be checked, so it has not been rejected: retry in a moment rather than replacing it.")
		}
		ops[rt.OperationID] = operation{summary: o.Summary, description: o.Description, params: ps,
			requestBody: o.RequestBody, responses: responses, security: sec}
	}
}

var notificationKinds = []string{store.NotifyComment, store.NotifyChangeRequest, store.NotifyReply, store.NotifyResolved, store.NotifyReopened,
	store.NotifyMention, store.NotifyQueryDecided, store.NotifyQueryBlocked, store.NotifyAccessRequest, store.NotifyAccessAdded}

// RegisterNotificationKind adds a kind of notification line. A kind that names a query starts with
// query_ and carries the query fields; a kind about access to a drop starts with access_ and carries
// no comment and no query; any other kind names a comment.
func RegisterNotificationKind(name string) {
	if !slices.Contains(notificationKinds, name) {
		notificationKinds = append(notificationKinds, name)
	}
}

// Feature is a capability this build serves, named in the instance answer so a client can tell what
// it may call before it calls it.
type Feature struct {
	Name string
	// Active is whether the feature is on now; nil is always. One that is off is left out of the
	// answer, the way a grant kind that is not Active is left out of what an admin may bind.
	Active func() bool
}

var features []Feature

// RegisterFeature adds a feature; a name registered again is ignored.
func RegisterFeature(f Feature) {
	if !slices.ContainsFunc(features, func(g Feature) bool { return g.Name == f.Name }) {
		features = append(features, f)
	}
}

// Features are the names of the registered features that are on, sorted.
func Features() []string {
	out := []string{}
	for _, f := range features {
		if f.Active == nil || f.Active() {
			out = append(out, f.Name)
		}
	}
	slices.Sort(out)
	return out
}

// NotificationKinds are the kinds a notification line may have.
func NotificationKinds() []string { return append([]string(nil), notificationKinds...) }

// The helpers a registered handler writes its answer with, the same ones the built-in handlers use.

// WriteJSON writes v as the body of a success response.
func WriteJSON(w http.ResponseWriter, status int, v any) { writeJSON(w, status, v) }

// WriteError answers err as a problem, as MapError maps it.
func WriteError(w http.ResponseWriter, r *http.Request, err error) { writeErr(w, r, err) }

// Principal is the caller of a request behind the API's authentication.
func Principal(r *http.Request) auth.Principal { return principal(r) }

// RequireAdmin answers 403 and returns false when the caller is not an admin.
func RequireAdmin(w http.ResponseWriter, r *http.Request) bool { return requireAdmin(w, r) }

// Actor is the caller as the event line and the admin service see them.
func (d Deps) Actor(r *http.Request) admin.Actor { return (&handlers{Deps: d}).actorOf(r) }
