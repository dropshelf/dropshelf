package deploy

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Sending the changed files, committing a planned version, and abandoning a plan (design 2026-11-11
// sections 6.3 and 6.5).

func (e *env) send(t *testing.T, res *PlanResult, path, body string) {
	t.Helper()
	require.NoError(t, e.svc.Receive(context.Background(), e.user, res.Deploy.ID, path, strings.NewReader(body), int64(len(body))))
}

// commit commits a plan and waits for its run, answering the deploy as it finished.
func (e *env) commit(t *testing.T, res *PlanResult) *store.Deploy {
	t.Helper()
	_, err := e.svc.Commit(context.Background(), e.user, res.Deploy.ID)
	require.NoError(t, err)
	e.svc.Wait()
	d, err := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.NoError(t, err)
	return d
}

func (e *env) has(t *testing.T, key string) bool {
	t.Helper()
	_, err := e.blob.Head(context.Background(), key)
	if err == nil {
		return true
	}
	require.ErrorIs(t, err, blob.ErrNotFound)
	return false
}

func zipOfFiles(t *testing.T, files map[string]string) (io.Reader, int64) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, _ = w.Write([]byte(body))
	}
	require.NoError(t, zw.Close())
	return bytes.NewReader(buf.Bytes()), int64(buf.Len())
}

func TestReceiveRefusesAHashMismatch(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "mismatch", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"big.bin": byHash("big")})
	err := e.svc.Receive(context.Background(), e.user, res.Deploy.ID, "big.bin", strings.NewReader("bog"), 3)
	require.ErrorIs(t, err, ErrHashMismatch)
	require.Contains(t, err.Error(), "big.bin")
	require.False(t, e.has(t, ObjectKey(drop.ID, res.Deploy.ID, "big.bin")), "nothing is stored")
	err = e.svc.Receive(context.Background(), e.user, res.Deploy.ID, "big.bin", strings.NewReader("bigger"), 6)
	require.ErrorIs(t, err, ErrHashMismatch, "a size other than declared")
	e.send(t, res, "big.bin", "big")
}

func TestReceiveRefusesAPathThatIsNotNeeded(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "notneeded", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"big.bin": byHash("big")})
	err := e.svc.Receive(context.Background(), e.user, res.Deploy.ID, "index.html", strings.NewReader("page"), 4)
	require.ErrorIs(t, err, ErrNotNeeded)
}

func TestReceiveZipTakesOnlyNeededPaths(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "zipsend", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"a.bin": byHash("aa"), "media/b.bin": byHash("bb")})
	body, n := zipOfFiles(t, map[string]string{"a.bin": "aa", "media/b.bin": "bb", "extra.bin": "x"})
	require.ErrorIs(t, e.svc.ReceiveZip(context.Background(), e.user, res.Deploy.ID, body, n), ErrNotNeeded)
	body, n = zipOfFiles(t, map[string]string{"a.bin": "aa", "media/b.bin": "bb"})
	require.NoError(t, e.svc.ReceiveZip(context.Background(), e.user, res.Deploy.ID, body, n))
	require.True(t, e.has(t, ObjectKey(drop.ID, res.Deploy.ID, "media/b.bin")))
}

func TestCommitCopiesUnchangedFilesAndFinishesAsADraft(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "copies", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": inline("page 2"), "new.bin": byHash("nn"), "old.css": removed})
	e.send(t, res, "new.bin", "nn")
	d := e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)
	require.Equal(t, 2, d.Version)
	require.Equal(t, v1.ID, *d.BaseID)

	got := e.manifest(t, drop.ID, d.ID)
	zipped := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "page 2"}, zfile{name: "data.js", body: "d1"},
		zfile{name: "chart.js", body: "c1"}, zfile{name: "new.bin", body: "nn"})
	require.Equal(t, e.manifest(t, drop.ID, zipped.ID).Files, got.Files, "the same files, hashes and content types as a zip of them")
	for p := range got.Files {
		require.True(t, e.has(t, ObjectKey(drop.ID, d.ID, p)), p)
	}
}

func TestCommitGivesTheSameInspectionAsAZip(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
	}{
		{"titled", map[string]string{"index.html": "<title>Hello</title><meta name=description content=Hi>", "a/b.svg": "<svg/>"}},
		{"no index", map[string]string{"page.html": "<p>x</p>", "data": "\x89PNG\r\n\x1a\n...."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, 4)
			body, n := zipOfFiles(t, c.files)
			zres, err := e.svc.Create(context.Background(), Request{Type: store.TypeSite, Principal: e.user, Slug: "z", Source: "api", Body: body, ContentLength: n})
			require.NoError(t, err)
			e.svc.Wait()
			changes := map[string]PlanChange{}
			for p, b := range c.files {
				changes[p] = inline(b)
			}
			pres, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Slug: "p", Type: store.TypeSite, Source: "cli", Changes: changes})
			require.NoError(t, err)
			d := e.commit(t, pres)
			require.Equal(t, store.DeployLive, d.Status, d.Error)
			zm, pm := e.manifest(t, zres.Drop.ID, zres.Deploy.ID), e.manifest(t, pres.Drop.ID, d.ID)
			require.Equal(t, zm.Files, pm.Files)
			require.Equal(t, zm.Warnings, pm.Warnings)
			require.Equal(t, zm.Title, pm.Title)
			require.Equal(t, zm.Description, pm.Description)
		})
	}
	t.Run("a refused queries file", func(t *testing.T) {
		e := newEnv(t, 4)
		files := map[string]string{"index.html": "x", "_dropshelf/queries.yaml": "q"}
		body, n := zipOfFiles(t, files)
		_, zerr := e.svc.Create(context.Background(), Request{Type: store.TypeSite, Principal: e.user, Slug: "z", Source: "api", Body: body, ContentLength: n})
		var ve *ValidationError
		require.ErrorAs(t, zerr, &ve)
		pres, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Slug: "p", Type: store.TypeSite,
			Changes: map[string]PlanChange{"index.html": inline("x"), "_dropshelf/queries.yaml": inline("q")}})
		require.NoError(t, err)
		d := e.commit(t, pres)
		require.Equal(t, store.DeployFailed, d.Status)
		require.Equal(t, ve.Msg, d.Error)
		_, err = e.st.Drops().GetBySlug(context.Background(), "p")
		require.ErrorIs(t, err, store.ErrNotFound, "a new drop whose first version failed frees its name")
	})
}

func TestCommitWithPublishGoesLiveWhenAllowed(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "golive", site...)
	yes := true
	res, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID, Publish: &yes, Changes: map[string]PlanChange{"index.html": inline("v2")}})
	require.NoError(t, err)
	d := e.commit(t, res)
	require.Equal(t, store.DeployLive, d.Status, d.Error)
	cur, err := e.st.Drops().Get(context.Background(), drop.ID)
	require.NoError(t, err)
	require.Equal(t, d.ID, *cur.CurrentDeployID)
}

func TestCommitWithPublishIsKeptAsADraftWhenLiveMoved(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "held", site...)
	yes := true
	res, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID, Publish: &yes, Changes: map[string]PlanChange{"index.html": inline("mine")}})
	require.NoError(t, err)
	theirs := e.on(t, drop, v1.ID, false, zfile{name: "index.html", body: "theirs"})
	d := e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)
	require.Equal(t, theirs.ID, *d.HeldBy)
}

func TestCommitWaitsForThePendingSlot(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "slot", site...)
	hold := func() *store.Deploy {
		lease := e.now.Add(time.Hour)
		p := &store.Deploy{ID: ulid.Make().String(), DropID: drop.ID, Status: store.DeployPending, Source: "api", CreatedBy: e.user.UserID, CreatedAt: e.now, LeaseUntil: &lease}
		require.NoError(t, e.st.Deploys().Create(ctx, p))
		return p
	}
	release := func(p *store.Deploy) {
		fin := e.now
		p.Status, p.FinishedAt, p.LeaseUntil, p.Error = store.DeployFailed, &fin, nil, "released"
		require.NoError(t, e.st.Deploys().Update(ctx, p))
	}

	held := hold()
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": inline("waited")})
	go func() { time.Sleep(2 * time.Second); release(held) }()
	d := e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)

	e.svc.PendingWait = 500 * time.Millisecond
	held = hold()
	res = e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": inline("gave up")})
	_, err := e.svc.Commit(ctx, e.user, res.Deploy.ID)
	require.ErrorIs(t, err, ErrPending)
	still, _ := e.stored(t, res.Deploy.ID)
	require.Equal(t, store.DeployPlanned, still.Status, "a commit that could not take the slot leaves the plan open")
	release(held)
}

func TestCommitAnswersNeedWhenACopySourceWasPruned(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "pruning", site...)
	draft := e.on(t, drop, v1.ID, true, append(site, zfile{name: "big.bin", body: "big"})...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"big.bin": byHash("big")})
	require.Empty(t, res.Need, "the writer's draft holds big.bin")

	// The draft is pruned before the commit: big.bin must now be sent.
	at := e.now
	draft.PurgedAt = &at
	require.NoError(t, e.st.Deploys().Update(ctx, draft))
	_, err := e.svc.Commit(ctx, e.user, res.Deploy.ID)
	var need *NeedError
	require.ErrorAs(t, err, &need)
	require.Equal(t, []string{"big.bin"}, need.Paths)
	e.send(t, res, "big.bin", "big")

	// A source whose objects vanish once the run has started puts the plan back, open, with the path
	// to send.
	require.NoError(t, e.blob.Delete(ctx, []string{ObjectKey(drop.ID, v1.ID, "data.js")}))
	_, err = e.svc.Commit(ctx, e.user, res.Deploy.ID)
	require.NoError(t, err)
	e.svc.Wait()
	d, sp := e.stored(t, res.Deploy.ID)
	require.Equal(t, store.DeployPlanned, d.Status, d.Error)
	require.Equal(t, []string{"big.bin", "data.js"}, sp.Need, "need is every path its writer sends; big.bin arrived already")
	e.send(t, res, "data.js", "d1")
	d = e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)
}

func TestCommitWithoutNeededFilesAnswersNeed(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "unsent", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"big.bin": byHash("big"), "b.bin": byHash("b")})
	e.send(t, res, "b.bin", "b")
	_, err := e.svc.Commit(context.Background(), e.user, res.Deploy.ID)
	var need *NeedError
	require.ErrorAs(t, err, &need)
	require.Equal(t, []string{"big.bin"}, need.Paths)
}

func TestAbandonRemovesThePlansObjects(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "abandon", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": inline("never")})
	require.NoError(t, e.svc.Abandon(ctx, e.user, res.Deploy.ID))
	require.False(t, e.has(t, ObjectKey(drop.ID, res.Deploy.ID, "index.html")))
	d, err := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, d.Status)
	_, err = e.svc.Commit(ctx, e.user, res.Deploy.ID)
	require.ErrorIs(t, err, ErrNotPlanned)

	fresh, err := e.svc.Plan(ctx, PlanRequest{Principal: e.user, Slug: "abandoned", Type: store.TypeSite, Changes: map[string]PlanChange{"index.html": inline("x")}})
	require.NoError(t, err)
	require.NoError(t, e.svc.Abandon(ctx, e.user, fresh.Deploy.ID))
	_, err = e.st.Drops().GetBySlug(ctx, "abandoned")
	require.ErrorIs(t, err, store.ErrNotFound, "an abandoned first plan frees its drop's name")
}

func TestOnlyTheAuthorMaySendAndCommit(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "author", site...)
	editor := member(t, e, "editor@example.com")
	require.NoError(t, e.st.Grants().Add(ctx, &store.Grant{DropID: drop.ID, Email: editor.Email, Role: store.RoleEditor, AddedBy: e.user.UserID, AddedAt: e.now}))
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"big.bin": byHash("big")})
	require.ErrorIs(t, e.svc.Receive(ctx, editor, res.Deploy.ID, "big.bin", strings.NewReader("big"), 3), ErrForbidden)
	_, err := e.svc.Commit(ctx, editor, res.Deploy.ID)
	require.ErrorIs(t, err, ErrForbidden)
	stranger := member(t, e, "stranger@example.com")
	require.ErrorIs(t, e.svc.Abandon(ctx, stranger, res.Deploy.ID), ErrForbidden)
	require.NoError(t, e.svc.Abandon(ctx, editor, res.Deploy.ID), "an editor may abandon someone's plan")
}

// receiveStatusStore isolates the read after Put, so the outcome matrix also guards against loading
// the full plan for every file in a zip.
type receiveStatusStore struct {
	store.Store
	repo *receiveStatusRepo
}

func (s *receiveStatusStore) Deploys() store.DeployRepo { return s.repo }

type receiveStatusRepo struct {
	store.DeployRepo
	status         store.DeployStatus
	err            error
	gets, statuses int
}

func (r *receiveStatusRepo) Get(context.Context, string) (*store.Deploy, error) {
	r.gets++
	return &store.Deploy{Status: r.status}, r.err
}

func (r *receiveStatusRepo) StatusOf(context.Context, string) (store.DeployStatus, error) {
	r.statuses++
	return r.status, r.err
}

func TestReceiveChecksOnlyStatusAfterStoring(t *testing.T) {
	unavailable := errors.New("database unavailable")
	for _, tc := range []struct {
		name             string
		status           store.DeployStatus
		readErr, wantErr error
		kept             bool
	}{
		{"planned", store.DeployPlanned, nil, nil, true},
		{"pending", store.DeployPending, nil, nil, true},
		{"live", store.DeployLive, nil, ErrNotPlanned, true},
		{"ready", store.DeployReady, nil, ErrNotPlanned, true},
		{"superseded", store.DeploySuperseded, nil, ErrNotPlanned, true},
		{"failed", store.DeployFailed, nil, ErrNotPlanned, false},
		{"missing", "", store.ErrNotFound, ErrNotPlanned, false},
		{"unavailable", "", unavailable, unavailable, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			objects, err := fs.New(t.TempDir())
			require.NoError(t, err)
			repo := &receiveStatusRepo{status: tc.status, err: tc.readErr}
			s := &Service{Store: &receiveStatusStore{repo: repo}, Blob: objects, SpoolDir: t.TempDir()}
			d := &store.Deploy{ID: "version", DropID: "drop"}
			err = s.receive(ctx, d, FileEntry{SHA256: sum("bytes"), Size: 5}, "file.bin", strings.NewReader("bytes"), 5)
			require.ErrorIs(t, err, tc.wantErr)
			require.Zero(t, repo.gets)
			require.Equal(t, 1, repo.statuses)
			_, err = objects.Head(ctx, ObjectKey(d.DropID, d.ID, "file.bin"))
			if tc.kept {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, blob.ErrNotFound)
			}
		})
	}
}

func TestCommittedAndAbandonedPlansAreDiscarded(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	res, err := e.svc.Plan(ctx, PlanRequest{Principal: e.user, Slug: "finished-plan", Type: store.TypeSite,
		Changes: map[string]PlanChange{"index.html": byHash("page")}})
	require.NoError(t, err)
	e.send(t, res, "index.html", "page")
	d := e.commit(t, res)
	require.Equal(t, store.DeployLive, d.Status, d.Error)
	require.Nil(t, d.Plan)
	draft := e.commit(t, e.plan(t, res.Drop, d.ID, map[string]PlanChange{"index.html": inline("draft")}))
	require.Equal(t, store.DeployReady, draft.Status, draft.Error)
	require.Nil(t, draft.Plan)
	abandoned := e.plan(t, res.Drop, d.ID, map[string]PlanChange{"index.html": inline("abandoned")})
	require.NoError(t, e.svc.Abandon(ctx, e.user, abandoned.Deploy.ID))
	got, err := e.st.Deploys().Get(ctx, abandoned.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, got.Status)
	require.Nil(t, got.Plan)
}

func TestReceiveStatusReadPreservesLifecycleHooks(t *testing.T) {
	ctx := context.Background()
	objects, err := fs.New(t.TempDir())
	require.NoError(t, err)
	repo := &receiveStatusRepo{status: store.DeployPlanned}
	observed := false
	st := lifecycletest.Wrap(&receiveStatusStore{repo: repo}, lifecycletest.Hooks{
		BeforeDeployGet: func() { repo.status = store.DeployFailed },
		AfterDeployGet: func(d *store.Deploy) {
			require.Equal(t, store.DeployFailed, d.Status)
			observed = true
		},
	})
	s := &Service{Store: st, Blob: objects, SpoolDir: t.TempDir()}
	d := &store.Deploy{ID: "version", DropID: "drop"}
	require.ErrorIs(t, s.receive(ctx, d, FileEntry{SHA256: sum("bytes"), Size: 5},
		"file.bin", strings.NewReader("bytes"), 5), ErrNotPlanned)
	require.True(t, observed, "the read still exposes the interleaving to both hooks")
	_, err = objects.Head(ctx, ObjectKey(d.DropID, d.ID, "file.bin"))
	require.ErrorIs(t, err, blob.ErrNotFound)
}
