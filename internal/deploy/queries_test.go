package deploy

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// stubChecker records how the deploy calls a QueryChecker; the checks themselves are the connector
// package's, tested there against a real database.
type stubChecker struct {
	mu        sync.Mutex
	checked   []string // dropID|visibility|file
	recorded  []string // dropID|deployID|by
	refuse    error
	inTx      bool
	publishOK error
}

func (s *stubChecker) Check(_ context.Context, p auth.Principal, dropID, visibility string, file []byte) ([]connector.CheckedQuery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checked = append(s.checked, dropID+"|"+visibility+"|"+string(file))
	if s.refuse != nil {
		return nil, s.refuse
	}
	return []connector.CheckedQuery{{Query: store.DropQuery{Name: "signups"}, Source: &store.ConnectorSource{Name: "sales"}}}, nil
}

func (s *stubChecker) Record(ctx context.Context, tx store.Store, dropID, deployID, by string, qs []connector.CheckedQuery, _ time.Time) ([]connector.QueryState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The deploy row exists inside the same transaction.
	_, err := tx.Deploys().Get(ctx, deployID)
	s.inTx = err == nil
	s.recorded = append(s.recorded, dropID+"|"+deployID+"|"+by)
	return []connector.QueryState{{Name: "signups", Source: "sales", State: store.QueryPending}}, nil
}

func (s *stubChecker) PublishAllowed(context.Context, *store.Drop, string) error { return s.publishOK }

func TestADeployChecksAndRecordsItsQueries(t *testing.T) {
	e := newEnv(t, 4)
	stub := &stubChecker{}
	e.svc.Queries = stub
	res, err := e.create(t, e.user, "dash", "", zfile{name: "index.html", body: "x"}, zfile{name: "_dropshelf/queries.yaml", body: "queries: {}"})
	require.NoError(t, err)
	require.Equal(t, []string{"|public|queries: {}"}, stub.checked, "a new drop has no id yet")
	require.Equal(t, []string{res.Drop.ID + "|" + res.Deploy.ID + "|" + e.user.UserID}, stub.recorded)
	require.True(t, stub.inTx)
	require.Equal(t, []connector.QueryState{{Name: "signups", Source: "sales", State: store.QueryPending}}, res.Queries)
	e.svc.Wait()

	m := e.manifest(t, res.Drop.ID, res.Deploy.ID)
	_, served := m.Files["_dropshelf/queries.yaml"]
	require.False(t, served, "the queries file is never stored as a file of the site")

	res2, err := e.redeploy(t, e.user, res.Drop, false, zfile{name: "index.html", body: "y"}, zfile{name: "_dropshelf/queries.yaml", body: "v2"})
	require.NoError(t, err)
	require.Equal(t, res.Drop.ID+"|public|v2", stub.checked[1], "a redeploy names the drop")
	require.Len(t, res2.Queries, 1)
	e.svc.Wait()
}

func TestARefusedQueryRefusesTheDeployAndLeavesNothing(t *testing.T) {
	e := newEnv(t, 4)
	e.svc.Queries = &stubChecker{refuse: &connector.CheckError{Query: "signups", Msg: "query signups reads sales.costs, which is not in the scope of source sales"}}
	_, err := e.create(t, e.user, "dash", "", zfile{name: "index.html", body: "x"}, zfile{name: "_dropshelf/queries.yaml", body: "q"})
	var ve *ValidationError
	require.True(t, errors.As(err, &ve), "got %v", err)
	require.Contains(t, ve.Msg, "sales.costs")
	_, err = e.st.Drops().GetBySlug(context.Background(), "dash")
	require.ErrorIs(t, err, store.ErrNotFound, "no drop row")
	e.svc.Wait()
}

func TestAQueriesFileWithConnectorsOffIsRefused(t *testing.T) {
	e := newEnv(t, 4)
	_, err := e.create(t, e.user, "dash", "", zfile{name: "index.html", body: "x"}, zfile{name: "_dropshelf/queries.yaml", body: "q"})
	var ve *ValidationError
	require.True(t, errors.As(err, &ve))
	require.Contains(t, ve.Msg, "connectors are off")
}

func TestAnOversizedQueriesFileIsRefused(t *testing.T) {
	e := newEnv(t, 4)
	e.svc.Queries = &stubChecker{}
	big := make([]byte, connector.MaxQueriesBytes+1)
	for i := range big {
		big[i] = 'x'
	}
	_, err := e.create(t, e.user, "dash", "", zfile{name: "index.html", body: "x"}, zfile{name: "_dropshelf/queries.yaml", body: string(big)})
	var ve *ValidationError
	require.True(t, errors.As(err, &ve))
	require.Contains(t, ve.Msg, "256 KiB")
}

func TestPublishingAsksTheChecker(t *testing.T) {
	e := newEnv(t, 4)
	stub := &stubChecker{}
	e.svc.Queries = stub
	res, err := e.create(t, e.user, "dash", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	e.svc.Wait()
	d, err := e.redeploy(t, e.user, res.Drop, true, zfile{name: "index.html", body: "y"})
	require.NoError(t, err)
	e.svc.Wait()
	stub.publishOK = &connector.CheckError{Msg: "this version reads source sales, which only restricted or private drops may use"}
	drop, err := e.st.Drops().Get(context.Background(), res.Drop.ID)
	require.NoError(t, err)
	err = e.svc.Publish(context.Background(), e.user, drop, d.Deploy.ID)
	var ve *ValidationError
	require.True(t, errors.As(err, &ve), "got %v", err)
	require.Contains(t, ve.Msg, "restricted or private")
}

// The visibility rule holds at the moment a publishing upload goes live, not only when it was
// checked: the drop may have been made public while the upload ran.
func TestAnUploadGoingLiveRespectsTheVisibilityRule(t *testing.T) {
	e := newEnv(t, 4)
	stub := &stubChecker{publishOK: &connector.CheckError{Msg: "this version reads source secret, which only restricted or private drops may use"}}
	e.svc.Queries = stub
	res, err := e.create(t, e.user, "dash", "", zfile{name: "index.html", body: "x"}, zfile{name: "_dropshelf/queries.yaml", body: "q"})
	require.NoError(t, err)
	e.svc.Wait()
	got, err := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, got.Status)
	require.Contains(t, got.Error, "restricted or private")
}
