package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// sqlKind is the kind of every source a Driver serves: one read-only statement, planned by the
// database and kept to the grants it is bound to.
type sqlKind struct{}

func (sqlKind) Name() string { return "sql" }

func (sqlKind) Owns(driver string) bool {
	_, ok := LookupDriver(driver)
	return ok
}

func (sqlKind) ValidateSource(driver string, cfg, _ json.RawMessage) error {
	d, ok := LookupDriver(driver)
	if !ok {
		return fmt.Errorf("no driver %q in this build", driver)
	}
	return d.ValidateConfig(cfg)
}

func (sqlKind) ValidateSecret(driver string, secret []byte) error {
	d, ok := LookupDriver(driver)
	if !ok {
		return fmt.Errorf("no driver %q in this build", driver)
	}
	return d.ValidateSecret(secret)
}

func (sqlKind) SecretRequired() bool { return true }

func (sqlKind) ValidateDef(def QueryDef) error {
	if def.Tool != "" {
		return fmt.Errorf("query %s has a tool, and its source %s runs sql", def.Name, def.Source)
	}
	if def.HTTP != nil {
		return fmt.Errorf("query %s has a path, and its source %s does not call an api", def.Name, def.Source)
	}
	return nil
}

// Check plans one statement, keeps it to its source's scope and binds it to the grants that cover
// it (design section 8.3, grants addendum 3).
func (sqlKind) Check(ctx context.Context, c *Checker, in CheckInput) (store.DropQuery, error) {
	def, src, who := in.Def, in.Source, in.Who
	var none store.DropQuery
	if !MayUse(who, src) {
		return none, refuse(def.Name, "query %s uses source %s, which you may not use; ask an admin for a grant on it", def.Name, src.Name)
	}
	if def.Cache != 0 && def.Cache < src.CacheMin {
		return none, refuse(def.Name, "query %s asks for cache %s, below source %s's minimum of %s", def.Name, def.Cache, src.Name, src.CacheMin)
	}
	d, ok := LookupDriver(src.Driver)
	if !ok {
		return none, refuse(def.Name, "query %s uses source %s, whose driver %s this server does not have", def.Name, src.Name, src.Driver)
	}
	prepared, _, err := Prepare(def, d.Bind(), d.DeniedFunctions())
	if err == nil {
		err = viewerParamsServed(def.Name, prepared)
	}
	if err != nil {
		return none, refuse(def.Name, "%v", err)
	}
	q := store.DropQuery{Name: def.Name, SourceID: src.ID, SQL: def.SQL, SQLHash: Hash(src.ID, prepared), ViewerParams: prepared.ViewerParams}
	if q.Params, err = json.Marshal(nonNil(prepared.Params)); err != nil {
		return none, err
	}
	if def.Cache != 0 {
		cache := def.Cache
		q.Cache = &cache
	}
	var pl planned
	if done, err := c.unchanged(ctx, in.DropID, src, q.SQLHash, &pl); err != nil {
		return none, err
	} else if !done {
		if pl, err = c.plan(ctx, def.Name, src, d, prepared, def.SQL); err != nil {
			return none, err
		}
	}
	// A public drop binds only to grants for any drop; when only a restricted-only grant covers
	// the query, the refusal says so (grants addendum 10).
	eligible := src.Grants
	if in.Visibility == store.VisibilityPublic {
		eligible = ForAnyDrop(src.Grants)
	}
	if q.BoundTo, err = Bind(who, eligible, pl.cat, pl.rels, pl.named, def.As); err != nil {
		if in.Visibility == store.VisibilityPublic {
			if bound, err2 := Bind(who, src.Grants, pl.cat, pl.rels, pl.named, def.As); err2 == nil {
				return none, refuse(def.Name, "query %s runs under %s, whose grant on source %s is for restricted or private drops only; restrict the drop first",
					def.Name, RefsWords(bound), src.Name)
			}
		}
		return none, notCovered(def.Name, src, err)
	}
	q.Columns = pl.cols
	if q.Relations, err = json.Marshal(nonNilRels(pl.rels)); err != nil {
		return none, err
	}
	if q.Named, err = json.Marshal(nonNilRels(pl.named)); err != nil {
		return none, err
	}
	return q, nil
}

func (sqlKind) Holds(q store.DropQuery, src *store.ConnectorSource) bool {
	return Holds(q.BoundTo, src.Grants)
}

func (sqlKind) RestrictedOnly(q store.DropQuery, src *store.ConnectorSource) bool {
	return len(RestrictedBound(q.BoundTo, src.Grants)) > 0
}

func (sqlKind) Args(q *store.DropQuery, src *store.ConnectorSource, values url.Values, v Viewer, now time.Time) ([]any, error) {
	d, ok := LookupDriver(src.Driver)
	if !ok {
		return nil, fmt.Errorf("no driver %q in this build", src.Driver)
	}
	prepared, err := PreparedFrom(q, d.Bind())
	if err != nil {
		return nil, err
	}
	args, err := ParseArgs(prepared, values, now)
	if err != nil {
		return nil, err
	}
	return FillViewer(prepared, args, v, d.Bind()), nil
}

// Run takes the source's pool and one of its slots, runs the statement and encodes the rows.
func (sqlKind) Run(ctx context.Context, rt *Runtime, req RunRequest) ([]byte, error) {
	start := rt.now()
	p, err := rt.acquire(ctx, req.Source)
	if err != nil {
		rt.count(req, 0, false, err)
		if rt.m != nil {
			rt.m.ConnectorRun(req.Source.Name, "error", 0)
		}
		return nil, err
	}
	defer rt.release(p)
	timer := time.NewTimer(req.Source.Timeout)
	select {
	case p.slots <- struct{}{}:
		timer.Stop()
	case <-timer.C:
		rt.count(req, 0, false, ErrBusy)
		if rt.m != nil {
			rt.m.ConnectorRun(req.Source.Name, "busy", 0)
		}
		return nil, ErrBusy
	case <-ctx.Done():
		timer.Stop()
		return nil, ctx.Err()
	}
	defer func() { <-p.slots }()
	if rt.m != nil {
		rt.m.ConnectorInFlight(req.Source.Name, 1)
		defer rt.m.ConnectorInFlight(req.Source.Name, -1)
	}
	d, _ := LookupDriver(req.Source.Driver)
	prepared, err := PreparedFrom(req.Query, d.Bind())
	if err != nil {
		rt.count(req, 0, false, err)
		return nil, err
	}
	enc := newEncoder(req.Source.MaxBytes)
	lim := Limits{MaxRows: req.Source.MaxRows, MaxBytes: req.Source.MaxBytes, Timeout: req.Source.Timeout}
	err = p.src.Run(ctx, prepared, req.Args, lim, req.Info, enc)
	took := rt.now().Sub(start)
	rt.count(req, took, false, err)
	if rt.m != nil {
		rt.m.ConnectorRun(req.Source.Name, resultLabel(err), took)
	}
	if err != nil {
		return nil, err
	}
	return enc.body(), nil
}
