package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

type reprReads struct {
	gets, many int
	ids        []string
	batchErr   error
	pointErrs  map[string]error
}

type reprUsers struct {
	store.UserRepo
	reads *reprReads
}

func (r reprUsers) Get(ctx context.Context, id string) (*store.User, error) {
	r.reads.gets++
	return r.UserRepo.Get(ctx, id)
}

func (r reprUsers) GetMany(ctx context.Context, ids []string) (map[string]*store.User, error) {
	r.reads.many++
	r.reads.ids = append(r.reads.ids, ids...)
	if r.reads.batchErr != nil {
		return nil, r.reads.batchErr
	}
	return r.UserRepo.GetMany(ctx, ids)
}

type reprDeploys struct {
	store.DeployRepo
	reads *reprReads
}

func (r reprDeploys) Get(ctx context.Context, id string) (*store.Deploy, error) {
	r.reads.gets++
	if err := r.reads.pointErrs[id]; err != nil {
		return nil, err
	}
	return r.DeployRepo.Get(ctx, id)
}

func (r reprDeploys) GetMany(ctx context.Context, ids []string) (map[string]*store.Deploy, error) {
	r.reads.many++
	r.reads.ids = append(r.reads.ids, ids...)
	if r.reads.batchErr != nil {
		return nil, r.reads.batchErr
	}
	return r.DeployRepo.GetMany(ctx, ids)
}

type reprStore struct {
	store.Store
	users, deploys *reprReads
}

func (s reprStore) Users() store.UserRepo {
	return reprUsers{UserRepo: s.Store.Users(), reads: s.users}
}

func (s reprStore) Deploys() store.DeployRepo {
	return reprDeploys{DeployRepo: s.Store.Deploys(), reads: s.deploys}
}

func TestDropPageBatchesOwnersAndCurrentDeploys(t *testing.T) {
	f := newFixture(t)
	for _, user := range []string{"alice", "bob", "admin"} {
		f.deployDrop(t, user, user+"-page")
	}
	request := call{method: "GET", path: "/api/v1/drops?all=true", user: "alice"}
	before, body := f.do(t, request)
	require.Equal(t, 200, before.Code)
	require.Len(t, body["items"], 3)

	users, deploys := &reprReads{}, &reprReads{}
	deps := f.deps
	deps.Store = reprStore{Store: f.st, users: users, deploys: deploys}
	f.h = New(deps)
	batched, _ := f.do(t, request)
	require.Equal(t, before.Body.String(), batched.Body.String())
	require.Equal(t, 1, users.many)
	require.Zero(t, users.gets)
	require.Len(t, users.ids, 3)
	require.Equal(t, 1, deploys.many)
	require.Zero(t, deploys.gets)
	require.Len(t, deploys.ids, 3)

	*users = reprReads{batchErr: errors.New("users batch unavailable")}
	*deploys = reprReads{batchErr: errors.New("deploys batch unavailable")}
	var logged bytes.Buffer
	deps.Log = slog.New(slog.NewTextHandler(&logged, nil))
	f.h = New(deps)
	fallback, _ := f.do(t, request)
	require.Equal(t, batched.Body.String(), fallback.Body.String())
	require.Equal(t, 1, users.many)
	require.Equal(t, 3, users.gets)
	require.Equal(t, 1, deploys.many)
	require.Equal(t, 3, deploys.gets)
	require.Contains(t, logged.String(), "users batch unavailable")
	require.Contains(t, logged.String(), "deploys batch unavailable")
}

func TestDropPageMemoisesMissingDeploysAndPreservesPointFallback(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	liveID := f.deployDrop(t, "alice", "memo")
	drop, err := f.st.Drops().GetBySlug(ctx, "memo")
	require.NoError(t, err)
	missingID := "missing-deploy"
	missing, empty := *drop, *drop
	missing.CurrentDeployID = &missingID
	missing.OwnerID = "missing-user"
	empty.CurrentDeployID = nil
	items := []store.Drop{*drop, missing, missing, empty}
	users, deploys := &reprReads{}, &reprReads{}
	st := reprStore{Store: f.st, users: users, deploys: deploys}
	builder := func() *reprBuilder {
		return newReprBuilder(st, f.deps.DropURL, f.deps.PreviewURL, "ALICE", f.deps.Log)
	}
	b := builder()
	batched := b.drops(ctx, items)
	require.NotNil(t, batched[0].CurrentDeploy)
	require.Nil(t, batched[1].CurrentDeploy)
	require.Equal(t, OwnerRepr{ID: "missing-user"}, batched[1].Owner)
	require.Nil(t, batched[2].CurrentDeploy)
	require.Nil(t, batched[3].CurrentDeploy)
	require.Equal(t, 1, deploys.many)
	require.ElementsMatch(t, []string{liveID, missingID}, deploys.ids)
	require.Zero(t, deploys.gets)
	require.Zero(t, users.gets)
	require.Equal(t, batched, b.drops(ctx, items))
	require.Equal(t, 1, deploys.many, "resolved and missing ids are not read again")
	require.Equal(t, 1, users.many)
	require.Zero(t, deploys.gets)

	*users = reprReads{batchErr: errors.New("users unavailable")}
	*deploys = reprReads{batchErr: errors.New("deploys unavailable")}
	fallback := builder().drops(ctx, items)
	require.Equal(t, batched, fallback)
	require.Equal(t, 3, deploys.gets, "a failed batch preserves a point read per drop")
	require.Equal(t, 2, users.gets)

	*users = reprReads{}
	*deploys = reprReads{pointErrs: map[string]error{liveID: errors.New("one deploy unreadable")}}
	b = builder()
	var single []DropRepr
	for i := range items {
		single = append(single, b.drop(ctx, &items[i]))
	}
	require.Zero(t, deploys.many, "single drops still use point reads")
	require.Equal(t, 3, deploys.gets)
	deploys.gets = 0
	deploys.batchErr = errors.New("batch unavailable")
	partial := builder().drops(ctx, items)
	want, err := json.Marshal(single)
	require.NoError(t, err)
	got, err := json.Marshal(partial)
	require.NoError(t, err)
	require.Equal(t, string(want), string(got), "partial point failures keep the same response")
	require.Equal(t, 3, deploys.gets)
}

func TestNotificationPageBatchesDistinctActors(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "actors")
	f.users["carol"] = f.principalLike(t, "bob", "CAROL", "carol@example.com")
	for _, actor := range []string{"bob", "admin", "carol"} {
		f.commentOn(t, "actors", actor, "hello")
	}
	request := call{method: "GET", path: "/api/v1/me/notifications", user: "alice"}
	before, body := f.do(t, request)
	require.Equal(t, 200, before.Code)
	require.Len(t, body["items"], 3)
	require.Equal(t, float64(3), body["unread"])
	users, deploys := &reprReads{}, &reprReads{}
	deps := f.deps
	deps.Store = reprStore{Store: f.st, users: users, deploys: deploys}
	f.h = New(deps)
	batched, _ := f.do(t, request)
	require.Equal(t, before.Body.String(), batched.Body.String())
	require.Equal(t, 1, users.many)
	require.Zero(t, users.gets)
	require.ElementsMatch(t, []string{"BOB", "ADMIN", "CAROL"}, users.ids)
	*users = reprReads{batchErr: errors.New("users unavailable")}
	fallback, _ := f.do(t, request)
	require.Equal(t, batched.Body.String(), fallback.Body.String())
	require.Equal(t, 3, users.gets)
	require.Equal(t, 1, users.many)
}
