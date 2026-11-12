package deploy

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Fixes from the review of Tasks 13 and 14.

func TestAHashAKeptVersionHoldsKeepsItsOwnSize(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "sizes", append(site, zfile{name: "big.bin", body: "a hundred bytes, say"})...)
	_, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID,
		Changes: map[string]PlanChange{"copy.bin": {SHA256: sum("a hundred bytes, say"), Size: 1}}})
	require.ErrorIs(t, err, ErrHashMismatch, "a declared size that is not the held file's")
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"copy.bin": byHash("a hundred bytes, say")})
	d := e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)
	require.Equal(t, int64(len("a hundred bytes, say")), e.manifest(t, drop.ID, d.ID).Files["copy.bin"].Size)
}

func TestAPublishingCommitReservesItsBytesWhileItRuns(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "reserve", site...)
	yes := true
	res, err := e.svc.Plan(ctx, PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID, Publish: &yes, Changes: map[string]PlanChange{"index.html": inline("bigger page")}})
	require.NoError(t, err)
	release := e.blob.Hold("manifest.json")
	_, err = e.svc.Commit(ctx, e.user, res.Deploy.ID)
	require.NoError(t, err)
	require.NoError(t, e.blob.Arrived(ctx))
	d, err := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployPending, d.Status)
	require.Equal(t, int64(len("bigger page")+len("d1")+len("o")+len("c1")), d.ReservedBytes)
	release()
	e.svc.Wait()
}

func TestAnEmptyFileWithNoExtensionIsCopied(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "empty", append(site, zfile{name: "LICENSE", body: ""}, zfile{name: ".nojekyll", body: ""})...)
	d := e.commit(t, e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": inline("v2")}))
	require.Equal(t, store.DeployReady, d.Status, d.Error)
}

func TestClosingAPlanThatCreatedItsDropSparesAnotherWritersPlan(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	first, err := e.svc.Plan(ctx, PlanRequest{Principal: e.user, Slug: "shared", Type: store.TypeSite, Changes: map[string]PlanChange{"index.html": inline("one")}})
	require.NoError(t, err)
	drop, err := e.st.Drops().Get(ctx, first.Drop.ID)
	require.NoError(t, err)
	second := e.plan(t, drop, "", map[string]PlanChange{"index.html": inline("two")})
	require.NoError(t, e.svc.Abandon(ctx, e.user, first.Deploy.ID))
	got, err := e.st.Drops().Get(ctx, drop.ID)
	require.NoError(t, err)
	require.Nil(t, got.DeletedAt, "another plan on the drop is still open")
	d := e.commit(t, second)
	require.Equal(t, store.DeployReady, d.Status, d.Error)

	// The last plan of a drop that never had a version frees it, whichever plan created it.
	other, err := e.svc.Plan(ctx, PlanRequest{Principal: e.user, Slug: "lonely", Type: store.TypeSite, Changes: map[string]PlanChange{"index.html": inline("one")}})
	require.NoError(t, err)
	od, _ := e.st.Drops().Get(ctx, other.Drop.ID)
	later := e.plan(t, od, "", map[string]PlanChange{"index.html": inline("two")})
	require.NoError(t, e.svc.Abandon(ctx, e.user, other.Deploy.ID))
	require.NoError(t, e.svc.Abandon(ctx, e.user, later.Deploy.ID))
	_, err = e.st.Drops().GetBySlug(ctx, "lonely")
	require.ErrorIs(t, err, store.ErrNotFound)
}

func TestASendThatLandsAfterItsPlanClosedLeavesNothing(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "late", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"big.bin": byHash("big")})
	release := e.blob.Hold("big.bin")
	done := make(chan error, 1)
	go func() { done <- e.svc.Receive(ctx, e.user, res.Deploy.ID, "big.bin", strings.NewReader("big"), 3) }()
	require.NoError(t, e.blob.Arrived(ctx))
	require.NoError(t, e.svc.Abandon(ctx, e.user, res.Deploy.ID))
	release()
	require.ErrorIs(t, <-done, ErrNotPlanned)
	require.False(t, e.has(t, ObjectKey(drop.ID, res.Deploy.ID, "big.bin")))
}

func TestAReopenedPlanGetsAFreshDeadline(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	e.svc.Now = func() time.Time { return e.now }
	drop, v1 := e.liveDrop(t, "deadline", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": inline("v2")})
	e.now = e.now.Add(9 * time.Minute)
	require.NoError(t, e.blob.Delete(ctx, []string{ObjectKey(drop.ID, v1.ID, "data.js")}))
	_, err := e.svc.Commit(ctx, e.user, res.Deploy.ID)
	require.NoError(t, err)
	e.svc.Wait()
	e.now = e.now.Add(5 * time.Minute) // past the plan's first ten minutes, inside the reopened ones
	got, err := e.st.Deploys().ClaimExpiredPlans(ctx, e.now, e.now.Add(time.Minute), 10)
	require.NoError(t, err)
	require.Empty(t, got)
	e.send(t, res, "data.js", "d1")
}

func TestAWriterWhoLostEditAccessCannotSendOrCommit(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "revoked", site...)
	editor := member(t, e, "ed@example.com")
	require.NoError(t, e.st.Grants().Add(ctx, &store.Grant{DropID: drop.ID, Email: editor.Email, Role: store.RoleEditor, AddedBy: e.user.UserID, AddedAt: e.now}))
	res, err := e.svc.Plan(ctx, PlanRequest{Principal: editor, Drop: drop, Base: v1.ID, Changes: map[string]PlanChange{"big.bin": byHash("big")}})
	require.NoError(t, err)
	require.NoError(t, e.st.Grants().Remove(ctx, drop.ID, editor.Email))
	require.ErrorIs(t, e.svc.Receive(ctx, editor, res.Deploy.ID, "big.bin", strings.NewReader("big"), 3), ErrForbidden)
	_, err = e.svc.Commit(ctx, editor, res.Deploy.ID)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestReceiveZipRefusesADuplicateAndSkipsWhatAZipLeavesOut(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "dupes", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"a.bin": byHash("aa")})
	body, n := zipBody(t, zfile{name: "a.bin", body: "aa"}, zfile{name: "a.bin", body: "aa"})
	var ve *ValidationError
	require.ErrorAs(t, e.svc.ReceiveZip(ctx, e.user, res.Deploy.ID, body, n), &ve)
	body, n = zipBody(t, zfile{name: "a.bin", body: "aa"}, zfile{name: "__MACOSX/._a.bin", body: "x"}, zfile{name: ".DS_Store", body: "x"})
	require.NoError(t, e.svc.ReceiveZip(ctx, e.user, res.Deploy.ID, body, n))
}

// From the review of Tasks 15 and 16.

func TestALateDuplicateSendLeavesTheFinishedVersionWhole(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "duplicate", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"big.bin": byHash("big")})
	planned, sp := e.stored(t, res.Deploy.ID)
	e.send(t, res, "big.bin", "big")
	d := e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)
	// A first send that stalled lands only now, after a retry made the version.
	err := e.svc.receive(ctx, planned, sp.Files["big.bin"], "big.bin", strings.NewReader("big"), 3)
	require.ErrorIs(t, err, ErrNotPlanned)
	require.True(t, e.has(t, ObjectKey(drop.ID, d.ID, "big.bin")), "the finished version keeps its file")
}

func TestAPlanOfADropTheCallerMayNotSeeIsUnknown(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "hidden", site...)
	require.NoError(t, e.st.Drops().SetVisibility(ctx, drop.ID, store.VisibilityRestricted, e.now))
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"big.bin": byHash("big")})
	stranger := member(t, e, "outsider@example.com")
	require.ErrorIs(t, e.svc.Receive(ctx, stranger, res.Deploy.ID, "big.bin", strings.NewReader("big"), 3), store.ErrNotFound)
	_, err := e.svc.Commit(ctx, stranger, res.Deploy.ID)
	require.ErrorIs(t, err, store.ErrNotFound)
	require.ErrorIs(t, e.svc.Abandon(ctx, stranger, res.Deploy.ID), store.ErrNotFound)
	require.ErrorIs(t, e.svc.Abandon(ctx, stranger, v1.ID), store.ErrNotFound, "a finished version of a hidden drop is as unknown as a plan")
}
