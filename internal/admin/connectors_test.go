package admin

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/connectortest"
	_ "github.com/dropshelf/dropshelf/internal/connector/postgres"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

// planDriver is the admin tests' driver: a query's relations are whatever reads says for its SQL,
// and the catalog is fixed, so a scope re-check is decided without a database.
type planDriver struct {
	catalogs atomic.Int64
}

var plans = &planDriver{}
var reads = map[string]connector.Relations{}
var readsMu sync.Mutex

// catalogFails makes every catalog read fail, as a warehouse that is down.
var catalogFails atomic.Bool

func init() { connector.Register(plans) }

func (d *planDriver) Name() string              { return "plantest" }
func (d *planDriver) Kind() string              { return "sql" }
func (d *planDriver) Bind() connector.BindStyle { return connector.BindNumbered }
func (d *planDriver) ValidateConfig(raw json.RawMessage) error {
	if strings.Contains(string(raw), "bad") {
		return errors.New("plantest: bad config")
	}
	return nil
}
func (d *planDriver) ValidateSecret(s []byte) error {
	if len(s) == 0 {
		return errors.New("plantest: empty secret")
	}
	return nil
}
func (d *planDriver) DeniedFunctions() []connector.DenyRule { return nil }
func (d *planDriver) DeniedRelations() []connector.DenyRule { return nil }
func (d *planDriver) Open(context.Context, json.RawMessage, []byte, connector.OpenOptions) (connector.Source, error) {
	return planSource{d}, nil
}

type planSource struct{ d *planDriver }

func (planSource) Ping(context.Context) error { return nil }
func (s planSource) Catalog(context.Context) (connector.Catalog, error) {
	s.d.catalogs.Add(1)
	if catalogFails.Load() {
		return connector.Catalog{}, errors.New("plantest: the warehouse is down")
	}
	return connector.Catalog{Relations: []connector.CatalogRelation{
		{Relation: connector.Relation{Schema: "marketing", Name: "signups"}},
		{Relation: connector.Relation{Schema: "sales", Name: "revenue"}},
		{Relation: connector.Relation{Schema: "hr", Name: "salaries"}},
	}}, nil
}
func (planSource) Check(_ context.Context, q connector.Prepared) (connector.Relations, error) {
	readsMu.Lock()
	defer readsMu.Unlock()
	return reads[q.SQL], nil
}

func (planSource) Describe(context.Context, connector.Prepared) ([]connector.Column, error) {
	return nil, nil
}
func (planSource) Run(context.Context, connector.Prepared, []any, connector.Limits, connector.RunInfo, connector.RowWriter) error {
	return nil
}
func (planSource) Close() error { return nil }

const plaintext = "pa55word-plaintext"

type connEnv struct {
	*env
	rt     *connector.Runtime
	sent   []connector.Invalidation
	sentMu sync.Mutex
}

func newConnEnv(t *testing.T) *connEnv {
	t.Helper()
	e := &connEnv{env: newEnv(t, lifecycletest.Postgres(t))}
	rt, err := connector.NewRuntime(connector.RuntimeConfig{CacheBytes: 1 << 20, RunsPerMinutePerDrop: 100,
		Secrets: []string{"newnewnewnewnewnewnewnewnewnewne", "0123456789abcdef0123456789abcdef"}}, e.db.Connectors(), func() time.Time { return T }, nil, nil)
	require.NoError(t, err)
	t.Cleanup(rt.Close)
	e.rt = rt
	e.svc.Connectors = rt
	e.svc.Rechecks = &Rechecks{}
	e.svc.ConnectorDefaults = config.Default().Connectors.Defaults
	e.svc.Invalidate = func(_ context.Context, inv connector.Invalidation) error {
		e.sentMu.Lock()
		defer e.sentMu.Unlock()
		e.sent = append(e.sent, inv)
		return nil
	}
	return e
}

var admin = Actor{Kind: obs.ActorUser, UserID: "ADMIN", Source: obs.SourceAPI}

func str(s string) *string { return &s }

func input(name string) SourceInput {
	return SourceInput{Name: name, Driver: "plantest", Config: json.RawMessage(`{}`), Secret: str(plaintext),
		Grants: []store.SourceGrant{
			{Kind: "crew", Value: "sales", Scope: []store.ScopeEntry{{Schema: "marketing"}, {Schema: "sales", Table: "revenue"}}},
			{Kind: store.GrantEmail, Value: "Kari@Example.com", Scope: []store.ScopeEntry{{Schema: "marketing"}}},
		}}
}

func TestSourceLifecycle(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, input("sales"))
	require.NoError(t, err)
	require.Equal(t, "", src.SecretRef)
	opened, err := e.rt.Sealer().Open(src.SecretSealed)
	require.NoError(t, err)
	require.Equal(t, plaintext, string(opened), "the credential is sealed, not stored as typed")
	require.Equal(t, 15*time.Minute, src.CacheDefault, "the instance default")
	require.Equal(t, 10000, src.MaxRows)
	require.Contains(t, noIDs(src.Grants), store.SourceGrant{Kind: store.GrantEmail, Value: "kari@example.com", Scope: []store.ScopeEntry{{Schema: "marketing"}},
		Policy: store.PolicyOpen, Visibility: store.GrantVisibilityAny}, "emails are stored canonical, with the default rules")

	in := input("sales")
	in.Secret = nil
	rows := 500
	in.MaxRows = &rows
	updated, _, err := e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.NoError(t, err)
	require.Equal(t, src.SecretSealed, updated.SecretSealed, "no secret: keep it")
	require.Equal(t, 500, updated.MaxRows)
	require.NoError(t, e.svc.DeleteSource(ctx, admin, src.ID))
	_, err = e.db.Connectors().GetSource(ctx, src.ID)
	require.ErrorIs(t, err, store.ErrNotFound)

	var names []string
	for _, ev := range e.events(t) {
		names = append(names, ev["event"].(string))
	}
	require.Equal(t, []string{"connector.source.create", "connector.source.update", "connector.source.delete"}, names)
	require.NotContains(t, e.log.String(), plaintext, "no log line holds the credential")
	require.NotContains(t, e.log.String(), string(src.SecretSealed), "nor its sealed form")
	require.Equal(t, []connector.Invalidation{{SourceID: src.ID}, {SourceID: src.ID}}, e.sent, "update and delete reach every replica")
}

func TestSourceInputIsChecked(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	big := config.ConnectorMaxRowsCeiling + 1
	long, short := time.Minute, time.Hour
	for name, edit := range map[string]func(*SourceInput){
		"bad name":        func(in *SourceInput) { in.Name = "Bad Name" },
		"unknown driver":  func(in *SourceInput) { in.Driver = "oracle" },
		"bad config":      func(in *SourceInput) { in.Config = json.RawMessage(`{"bad":1}`) },
		"no secret":       func(in *SourceInput) { in.Secret = nil },
		"empty secret":    func(in *SourceInput) { in.Secret = str("") },
		"session ref":     func(in *SourceInput) { in.Secret = str("${DROPSHELF_SESSION_SECRET}") },
		"policy":          func(in *SourceInput) { in.Grants[0].Policy = "sometimes" },
		"visibility":      func(in *SourceInput) { in.Grants[0].Visibility = "public" },
		"rows over":       func(in *SourceInput) { in.MaxRows = &big },
		"min above cache": func(in *SourceInput) { in.CacheDefault, in.CacheMin = &long, &short },
		"grant kind":      func(in *SourceInput) { in.Grants = []store.SourceGrant{{Kind: "team", Value: "x", All: true}} },
		"scope no schema": func(in *SourceInput) {
			in.Grants = []store.SourceGrant{{Kind: "crew", Value: "x", Scope: []store.ScopeEntry{{Table: "x"}}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := input("s" + strings.ReplaceAll(name, " ", ""))
			edit(&in)
			_, err := e.svc.CreateSource(ctx, admin, in)
			var ie *InputError
			require.ErrorAs(t, err, &ie)
		})
	}
	ref := input("viaenv")
	ref.Secret = str("${DROPSHELF_CONNECTOR_SALES}")
	src, err := e.svc.CreateSource(ctx, admin, ref)
	require.NoError(t, err)
	require.Equal(t, "${DROPSHELF_CONNECTOR_SALES}", src.SecretRef)
	require.Nil(t, src.SecretSealed)
	_, err = e.svc.CreateSource(ctx, admin, input("viaenv"))
	require.ErrorIs(t, err, store.ErrConflict, "names are unique")
}

// deployQuery gives a drop a version with one query reading sql, and an approval in state.
func (e *connEnv) deployQuery(t *testing.T, src *store.ConnectorSource, slug, sql, state string, rels ...connector.Relation) (*store.Drop, string) {
	t.Helper()
	return e.deployBound(t, src, slug, sql, state, []store.GrantRef{{Kind: "crew", Value: "sales"}}, rels...)
}

// deployBound is deployQuery with the query bound to bound, its relations both read and named, and
// the new version live. A ref with no id is bound to the source's grant for the same grantee, by
// its id, as Bind binds it.
func (e *connEnv) deployBound(t *testing.T, src *store.ConnectorSource, slug, sql, state string, bound []store.GrantRef, rels ...connector.Relation) (*store.Drop, string) {
	t.Helper()
	ctx := context.Background()
	now, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	bound = slices.Clone(bound)
	for i, b := range bound {
		if at := slices.IndexFunc(now.Grants, func(g store.SourceGrant) bool { return g.Kind == b.Kind && g.Value == b.Value }); b.ID == "" && at >= 0 {
			bound[i] = store.RefOf(now.Grants[at])
		}
	}
	readsMu.Lock()
	reads[sql] = rels
	readsMu.Unlock()
	d, err := e.db.Drops().GetBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		d = &store.Drop{Type: store.TypeSite, ID: ulid.Make().String(), Slug: slug, OwnerID: "ALICE", Visibility: store.VisibilityPublic, CreatedAt: T, UpdatedAt: T}
		require.NoError(t, e.db.Drops().Create(ctx, d))
	}
	dep := &store.Deploy{ID: ulid.Make().String(), DropID: d.ID, Status: store.DeployReady, Source: "api", CreatedBy: "ALICE", CreatedAt: T}
	require.NoError(t, e.db.Deploys().Create(ctx, dep))
	p, _, err := connector.Prepare(connector.QueryDef{Name: "q", SQL: sql}, connector.BindNumbered, nil)
	require.NoError(t, err)
	hash := connector.Hash(src.ID, p)
	relsJSON, err := json.Marshal(append(connector.Relations{}, rels...))
	require.NoError(t, err)
	require.NoError(t, e.db.Connectors().PutDeployQueries(ctx, dep.ID, []store.DropQuery{{Name: "q", SourceID: src.ID, SQL: sql, SQLHash: hash, Params: json.RawMessage(`[]`),
		Relations: relsJSON, Named: relsJSON, BoundTo: bound}}))
	_, err = e.db.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: d.ID, SourceID: src.ID, SQLHash: hash, State: state, FirstName: "q", DecidedAt: T})
	require.NoError(t, err)
	_, err = e.db.Drops().SetCurrentDeploy(ctx, d.ID, dep.ID, d.CurrentDeployID, T)
	require.NoError(t, err)
	d.CurrentDeployID = &dep.ID
	return d, hash
}

func (e *connEnv) state(t *testing.T, dropID, sourceID, hash string) *store.QueryApproval {
	t.Helper()
	a, err := e.db.Connectors().GetApproval(context.Background(), dropID, sourceID, hash)
	require.NoError(t, err)
	return a
}

// Restricting a grant a public drop's live version runs under would leave it answering every
// visitor, so the change is refused with the drops named.
func TestRestrictingAGrantPublicDropsRunUnderIsRefused(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, input("sales"))
	require.NoError(t, err)
	e.deployQuery(t, src, "board", "SELECT a", store.QueryApproved, connector.Relation{Schema: "marketing", Name: "signups"})
	in := input("sales")
	in.Secret, in.GrantsVersion = nil, src.GrantsVersion
	in.Grants[1].Visibility = store.GrantVisibilityRestricted
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.NoError(t, err, "no public drop runs under kari's grant")
	src, err = e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)

	in.Grants[0].Visibility, in.GrantsVersion = store.GrantVisibilityRestricted, src.GrantsVersion
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, in)
	var pub *PublicDropsError
	require.ErrorAs(t, err, &pub)
	require.Equal(t, []string{"board"}, pub.Slugs)
	got, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	require.Equal(t, store.GrantVisibilityAny, got.Grants[slices.IndexFunc(got.Grants, func(g store.SourceGrant) bool { return g.Kind == "crew" })].Visibility, "nothing changed")

	d, err := e.db.Drops().GetBySlug(ctx, "board")
	require.NoError(t, err)
	require.NoError(t, e.db.Drops().SetVisibility(ctx, d.ID, store.VisibilityRestricted, T))
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.NoError(t, err, "once the drop is restricted the grant may be")
}

func TestTestDropsTheCachedCatalog(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, input("sales"))
	require.NoError(t, err)
	before := plans.catalogs.Load()
	res, err := e.svc.TestSource(ctx, src.ID)
	require.NoError(t, err)
	require.True(t, res.OK)
	require.Equal(t, 3, res.Relations)
	require.Equal(t, 2, res.Covered, "the grants together admit marketing.signups and sales.revenue")
	require.True(t, res.RoleWider, "hr.salaries is readable but no grant has it")
	_, err = e.svc.TestSource(ctx, src.ID)
	require.NoError(t, err)
	require.Equal(t, before+2, plans.catalogs.Load(), "each Test reads the catalog afresh")
}

func TestTestConnectionAgainstTheFixture(t *testing.T) {
	e := newConnEnv(t)
	u := connectortest.PostgresFixture(t)
	ctx := context.Background()
	in := SourceInput{Name: "warehouse", Driver: "postgres", Config: connectortest.PostgresConfig(t, u, "dropshelf_reader"), Secret: str("reader"),
		Grants: []store.SourceGrant{{Kind: "crew", Value: "marketing", Scope: []store.ScopeEntry{{Schema: "marketing"}}}}}
	src, err := e.svc.CreateSource(ctx, admin, in)
	require.NoError(t, err)
	res, err := e.svc.TestSource(ctx, src.ID)
	require.NoError(t, err)
	require.True(t, res.OK, res.Error)
	require.Equal(t, 7, res.Relations, "four in marketing, the two granted in sales and the one read through column grants")
	require.Equal(t, 4, res.Covered)
	require.True(t, res.RoleWider)
	cat, err := e.svc.SourceCatalog(ctx, src.ID, &connector.Scope{Entries: []store.ScopeEntry{{Schema: "marketing"}}})
	require.NoError(t, err)
	require.Len(t, cat.Relations, 4, "the scoped catalog")

	bad := in
	bad.Name, bad.Secret = "wrong", str("not-the-password")
	src2, err := e.svc.CreateSource(ctx, admin, bad)
	require.NoError(t, err)
	res, err = e.svc.TestSource(ctx, src2.ID)
	require.NoError(t, err)
	require.False(t, res.OK)
	require.NotEmpty(t, res.Error)
}

// Test connection works on typed fields before the first save, and on an edit over the stored
// credential, storing nothing either way.
func TestTestTypedFields(t *testing.T) {
	e := newConnEnv(t)
	u := connectortest.PostgresFixture(t)
	ctx := context.Background()
	in := SourceInput{Driver: "postgres", Config: connectortest.PostgresConfig(t, u, "dropshelf_reader"), Secret: str("reader"),
		Grants: []store.SourceGrant{{Kind: "crew", Value: "marketing", Scope: []store.ScopeEntry{{Schema: "marketing"}}}}}
	res, err := e.svc.TestTyped(ctx, "", in)
	require.NoError(t, err)
	require.True(t, res.OK, res.Error)
	require.Equal(t, 7, res.Relations)
	require.Equal(t, 4, res.Covered, "counted against the typed grants")
	srcs, err := e.db.Connectors().ListSources(ctx)
	require.NoError(t, err)
	require.Empty(t, srcs, "a test stores nothing")

	wrong := in
	wrong.Secret = str("not-the-password")
	res, err = e.svc.TestTyped(ctx, "", wrong)
	require.NoError(t, err)
	require.False(t, res.OK)
	require.NotEmpty(t, res.Error)

	noSecret := in
	noSecret.Secret = nil
	_, err = e.svc.TestTyped(ctx, "", noSecret)
	var ie *InputError
	require.ErrorAs(t, err, &ie, "a new source is tried with its credential")

	in.Name = "warehouse"
	src, err := e.svc.CreateSource(ctx, admin, in)
	require.NoError(t, err)
	res, err = e.svc.TestTyped(ctx, src.ID, noSecret)
	require.NoError(t, err)
	require.True(t, res.OK, "an edit is tried with the stored credential: %s", res.Error)
}

func TestDeletingAUsedSourceNamesTheDrops(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, input("sales"))
	require.NoError(t, err)
	e.deployQuery(t, src, "dash", "SELECT 1", store.QueryApproved)
	err = e.svc.DeleteSource(ctx, admin, src.ID)
	require.ErrorIs(t, err, store.ErrSourceInUse)
	require.Contains(t, err.Error(), "dash")
}

func TestVisibilityAllowed(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	in := input("secret")
	in.Grants[0].Visibility = store.GrantVisibilityRestricted
	src, err := e.svc.CreateSource(ctx, admin, in)
	require.NoError(t, err)
	d, _ := e.deployQuery(t, src, "dash", "SELECT 1", store.QueryApproved)
	require.NoError(t, e.svc.VisibilityAllowed(ctx, d, store.VisibilityRestricted))
	err = e.svc.VisibilityAllowed(ctx, d, store.VisibilityPublic)
	var rs *RestrictedGrantError
	require.ErrorAs(t, err, &rs)
	require.Equal(t, []string{"secret"}, rs.Sources)

	other, _ := e.deployBound(t, src, "board", "SELECT 2", store.QueryApproved, []store.GrantRef{{Kind: store.GrantEmail, Value: "kari@example.com"}})
	require.NoError(t, e.svc.VisibilityAllowed(ctx, other, store.VisibilityPublic), "the rule is the grant's, not the source's")
}

func TestSwitchingToOpenApprovesWhatWaits(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	in := input("sales")
	in.Grants[0].Policy, in.Grants[1].Policy = "held", "held"
	src, err := e.svc.CreateSource(ctx, admin, in)
	require.NoError(t, err)
	d, h := e.deployQuery(t, src, "dash", "SELECT 1", store.QueryPending)
	both, bh := e.deployBound(t, src, "board", "SELECT 2", store.QueryPending,
		[]store.GrantRef{{Kind: "crew", Value: "sales"}, {Kind: store.GrantEmail, Value: "kari@example.com"}})
	in.Grants[0].Policy, in.Secret, in.GrantsVersion = store.PolicyOpen, nil, src.GrantsVersion
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.NoError(t, err)
	require.Equal(t, store.QueryApproved, e.state(t, d.ID, src.ID, h).State)
	require.Equal(t, store.QueryPending, e.state(t, both.ID, src.ID, bh).State, "a query waits until every grant it runs under is open")
}

func TestReseal(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	old, err := connector.NewSealer([]string{"0123456789abcdef0123456789abcdef"})
	require.NoError(t, err)
	sealed, err := old.Seal([]byte(plaintext))
	require.NoError(t, err)
	src := &store.ConnectorSource{ID: ulid.Make().String(), Name: "legacy", Kind: "sql", Driver: "plantest", Config: json.RawMessage(`{}`), SecretSealed: sealed,
		CacheDefault: time.Minute, CacheMin: time.Minute,
		Timeout: time.Second, MaxRows: 1, MaxBytes: 1, MaxConcurrent: 1, CreatedBy: "ADMIN", CreatedAt: T, UpdatedAt: T}
	require.NoError(t, e.db.Connectors().CreateSource(ctx, src))
	n, err := e.svc.Reseal(ctx, admin)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	got, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	onlyNew, err := connector.NewSealer([]string{"newnewnewnewnewnewnewnewnewnewne"})
	require.NoError(t, err)
	opened, err := onlyNew.Open(got.SecretSealed)
	require.NoError(t, err, "sealed with the first key now")
	require.Equal(t, plaintext, string(opened))
	require.NotContains(t, e.log.String(), plaintext)
}

func approvalEnv(t *testing.T) (*connEnv, *store.ConnectorSource) {
	t.Helper()
	e := newConnEnv(t)
	in := input("sales")
	in.Grants[0].Policy = "held"
	src, err := e.svc.CreateSource(context.Background(), admin, in)
	require.NoError(t, err)
	return e, src
}

func TestApproveAndDenyTransitions(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		from, op, want string
		refused        bool
	}{
		{store.QueryPending, "approve", store.QueryApproved, false},
		{store.QueryDenied, "approve", store.QueryApproved, false},
		{store.QueryBlocked, "approve", "", true},
		{store.QueryPending, "deny", store.QueryDenied, false},
		{store.QueryApproved, "deny", store.QueryDenied, false},
		{store.QueryBlocked, "deny", store.QueryDenied, false},
	} {
		t.Run(tc.from+" "+tc.op, func(t *testing.T) {
			e, src := approvalEnv(t)
			d, h := e.deployQuery(t, src, "dash", "SELECT 1", tc.from)
			if tc.from == store.QueryBlocked {
				a := e.state(t, d.ID, src.ID, h)
				a.PriorState = store.QueryApproved
				require.NoError(t, e.db.Connectors().SetApproval(ctx, a))
			}
			var err error
			if tc.op == "approve" {
				err = e.svc.Approve(ctx, admin, d.ID, src.ID, h)
			} else {
				err = e.svc.Deny(ctx, admin, d.ID, src.ID, h, "costs are private")
			}
			if tc.refused {
				require.ErrorIs(t, err, ErrBlockedByGrants)
				require.Equal(t, store.QueryBlocked, e.state(t, d.ID, src.ID, h).State)
				return
			}
			require.NoError(t, err)
			got := e.state(t, d.ID, src.ID, h)
			require.Equal(t, tc.want, got.State)
			require.Equal(t, "ADMIN", got.DecidedBy)
			require.True(t, got.DecidedAt.Equal(T))
			require.Equal(t, "", got.PriorState, "a decision clears what a block kept, so widening never undoes it")
			if tc.op == "deny" {
				require.Equal(t, "costs are private", got.Reason)
			}
		})
	}
}

func TestADecisionTellsTheDropsManagers(t *testing.T) {
	e, src := approvalEnv(t)
	ctx := context.Background()
	d, h := e.deployQuery(t, src, "dash", "SELECT 1", store.QueryPending)
	require.NoError(t, e.db.Grants().Add(ctx, &store.Grant{DropID: d.ID, Email: "bob@example.com", Role: store.RoleEditor, AddedBy: "ALICE", AddedAt: T}))
	require.NoError(t, e.db.Grants().ResolveForUser(ctx, "BOB", "bob@example.com"))
	e.sent = nil
	require.NoError(t, e.svc.Deny(ctx, admin, d.ID, src.ID, h, "no"))
	require.NoError(t, e.svc.Approve(ctx, admin, d.ID, src.ID, h))
	for _, user := range []string{"ALICE", "BOB"} {
		page, err := e.db.Notifications().List(ctx, user, store.ListOptions{})
		require.NoError(t, err)
		require.Len(t, page.Items, 2, "%s: a denial and an approval are two lines, never grouped into one", user)
		require.Equal(t, store.NotifyQueryDecided, page.Items[0].Kind)
		require.Equal(t, "q", page.Items[0].QueryName)
		require.Equal(t, "ADMIN", page.Items[0].ActorID)
	}
	require.Contains(t, e.sent, connector.Invalidation{SourceID: src.ID, SQLHash: h}, "a denial drops cached answers everywhere")
	var names []string
	for _, ev := range e.events(t) {
		if n := ev["event"].(string); strings.HasPrefix(n, "query.") {
			names = append(names, n)
		}
	}
	require.Equal(t, []string{"query.deny", "query.approve"}, names)
}

// A reason that runs past the excerpt's length is cut between characters, never inside one: a cut
// inside "ø" is bytes Postgres refuses, which would lose the decision with a 500.
func TestALongReasonIsCutBetweenCharacters(t *testing.T) {
	e, src := approvalEnv(t)
	ctx := context.Background()
	d, h := e.deployQuery(t, src, "dash", "SELECT 1", store.QueryPending)
	reason := strings.Repeat("a", 131) + "ø og mer tekst"
	require.NoError(t, e.svc.Deny(ctx, admin, d.ID, src.ID, h, reason))
	require.Equal(t, store.QueryDenied, e.state(t, d.ID, src.ID, h).State)
	require.Equal(t, reason, e.state(t, d.ID, src.ID, h).Reason, "the stored reason is whole")
	page, err := e.db.Notifications().List(ctx, "ALICE", store.ListOptions{})
	require.NoError(t, err)
	require.True(t, utf8.ValidString(page.Items[0].Excerpt))
}

func TestSourcesFor(t *testing.T) {
	e, src := approvalEnv(t)
	ctx := context.Background()
	in := input("hr")
	in.Grants = []store.SourceGrant{{Kind: store.GrantEmail, Value: "bob@example.com", All: true}}
	_, err := e.svc.CreateSource(ctx, admin, in)
	require.NoError(t, err)
	names := func(p Principal) []string {
		srcs, err := e.svc.SourcesFor(ctx, p.p, p.groups)
		require.NoError(t, err)
		var out []string
		for _, s := range srcs {
			out = append(out, s.Source.Name)
		}
		return out
	}
	require.Equal(t, []string{"sales"}, names(Principal{p: principalOf("alice@example.com", false), groups: []string{"sales"}}))
	require.Equal(t, []string{"hr"}, names(Principal{p: principalOf("bob@example.com", false)}))
	require.Equal(t, []string{"hr", "sales"}, names(Principal{p: principalOf("admin@example.com", true)}))
	_ = src
}

func TestRunAdHoc(t *testing.T) {
	e := newConnEnv(t)
	u := connectortest.PostgresFixture(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, SourceInput{Name: "warehouse", Driver: "postgres", Config: connectortest.PostgresConfig(t, u, "dropshelf_reader"),
		Secret: str("reader"),
		Grants: []store.SourceGrant{{Kind: store.GrantEmail, Value: "alice@example.com", Scope: []store.ScopeEntry{{Schema: "marketing"}}}}})
	require.NoError(t, err)
	p := principalOf("alice@example.com", false)
	_, err = e.svc.RunAdHoc(ctx, principalOf("bob@example.com", false), nil, src.Name, "SELECT 1 AS one", nil)
	require.ErrorIs(t, err, store.ErrNotFound, "a source Bob may not use does not exist for him")
	a, err := e.svc.RunAdHoc(ctx, p, nil, src.Name, "SELECT channel, count(*) AS n FROM marketing.daily_signups WHERE day >= :from GROUP BY channel ORDER BY channel",
		map[string]string{"from": "2000-01-01"})
	require.NoError(t, err)
	// Every channel has a row a day, however many days the fixture database was seeded with: a
	// fresh one holds 90, ending the day it was made, and an older one keeps what it had.
	var counted struct{ Rows [][]any }
	require.NoError(t, json.Unmarshal(a.Body, &counted))
	require.Len(t, counted.Rows, 3)
	for i, ch := range []string{"app", "tv", "web"} {
		require.Equal(t, ch, counted.Rows[i][0])
		require.Equal(t, counted.Rows[0][1], counted.Rows[i][1], "the same number of days for %s", ch)
	}

	_, err = e.svc.RunAdHoc(ctx, p, nil, src.Name, "SELECT * FROM sales.revenue_by_region", nil)
	var ce *connector.CheckError
	require.ErrorAs(t, err, &ce)
	require.Contains(t, ce.Error(), "admit only through a view", "the table behind marketing.region_totals, the same words as a deploy")
	_, err = e.svc.RunAdHoc(ctx, p, nil, src.Name, "SELECT * FROM sales.region_owners", nil)
	require.ErrorAs(t, err, &ce)
	require.Contains(t, ce.Error(), "which none of your grants on source warehouse covers", "the same words as a deploy")

	_, err = e.svc.RunAdHoc(ctx, p, nil, src.Name, "SELECT day FROM marketing.daily_signups", nil)
	require.ErrorIs(t, err, connector.ErrTooManyRows, "at most 100 rows")
	_, err = e.svc.RunAdHoc(ctx, p, nil, src.Name, "SELECT 1 AS one WHERE :x = 'a'", map[string]string{})
	var pe *connector.ParamError
	require.ErrorAs(t, err, &pe, "a placeholder needs a value")

	e.rt.Flush(ctx)
	page, err := e.db.Connectors().ListApprovals(ctx, store.ApprovalListOptions{})
	require.NoError(t, err)
	require.Empty(t, page.Items, "an ad hoc run approves nothing")
}

type Principal struct {
	p      auth.Principal
	groups []string
}

func principalOf(email string, isAdmin bool) auth.Principal {
	return auth.Principal{UserID: strings.ToUpper(strings.SplitN(email, "@", 2)[0]), Email: email, Admin: isAdmin}
}
