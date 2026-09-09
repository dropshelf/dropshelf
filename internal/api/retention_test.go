package api

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/store"
)

// heldBlob is an object store whose Put waits until the test lets it through. Holding a deploy there
// holds it exactly where a real one spends its time, between the pending row a request answers 202
// with and the flip that points the site at it, and it holds it for as long as a test needs rather
// than for as long as a sleep guesses. Nothing else about the deploy is changed: the same uploader
// writes the same objects through the same flip once the hold is released.
type heldBlob struct {
	blob.Store
	mu   sync.Mutex
	hold chan struct{}
}

// holdPuts blocks every Put from now on and returns the release. Calling the release lets the held
// deploy finish; f.svc.Wait then waits for its flip to commit.
func (h *heldBlob) holdPuts() (release func()) {
	c := make(chan struct{})
	h.mu.Lock()
	h.hold = c
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		if h.hold == c {
			h.hold = nil
		}
		h.mu.Unlock()
		close(c)
	}
}

func (h *heldBlob) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) error {
	h.mu.Lock()
	hold := h.hold
	h.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return h.Store.Put(ctx, key, r, size, opts)
}

// hookStore fires a callback the first time a handler reads a site by slug. That read is where
// patchSite obtains the row it then writes, and it is outside any transaction, so it is the one
// place a test can commit the concurrent deploy that makes the row stale. Everything else, Tx
// included, delegates to the real store, so the deploy the callback drives goes through production
// code and the write under test is the real one.
type hookStore struct {
	store.Store
	afterGetBySlug func()
}

func (h *hookStore) Sites() store.SiteRepo {
	return &hookSites{SiteRepo: h.Store.Sites(), after: h.afterGetBySlug}
}

type hookSites struct {
	store.SiteRepo
	after func()
}

func (h *hookSites) GetBySlug(ctx context.Context, slug string) (*store.Site, error) {
	out, err := h.SiteRepo.GetBySlug(ctx, slug)
	if h.after != nil {
		h.after()
	}
	return out, err
}

func once(fn func()) func() {
	var o sync.Once
	return func() { o.Do(fn) }
}

// interleave rebuilds the handler over a store that runs fn once, right after a handler has read a
// site by slug. The deploy service keeps the unwrapped store, so what fn drives is production.
func (f *fixture) interleave(fn func()) {
	deps := f.deps
	deps.Store = &hookStore{Store: f.st, afterGetBySlug: once(fn)}
	f.h = New(deps)
}

// TestARetentionChangeNeverWritesTheDeployPointer is the lost update behind this branch's serving
// argument. A retention change reads the site row over the network's latency and then writes it
// back; a deploy flipping in that gap is overwritten by what the read carried, because the write
// went through a whole-row Update guarded by nothing but "the row is live".
//
// Both halves are demonstrated, because they are different faults:
//
//   - The pointer goes to null on a site whose deploy is live. Every replica then re-reads a row
//     that says nothing is serving, and the site host answers a 503 holding page that refreshes
//     itself forever, on a site that has been published. It is also the state the serving path's
//     read ordering was justified by being impossible.
//   - The pointer goes back to a superseded deploy. The site serves objects the reaper purges once
//     the supersede grace elapses, so this one loses the site rather than the wording.
//
// The invariant that makes both unreachable is that the retention change does not carry the column
// at all: it writes its own two fields by id through SetRetention, which is what these assert.
func TestARetentionChangeNeverWritesTheDeployPointer(t *testing.T) {
	t.Run("a first deploy that goes live while the change is in flight", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		release := f.bl.holdPuts()
		rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites?slug=raced&retention=30d", user: "alice",
			body: zipOf(t, map[string]string{"index.html": "<h1>live</h1>"}), contentType: "application/zip"})
		require.Equal(t, 202, rr.Code, rr.Body.String())
		deployID := out["deploy"].(map[string]any)["id"].(string)

		pending, err := f.st.Sites().GetBySlug(ctx, "raced")
		require.NoError(t, err)
		require.Nil(t, pending.CurrentDeployID, "the first deploy is still uploading, so nothing is serving yet")

		// The real sequence: the flip commits between the row the retention change reads and the write
		// it makes. Driven by the deploy service rather than posed in the store.
		f.interleave(func() {
			release()
			f.svc.Wait()
		})
		rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/sites/raced", user: "alice", body: `{"retention":"pinned"}`})
		require.Equal(t, 200, rr.Code, rr.Body.String())

		dep, err := f.st.Deploys().Get(ctx, deployID)
		require.NoError(t, err)
		require.Equal(t, store.DeployLive, dep.Status, "the deploy this test is about did go live")

		after, err := f.st.Sites().Get(ctx, pending.ID)
		require.NoError(t, err)
		require.NotNil(t, after.CurrentDeployID,
			"the retention change wrote the flip's deploy pointer back to null: the site is live and every replica says nothing was published")
		require.Equal(t, deployID, *after.CurrentDeployID)
		require.Nil(t, after.RetentionDays, "and the retention change itself landed: the row is pinned")
		require.Nil(t, after.ExpiresAt)

		// The answer the client gets describes the row as it now stands rather than the copy the
		// request read before the flip, so a client that changes retention during its first deploy is
		// not told the site has nothing serving.
		require.NotNil(t, out["currentDeploy"], "the response reports the deploy that is serving")
		require.Equal(t, deployID, out["currentDeploy"].(map[string]any)["id"])
	})

	t.Run("a redeploy that supersedes while the change is in flight", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		first := f.deploySite(t, "alice", "swapped")

		release := f.bl.holdPuts()
		rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites/swapped/deploys", user: "alice",
			body: zipOf(t, map[string]string{"index.html": "<h1>second</h1>"}), contentType: "application/zip"})
		require.Equal(t, 202, rr.Code, rr.Body.String())
		second := out["deploy"].(map[string]any)["id"].(string)

		f.interleave(func() {
			release()
			f.svc.Wait()
		})
		rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/sites/swapped", user: "alice", body: `{"retention":"pinned"}`})
		require.Equal(t, 200, rr.Code, rr.Body.String())

		site, err := f.st.Sites().GetBySlug(ctx, "swapped")
		require.NoError(t, err)
		require.NotNil(t, site.CurrentDeployID)
		require.Equal(t, second, *site.CurrentDeployID,
			"the retention change put the site back on the deploy the redeploy superseded")
		require.Nil(t, site.RetentionDays, "and the retention change itself landed")
		require.Equal(t, second, out["currentDeploy"].(map[string]any)["id"], "the response names the deploy that is serving")

		// Why the assertion above is a lost site and not a stale field. The superseded deploy the row
		// was written back to is on the reaper's purge list from the moment its grace elapses, and the
		// purge empties the prefix the site would have been serving from.
		old, err := f.st.Deploys().Get(ctx, first)
		require.NoError(t, err)
		require.Equal(t, store.DeploySuperseded, old.Status)
		graced := f.now.Add(time.Hour)
		claimed, err := f.st.Deploys().ClaimUnpurged(ctx, store.DeploySuperseded, graced, graced, graced.Add(time.Minute), 10)
		require.NoError(t, err)
		require.Len(t, claimed, 1)
		require.Equal(t, first, claimed[0].ID, "the reaper purges the objects of the superseded deploy")
	})
}
