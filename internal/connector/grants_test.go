package connector

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

var (
	signupsRel = Relation{Schema: "marketing", Name: "daily_signups"}
	totalsRel  = Relation{Schema: "marketing", Name: "region_totals"}
	revenueRel = Relation{Schema: "sales", Name: "revenue_by_region"}
	ownersRel  = Relation{Schema: "sales", Name: "region_owners"}
	// grantsCat is a warehouse with a marketing view over a sales table.
	grantsCat = Catalog{Relations: []CatalogRelation{
		{Relation: signupsRel}, {Relation: totalsRel, View: true, DependsOn: []Relation{revenueRel}},
		{Relation: revenueRel}, {Relation: ownersRel},
	}}
	gSalesAll   = store.SourceGrant{ID: "GS", Kind: "crew", Value: "sales", All: true}
	gMarketing  = store.SourceGrant{ID: "GM", Kind: "crew", Value: "marketing", Scope: []store.ScopeEntry{{Schema: "marketing"}}}
	gKari       = store.SourceGrant{ID: "GK", Kind: store.GrantEmail, Value: "kari@example.com", Scope: []store.ScopeEntry{{Schema: "sales", Table: "region_owners"}}}
	gEveryone   = store.SourceGrant{ID: "GE", Kind: store.GrantEveryone, Scope: []store.ScopeEntry{{Schema: "marketing", Table: "daily_signups"}}}
	gSalesTable = store.SourceGrant{ID: "GT", Kind: "crew", Value: "revenue", Scope: []store.ScopeEntry{{Schema: "sales", Table: "revenue_by_region"}}}
)

func TestScopeForIsTheUnionOfMatchingGrants(t *testing.T) {
	grants := []store.SourceGrant{gSalesAll, gMarketing, gKari}
	s, ok := ScopeFor(Who{Groups: []string{"marketing", "sales"}}, grants)
	require.True(t, ok)
	require.True(t, s.All, "one all grant makes the union all")

	s, ok = ScopeFor(Who{Groups: []string{"marketing"}}, grants)
	require.True(t, ok)
	require.False(t, s.All)
	require.Equal(t, []store.ScopeEntry{{Schema: "marketing"}}, s.Entries)

	s, ok = ScopeFor(Who{Email: "Kari@Example.com", Groups: []string{"marketing"}}, grants)
	require.True(t, ok, "emails compare canonically")
	require.ElementsMatch(t, []store.ScopeEntry{{Schema: "marketing"}, {Schema: "sales", Table: "region_owners"}}, s.Entries)

	_, ok = ScopeFor(Who{Groups: []string{"Sales"}}, grants)
	require.False(t, ok, "groups compare exactly")
	_, ok = ScopeFor(Who{Email: "nobody@example.com"}, grants)
	require.False(t, ok)

	s, ok = ScopeFor(Who{Email: "nobody@example.com"}, append(grants, gEveryone))
	require.True(t, ok, "everyone matches every member")
	require.Equal(t, gEveryone.Scope, s.Entries)

	_, ok = ScopeFor(Who{Email: "member@example.com", Groups: []string{"sales"}}, nil)
	require.False(t, ok, "a source with no grants is admins only")
	s, ok = ScopeFor(Who{Admin: true}, nil)
	require.True(t, ok)
	require.True(t, s.All, "an admin's scope is all")

	require.True(t, MayUse(WhoOf(auth.Principal{Email: "kari@example.com"}, nil), &store.ConnectorSource{Grants: grants}))
	require.False(t, MayUse(WhoOf(auth.Principal{Email: "x@example.com"}, nil), &store.ConnectorSource{Grants: grants}))
}

// A view admitted brings its tables, but only through the view: naming the table is refused.
func TestAdmitAndTheViewRule(t *testing.T) {
	a := AdmitFor(Scope{Entries: []store.ScopeEntry{{Schema: "marketing"}}}, grantsCat)
	require.True(t, a.Direct(totalsRel))
	require.True(t, a.Direct(signupsRel))
	require.False(t, a.Direct(revenueRel))
	require.True(t, a.Through(revenueRel), "the view reads it")
	require.False(t, a.Through(ownersRel))

	outside, through := a.Allowed(Relations{revenueRel}, Relations{totalsRel})
	require.Empty(t, outside)
	require.Empty(t, through, "read through the view it names")
	outside, through = a.Allowed(Relations{revenueRel}, Relations{revenueRel})
	require.Empty(t, outside)
	require.Equal(t, Relations{revenueRel}, through, "named raw, refused")
	outside, _ = a.Allowed(Relations{ownersRel}, Relations{ownersRel})
	require.Equal(t, Relations{ownersRel}, outside)

	all := AdmitFor(Scope{All: true}, grantsCat)
	outside, through = all.Allowed(Relations{revenueRel, ownersRel}, Relations{revenueRel, ownersRel})
	require.Empty(t, outside)
	require.Empty(t, through, "all admits every relation directly")
}

func TestNamedRelations(t *testing.T) {
	for sql, want := range map[string]Relations{
		"SELECT * FROM marketing.region_totals":                                       {totalsRel},
		"SELECT * FROM sales.revenue_by_region":                                       {revenueRel},
		`SELECT * FROM "sales"."revenue_by_region" r`:                                 {revenueRel},
		"select * from SALES.REVENUE_BY_REGION":                                       {revenueRel},
		"SELECT * FROM revenue_by_region":                                             {revenueRel},
		"SELECT 'sales.revenue_by_region' AS s -- revenue_by_region\nFROM x":          nil,
		"SELECT r.region FROM marketing.region_totals r WHERE r.region = 'north'":     {totalsRel},
		"WITH t AS (SELECT 1) SELECT * FROM t JOIN marketing.daily_signups d ON true": {signupsRel},
	} {
		require.ElementsMatch(t, want, NamedRelations(sql, grantsCat), sql)
	}
	require.Equal(t, Relations{revenueRel}, NamedRelations(`SELECT * FROM "SALES"."revenue_by_region"`, grantsCat),
		"a quoted name is matched without case too, which refuses more where an account ignores the case of quoted names")

	// Snowflake names a table in a string with IDENTIFIER('...') and TABLE('...').
	for _, sql := range []string{"SELECT * FROM IDENTIFIER('sales.revenue_by_region')", "select * from table( 'SALES.REVENUE_BY_REGION' )",
		`SELECT * FROM IDENTIFIER('"sales"."revenue_by_region"')`,
		// A dollar-quoted string is a string on Snowflake too (final review, Codex 2).
		"SELECT * FROM IDENTIFIER($$sales.revenue_by_region$$)", "select * from table($tag$SALES.REVENUE_BY_REGION$tag$)"} {
		require.Equal(t, Relations{revenueRel}, NamedRelations(sql, grantsCat), sql)
	}
	require.Empty(t, NamedRelations("SELECT * FROM TABLE(FLATTEN(input => PARSE_JSON('[1]')))", grantsCat), "a table function is not a name")

	// Letters beyond ASCII are part of an unquoted name on Postgres.
	accented := Relation{Schema: "sales", Name: "région"}
	cat := Catalog{Relations: append(append([]CatalogRelation{}, grantsCat.Relations...), CatalogRelation{Relation: accented})}
	require.Equal(t, Relations{accented}, NamedRelations("SELECT * FROM sales.région", cat))

	require.True(t, UnicodeEscaped(`SELECT * FROM U&"x"`))
	require.True(t, UnicodeEscaped(`SELECT * FROM sales.u&"x"`))
	require.False(t, UnicodeEscaped(`SELECT 'U&"x"' AS s`))
	require.False(t, UnicodeEscaped(`SELECT * FROM "U&x"`))
}

func TestBindPicksTheNarrowestCoveringGrant(t *testing.T) {
	grants := []store.SourceGrant{gSalesAll, gMarketing, gKari, gEveryone}
	both := Who{Groups: []string{"sales", "marketing"}}
	ref := func(g store.SourceGrant) []store.GrantRef { return []store.GrantRef{store.RefOf(g)} }

	got, err := Bind(both, grants, grantsCat, Relations{signupsRel}, Relations{signupsRel}, "")
	require.NoError(t, err)
	require.Equal(t, ref(gEveryone), got, "a scoped grant before all, then the fewest relations: everyone admits one table")

	got, err = Bind(both, grants, grantsCat, Relations{revenueRel}, Relations{totalsRel}, "")
	require.NoError(t, err)
	require.Equal(t, ref(gMarketing), got, "through the view, marketing covers and is narrower than all")

	got, err = Bind(both, grants, grantsCat, Relations{revenueRel}, Relations{revenueRel}, "")
	require.NoError(t, err)
	require.Equal(t, ref(gSalesAll), got, "named raw, only the all grant covers")

	got, err = Bind(both, grants, grantsCat, Relations{signupsRel}, Relations{signupsRel}, "crew:sales")
	require.NoError(t, err)
	require.Equal(t, ref(gSalesAll), got, "as: picks the grant")
	_, err = Bind(both, grants, grantsCat, Relations{signupsRel}, Relations{signupsRel}, "email:kari@example.com")
	require.ErrorContains(t, err, "kari@example.com", "as: a grant the deployer does not match")
	_, err = Bind(Who{Email: "kari@example.com"}, grants, grantsCat, Relations{revenueRel}, Relations{revenueRel}, "email:kari@example.com")
	require.Error(t, err, "as: a grant that does not cover")

	kariAndMarketing := Who{Email: "kari@example.com", Groups: []string{"marketing"}}
	got, err = Bind(kariAndMarketing, grants, grantsCat, Relations{signupsRel, ownersRel}, Relations{signupsRel, ownersRel}, "")
	require.NoError(t, err)
	require.ElementsMatch(t, append(ref(gMarketing), ref(gKari)...), got, "only the two together cover a join across them")

	// A grant that only makes a named relation direct still belongs to the union (review of G1-G2, M1).
	got, err = Bind(Who{Groups: []string{"marketing", "revenue"}}, []store.SourceGrant{gMarketing, gSalesTable}, grantsCat,
		Relations{signupsRel}, Relations{signupsRel, revenueRel}, "")
	require.NoError(t, err)
	require.ElementsMatch(t, append(ref(gMarketing), ref(gSalesTable)...), got)

	_, err = Bind(Who{Groups: []string{"marketing"}}, grants, grantsCat, Relations{ownersRel}, Relations{ownersRel}, "")
	var nc *NotCoveredError
	require.ErrorAs(t, err, &nc)
	require.Equal(t, Relations{ownersRel}, nc.Outside)

	admin := Who{Admin: true}
	got, err = Bind(admin, grants, grantsCat, Relations{ownersRel}, Relations{ownersRel}, "")
	require.NoError(t, err)
	require.Equal(t, ref(gKari), got, "an admin matches every grant and binds to a real one")
	got, err = Bind(admin, []store.SourceGrant{gMarketing}, grantsCat, Relations{ownersRel}, Relations{ownersRel}, "")
	require.NoError(t, err)
	require.Equal(t, []store.GrantRef{{Kind: store.GrantRole}}, got, "and to the role when none covers")
	_, err = Bind(both, grants, grantsCat, Relations{signupsRel}, Relations{signupsRel}, "role")
	require.Error(t, err, "only an admin binds to the role")

	got, err = Bind(Who{Groups: []string{"sales", "revenue"}, Email: "x@example.com"}, []store.SourceGrant{gSalesAll, gSalesTable, {Kind: store.GrantEmail, Value: "x@example.com", Scope: gSalesTable.Scope}},
		grantsCat, Relations{revenueRel}, Relations{revenueRel}, "")
	require.NoError(t, err)
	require.Equal(t, []store.GrantRef{{Kind: store.GrantEmail, Value: "x@example.com"}}, got, "equal scopes: email before group")
}

func TestCovers(t *testing.T) {
	grants := []store.SourceGrant{gSalesAll, gMarketing}
	ref := []store.GrantRef{store.RefOf(gMarketing)}
	require.True(t, Covers(ref, grants, grantsCat, Relations{revenueRel}, Relations{totalsRel}))
	require.False(t, Covers(ref, grants, grantsCat, Relations{revenueRel}, Relations{revenueRel}), "named raw")
	narrowed := []store.SourceGrant{gSalesAll, {ID: "GM", Kind: "crew", Value: "marketing", Scope: []store.ScopeEntry{{Schema: "marketing", Table: "daily_signups"}}}}
	require.False(t, Covers(ref, narrowed, grantsCat, Relations{revenueRel}, Relations{totalsRel}), "the grant was narrowed")
	require.False(t, Covers(ref, []store.SourceGrant{gSalesAll}, grantsCat, Relations{signupsRel}, nil), "the grant is gone")
	require.True(t, Covers([]store.GrantRef{{Kind: store.GrantRole}}, nil, grantsCat, Relations{ownersRel}, nil), "the role always covers")
	require.False(t, Covers(nil, grants, grantsCat, Relations{signupsRel}, nil), "nothing bound covers nothing")
}

func TestScopeWords(t *testing.T) {
	require.Equal(t, "everything the role can read", Scope{All: true}.Words())
	require.Equal(t, "marketing.*, sales.region_owners", Scope{Entries: []store.ScopeEntry{{Schema: "sales", Table: "region_owners"}, {Schema: "marketing"}}}.Words())
	require.Equal(t, "nothing", Scope{}.Words())
}

// A binding follows the grant, not the grantee: given to someone else, the grant still covers what
// was bound to it, and its rules still decide (grant ids, the owner's call 2026-10-26).
func TestABindingFollowsTheGrant(t *testing.T) {
	kari := store.SourceGrant{ID: "G1", Kind: store.GrantEmail, Value: "kari@example.com", Scope: []store.ScopeEntry{{Schema: "sales"}}, Policy: "held", Visibility: store.GrantVisibilityRestricted}
	bound, err := Bind(Who{Email: "kari@example.com"}, []store.SourceGrant{kari}, grantsCat, Relations{revenueRel}, Relations{revenueRel}, "")
	require.NoError(t, err)
	require.Equal(t, []store.GrantRef{{ID: "G1", Kind: store.GrantEmail, Value: "kari@example.com"}}, bound, "the binding names the grant")

	ola := kari
	ola.Value = "ola@example.com"
	now := []store.SourceGrant{ola}
	require.True(t, Covers(bound, now, grantsCat, Relations{revenueRel}, Relations{revenueRel}))
	require.True(t, BoundGrantsExist(bound, now))
	require.True(t, Holds(bound, now))
	require.Equal(t, []store.GrantRef{{ID: "G1", Kind: store.GrantEmail, Value: "ola@example.com"}}, RestrictedBound(bound, now), "named by who it is for now")
	require.False(t, BoundGrantsExist(bound, []store.SourceGrant{{ID: "G2", Kind: kari.Kind, Value: kari.Value, All: true}}), "another grant for kari is another grant")
	require.False(t, BoundGrantsExist([]store.GrantRef{{Kind: kari.Kind, Value: kari.Value}}, []store.SourceGrant{kari}), "a binding with no id names no grant")
}

// "Everything" on an API is every GET, so what a grant names beyond that is still said: someone
// with one grant for everything and another that names a POST holds both.
func TestScopeForKeepsWhatEverythingDoesNotAdmit(t *testing.T) {
	grants := []store.SourceGrant{
		{Kind: store.GrantEveryone, All: true},
		{Kind: store.GrantEmail, Value: "kari@example.com", Scope: []store.ScopeEntry{{Method: "POST", Path: "/search"}, {Method: "GET", Path: "/items"}}},
		{Kind: store.GrantEmail, Value: "ola@example.com", Scope: []store.ScopeEntry{{Method: "POST", Path: "/other"}}},
	}
	s, ok := ScopeFor(Who{Email: "kari@example.com"}, grants)
	require.True(t, ok)
	require.True(t, s.All)
	require.Equal(t, []store.ScopeEntry{{Method: "POST", Path: "/search"}}, s.Entries, "the GET is within everything; the POST is not")

	s, _ = ScopeFor(Who{Email: "per@example.com"}, grants)
	require.True(t, s.All)
	require.Empty(t, s.Entries)

	// An admin may bind any grant, so theirs is every grant's.
	s, ok = ScopeFor(Who{Admin: true}, grants)
	require.True(t, ok)
	require.True(t, s.All)
	require.ElementsMatch(t, []store.ScopeEntry{{Method: "POST", Path: "/search"}, {Method: "POST", Path: "/other"}}, s.Entries)

	// A database's entries are all within everything.
	s, _ = ScopeFor(Who{Email: "kari@example.com"}, []store.SourceGrant{{Kind: store.GrantEveryone, All: true}, {Kind: store.GrantEmail, Value: "kari@example.com", Scope: []store.ScopeEntry{{Schema: "sales"}}}})
	require.True(t, s.All)
	require.Empty(t, s.Entries)
}

// The codes a page branches on are part of what is released: each way an API fails has its own.
func TestUpstreamCodesAreStable(t *testing.T) {
	for code, want := range map[string]struct {
		status int
		told   string
	}{
		UpstreamCredentialRefused: {502, "credential_refused"},
		UpstreamRateLimited:       {503, "upstream_busy"},
		UpstreamRefused:           {502, "upstream_refused"},
		UpstreamRedirect:          {502, "upstream_redirect"},
		UpstreamNotJSON:           {502, "not_json"},
		UpstreamAddress:           {502, "address_refused"},
		UpstreamFailed:            {502, "upstream_failed"},
	} {
		status, told, _, _, _ := (&UpstreamError{Code: code, Status: 418}).Told("api")
		require.Equal(t, want.status, status, code)
		require.Equal(t, want.told, told, code)
	}
}
