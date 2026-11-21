package deploy

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// stubChecker records how the deploy calls a QueryChecker; the checks themselves are the connector
// package's, tested there against a real database.
type stubChecker struct {
	mu        sync.Mutex
	checked   []string // dropID|visibility|file
	recorded  []string // dropID|deployID|by
	carried   []string // dropID|deployID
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

func (s *stubChecker) Carry(_ context.Context, _ store.Store, dropID, deployID string, rows []store.DropQuery, _ time.Time) ([]connector.QueryState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.carried = append(s.carried, dropID+"|"+deployID)
	return []connector.QueryState{{Name: "signups", Source: "sales", State: store.QueryApproved}}, nil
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
	_, stored := m.Files["_dropshelf/queries.yaml"]
	require.True(t, stored, "the queries file is stored with its version (design 2026-11-11 section 6.4)")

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
	err = e.svc.Publish(context.Background(), e.user, drop, d.Deploy.ID, false)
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

// TestQueriesFileIsStoredAndListed: the queries file is a file of its version, marked reserved, with
// its bytes under the version's prefix (design 2026-11-11 section 6.4).
func TestQueriesFileIsStoredAndListed(t *testing.T) {
	e := newEnv(t, 4)
	e.svc.Queries = &stubChecker{}
	res, err := e.create(t, e.user, "stored", "", zfile{name: "index.html", body: "x"}, zfile{name: "_dropshelf/queries.yaml", body: "queries: {}"})
	require.NoError(t, err)
	e.svc.Wait()
	m := e.manifest(t, res.Drop.ID, res.Deploy.ID)
	fe, ok := m.Files[connector.QueriesPath]
	require.True(t, ok)
	require.True(t, fe.Reserved)
	require.False(t, m.Files["index.html"].Reserved)
	require.Equal(t, int64(len("queries: {}")), fe.Size)
	o, err := e.blob.Get(context.Background(), ObjectKey(res.Drop.ID, res.Deploy.ID, connector.QueriesPath), blob.GetOptions{})
	require.NoError(t, err)
	b, _ := io.ReadAll(o.Body)
	_ = o.Body.Close()
	require.Equal(t, "queries: {}", string(b))
}

// TestUnchangedQueriesAreCarriedByAWriterWithNoGrant: a version whose queries file is the one the
// version it is built on carries keeps that version's queries without checking them as its writer,
// so an editor with no grant on the owner's source can still fix the page (design 2026-11-11
// section 6.4).
func TestUnchangedQueriesAreCarriedByAWriterWithNoGrant(t *testing.T) {
	e := newEnv(t, 4)
	stub := &stubChecker{}
	e.svc.Queries = stub
	res, err := e.create(t, e.user, "carry", "", zfile{name: "index.html", body: "x"}, zfile{name: "_dropshelf/queries.yaml", body: "queries: {a: 1}"})
	require.NoError(t, err)
	e.svc.Wait()
	drop, err := e.st.Drops().Get(context.Background(), res.Drop.ID)
	require.NoError(t, err)

	stub.refuse = &connector.CheckError{Msg: "query a uses source sales, which you may not use"}
	res2, err := e.redeploy(t, e.user, drop, false, zfile{name: "index.html", body: "y"}, zfile{name: "_dropshelf/queries.yaml", body: "queries: {a: 1}"})
	require.NoError(t, err, "an unchanged queries file is not checked again")
	require.Len(t, stub.checked, 1, "only the first version was checked")
	require.Equal(t, []string{drop.ID + "|" + res2.Deploy.ID}, stub.carried)
	require.Equal(t, []connector.QueryState{{Name: "signups", Source: "sales", State: store.QueryApproved}}, res2.Queries)
	e.svc.Wait()
}

// TestChangedQueriesAreCheckedAsTheWriter: one byte of difference and the file is checked in full,
// as whoever makes the version.
func TestChangedQueriesAreCheckedAsTheWriter(t *testing.T) {
	e := newEnv(t, 4)
	stub := &stubChecker{}
	e.svc.Queries = stub
	res, err := e.create(t, e.user, "recheck", "", zfile{name: "index.html", body: "x"}, zfile{name: "_dropshelf/queries.yaml", body: "queries: {a: 1}"})
	require.NoError(t, err)
	e.svc.Wait()
	drop, err := e.st.Drops().Get(context.Background(), res.Drop.ID)
	require.NoError(t, err)

	stub.refuse = &connector.CheckError{Msg: "query a uses source sales, which you may not use"}
	_, err = e.redeploy(t, e.user, drop, false, zfile{name: "index.html", body: "y"}, zfile{name: "_dropshelf/queries.yaml", body: "queries: {a: 2}"})
	var ve *ValidationError
	require.ErrorAs(t, err, &ve)
	require.Contains(t, ve.Msg, "which you may not use")
	require.Empty(t, stub.carried)
}

// baseWithQueries publishes a drop whose queries file is file and stores rows for it as the checker
// would have, so a later write with the same file has something to carry.
func baseWithQueries(t *testing.T, e *env, stub *stubChecker, file string, rows ...store.DropQuery) *store.Drop {
	t.Helper()
	ctx := context.Background()
	res, err := e.create(t, e.user, "dash", "", zfile{name: "index.html", body: "x"}, zfile{name: "_dropshelf/queries.yaml", body: file})
	require.NoError(t, err)
	e.svc.Wait()
	src := &store.ConnectorSource{ID: "src1", Name: "company", Kind: "mcp", Driver: "mcp", Config: []byte(`{}`),
		CacheDefault: time.Minute, CacheMin: time.Minute, Timeout: time.Second, MaxRows: 1, MaxBytes: 1, MaxConcurrent: 1,
		CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, e.st.Connectors().CreateSource(ctx, src))
	for i := range rows {
		rows[i].DeployID, rows[i].SourceID = res.Deploy.ID, src.ID
	}
	require.NoError(t, e.st.Connectors().PutDeployQueries(ctx, res.Deploy.ID, rows))
	d, err := e.st.Drops().Get(ctx, res.Drop.ID)
	require.NoError(t, err)
	stub.mu.Lock()
	stub.checked, stub.carried = nil, nil
	stub.mu.Unlock()
	return d
}

// An unchanged queries file is carried, calls included: whoever fixes a typo in the page is not
// held to the queries again.
func TestUnchangedFileCarriesItsCalls(t *testing.T) {
	e := newEnv(t, 4)
	stub := &stubChecker{}
	e.svc.Queries = stub
	d := baseWithQueries(t, e, stub, "same", store.DropQuery{Name: "by_day", Tool: "sales_by_day", Args: []byte(`{}`), SQLHash: "h1"})
	_, err := e.redeploy(t, e.user, d, false, zfile{name: "index.html", body: "a typo fixed"}, zfile{name: "_dropshelf/queries.yaml", body: "same"})
	require.NoError(t, err)
	e.svc.Wait()
	require.Empty(t, stub.checked, "an unchanged file is not checked again")
	require.Len(t, stub.carried, 1)
}
