package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// connectorFixture is an owner, a drop and a source, the ground most connector tests stand on.
type connectorFixture struct {
	s     store.Store
	owner *store.User
	drop  *store.Drop
	src   *store.ConnectorSource
}

func newConnectorFixture(t *testing.T, open Opener) *connectorFixture {
	t.Helper()
	s := openStore(t, open)
	ctx := context.Background()
	owner := user("owner@example.com")
	require.NoError(t, s.Users().Create(ctx, owner))
	d := newDrop(owner.ID, "sales-board")
	require.NoError(t, s.Drops().Create(ctx, d))
	src := newSource(owner.ID, "sales")
	require.NoError(t, s.Connectors().CreateSource(ctx, src))
	return &connectorFixture{s: s, owner: owner, drop: d, src: src}
}

func newSource(by, name string) *store.ConnectorSource {
	return &store.ConnectorSource{ID: newID(), Name: name, Kind: "sql", Driver: "postgres",
		Config: json.RawMessage(`{"host":"db","port":5432}`), SecretSealed: []byte("sealed"),
		CacheDefault: 15 * time.Minute, CacheMin: time.Minute, Timeout: 30 * time.Second,
		MaxRows: 10000, MaxConcurrent: 4, MaxBytes: 5 << 20,
		Grants: []store.SourceGrant{{Kind: store.GrantEmail, Value: "a@example.com", All: true, Policy: store.PolicyOpen, Visibility: store.GrantVisibilityAny},
			{Kind: "crew", Value: "sales", Scope: []store.ScopeEntry{{Schema: "marketing"}, {Schema: "sales", Table: "revenue"}},
				Policy: "held", Visibility: store.GrantVisibilityRestricted}},
		CreatedBy: by, CreatedAt: T, UpdatedAt: T}
}

// deployWithQuery stores a ready deploy of f.drop carrying one query on src with the given hash.
func (f *connectorFixture) deployWithQuery(t *testing.T, name, hash string) *store.Deploy {
	t.Helper()
	ctx := context.Background()
	dep := &store.Deploy{ID: newID(), DropID: f.drop.ID, Status: store.DeployReady, Source: "api", CreatedBy: f.owner.ID, CreatedAt: T}
	require.NoError(t, f.s.Deploys().Create(ctx, dep))
	cache := time.Hour
	require.NoError(t, f.s.Connectors().PutDeployQueries(ctx, dep.ID, []store.DropQuery{{
		DeployID: dep.ID, Name: name, SourceID: f.src.ID, SQL: "SELECT 1 WHERE :x = 1", SQLHash: hash,
		Params: json.RawMessage(`[{"name":"x","type":"int"}]`), ViewerParams: []string{"viewer_email"}, Cache: &cache,
		Columns: json.RawMessage(`[{"name":"one","type":"int"}]`)}}))
	return dep
}

func testConnectorSources(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()

	got, err := c.GetSource(ctx, f.src.ID)
	require.NoError(t, err)
	require.Equal(t, f.src.Name, got.Name)
	require.JSONEq(t, string(f.src.Config), string(got.Config))
	require.Equal(t, f.src.SecretSealed, got.SecretSealed)
	require.Equal(t, "", got.SecretRef)
	require.ElementsMatch(t, f.src.Grants, noIDs(got.Grants))
	require.Equal(t, 15*time.Minute, got.CacheDefault)
	require.Equal(t, time.Minute, got.CacheMin)
	require.Equal(t, 30*time.Second, got.Timeout)
	require.Equal(t, 10000, got.MaxRows)
	require.Equal(t, 4, got.MaxConcurrent)
	require.Equal(t, int64(5<<20), got.MaxBytes)
	require.True(t, got.CreatedAt.Equal(T))

	byName, err := c.GetSourceByName(ctx, "sales")
	require.NoError(t, err)
	require.Equal(t, f.src.ID, byName.ID)
	_, err = c.GetSourceByName(ctx, "nope")
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = c.GetSource(ctx, "nope")
	require.ErrorIs(t, err, store.ErrNotFound)

	require.ErrorIs(t, c.CreateSource(ctx, newSource(f.owner.ID, "sales")), store.ErrConflict, "names are unique")

	got.SecretSealed, got.SecretRef = nil, "${DROPSHELF_CONNECTOR_SALES}"
	got.CacheMin = 2 * time.Minute
	got.UpdatedAt = T.Add(time.Hour)
	require.NoError(t, c.UpdateSource(ctx, got))
	again, err := c.GetSource(ctx, f.src.ID)
	require.NoError(t, err)
	require.Nil(t, again.SecretSealed)
	require.Equal(t, "${DROPSHELF_CONNECTOR_SALES}", again.SecretRef)
	require.ElementsMatch(t, got.Grants, again.Grants, "an update leaves the grants alone")
	require.Equal(t, 2*time.Minute, again.CacheMin)
	require.True(t, again.UpdatedAt.Equal(T.Add(time.Hour)))
	missing := newSource(f.owner.ID, "ghost")
	require.ErrorIs(t, c.UpdateSource(ctx, missing), store.ErrNotFound)

	_, err = c.SetGrants(ctx, f.src.ID, nil, again.GrantsVersion)
	require.NoError(t, err)
	list, err := c.ListSources(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Empty(t, list[0].Grants, "no grants: admins only")
}

func testConnectorSourceDelete(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	dep := f.deployWithQuery(t, "signups", "h1")

	err := c.DeleteSource(ctx, f.src.ID)
	require.ErrorIs(t, err, store.ErrSourceInUse)
	var inUse *store.InUseError
	require.True(t, errors.As(err, &inUse))
	require.Equal(t, []string{"sales-board"}, inUse.Slugs)

	// A purged version no longer holds a source, even if its rows are still there.
	purged := T.Add(time.Hour)
	dep.PurgedAt = &purged
	fired, err := f.s.Deploys().Transition(ctx, dep, store.DeployReady)
	require.NoError(t, err)
	require.True(t, fired)
	require.NoError(t, c.DeleteSource(ctx, f.src.ID))
	_, err = c.GetSource(ctx, f.src.ID)
	require.ErrorIs(t, err, store.ErrNotFound)
	require.ErrorIs(t, c.DeleteSource(ctx, f.src.ID), store.ErrNotFound)
}

func testConnectorDeployQueries(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	dep := f.deployWithQuery(t, "signups", "h1")

	qs, err := c.DeployQueries(ctx, dep.ID)
	require.NoError(t, err)
	require.Len(t, qs, 1)
	q := qs[0]
	require.Equal(t, "signups", q.Name)
	require.Equal(t, f.src.ID, q.SourceID)
	require.Equal(t, "h1", q.SQLHash)
	require.Equal(t, []string{"viewer_email"}, q.ViewerParams)
	require.NotNil(t, q.Cache)
	require.Equal(t, time.Hour, *q.Cache)
	require.JSONEq(t, `[{"name":"x","type":"int"}]`, string(q.Params))
	require.JSONEq(t, `[{"name":"one","type":"int"}]`, string(q.Columns))

	one, err := c.DeployQuery(ctx, dep.ID, "signups")
	require.NoError(t, err)
	require.Equal(t, "SELECT 1 WHERE :x = 1", one.SQL)
	_, err = c.DeployQuery(ctx, dep.ID, "nope")
	require.ErrorIs(t, err, store.ErrNotFound)

	none, err := c.DeployQueries(ctx, newID())
	require.NoError(t, err)
	require.Empty(t, none)

	require.NoError(t, c.DeleteDeployQueries(ctx, dep.ID))
	qs, err = c.DeployQueries(ctx, dep.ID)
	require.NoError(t, err)
	require.Empty(t, qs)
}

func testConnectorApprovals(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	f.deployWithQuery(t, "signups", "h1")
	f.deployWithQuery(t, "revenue", "h2")

	a := &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", State: "pending", FirstName: "signups", DecidedAt: T}
	created, err := c.EnsureApproval(ctx, a)
	require.NoError(t, err)
	require.True(t, created)
	again := &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", State: "approved", FirstName: "renamed", DecidedAt: T.Add(time.Hour)}
	created, err = c.EnsureApproval(ctx, again)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, "pending", again.State, "the stored row wins")
	require.Equal(t, "signups", again.FirstName)

	got, err := c.GetApproval(ctx, f.drop.ID, f.src.ID, "h1")
	require.NoError(t, err)
	require.Equal(t, "pending", got.State)
	_, err = c.GetApproval(ctx, f.drop.ID, f.src.ID, "nope")
	require.ErrorIs(t, err, store.ErrNotFound)

	require.Equal(t, "", got.Note)
	require.NoError(t, c.SetApprovalNote(ctx, f.drop.ID, f.src.ID, "h1", "Finance asked for this one."))
	require.ErrorIs(t, c.SetApprovalNote(ctx, f.drop.ID, f.src.ID, "nope", "x"), store.ErrNotFound)
	got, err = c.GetApproval(ctx, f.drop.ID, f.src.ID, "h1")
	require.NoError(t, err)
	require.Equal(t, "Finance asked for this one.", got.Note)

	got.State, got.Reason, got.DecidedBy, got.DecidedAt = "denied", "no costs", f.owner.ID, T.Add(2*time.Hour)
	require.NoError(t, c.SetApproval(ctx, got))
	got, err = c.GetApproval(ctx, f.drop.ID, f.src.ID, "h1")
	require.NoError(t, err)
	require.Equal(t, "denied", got.State)
	require.Equal(t, "no costs", got.Reason)
	require.Equal(t, f.owner.ID, got.DecidedBy)
	require.True(t, got.DecidedAt.Equal(T.Add(2*time.Hour)))
	require.Equal(t, "Finance asked for this one.", got.Note, "a decision keeps the note")

	// A conditional write lands only on the state it was read in.
	stale := *got
	stale.State = "approved"
	ok, err := c.SetApprovalIf(ctx, &stale, "pending")
	require.NoError(t, err)
	require.False(t, ok, "the row is denied now, not pending")
	ok, err = c.SetApprovalIf(ctx, &stale, "denied")
	require.NoError(t, err)
	require.True(t, ok)
	stale.State = "denied"
	ok, err = c.SetApprovalIf(ctx, &stale, "approved")
	require.NoError(t, err)
	require.True(t, ok)

	b := &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h2", State: "approved", FirstName: "revenue", DecidedAt: T.Add(3 * time.Hour)}
	_, err = c.EnsureApproval(ctx, b)
	require.NoError(t, err)
	b.State, b.PriorState, b.Reason = "blocked", "approved", "reads sales.costs, out of scope"
	require.NoError(t, c.SetApproval(ctx, b))

	page, err := c.ListApprovals(ctx, store.ApprovalListOptions{State: "denied"})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	row := page.Items[0]
	require.Equal(t, "h1", row.SQLHash)
	require.Equal(t, "sales-board", row.DropSlug)
	require.Equal(t, "sales", row.SourceName)
	require.Equal(t, "SELECT 1 WHERE :x = 1", row.SQL)
	require.Equal(t, f.owner.ID, row.DeployedBy)

	page, err = c.ListApprovals(ctx, store.ApprovalListOptions{SourceID: f.src.ID, Limit: 1})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, "h2", page.Items[0].SQLHash, "newest decision first")
	require.NotEmpty(t, page.NextCursor)
	page, err = c.ListApprovals(ctx, store.ApprovalListOptions{SourceID: f.src.ID, Limit: 1, Cursor: page.NextCursor})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, "h1", page.Items[0].SQLHash)
	require.Empty(t, page.NextCursor)
	page, err = c.ListApprovals(ctx, store.ApprovalListOptions{DropID: newID()})
	require.NoError(t, err)
	require.Empty(t, page.Items)

	qs, err := c.QueriesForSource(ctx, f.src.ID)
	require.NoError(t, err)
	require.Len(t, qs, 2)
	byHash := map[string]store.SourceQuery{}
	for _, q := range qs {
		byHash[q.SQLHash] = q
	}
	require.Equal(t, "blocked", byHash["h2"].State)
	require.Equal(t, "approved", byHash["h2"].PriorState)
	require.Equal(t, "sales-board", byHash["h2"].DropSlug)
	require.Equal(t, "SELECT 1 WHERE :x = 1", byHash["h1"].SQL)
}

func testConnectorStats(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	day := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	at1, at2 := day.Add(time.Hour), day.Add(2*time.Hour)
	require.NoError(t, c.AddStats(ctx, []store.QueryStat{
		{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", Day: day, Runs: 2, CacheHits: 5, Errors: 1, TotalMS: 300, MaxMS: 200, LastRunAt: &at2, LastError: "boom"},
		{DropID: "-", SourceID: f.src.ID, SQLHash: "adhoc", Day: day, Runs: 1, TotalMS: 10, MaxMS: 10, LastRunAt: &at1},
	}))
	require.NoError(t, c.AddStats(ctx, []store.QueryStat{
		{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", Day: day, Runs: 3, CacheHits: 1, TotalMS: 90, MaxMS: 50, LastRunAt: &at1},
	}))
	f.deployWithQuery(t, "signups", "h1")
	_, err := c.EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", State: "approved", FirstName: "signups", DecidedAt: day})
	require.NoError(t, err)
	page, err := c.ListApprovals(ctx, store.ApprovalListOptions{DropID: f.drop.ID, Now: day.Add(3 * time.Hour)})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	st := page.Items[0].Stats7d
	require.Equal(t, int64(5), st.Runs, "counters add")
	require.Equal(t, int64(6), st.CacheHits)
	require.Equal(t, int64(1), st.Errors)
	require.Equal(t, int64(390), st.TotalMS)
	require.Equal(t, int64(200), st.MaxMS, "the max is kept")
	require.NotNil(t, st.LastRunAt)
	require.True(t, st.LastRunAt.Equal(at2), "the latest run is kept")
	require.Equal(t, "boom", st.LastError, "an older flush does not clear the last error")

	// An error flushed with no run time is still kept.
	require.NoError(t, c.AddStats(ctx, []store.QueryStat{{DropID: "-", SourceID: f.src.ID, SQLHash: "adhoc", Day: day, Errors: 1, LastError: "late"}}))
	page, err = c.ListApprovals(ctx, store.ApprovalListOptions{DropID: f.drop.ID, Now: day.Add(3 * time.Hour)})
	require.NoError(t, err)
	require.Equal(t, "boom", page.Items[0].Stats7d.LastError)
	require.NoError(t, c.AddStats(ctx, []store.QueryStat{{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", Day: day, Errors: 1, LastError: "no time"}}))
	page, err = c.ListApprovals(ctx, store.ApprovalListOptions{DropID: f.drop.ID, Now: day.Add(3 * time.Hour)})
	require.NoError(t, err)
	require.Equal(t, "no time", page.Items[0].Stats7d.LastError, "an error without a run time is the newest one")

	n, err := c.DeleteStatsBefore(ctx, day.Add(24*time.Hour))
	require.NoError(t, err)
	require.Equal(t, 2, n)
}

func testConnectorRowsGoWithTheDrop(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	f.deployWithQuery(t, "signups", "h1")
	_, err := c.EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", State: "approved", FirstName: "signups", DecidedAt: T})
	require.NoError(t, err)
	require.NoError(t, c.AddStats(ctx, []store.QueryStat{{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", Day: T, Runs: 1}}))

	// The reaper's drop purge, in its order.
	require.NoError(t, f.s.Tx(ctx, func(tx store.Store) error {
		if err := tx.Connectors().DeleteByDrop(ctx, f.drop.ID); err != nil {
			return err
		}
		if err := tx.Deploys().DeleteByDrop(ctx, f.drop.ID); err != nil {
			return err
		}
		return tx.Drops().HardDelete(ctx, f.drop.ID)
	}))
	_, err = c.GetApproval(ctx, f.drop.ID, f.src.ID, "h1")
	require.ErrorIs(t, err, store.ErrNotFound)
	n, err := c.DeleteStatsBefore(ctx, T.Add(365*24*time.Hour))
	require.NoError(t, err)
	require.Zero(t, n, "the drop's stats went with it")
	require.NoError(t, c.DeleteSource(ctx, f.src.ID), "and nothing holds the source")
}

func testQueryNotifications(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	admin := user("admin@example.com")
	require.NoError(t, f.s.Users().Create(ctx, admin))
	n := &store.Notification{ID: newID(), UserID: admin.ID, Kind: "query_held", DropID: f.drop.ID, ActorID: f.owner.ID,
		QuerySourceID: f.src.ID, QueryHash: "h1", QueryName: "signups", CreatedAt: T}
	require.NoError(t, f.s.Notifications().Notify(ctx, n, 10*time.Minute))
	second := *n
	second.ID, second.QueryHash, second.QueryName, second.CreatedAt = newID(), "h2", "revenue", T.Add(time.Minute)
	require.NoError(t, f.s.Notifications().Notify(ctx, &second, 10*time.Minute))

	page, err := f.s.Notifications().List(ctx, admin.ID, store.ListOptions{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1, "a burst of waiting queries is one line")
	got := page.Items[0]
	require.Equal(t, "query_held", got.Kind)
	require.Equal(t, "", got.CommentID)
	require.Equal(t, f.src.ID, got.QuerySourceID)
	require.Equal(t, "h2", got.QueryHash)
	require.Equal(t, "revenue", got.QueryName)
	require.Equal(t, 2, got.Count)
	unread, err := f.s.Notifications().CountUnread(ctx, admin.ID, "")
	require.NoError(t, err)
	require.Equal(t, 1, unread.All)

	// A window of zero never groups, even two lines in one instant.
	decided := &store.Notification{ID: newID(), UserID: admin.ID, Kind: store.NotifyQueryDecided, DropID: f.drop.ID, ActorID: f.owner.ID,
		QuerySourceID: f.src.ID, QueryHash: "h1", QueryName: "signups", Excerpt: "denied", CreatedAt: T}
	require.NoError(t, f.s.Notifications().Notify(ctx, decided, 0))
	again := *decided
	again.ID, again.Excerpt = newID(), "approved"
	require.NoError(t, f.s.Notifications().Notify(ctx, &again, 0))
	page, err = f.s.Notifications().List(ctx, admin.ID, store.ListOptions{})
	require.NoError(t, err)
	require.Len(t, page.Items, 3, "the grouped pending line and two decisions")

	bad := &store.Notification{ID: newID(), UserID: admin.ID, Kind: "query_held", DropID: f.drop.ID, ActorID: f.owner.ID, CreatedAt: T}
	require.Error(t, f.s.Notifications().Notify(ctx, bad, 0), "a query line names its query")
}

func testConnectorSourceDeleteDetails(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	kept := f.deployWithQuery(t, "signups", "h1")
	require.NoError(t, f.s.Drops().SoftDelete(ctx, f.drop.ID, "user", T.Add(time.Hour)))
	err := c.DeleteSource(ctx, f.src.ID)
	var inUse *store.InUseError
	require.True(t, errors.As(err, &inUse))
	require.Equal(t, []string{"sales-board (deleted)"}, inUse.Slugs, "a drop in the trash can come back, and is named as such")
	qs, err := c.DeployQueries(ctx, kept.ID)
	require.NoError(t, err)
	require.Len(t, qs, 1, "a refused delete touches nothing")

	other := newSource(f.owner.ID, "other")
	require.NoError(t, c.CreateSource(ctx, other))
	require.NoError(t, c.AddStats(ctx, []store.QueryStat{{DropID: "-", SourceID: other.ID, SQLHash: "adhoc", Day: T, Runs: 1}}))
	require.NoError(t, c.DeleteSource(ctx, other.ID))
	n, err := c.DeleteStatsBefore(ctx, T.Add(365*24*time.Hour))
	require.NoError(t, err)
	require.Zero(t, n, "a deleted source's stats go with it")
}

func testQueryNotificationRowsAreChecked(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	fresh := user("fresh@example.com")
	require.NoError(t, f.s.Users().Create(ctx, fresh))
	bad := &store.Notification{ID: newID(), UserID: fresh.ID, Kind: "query_held", DropID: f.drop.ID, ActorID: f.owner.ID, CreatedAt: T}
	require.Error(t, f.s.Notifications().Notify(ctx, bad, 0), "the insert path refuses a query line without its query")
}

func testConnectorSourceUsage(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	idle := newSource(f.owner.ID, "idle")
	require.NoError(t, c.CreateSource(ctx, idle))
	day := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	f.deployWithQuery(t, "signups", "h1")
	f.deployWithQuery(t, "signups", "h1")
	_, err := c.EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", State: store.QueryPending, FirstName: "signups", DecidedAt: day})
	require.NoError(t, err)
	_, err = c.EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h2", State: store.QueryApproved, FirstName: "revenue", DecidedAt: day})
	require.NoError(t, err)
	require.NoError(t, c.AddStats(ctx, []store.QueryStat{
		{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", Day: day, Runs: 4, Errors: 2},
		{DropID: "-", SourceID: f.src.ID, SQLHash: "adhoc", Day: day, Runs: 1, Errors: 1},
		{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", Day: day.Add(-24 * time.Hour), Runs: 9, Errors: 5},
	}))

	// A trashed drop and a drop whose only version failed count for nothing.
	for _, x := range []struct {
		slug   string
		status store.DeployStatus
		trash  bool
	}{{"trashed", store.DeployReady, true}, {"failed", store.DeployFailed, false}} {
		d := newDrop(f.owner.ID, x.slug)
		require.NoError(t, f.s.Drops().Create(ctx, d))
		dep := &store.Deploy{ID: newID(), DropID: d.ID, Status: x.status, Source: "api", CreatedBy: f.owner.ID, CreatedAt: T}
		require.NoError(t, f.s.Deploys().Create(ctx, dep))
		require.NoError(t, c.PutDeployQueries(ctx, dep.ID, []store.DropQuery{{DeployID: dep.ID, Name: "q", SourceID: f.src.ID, SQL: "SELECT 1", SQLHash: "h9",
			Params: json.RawMessage(`[]`), Columns: json.RawMessage(`[]`)}}))
		_, err = c.EnsureApproval(ctx, &store.QueryApproval{DropID: d.ID, SourceID: f.src.ID, SQLHash: "h9", State: store.QueryPending, FirstName: "q", DecidedAt: day})
		require.NoError(t, err)
		if x.trash {
			require.NoError(t, f.s.Drops().SoftDelete(ctx, d.ID, "owner", T))
		}
	}

	got, err := c.SourceUsage(ctx, day)
	require.NoError(t, err)
	require.Equal(t, store.SourceUsage{Drops: 1, Waiting: 2, ErrorsDay: 3}, got[f.src.ID],
		"one drop however many versions, kept versions of drops not in the trash; waiting counts the upload that failed, which an admin can still decide; the day's errors only")
	require.Equal(t, store.SourceUsage{}, got[idle.ID])
	require.Contains(t, got, idle.ID, "every source has a row")
}

// testConnectorResealSecret: a reseal writes the sealed credential alone, and only over the one it
// read, so an admin's change made meanwhile is never reverted (final review, Codex 4).
func testConnectorResealSecret(t *testing.T, open Opener) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	c := f.s.Connectors()
	read, err := c.GetSource(ctx, f.src.ID)
	require.NoError(t, err)
	edited := *read
	edited.MaxRows, edited.SecretSealed = 7, []byte("typed-by-an-admin")
	require.NoError(t, c.UpdateSource(ctx, &edited), "an admin saves after the reseal read the source")

	wrote, err := c.ResealSecret(ctx, f.src.ID, read.SecretSealed, []byte("resealed"))
	require.NoError(t, err)
	require.False(t, wrote, "the credential moved since it was read")
	got, err := c.GetSource(ctx, f.src.ID)
	require.NoError(t, err)
	require.Equal(t, []byte("typed-by-an-admin"), got.SecretSealed)
	require.Equal(t, 7, got.MaxRows)

	wrote, err = c.ResealSecret(ctx, f.src.ID, got.SecretSealed, []byte("resealed"))
	require.NoError(t, err)
	require.True(t, wrote)
	got, err = c.GetSource(ctx, f.src.ID)
	require.NoError(t, err)
	require.Equal(t, []byte("resealed"), got.SecretSealed)
	require.Equal(t, 7, got.MaxRows, "nothing else is written")
	require.True(t, got.UpdatedAt.Equal(edited.UpdatedAt), "a reseal is no change to the source: its pools stay open")
}

func TestConnectorStatsBatchIsAtomic(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, open)
	db := st.(*DB)
	c := st.Connectors()
	rows := []store.QueryStat{
		{DropID: "drop", SourceID: "source", SQLHash: "first", Day: T, Runs: 2},
		{DropID: "drop", SourceID: "source", SQLHash: "second", Day: T, Runs: 1},
	}
	// The later upsert overflows a real BIGINT, after both an update and an insert succeeded.
	seed := rows[1]
	seed.Runs = math.MaxInt64
	require.NoError(t, c.AddStats(ctx, []store.QueryStat{seed, rows[0]}))
	batch := []store.QueryStat{rows[0], {DropID: "drop", SourceID: "source", SQLHash: "new", Day: T, Runs: 3}, rows[1]}
	err := c.AddStats(ctx, batch)
	var pgerr *pgconn.PgError
	require.ErrorAs(t, err, &pgerr)
	require.Equal(t, "22003", pgerr.Code)
	read := func() map[string]int64 {
		t.Helper()
		got := map[string]int64{}
		r, err := db.q.QueryContext(ctx, `SELECT sql_hash, runs FROM query_stats`)
		require.NoError(t, err)
		defer func() { require.NoError(t, r.Close()) }()
		for r.Next() {
			var hash string
			var runs int64
			require.NoError(t, r.Scan(&hash, &runs))
			got[hash] = runs
		}
		require.NoError(t, r.Err())
		return got
	}
	require.Equal(t, map[string]int64{"first": 2, "second": math.MaxInt64}, read())
	batch[2].Runs = 0
	require.NoError(t, c.AddStats(ctx, batch))
	require.Equal(t, map[string]int64{"first": 4, "new": 3, "second": math.MaxInt64}, read())
}

func TestConnectorStatsParticipatesInOuterTransaction(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, open)
	rollback := errors.New("roll back the outer transaction")
	err := st.Tx(ctx, func(tx store.Store) error {
		require.NoError(t, tx.Connectors().AddStats(ctx, []store.QueryStat{
			{DropID: "drop", SourceID: "source", SQLHash: "hash", Day: T, Runs: 7},
		}))
		var runs int64
		require.NoError(t, tx.(*DB).q.QueryRowContext(ctx, `SELECT runs FROM query_stats`).Scan(&runs))
		require.Equal(t, int64(7), runs)
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	var count int
	require.NoError(t, st.(*DB).q.QueryRowContext(ctx, `SELECT COUNT(*) FROM query_stats`).Scan(&count))
	require.Zero(t, count)
}
