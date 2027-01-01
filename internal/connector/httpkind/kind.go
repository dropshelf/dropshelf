package httpkind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Options are what the kind needs from the server it runs in.
type Options struct {
	// Client sends the calls. It carries the instance's connectors.http settings.
	Client *Client
	// Sealer opens a source's credential.
	Sealer *connector.Sealer
}

var options atomic.Pointer[Options]

// Setup gives the kind its server. The kind is registered from init, before any configuration is
// read, so the server calls this once it has one.
func Setup(o Options) { options.Store(&o) }

func opts() Options {
	if o := options.Load(); o != nil {
		return *o
	}
	return Options{}
}

// kind is the connector kind of sources that are JSON APIs.
type kind struct{}

func init() { connector.RegisterKind(kind{}) }

func (kind) Name() string { return Kind }

func (kind) Owns(driver string) bool { return driver == Driver }

// DriverNames is the one driver name a source of this kind has.
func (kind) DriverNames() []string { return []string{Driver} }

// ValidateSource holds a source's config to what such a source may be, under the instance's
// settings: https unless the instance allows http, and no private host where it allows none.
func (kind) ValidateSource(_ string, cfg, stored json.RawMessage) error {
	c, err := ParseConfig(cfg)
	if err != nil {
		return err
	}
	// With no client to say what the instance allows, nothing beyond the strictest is.
	allowHTTP, allowPrivate := false, false
	if client := opts().Client; client != nil {
		allowHTTP, allowPrivate = client.AllowHTTP, client.AllowPrivate
	}
	if err := c.Check(allowHTTP, allowPrivate); err != nil {
		return err
	}
	// Saving says at once what every call would be refused for, when the address is set or moved.
	// A save that leaves it alone is not held to it again: whoever finds that a source's address
	// has gone bad must still be able to rename it or take its grants away, and every call is
	// checked where it connects whatever was found here. The lookup is given a short time: a name
	// server that is slow now does not hold a save up.
	if was, err := ParseConfig(stored); len(stored) > 0 && err == nil && was.BaseURL == c.BaseURL && was.Private == c.Private {
		return nil
	}
	if client := opts().Client; client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return c.CheckAddress(ctx, client.Rule, allowPrivate)
	}
	return nil
}

// ValidateSecret holds a credential to something a header can carry.
func (kind) ValidateSecret(_ string, secret []byte) error {
	switch {
	case len(secret) == 0:
		return errors.New("the credential is empty")
	case strings.IndexFunc(string(secret), unicode.IsControl) >= 0:
		return errors.New("the credential may not hold a line break or a control character")
	case strings.TrimSpace(string(secret)) != string(secret):
		// A header is sent without the spaces around its value, so the credential would go out in
		// another form than the one that is taken out of what the API says.
		return errors.New("the credential may not start or end with a space")
	}
	return nil
}

// RunsWhileWaiting is whether a call that waits for an admin may run for its drop's editors on a
// preview address. A GET may, as a waiting statement may. A POST carries a body nobody has seen,
// so while it waits it is sent for nobody.
func (kind) RunsWhileWaiting(q *store.DropQuery) bool {
	def, _, err := stored(q)
	return err == nil && def.Method == connector.MethodGet
}

// CanonicalConfig is cfg as it is stored: read once, and written back under its fields' exact names.
func (kind) CanonicalConfig(cfg json.RawMessage) (json.RawMessage, error) {
	c, err := ParseConfig(cfg)
	if err != nil {
		return nil, err
	}
	return Canonical(c)
}

// SecretRequired is false: whether a source needs a credential depends on how it signs in.
func (kind) SecretRequired() bool { return false }

func (kind) ValidateDef(def connector.QueryDef) error {
	switch {
	case def.SQL != "":
		return fmt.Errorf("query %s has sql, and its source %s calls an api; give it a path", def.Name, def.Source)
	case def.Tool != "":
		return fmt.Errorf("query %s has a tool, and its source %s calls an api; give it a path", def.Name, def.Source)
	case def.Docs != nil:
		return fmt.Errorf("query %s names a collection and a source; a collection query takes no source", def.Name)
	case def.HTTP == nil:
		return fmt.Errorf("query %s has no path, and its source %s calls an api", def.Name, def.Source)
	}
	return nil
}

func refuse(query, format string, args ...any) error {
	return &connector.CheckError{Query: query, Msg: fmt.Sprintf(format, args...)}
}

// Check holds one call of a version being written to its source's grants and binds it to the one
// that covers it (design sections 9 and 10.3). Nothing is sent to the API.
func (kind) Check(_ context.Context, _ *connector.Checker, in connector.CheckInput) (store.DropQuery, error) {
	def, src, who := in.Def, in.Source, in.Who
	var none store.DropQuery
	if def.HTTP == nil {
		return none, refuse(def.Name, "query %s has no path, and its source %s calls an api", def.Name, src.Name)
	}
	call := *def.HTTP
	if !connector.MayUse(who, src) {
		return none, refuse(def.Name, "query %s uses source %s, which you may not use; ask an admin for a grant on it", def.Name, src.Name)
	}
	if def.Cache != 0 && def.Cache < src.CacheMin {
		return none, refuse(def.Name, "query %s asks for cache %s, below source %s's minimum of %s", def.Name, def.Cache, src.Name, src.CacheMin)
	}
	// The rules a queries file holds a call to, held here too: a call a member tries never went
	// through the file's parser.
	if err := connector.CheckCall(call); err != nil {
		return none, refuse(def.Name, "query %s: %v", def.Name, err)
	}
	path, err := ParseCallPath(call.Path)
	if err != nil {
		return none, refuse(def.Name, "query %s: path %s: %v", def.Name, call.Path, err)
	}
	if err := CheckPick(call.Pick); err != nil {
		return none, refuse(def.Name, "query %s: %v", def.Name, err)
	}
	uses, err := Scan(call, def.Params)
	if err != nil {
		return none, refuse(def.Name, "query %s: %v", def.Name, err)
	}
	if def.Listed && call.Method != connector.MethodGet {
		// Asked by a member's agent with nobody looking at a page: only what reads by its method.
		return none, refuse(def.Name, "query %s is listed and is a %s; a listed call is a GET", def.Name, call.Method)
	}
	// A public drop binds only to grants for any drop; when only a restricted-only grant covers the
	// call, the refusal says so.
	eligible := src.Grants
	if in.Visibility == store.VisibilityPublic {
		eligible = connector.ForAnyDrop(src.Grants)
	}
	bound, err := Bind(who, eligible, call.Method, path, def.As)
	if err != nil {
		if in.Visibility == store.VisibilityPublic {
			if any, err2 := Bind(who, src.Grants, call.Method, path, def.As); err2 == nil {
				return none, refuse(def.Name, "query %s runs under %s, whose grant on source %s is for restricted or private drops only; restrict the drop first",
					def.Name, connector.RefsWords(any), src.Name)
			}
		}
		var nc *NotCovered
		if errors.As(err, &nc) {
			return none, refuse(def.Name, "query %s %s", def.Name, nc.On(src.Name))
		}
		return none, refuse(def.Name, "query %s: %v", def.Name, err)
	}
	request, err := json.Marshal(call)
	if err != nil {
		return none, err
	}
	q := store.DropQuery{Name: def.Name, SourceID: src.ID, Request: request, SQLHash: Hash(src.ID, call, def.Params), ViewerParams: uses.Viewer, BoundTo: bound}
	if q.ViewerParams == nil {
		q.ViewerParams = []string{}
	}
	params := def.Params
	if params == nil {
		params = []connector.Param{}
	}
	if q.Params, err = json.Marshal(params); err != nil {
		return none, err
	}
	if def.Cache != 0 {
		cache := def.Cache
		q.Cache = &cache
	}
	return q, nil
}

// Holds is whether a newly recorded call waits for an admin: the policy of its grant says.
func (kind) Holds(q store.DropQuery, src *store.ConnectorSource) bool {
	return connector.Holds(q.BoundTo, src.Grants)
}

func (kind) RestrictedOnly(q store.DropQuery, src *store.ConnectorSource) bool {
	return len(connector.RestrictedBound(q.BoundTo, src.Grants)) > 0
}

// stored reads a query's request and declared parameters back.
func stored(q *store.DropQuery) (connector.HTTPDef, []connector.Param, error) {
	var def connector.HTTPDef
	if err := json.Unmarshal(q.Request, &def); err != nil {
		return def, nil, fmt.Errorf("http: query %s's request cannot be read: %w", q.Name, err)
	}
	var params []connector.Param
	if len(q.Params) > 0 {
		if err := json.Unmarshal(q.Params, &params); err != nil {
			return def, nil, err
		}
	}
	return def, params, nil
}

// Args fills the call from the request: declared parameters parsed to their types, the visitor's
// values added, every placeholder replaced. The one argument is the filled request.
func (kind) Args(q *store.DropQuery, _ *store.ConnectorSource, values url.Values, v connector.Viewer, now time.Time) ([]any, error) {
	def, params, err := stored(q)
	if err != nil {
		return nil, err
	}
	vals, err := connector.ParseValues(params, values, now)
	if err != nil {
		return nil, err
	}
	for _, name := range q.ViewerParams {
		val := connector.ViewerValue(name, v)
		// A visitor's own value that is missing, because nobody is signed in or because this
		// server does not fill it, is not sent as a blank or left off: many APIs read a missing
		// filter as no filter, and would answer with everyone's rows. A list may be empty in a
		// body, where an empty list says what it is; FillRequest refuses one in a query.
		if s, isText := val.(string); val == nil || (isText && s == "") {
			return nil, &connector.ParamError{Name: name, Msg: "has no value for this visitor, so the call is not made"}
		}
		vals[name] = val
	}
	req, err := FillRequest(def, params, vals)
	if err != nil {
		return nil, err
	}
	return []any{req}, nil
}

// Run sends the call once, with the source's credential, within the source's concurrency, timeout
// and size limits, and narrows the answer as the call says.
func (kind) Run(ctx context.Context, rt *connector.Runtime, req connector.RunRequest) ([]byte, error) {
	start := rt.Clock()
	o := opts()
	if o.Client == nil || o.Sealer == nil {
		err := errors.New("http: this server has no client for sources that call an api")
		rt.Observe(req, start, err)
		return nil, err
	}
	call, ok := Request{}, len(req.Args) == 1
	if ok {
		call, ok = req.Args[0].(Request)
	}
	if !ok {
		err := errors.New("http: a call runs with its filled request")
		rt.Observe(req, start, err)
		return nil, err
	}
	release, err := rt.Slot(ctx, req.Source)
	if err != nil {
		if errors.Is(err, connector.ErrBusy) {
			rt.Observe(req, start, err)
		}
		return nil, err
	}
	defer release()
	cctx, cancel := context.WithTimeout(ctx, req.Source.Timeout)
	defer cancel()
	body, err := run(cctx, o, req, call)
	rt.Observe(req, start, err)
	return body, err
}

// run is Run between taking a slot and counting the run.
func run(ctx context.Context, o Options, req connector.RunRequest, call Request) ([]byte, error) {
	cfg, err := ParseConfig(req.Source.Config)
	if err != nil {
		return nil, err
	}
	var secret []byte
	if cfg.Auth != AuthNone {
		if secret, err = o.Sealer.Open(req.Source.SecretSealed); err != nil {
			return nil, fmt.Errorf("http: source %s's credential cannot be opened: %w", req.Source.Name, err)
		}
	}
	raw, status, err := o.Client.Raw(ctx, cfg, secret, call)
	if err != nil {
		return nil, err
	}
	var def connector.HTTPDef
	if err := json.Unmarshal(req.Query.Request, &def); err != nil {
		return nil, fmt.Errorf("http: query %s's request cannot be read: %w", req.Query.Name, err)
	}
	return answerBody(raw, status, def, redactions(cfg, secret), req.Source.MaxBytes)
}

// SecretFor is what a source needs of its credential at a save. It is never a reference to the
// environment: any admin could otherwise send any such value to an address of their choosing. A
// source that signs in with none keeps none. One that signs in needs its credential typed when it
// is new, and again whenever the place or the form it is sent in changes: a credential stored for
// one address is never sent to another.
func (kind) SecretFor(cfg, stored json.RawMessage) connector.SecretNeed {
	need := connector.SecretNeed{NoRef: true}
	c, err := ParseConfig(cfg)
	if err != nil {
		return need // ValidateSource says what is wrong with it
	}
	if c.Auth == AuthNone {
		need.None = true
		return need
	}
	if stored == nil {
		need.Typed = true
		return need
	}
	old, err := ParseConfig(stored)
	need.Typed = err != nil || old.Auth == AuthNone || !c.SameDoor(old)
	return need
}

// Test sends one GET to the source's base address and check path, with its credential, and answers the
// status. Nothing of the answer is kept.
func (kind) Test(ctx context.Context, src *store.ConnectorSource, secret []byte) (int, time.Duration, error) {
	o := opts()
	if o.Client == nil {
		return 0, 0, errors.New("http: this server has no client for sources that call an api")
	}
	cfg, err := ParseConfig(src.Config)
	if err != nil {
		return 0, 0, err
	}
	timeout := src.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	_, status, err := o.Client.DoStatus(ctx, cfg, secret, Request{Method: connector.MethodGet, Path: cfg.CheckPath})
	took := time.Since(start)
	var ue *connector.UpstreamError
	switch {
	case err == nil:
		return status, took, nil
	case errors.As(err, &ue) && ue.Code == connector.UpstreamNotJSON, errors.Is(err, connector.ErrTooLarge):
		// It answered, which is all a test asks; what it answered is a call's business.
		return status, took, nil
	case errors.As(err, &ue) && ue.Code == connector.UpstreamFailed && ue.Status >= 200 && ue.Status <= 299:
		// An answer that began well and broke off is not a source that works.
		return 0, took, err
	case errors.As(err, &ue) && ue.Status != 0:
		return ue.Status, took, nil
	}
	return 0, took, err
}

// Try checks a call no drop declares as a publish by in.Who would check it. held is whether every
// grant of theirs that covers it holds new queries: the grant the call is bound to is the most
// exact, which need not be the one that serves at once.
func (k kind) Try(ctx context.Context, in connector.CheckInput) (store.DropQuery, bool, error) {
	q, err := k.Check(ctx, nil, in)
	if err != nil {
		return q, false, err
	}
	path, err := ParseCallPath(in.Def.HTTP.Path)
	if err != nil {
		return q, false, err
	}
	held := true
	for _, g := range connector.Candidates(in.Who, in.Source.Grants) {
		if _, ok := covering(g, in.Def.HTTP.Method, path); ok && !connector.Holds([]store.GrantRef{store.RefOf(g)}, in.Source.Grants) {
			held = false
		}
	}
	if len(q.BoundTo) == 1 && q.BoundTo[0].Kind == store.GrantRole {
		// An admin's GET under the source's own credential waits for nobody.
		held = false
	}
	return q, held, nil
}

// About is the base address, the note and the docs link, for the members who may use the source.
func (kind) About(src *store.ConnectorSource) connector.About {
	c, err := ParseConfig(src.Config)
	if err != nil {
		return connector.About{}
	}
	return connector.About{Address: c.BaseURL, Note: c.Note, Docs: c.Docs}
}

// EventDetails is where a source calls and how it signs in: the host, never the path, which can
// name a tenant, and never a header's value or the credential.
func (kind) EventDetails(src *store.ConnectorSource) map[string]any {
	c, err := ParseConfig(src.Config)
	if err != nil {
		return nil
	}
	d := map[string]any{"auth": c.Auth}
	if u, err := url.Parse(c.BaseURL); err == nil {
		d["host"] = u.Host
	}
	return d
}
