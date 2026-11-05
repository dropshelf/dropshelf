package api

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// interleave rebuilds the handler over a store that runs fn once, right after a handler has read a
// drop by slug. That read is where patchDrop obtains the row it then writes, and it is outside any
// transaction, so it is the one place a test can commit the concurrent deploy that makes the row
// stale. The deploy service keeps the unwrapped store, so what fn drives is production.
func (f *fixture) interleave(fn func()) {
	deps := f.deps
	deps.Store = lifecycletest.Wrap(f.st, lifecycletest.Hooks{AfterDropGetBySlug: lifecycletest.Once(fn)})
	f.h = New(deps)
}

// TestARetentionChangeNeverWritesTheDeployPointer is the lost update behind this branch's serving
// argument. A retention change reads the drop row over the network's latency and then writes it
// back; a deploy flipping in that gap is overwritten by what the read carried, because the write
// went through a whole-row Update guarded by nothing but "the row is live".
//
// Both halves are demonstrated, because they are different faults:
//
//   - The pointer goes to null on a drop whose deploy is live. Every replica then re-reads a row
//     that says nothing is serving, and the drop host answers a 503 holding page that refreshes
//     itself forever, on a drop that has been published. It is also the state the serving path's
//     read ordering was justified by being impossible.
//   - The pointer goes back to a superseded deploy. The drop serves objects the reaper purges once
//     the supersede grace elapses, so this one loses the drop rather than the wording.
//
// The invariant that makes both unreachable is that the retention change does not carry the column
// at all: it writes its own two fields by id through SetRetention, which is what these assert.
func TestARetentionChangeNeverWritesTheDeployPointer(t *testing.T) {
	t.Run("a first deploy that goes live while the change is in flight", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		release := f.bl.Hold("")
		rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=raced&retention=30d", user: "alice",
			body: zipOf(t, map[string]string{"index.html": "<h1>live</h1>"}), contentType: "application/zip"})
		require.Equal(t, 202, rr.Code, rr.Body.String())
		deployID := out["deploy"].(map[string]any)["id"].(string)

		pending, err := f.st.Drops().GetBySlug(ctx, "raced")
		require.NoError(t, err)
		require.Nil(t, pending.CurrentDeployID, "the first deploy is still uploading, so nothing is serving yet")

		// The real sequence: the flip commits between the row the retention change reads and the write
		// it makes. Driven by the deploy service rather than posed in the store.
		f.interleave(func() {
			release()
			f.svc.Wait()
		})
		rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/drops/raced", user: "alice", body: `{"retention":"forever"}`})
		require.Equal(t, 200, rr.Code, rr.Body.String())

		dep, err := f.st.Deploys().Get(ctx, deployID)
		require.NoError(t, err)
		require.Equal(t, store.DeployLive, dep.Status, "the deploy this test is about did go live")

		after, err := f.st.Drops().Get(ctx, pending.ID)
		require.NoError(t, err)
		require.NotNil(t, after.CurrentDeployID,
			"the retention change wrote the flip's deploy pointer back to null: the drop is live and every replica says nothing was published")
		require.Equal(t, deployID, *after.CurrentDeployID)
		require.Nil(t, after.RetentionDays, "and the retention change itself landed: the row is kept forever")
		require.Nil(t, after.ExpiresAt)

		// The answer the client gets describes the row as it now stands rather than the copy the
		// request read before the flip, so a client that changes retention during its first deploy is
		// not told the drop has nothing serving.
		require.NotNil(t, out["currentDeploy"], "the response reports the deploy that is serving")
		require.Equal(t, deployID, out["currentDeploy"].(map[string]any)["id"])
	})

	t.Run("a redeploy that supersedes while the change is in flight", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		first := f.deployDrop(t, "alice", "swapped")

		release := f.bl.Hold("")
		rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/swapped/deploys", user: "alice",
			body: zipOf(t, map[string]string{"index.html": "<h1>second</h1>"}), contentType: "application/zip"})
		require.Equal(t, 202, rr.Code, rr.Body.String())
		second := out["deploy"].(map[string]any)["id"].(string)

		f.interleave(func() {
			release()
			f.svc.Wait()
		})
		rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/drops/swapped", user: "alice", body: `{"retention":"forever"}`})
		require.Equal(t, 200, rr.Code, rr.Body.String())

		drop, err := f.st.Drops().GetBySlug(ctx, "swapped")
		require.NoError(t, err)
		require.NotNil(t, drop.CurrentDeployID)
		require.Equal(t, second, *drop.CurrentDeployID,
			"the retention change put the drop back on the deploy the redeploy superseded")
		require.Nil(t, drop.RetentionDays, "and the retention change itself landed")
		require.Equal(t, second, out["currentDeploy"].(map[string]any)["id"], "the response names the deploy that is serving")

		// Why the assertion above is a lost drop and not a stale field. The superseded deploy the row
		// was written back to is on the reaper's purge list from the moment its grace elapses, and the
		// purge empties the prefix the drop would have been serving from.
		old, err := f.st.Deploys().Get(ctx, first)
		require.NoError(t, err)
		require.Equal(t, store.DeploySuperseded, old.Status)
		graced := f.now.Add(time.Hour)
		claimed, err := f.st.Deploys().ClaimUnpurged(ctx, []store.DeployStatus{store.DeploySuperseded}, graced, graced, graced.Add(time.Minute), 0, 10)
		require.NoError(t, err)
		require.Len(t, claimed, 1)
		require.Equal(t, first, claimed[0].ID, "the reaper purges the objects of the superseded deploy")
	})
}
