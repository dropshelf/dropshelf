package connector

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// catalogDriver is a driver whose catalog the test sets, and can make unreadable.
type catalogDriver struct {
	fakeDriver
	mu  sync.Mutex
	cat Catalog
	err error
}

func (d *catalogDriver) Name() string { return "catalogfake" }

func (d *catalogDriver) Open(context.Context, json.RawMessage, []byte, OpenOptions) (Source, error) {
	return &catalogSource{d: d}, nil
}

func (d *catalogDriver) set(cat Catalog, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cat, d.err = cat, err
}

type catalogSource struct {
	fakeSource
	d *catalogDriver
}

func (s *catalogSource) Catalog(context.Context) (Catalog, error) {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	return s.d.cat, s.d.err
}

func (s *catalogSource) Close() error { return nil }

var theCatalogDriver = &catalogDriver{}

func init() { Register(theCatalogDriver) }

func catalogSourceRow(t *testing.T, id string, cat Catalog, err error) *store.ConnectorSource {
	t.Helper()
	theCatalogDriver.set(cat, err)
	src := fakeSourceRow(id)
	src.Driver = "catalogfake"
	return src
}

func served(name string, bound []store.GrantRef, rels, named Relations) store.ServedQuery {
	r, _ := json.Marshal(rels)
	n, _ := json.Marshal(named)
	return store.ServedQuery{DropID: "D1", SourceID: "S1", SQLHash: name, Name: name, State: store.QueryApproved, Relations: r, Named: n, BoundTo: bound}
}

func sqlGranted(t *testing.T) Granted {
	t.Helper()
	g, ok := GrantedOf(&store.ConnectorSource{Kind: "sql", Driver: "catalogfake"})
	require.True(t, ok)
	return g
}

func TestSQLValidateScope(t *testing.T) {
	g := sqlGranted(t)
	require.NoError(t, g.ValidateScope(store.SourceGrant{Kind: "email", Value: "a@example.com", All: true}))
	require.NoError(t, g.ValidateScope(store.SourceGrant{Kind: "email", Value: "a@example.com", Scope: []store.ScopeEntry{{Schema: "sales"}}}))

	err := g.ValidateScope(store.SourceGrant{Kind: "email", Value: "a@example.com", All: true, Scope: []store.ScopeEntry{{Schema: "sales"}}})
	require.EqualError(t, err, "email:a@example.com may read everything or a list of tables, not both.")

	err = g.ValidateScope(store.SourceGrant{Kind: "everyone"})
	require.EqualError(t, err, "Choose what everyone: may read: everything, or schemas and tables.")

	err = g.ValidateScope(store.SourceGrant{Kind: "email", Value: "a@example.com", Scope: []store.ScopeEntry{{Table: "orders"}}})
	require.EqualError(t, err, "Every scope entry names a schema.")

	err = g.ValidateScope(store.SourceGrant{Kind: "email", Value: "a@example.com", Scope: []store.ScopeEntry{{Schema: "sales", Method: "POST", Path: "/y"}}})
	require.EqualError(t, err, "A database's grant names schemas and tables, not methods and paths.")
}

func TestSQLRecheckWithCatalog(t *testing.T) {
	rt, _, _ := newTestRuntime(t, 100)
	src := catalogSourceRow(t, "S1", grantsCat, nil)
	g := sqlGranted(t)
	kari := []store.GrantRef{store.RefOf(gKari)}
	marketing := []store.GrantRef{store.RefOf(gMarketing)}

	inside := served("inside", kari, Relations{ownersRel}, Relations{ownersRel})
	got := g.Recheck(context.Background(), rt, src, []store.SourceGrant{gKari}, []store.ServedQuery{inside})
	require.Nil(t, got.Stale)
	require.Len(t, got.Verdicts, 1)
	require.True(t, got.Verdicts[0].OK)
	require.False(t, got.Verdicts[0].Unchecked)
	require.Equal(t, "inside", got.Verdicts[0].Query.Name)

	// The grant now admits another table only.
	narrowed := gKari
	narrowed.Scope = []store.ScopeEntry{{Schema: "marketing", Table: "daily_signups"}}
	got = g.Recheck(context.Background(), rt, src, []store.SourceGrant{narrowed}, []store.ServedQuery{inside})
	require.False(t, got.Verdicts[0].OK)
	require.False(t, got.Verdicts[0].Unchecked)
	require.Equal(t, "runs under email:kari@example.com, which no longer covers sales.region_owners", got.Verdicts[0].Reason)

	// The grant is gone.
	got = g.Recheck(context.Background(), rt, src, []store.SourceGrant{gMarketing}, []store.ServedQuery{inside})
	require.False(t, got.Verdicts[0].OK)
	require.Equal(t, "runs under email:kari@example.com, which was removed", got.Verdicts[0].Reason)

	// A table the grant admits only through its view, named in the statement.
	through := served("through", marketing, Relations{totalsRel, revenueRel}, Relations{revenueRel})
	got = g.Recheck(context.Background(), rt, src, []store.SourceGrant{gMarketing}, []store.ServedQuery{through})
	require.False(t, got.Verdicts[0].OK)
	require.Equal(t, "runs under crew:marketing, which admits sales.revenue_by_region only through a view; read it through the view", got.Verdicts[0].Reason)
}

func TestSQLRecheckWithoutCatalog(t *testing.T) {
	rt, _, _ := newTestRuntime(t, 100)
	src := catalogSourceRow(t, "S-down", Catalog{}, errors.New("connection refused"))
	g := sqlGranted(t)
	kari := []store.GrantRef{store.RefOf(gKari)}
	q := served("q", kari, Relations{ownersRel}, Relations{ownersRel})

	// A grant that is gone decides without a catalog.
	got := g.Recheck(context.Background(), rt, src, []store.SourceGrant{gMarketing}, []store.ServedQuery{q})
	require.Nil(t, got.Stale)
	require.Len(t, got.Verdicts, 1)
	require.False(t, got.Verdicts[0].OK)
	require.False(t, got.Verdicts[0].Unchecked)
	require.Equal(t, "runs under email:kari@example.com, which was removed", got.Verdicts[0].Reason)

	// The grant names the table itself: that decides without a catalog too.
	got = g.Recheck(context.Background(), rt, src, []store.SourceGrant{gKari}, []store.ServedQuery{q})
	require.True(t, got.Verdicts[0].OK)
	require.False(t, got.Verdicts[0].Unchecked)

	// What a view reads is known only from the catalog: closed, and tried again.
	view := served("view", []store.GrantRef{store.RefOf(gMarketing)}, Relations{totalsRel, revenueRel}, Relations{totalsRel})
	got = g.Recheck(context.Background(), rt, src, []store.SourceGrant{gMarketing}, []store.ServedQuery{view})
	require.False(t, got.Verdicts[0].OK)
	require.True(t, got.Verdicts[0].Unchecked)
	require.Equal(t, UncheckedPrefix+": the source did not list its tables; it is checked again in the background", got.Verdicts[0].Reason)

	// A grant for everything needs no catalog to cover.
	all := gKari
	all.All, all.Scope = true, nil
	got = g.Recheck(context.Background(), rt, src, []store.SourceGrant{all}, []store.ServedQuery{q})
	require.True(t, got.Verdicts[0].OK)
	require.False(t, got.Verdicts[0].Unchecked)
}

func TestSQLRecheckStale(t *testing.T) {
	rt, c, _ := newTestRuntime(t, 100)
	src := catalogSourceRow(t, "S-stale", grantsCat, nil)
	g := sqlGranted(t)
	// Only a catalog says what the marketing view reads, so only the last one read can decide this.
	q := served("q", []store.GrantRef{store.RefOf(gMarketing)}, Relations{totalsRel, revenueRel}, Relations{totalsRel})

	first := g.Recheck(context.Background(), rt, src, []store.SourceGrant{gMarketing}, []store.ServedQuery{q})
	require.Nil(t, first.Stale)
	readAt := c.now()

	// The source stops answering after its catalog has expired: the last one read decides.
	theCatalogDriver.set(Catalog{}, errors.New("connection refused"))
	c.add(catalogTTL + time.Minute)
	got := g.Recheck(context.Background(), rt, src, []store.SourceGrant{gMarketing}, []store.ServedQuery{q})
	require.NotNil(t, got.Stale)
	require.True(t, got.Stale.Equal(readAt))
	require.True(t, got.Verdicts[0].OK)
	require.False(t, got.Verdicts[0].Unchecked)
}

func TestSQLRecheckSkips(t *testing.T) {
	rt, _, _ := newTestRuntime(t, 100)
	src := catalogSourceRow(t, "S-skip", grantsCat, nil)
	g := sqlGranted(t)

	unbound := served("unbound", nil, Relations{ownersRel}, Relations{ownersRel})
	broken := served("broken", []store.GrantRef{store.RefOf(gKari)}, nil, nil)
	broken.Relations = json.RawMessage(`not json`)
	brokenNamed := served("broken-named", []store.GrantRef{store.RefOf(gKari)}, Relations{ownersRel}, nil)
	brokenNamed.Named = json.RawMessage(`not json`)
	good := served("good", []store.GrantRef{store.RefOf(gKari)}, Relations{ownersRel}, Relations{ownersRel})

	got := g.Recheck(context.Background(), rt, src, []store.SourceGrant{gKari}, []store.ServedQuery{unbound, broken, brokenNamed, good})
	require.Len(t, got.Verdicts, 1)
	require.Equal(t, "good", got.Verdicts[0].Query.Name)
}
