package postgres

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// A query row is a statement, a tool call, a read of a collection or a request, and exactly one.
func TestAQueryRowMayBeARequest(t *testing.T) {
	f := newConnectorFixture(t, open)
	ctx := context.Background()
	dep := &store.Deploy{ID: newID(), DropID: f.drop.ID, Status: store.DeployReady, Source: "api", CreatedBy: f.owner.ID, CreatedAt: T}
	require.NoError(t, f.s.Deploys().Create(ctx, dep))

	request := json.RawMessage(`{"method":"GET","path":"/items"}`)
	call := store.DropQuery{Name: "items", SourceID: f.src.ID, Request: request, SQLHash: "h1", Params: json.RawMessage(`[]`),
		BoundTo: []store.GrantRef{{Kind: store.GrantRole}}}
	require.NoError(t, f.s.Connectors().PutDeployQueries(ctx, dep.ID, []store.DropQuery{call}))

	got, err := f.s.Connectors().DeployQueries(ctx, dep.ID)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.JSONEq(t, string(request), string(got[0].Request))
	require.Empty(t, got[0].SQL)
	require.Empty(t, got[0].Tool)
	require.Empty(t, got[0].Docs)

	_, err = f.s.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: "h1", State: store.QueryApproved, FirstName: "items", DecidedAt: T})
	require.NoError(t, err)
	f.goLive(t, f.drop, dep)
	served, err := f.s.Connectors().ServedQueries(ctx, f.src.ID)
	require.NoError(t, err)
	require.Len(t, served, 1)
	require.JSONEq(t, string(request), string(served[0].Request), "a re-check reads the request it has to decide")

	page, err := f.s.Connectors().ListApprovals(ctx, store.ApprovalListOptions{Now: T, Limit: 10})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.JSONEq(t, string(request), string(page.Items[0].Request), "the admin's list shows it")

	// Two shapes at once, and none, are refused by the table.
	dep2 := &store.Deploy{ID: newID(), DropID: f.drop.ID, Status: store.DeployReady, Source: "api", CreatedBy: f.owner.ID, CreatedAt: T}
	require.NoError(t, f.s.Deploys().Create(ctx, dep2))
	both := call
	both.SQL = "SELECT 1"
	require.Error(t, f.s.Connectors().PutDeployQueries(ctx, dep2.ID, []store.DropQuery{both}))
	none := call
	none.Request = nil
	require.Error(t, f.s.Connectors().PutDeployQueries(ctx, dep2.ID, []store.DropQuery{none}))
}
