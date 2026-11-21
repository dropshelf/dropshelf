package api

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

type answeringChecker struct{}

func (answeringChecker) Check(context.Context, auth.Principal, string, string, []byte, connector.CheckOptions) ([]connector.CheckedQuery, error) {
	return []connector.CheckedQuery{{Query: store.DropQuery{Name: "signups"}, Source: &store.ConnectorSource{Name: "sales"}}}, nil
}
func (answeringChecker) Record(context.Context, store.Store, string, string, string, []connector.CheckedQuery, time.Time) ([]connector.QueryState, error) {
	return []connector.QueryState{{Name: "signups", Source: "sales", State: store.QueryPending}}, nil
}
func (answeringChecker) Carry(context.Context, store.Store, string, string, []store.DropQuery, time.Time) ([]connector.QueryState, error) {
	return nil, nil
}
func (answeringChecker) PublishAllowed(context.Context, *store.Drop, string) error { return nil }

func TestADeployAnswersItsQueries(t *testing.T) {
	f := newFixture(t)
	f.svc.Queries = answeringChecker{}
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=dash", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "hi", "_dropshelf/queries.yaml": "queries: {}"}), contentType: "application/zip"})
	f.svc.Wait()
	require.Equal(t, 202, rr.Code)
	require.Equal(t, []any{map[string]any{"name": "signups", "source": "sales", "state": "pending", "boundTo": []any{}}}, out["queries"])

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=plain", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "hi"}), contentType: "application/zip"})
	f.svc.Wait()
	require.Equal(t, 202, rr.Code)
	require.Equal(t, []any{}, out["queries"], "an empty list without a queries file")
}
