package postgres

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

var (
	salesAll  = store.SourceGrant{Kind: "crew", Value: "sales", All: true, Policy: store.PolicyOpen, Visibility: store.GrantVisibilityAny}
	kariScope = store.SourceGrant{Kind: store.GrantEmail, Value: "kari@example.com", Scope: []store.ScopeEntry{{Schema: "marketing"}, {Schema: "sales", Table: "revenue"}},
		Policy: "held", Visibility: store.GrantVisibilityRestricted, Note: "Kari builds the weekly board."}
)

// Grants round-trip through every read, SetGrants replaces the list and moves the version, and a
// stale version changes nothing.
func testConnectorGrants(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()

	src := newSource(f.owner.ID, "warehouse")
	src.Grants = []store.SourceGrant{salesAll, kariScope}
	require.NoError(t, c.CreateSource(ctx, src))
	got, err := c.GetSource(ctx, src.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []store.SourceGrant{salesAll, kariScope}, noIDs(got.Grants))
	require.Equal(t, int64(0), got.GrantsVersion)
	byName, err := c.GetSourceByName(ctx, "warehouse")
	require.NoError(t, err)
	require.ElementsMatch(t, got.Grants, byName.Grants)
	all, err := c.ListSources(ctx)
	require.NoError(t, err)
	for _, s := range all {
		if s.ID == src.ID {
			require.ElementsMatch(t, got.Grants, s.Grants)
		}
	}

	everyone := store.SourceGrant{Kind: store.GrantEveryone, Scope: []store.ScopeEntry{{Schema: "public"}}, Note: "Public reference tables."}
	v, err := c.SetGrants(ctx, src.ID, []store.SourceGrant{everyone}, 0)
	require.NoError(t, err)
	require.Equal(t, int64(1), v)
	got, err = c.GetSource(ctx, src.ID)
	require.NoError(t, err)
	everyone.Policy, everyone.Visibility = store.PolicyOpen, store.GrantVisibilityAny
	require.Equal(t, []store.SourceGrant{everyone}, noIDs(got.Grants), "the list is replaced, rules left out are open and any")
	_, err = c.SetGrants(ctx, src.ID, []store.SourceGrant{{Kind: "crew", Value: "x", All: true, Policy: "Sometimes!"}}, 1)
	require.Error(t, err, "a policy is a lower-case name")
	require.Equal(t, int64(1), got.GrantsVersion)
	n, err := c.GrantsVersion(ctx, src.ID)
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	_, err = c.SetGrants(ctx, src.ID, []store.SourceGrant{salesAll}, 0)
	require.ErrorIs(t, err, store.ErrConflict, "another admin saved in between")
	got, err = c.GetSource(ctx, src.ID)
	require.NoError(t, err)
	require.Equal(t, []store.SourceGrant{everyone}, noIDs(got.Grants), "a conflict changes nothing")

	_, err = c.SetGrants(ctx, src.ID, []store.SourceGrant{{Kind: store.GrantEveryone, Value: "x", All: true}}, 1)
	require.Error(t, err, "everyone has no value")
	_, err = c.SetGrants(ctx, src.ID, []store.SourceGrant{{Kind: "crew", Value: "x", All: true, Scope: []store.ScopeEntry{{Schema: "s"}}}}, 1)
	require.Error(t, err, "all has no entries")
	_, err = c.SetGrants(ctx, src.ID, []store.SourceGrant{{Kind: "crew", Value: "x"}}, 1)
	require.Error(t, err, "not all needs entries")
	got, err = c.GetSource(ctx, src.ID)
	require.NoError(t, err)
	require.Equal(t, int64(1), got.GrantsVersion, "a refused list moves nothing")
}

// deployServing stores a deploy of f.drop by `by` carrying one query with hash on src, bound to bound.
func (f *connectorFixture) deployServing(t *testing.T, src *store.ConnectorSource, by, hash string, status store.DeployStatus, bound []store.GrantRef) *store.Deploy {
	t.Helper()
	ctx := context.Background()
	dep := &store.Deploy{ID: newID(), DropID: f.drop.ID, Status: status, Source: "api", CreatedBy: by, CreatedAt: T}
	require.NoError(t, f.s.Deploys().Create(ctx, dep))
	require.NoError(t, f.s.Connectors().PutDeployQueries(ctx, dep.ID, []store.DropQuery{{
		DeployID: dep.ID, Name: "q", SourceID: src.ID, SQL: "SELECT 1", SQLHash: hash, Params: json.RawMessage(`[]`),
		Columns: json.RawMessage(`[]`), Relations: json.RawMessage(`[{"schema":"sales","name":"revenue_by_region"}]`),
		Named: json.RawMessage(`[{"schema":"sales","name":"revenue_by_region"}]`), BoundTo: bound}}))
	return dep
}

// The serving version is the live one when it has the query, else the newest kept one; purged and
// failed versions never serve, and an approval no version serves is left out.
func testConnectorServedQueries(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	other := user("other@example.com")
	require.NoError(t, f.s.Users().Create(ctx, other))
	sales := []store.GrantRef{{Kind: "crew", Value: "sales"}}
	role := []store.GrantRef{{Kind: store.GrantRole}}

	live := f.deployServing(t, f.src, f.owner.ID, "H", store.DeployLive, sales)
	_, err := f.s.Drops().SetCurrentDeploy(ctx, f.drop.ID, live.ID, nil, T)
	require.NoError(t, err)
	f.deployServing(t, f.src, other.ID, "H", store.DeployReady, role)
	f.deployServing(t, f.src, other.ID, "H", store.DeployFailed, role)
	for _, h := range []string{"H", "GONE", "NO"} {
		_, err := c.EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: h, State: store.QueryApproved, FirstName: "q", DecidedAt: T})
		require.NoError(t, err)
	}
	purged := f.deployServing(t, f.src, other.ID, "GONE", store.DeployReady, role)
	at := T
	purged.PurgedAt = &at
	require.NoError(t, f.s.Deploys().Update(ctx, purged))

	qs, err := c.ServedQueries(ctx, f.src.ID)
	require.NoError(t, err)
	require.Len(t, qs, 1, "GONE is in a purged version only and NO in none")
	q := qs[0]
	require.Equal(t, "H", q.SQLHash)
	require.Equal(t, f.owner.ID, q.DeployedBy, "the live version serves it, though a newer kept one has it too")
	require.Equal(t, sales, q.BoundTo)
	require.Equal(t, "q", q.Name)
	require.Equal(t, f.drop.Slug, q.DropSlug)
	require.JSONEq(t, `[{"schema":"sales","name":"revenue_by_region"}]`, string(q.Relations))
	require.JSONEq(t, `[{"schema":"sales","name":"revenue_by_region"}]`, string(q.Named))

	// Live without the query: the newest kept version that has it serves, never the failed one.
	bare := &store.Deploy{ID: newID(), DropID: f.drop.ID, Status: store.DeployLive, Source: "api", CreatedBy: f.owner.ID, CreatedAt: T}
	require.NoError(t, f.s.Deploys().Create(ctx, bare))
	_, err = f.s.Drops().SetCurrentDeploy(ctx, f.drop.ID, bare.ID, &live.ID, T)
	require.NoError(t, err)
	qs, err = c.ServedQueries(ctx, f.src.ID)
	require.NoError(t, err)
	require.Len(t, qs, 1)
	require.Equal(t, other.ID, qs[0].DeployedBy)
	require.Equal(t, role, qs[0].BoundTo)

	// A denied approval is left out; one drop's served queries span its sources.
	require.NoError(t, c.SetApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "H", State: store.QueryDenied, DecidedAt: T}))
	qs, err = c.ServedQueries(ctx, f.src.ID)
	require.NoError(t, err)
	require.Empty(t, qs)
	require.NoError(t, c.SetApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "H", State: store.QueryApproved, DecidedAt: T}))
	second := newSource(f.owner.ID, "second")
	require.NoError(t, c.CreateSource(ctx, second))
	f.deployServing(t, second, f.owner.ID, "S2", store.DeployReady, sales)
	_, err = c.EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: second.ID, SQLHash: "S2", State: store.QueryPending, FirstName: "q", DecidedAt: T})
	require.NoError(t, err)
	byDrop, err := c.ServedByDrop(ctx, f.drop.ID)
	require.NoError(t, err)
	require.Len(t, byDrop, 2)

	cols, rels, named, err := c.PlannedQuery(ctx, f.drop.ID, f.src.ID, "H")
	require.NoError(t, err)
	require.JSONEq(t, `[]`, string(cols))
	require.JSONEq(t, `[{"schema":"sales","name":"revenue_by_region"}]`, string(rels))
	require.JSONEq(t, `[{"schema":"sales","name":"revenue_by_region"}]`, string(named))
	_, _, _, err = c.PlannedQuery(ctx, f.drop.ID, f.src.ID, "NO")
	require.ErrorIs(t, err, store.ErrNotFound)
}

func testQueryBlockedNotifications(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	n := &store.Notification{ID: newID(), UserID: f.owner.ID, Kind: store.NotifyQueryBlocked, DropID: f.drop.ID, ActorID: f.owner.ID,
		QuerySourceID: f.src.ID, QueryHash: "h1", QueryName: "signups", Excerpt: "crew:sales", CreatedAt: T}
	require.NoError(t, f.s.Notifications().Notify(ctx, n, 0))
	page, err := f.s.Notifications().List(ctx, f.owner.ID, store.ListOptions{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, store.NotifyQueryBlocked, page.Items[0].Kind)
	require.Equal(t, "signups", page.Items[0].QueryName)
}

// The admin's Queries list shows a query's SQL even when no version serves it, as when its only
// version failed after recording it (review of G1-G2, M2).
func testApprovalListShowsUnservedSQL(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	f.deployServing(t, f.src, f.owner.ID, "F", store.DeployFailed, []store.GrantRef{{Kind: store.GrantRole}})
	_, err := f.s.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "F", State: store.QueryPending, FirstName: "q", DecidedAt: T})
	require.NoError(t, err)
	page, err := f.s.Connectors().ListApprovals(ctx, store.ApprovalListOptions{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, "SELECT 1", page.Items[0].SQL)
}

// A grant has an id of its own: the store gives one to a grant that has none, a save keeps it, and
// changing who a grant is for updates that grant in place (grant ids, the owner's call 2026-10-26).
func testConnectorGrantIDs(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	src := newSource(f.owner.ID, "warehouse")
	src.Grants = []store.SourceGrant{salesAll, kariScope}
	require.NoError(t, c.CreateSource(ctx, src))
	got, err := c.GetSource(ctx, src.ID)
	require.NoError(t, err)
	require.Len(t, got.Grants, 2)
	for _, g := range got.Grants {
		require.NotEmpty(t, g.ID, "every grant has an id")
	}
	kari := got.Grants[slices.IndexFunc(got.Grants, func(g store.SourceGrant) bool { return g.Value == "kari@example.com" })]

	ola := kari
	ola.Value = "ola@example.com"
	others := slices.DeleteFunc(slices.Clone(got.Grants), func(g store.SourceGrant) bool { return g.ID == kari.ID })
	_, err = c.SetGrants(ctx, src.ID, append(others, ola), got.GrantsVersion)
	require.NoError(t, err)
	got, err = c.GetSource(ctx, src.ID)
	require.NoError(t, err)
	moved := got.Grants[slices.IndexFunc(got.Grants, func(g store.SourceGrant) bool { return g.ID == kari.ID })]
	require.Equal(t, "ola@example.com", moved.Value, "the same grant, for someone else")

	// Two grants may swap who they are for in one save: the pair is unique when the save commits.
	sales := got.Grants[slices.IndexFunc(got.Grants, func(g store.SourceGrant) bool { return g.Value == "sales" })]
	a, b := sales, moved
	a.Kind, a.Value, b.Kind, b.Value = moved.Kind, moved.Value, sales.Kind, sales.Value
	_, err = c.SetGrants(ctx, src.ID, []store.SourceGrant{a, b}, got.GrantsVersion)
	require.NoError(t, err)
	_, err = c.SetGrants(ctx, src.ID, []store.SourceGrant{a, {ID: "other", Kind: a.Kind, Value: a.Value, All: true}}, got.GrantsVersion+1)
	require.Error(t, err, "one grant per person or team on a source")
}

// noIDs is grants without the ids the store gave them, for comparing with grants written without.
func noIDs(gs []store.SourceGrant) []store.SourceGrant {
	out := make([]store.SourceGrant, len(gs))
	for i, g := range gs {
		g.ID = ""
		out[i] = g
	}
	return out
}
