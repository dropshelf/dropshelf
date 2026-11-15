package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Planning a version from the files that changed (design 2026-11-11 section 6.3).

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// inline is a change given with its bytes.
func inline(s string) PlanChange { return PlanChange{Content: []byte(s)} }

// byHash is a change given by its hash and size, its bytes to be sent later.
func byHash(s string) PlanChange { return PlanChange{SHA256: sum(s), Size: int64(len(s))} }

var removed = PlanChange{Remove: true}

func (e *env) plan(t *testing.T, drop *store.Drop, base string, changes map[string]PlanChange) *PlanResult {
	t.Helper()
	res, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: base, Source: "cli", Changes: changes})
	require.NoError(t, err)
	return res
}

// stored reads a planned deploy's stored plan.
func (e *env) stored(t *testing.T, id string) (*store.Deploy, storedPlan) {
	t.Helper()
	d, err := e.st.Deploys().Get(context.Background(), id)
	require.NoError(t, err)
	var p storedPlan
	require.NoError(t, json.Unmarshal(d.Plan, &p))
	return d, p
}

func targetPaths(p storedPlan) map[string]string {
	out := map[string]string{}
	for path, f := range p.Files {
		out[path] = f.SHA256
	}
	return out
}

func TestPlanBuildsTheTargetFromBaseAndChanges(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "target", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": inline("page 2"), "new.js": byHash("n")})
	require.False(t, res.Unchanged)
	require.Equal(t, e.now.Add(PlanTTL), res.ExpiresAt)
	d, p := e.stored(t, res.Deploy.ID)
	require.Equal(t, store.DeployPlanned, d.Status)
	require.Equal(t, 0, d.Version)
	require.Equal(t, v1.ID, *d.BaseID)
	require.False(t, d.PublishWanted, "a write to an existing drop makes a draft unless it asks")
	require.Equal(t, map[string]string{"index.html": sum("page 2"), "data.js": sum("d1"), "old.css": sum("o"), "chart.js": sum("c1"), "new.js": sum("n")}, targetPaths(p))
	require.Equal(t, []string{"new.js"}, res.Need)
}

func TestPlanRemovesAPathSetToRemove(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "remove", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"old.css": removed})
	_, p := e.stored(t, res.Deploy.ID)
	require.NotContains(t, p.Files, "old.css")
	require.Len(t, p.Files, 3)
	require.Empty(t, res.Need)
}

func TestPlanNeedsOnlyHashesNoKeptVersionHolds(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "needs", site...)
	// The writer's own earlier draft holds big.bin; another drop holds other.bin.
	e.on(t, drop, v1.ID, true, append(site, zfile{name: "big.bin", body: "big bytes"})...)
	e.liveDrop(t, "elsewhere", zfile{name: "index.html", body: "x"}, zfile{name: "other.bin", body: "other bytes"})
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"media/big.bin": byHash("big bytes"), "other.bin": byHash("other bytes")})
	require.Equal(t, []string{"other.bin"}, res.Need, "copies never cross drops")
}

func TestPlanStoresInlineContentAndChecksItsHash(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "inline", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": inline("<h1>two</h1>")})
	o, err := e.blob.Get(context.Background(), ObjectKey(drop.ID, res.Deploy.ID, "index.html"), blob.GetOptions{})
	require.NoError(t, err)
	body, _ := io.ReadAll(o.Body)
	_ = o.Body.Close()
	require.Equal(t, "<h1>two</h1>", string(body))
	require.Equal(t, "text/html; charset=utf-8", o.ContentType)

	bad := PlanChange{Content: []byte("one"), SHA256: sum("two")}
	_, err = e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID, Changes: map[string]PlanChange{"index.html": bad}})
	var ve *ValidationError
	require.ErrorAs(t, err, &ve)
	require.Contains(t, ve.Msg, "index.html")
}

func TestPlanRefusesInlineOverFiveMegabytes(t *testing.T) {
	e := newEnv(t, 4)
	e.svc.Limits.MaxFileBytes, e.svc.Limits.MaxTotalBytes = 10<<20, 20<<20
	drop, v1 := e.liveDrop(t, "toobig", site...)
	half := strings.Repeat("a", MaxInlineBytes/2+1)
	_, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID,
		Changes: map[string]PlanChange{"a.txt": inline(half), "b.txt": inline(half)}})
	require.ErrorIs(t, err, ErrInlineTooLarge)
}

func TestPlanThatChangesNothingMakesNoVersion(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "same", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": byHash("page"), "gone.css": removed})
	require.True(t, res.Unchanged)
	require.Nil(t, res.Deploy)
	all, err := e.st.Deploys().ListByDrop(context.Background(), drop.ID)
	require.NoError(t, err)
	require.Len(t, all, 1)
}

func TestPlanRequiresABaseOnceTheDropHasBeenLive(t *testing.T) {
	e := newEnv(t, 4)
	drop, _ := e.liveDrop(t, "nobase", site...)
	_, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Changes: map[string]PlanChange{"index.html": inline("x")}})
	require.ErrorIs(t, err, ErrBaseRequired)

	// A drop of drafts only takes a write with no base.
	body, n := zipBody(t, site...)
	draftOnly, err := e.svc.Create(context.Background(), Request{Type: store.TypeSite, Principal: e.user, Slug: "onlydrafts", Draft: true, Source: "api", Body: body, ContentLength: n})
	require.NoError(t, err)
	e.svc.Wait()
	d, err := e.st.Drops().Get(context.Background(), draftOnly.Drop.ID)
	require.NoError(t, err)
	_, err = e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: d, Changes: map[string]PlanChange{"index.html": inline("x")}})
	require.NoError(t, err)
}

func TestPlanOnAPrunedBaseAnswersBaseGone(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "pruned", site...)
	v2 := e.on(t, drop, v1.ID, false, zfile{name: "index.html", body: "v2"})
	old, err := e.st.Deploys().Get(context.Background(), v1.ID)
	require.NoError(t, err)
	at := e.now
	old.PurgedAt = &at
	require.NoError(t, e.st.Deploys().Update(context.Background(), old))
	_, err = e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID, Changes: map[string]PlanChange{"index.html": inline("x")}})
	require.ErrorIs(t, err, ErrBaseGone)
	_, err = e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v2.ID, Changes: map[string]PlanChange{"index.html": inline("x")}})
	require.NoError(t, err)
}

func TestPlanOnANewDropWritesTheDropAndThePlanTogether(t *testing.T) {
	e := newEnv(t, 4)
	res, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Slug: "fresh", Type: store.TypeSite, Source: "cli",
		Changes: map[string]PlanChange{"index.html": inline("<h1>hi</h1>"), "big.bin": byHash("big")}})
	require.NoError(t, err)
	require.Equal(t, "fresh", res.Drop.Slug)
	drop, err := e.st.Drops().GetBySlug(context.Background(), "fresh")
	require.NoError(t, err)
	require.Equal(t, res.Drop.ID, drop.ID)
	d, p := e.stored(t, res.Deploy.ID)
	require.Equal(t, store.DeployPlanned, d.Status)
	require.Nil(t, d.BaseID)
	require.True(t, d.PublishWanted, "the write that creates a drop goes live unless it says otherwise")
	require.Len(t, p.Files, 2)
	require.Equal(t, []string{"big.bin"}, res.Need)

	// A new drop is refused whole when its name is taken: no second drop, no plan.
	_, err = e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Slug: "fresh", Type: store.TypeSite, Changes: map[string]PlanChange{"index.html": inline("x")}})
	require.ErrorIs(t, err, ErrSlugTaken)
}

func TestPlanAppliesTheDeployLimitsToTheTarget(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "limits", site...)
	e.svc.Limits.MaxFiles = 4
	_, err := e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID, Changes: map[string]PlanChange{"five.js": inline("5")}})
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "the base's four files plus one is over the limit")
	e.svc.Limits.MaxFiles = 100
	_, err = e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID,
		Changes: map[string]PlanChange{"huge.bin": {SHA256: sum("x"), Size: e.svc.Limits.MaxFileBytes + 1}}})
	require.ErrorAs(t, err, &ve, "a declared size over the per-file limit")
	for _, bad := range []string{"../escape", "_dropshelf/manifest.json", "a//b", "/abs"} {
		_, err = e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID, Changes: map[string]PlanChange{bad: inline("x")}})
		require.ErrorAs(t, err, &ve, bad)
	}
	_, err = e.svc.Plan(context.Background(), PlanRequest{Principal: e.user, Drop: drop, Base: v1.ID, Changes: map[string]PlanChange{"x.bin": {SHA256: "nothex", Size: 1}}})
	require.ErrorAs(t, err, &ve, "a hash that is not 64 hex characters")
}

func TestAPlannedDeployBlocksNoPublishDeleteOrDeploy(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "unblocked", site...)
	e.plan(t, drop, v1.ID, map[string]PlanChange{"index.html": inline("planned")})
	d := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "zip"})
	require.Equal(t, store.DeployReady, d.Status, "a zip deploy runs beside an open plan")
	require.NoError(t, e.publishErr(t, drop, d.ID, false))
	cur, err := e.st.Drops().Get(ctx, drop.ID)
	require.NoError(t, err)
	require.NoError(t, e.svc.Delete(ctx, cur))
}

func TestOnlyAnEditorMayPlan(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "mine", site...)
	stranger := member(t, e, "stranger@example.com")
	_, err := e.svc.Plan(context.Background(), PlanRequest{Principal: stranger, Drop: drop, Base: v1.ID, Changes: map[string]PlanChange{"index.html": inline("x")}})
	require.True(t, errors.Is(err, ErrForbidden), "%v", err)
}

type manifestReads struct {
	blob.Store
	reads map[string]int
}

func (b *manifestReads) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	if strings.HasSuffix(key, "/manifest.json") {
		b.reads[key]++
	}
	return b.Store.Get(ctx, key, opts)
}

func TestPlanReadsKeptManifestsOnlyForHashChanges(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, base := e.liveDrop(t, "lazy-manifests", site...)
	older := e.on(t, drop, base.ID, true, append(site, zfile{name: "big.bin", body: "kept bytes"})...)
	newer := e.on(t, drop, base.ID, true, append(site, zfile{name: "big.bin", body: "kept bytes"})...)
	objects := &manifestReads{Store: e.svc.Blob}
	e.svc.Blob = objects
	for _, tc := range []struct {
		name    string
		changes map[string]PlanChange
	}{
		{"inline", map[string]PlanChange{"index.html": inline("updated")}},
		{"removal", map[string]PlanChange{"old.css": removed}},
		{"empty inline", map[string]PlanChange{"empty.txt": inline("")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			objects.reads = map[string]int{}
			e.plan(t, drop, base.ID, tc.changes)
			require.Equal(t, map[string]int{ManifestKey(drop.ID, base.ID): 1}, objects.reads,
				"only the base manifest is needed")
		})
	}
	objects.reads = map[string]int{}
	res := e.plan(t, drop, base.ID, map[string]PlanChange{
		"index.html": inline("mixed"), "copy.bin": byHash("kept bytes"), "missing.bin": byHash("new bytes"),
	})
	require.Equal(t, []string{"missing.bin"}, res.Need)
	_, sp := e.stored(t, res.Deploy.ID)
	require.Equal(t, newer.ID, sp.From["copy.bin"].Deploy, "the newest kept source still wins")
	require.Equal(t, map[string]int{ManifestKey(drop.ID, base.ID): 2,
		ManifestKey(drop.ID, older.ID): 1, ManifestKey(drop.ID, newer.ID): 1}, objects.reads,
		"multiple hash changes share one scan of kept versions")
	e.send(t, res, "missing.bin", "new bytes")
	d := e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)
	obj, err := e.blob.Get(ctx, ObjectKey(drop.ID, d.ID, "copy.bin"), blob.GetOptions{})
	require.NoError(t, err)
	body, err := io.ReadAll(obj.Body)
	require.NoError(t, obj.Body.Close())
	require.NoError(t, err)
	require.Equal(t, "kept bytes", string(body))
	_, err = e.svc.Plan(ctx, PlanRequest{Principal: e.user, Drop: drop, Base: base.ID,
		Changes: map[string]PlanChange{"index.html": inline("mixed"), "copy.bin": {SHA256: sum("kept bytes"), Size: 1}}})
	require.ErrorIs(t, err, ErrHashMismatch)
}
