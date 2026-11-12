package serve

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/store"
)

// TestTheDropAddressAlwaysServesTheLiveVersion is the whole point of serving a version on its own
// host, and the defect that put it there. Previewing used to be a mode the drop's own address was
// put into: a manager who opened one version went on being served that version at the drop itself
// for an hour, for every path, while everyone else saw the live one. Nothing on screen said so, and
// the person it happened to was the person most likely to be checking whether a deploy had worked.
//
// So the claim is not that the preview ends promptly. It is that the drop's address cannot express a
// preview at all. Every kind of answer is asserted, because the old cookie hijacked all of them:
// pages, assets, a nested path, and the version's own 404.
func TestTheDropAddressAlwaysServesTheLiveVersion(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "always", map[string]string{
		"index.html": "live home", "docs/index.html": "live docs", "app.js": "live js", "404.html": "live 404"})
	old := &store.Deploy{ID: "D-always-old", DropID: f.drop.ID, Status: store.DeploySuperseded,
		Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.drop.ID, old.ID, map[string]string{
		"index.html": "old home", "docs/index.html": "old docs", "app.js": "old js", "404.html": "old 404"})

	// The manager looks at the older version, thoroughly, on its own host.
	for _, path := range []string{"/", "/docs/", "/app.js", "/nope"} {
		require.Contains(t, f.onVersion("GET", "always", old.Version, path, nil).Body.String(), "old",
			"the version's own host serves that version at %s", path)
	}

	// The drop's own address is untouched by any of it, in the same browser, immediately after.
	for _, c := range []struct{ path, want string }{
		{"/", "live home"}, {"/docs/", "live docs"}, {"/app.js", "live js"}, {"/nope", "live 404"},
	} {
		rr := f.get("GET", "always", c.path, nil)
		require.Equal(t, c.want, rr.Body.String(), "the drop's address serves the live version at %s", c.path)
		require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"), "and never claims to be a preview at %s", c.path)
	}
}

// TestVersionHostServesAKeptVersionToTheOwner is the ordinary case: a superseded version, still
// holding its objects, served to whoever manages the drop, marked as a preview and never stored.
func TestVersionHostServesAKeptVersionToTheOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "pv", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-old", DropID: f.drop.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.drop.ID, old.ID, map[string]string{"index.html": "old"})

	rr := f.onVersion("GET", "pv", old.Version, "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "old", rr.Body.String(), "the version named by the host is served")
	// The header keeps carrying the deploy id rather than the version: it is the machine-readable
	// handle every other route takes, and it is the same whichever way the address is spelled.
	require.Equal(t, "D-old", rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"), "a preview is never stored")
	require.Empty(t, rr.Result().Cookies(), "nothing is remembered in a cookie")

	require.Equal(t, "live", f.get("GET", "pv", "/", nil).Body.String(), "the drop's address is unaffected")
}

// TestVersionHostServesTheDropsOwnLiveVersion is the case previewable's live arm exists for. The
// versions table renders a preview link for every previewable row, the live one included, so the
// live row's link has to land on a working preview rather than the unknown-drop page.
func TestVersionHostServesTheDropsOwnLiveVersion(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "cur", map[string]string{"index.html": "the live one"})
	live := f.live
	old := &store.Deploy{ID: "D-cur-old", DropID: f.drop.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.drop.ID, old.ID, map[string]string{"index.html": "the old one"})

	require.Equal(t, "the old one", f.onVersion("GET", "cur", old.Version, "/", nil).Body.String())

	rr := f.onVersion("GET", "cur", live.Version, "/", nil)
	require.Equal(t, 200, rr.Code, "the live version is previewable")
	require.Equal(t, "the live one", rr.Body.String())
	require.Equal(t, live.ID, rr.Header().Get("X-Dropshelf-Preview"), "it came through the preview branch")
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))

	// Switching between the two is the same machinery in both directions, which is what proves the
	// host and not some cache decided each body.
	require.Equal(t, "the old one", f.onVersion("GET", "cur", old.Version, "/", nil).Body.String())
	require.Equal(t, "the live one", f.onVersion("GET", "cur", live.Version, "/", nil).Body.String())
}

// TestPreviewMarksEveryAnswerDrawnFromTheVersion covers the answers that are not a plain body. The
// directory redirect and the deploy's own 404 page both come out of the previewed manifest, so both
// say which version they came from and neither is stored, and a path that exists in one version and
// not in the other proves they really are the previewed manifest's answers.
func TestPreviewMarksEveryAnswerDrawnFromTheVersion(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "shape", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-shape-old", DropID: f.drop.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.drop.ID, old.ID, map[string]string{"index.html": "old", "docs/index.html": "old docs", "404.html": "old 404"})

	// The live version has no /docs at all, so the redirect is the previewed version's answer.
	require.Equal(t, 404, f.get("GET", "shape", "/docs", nil).Code)
	rr := f.onVersion("GET", "shape", old.Version, "/docs", nil)
	require.Equal(t, 302, rr.Code)
	require.Equal(t, "/docs/", rr.Header().Get("Location"), "host-relative, so it stays on the version's host")
	require.Equal(t, old.ID, rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))

	// The deploy's own 404 page is content too, so it carries both headers.
	rr = f.onVersion("GET", "shape", old.Version, "/nope", nil)
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "old 404", rr.Body.String())
	require.Equal(t, old.ID, rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))

	// A version with no 404.html of its own takes the branded path-miss page instead, which is the
	// other branch and the one that returns before the shared header block.
	bare := &store.Deploy{ID: "D-shape-bare", DropID: f.drop.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, bare))
	f.upload(t, f.drop.ID, bare.ID, map[string]string{"index.html": "bare"})
	require.Equal(t, "bare", f.onVersion("GET", "shape", bare.Version, "/", nil).Body.String(), "the preview is running")

	rr = f.onVersion("GET", "shape", bare.Version, "/nope", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "File not found on this drop", "the branded page, not a version's own 404")
	require.NotContains(t, rr.Body.String(), "old 404")
	require.Equal(t, bare.ID, rr.Header().Get("X-Dropshelf-Preview"))
}

// TestPreviewLeavesNothingBehindForTheNextVisitor is the cache half of the claim above. The two
// caches a served object passes through, the manifest cache and the object cache on disk, are keyed
// by deploy id and by object key, and an object key carries the deploy id. So a preview fills
// entries of its own rather than overwriting the live ones, and the anonymous visitor who arrives
// next sees the live version whichever order the two requests happen in. It is asserted both ways
// round, because a cache poisoned by a preview would show up in one order only.
func TestPreviewLeavesNothingBehindForTheNextVisitor(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "cold", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-cold-old", DropID: f.drop.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.drop.ID, old.ID, map[string]string{"index.html": "old"})

	// Cold caches, preview first.
	require.Equal(t, "old", f.onVersion("GET", "cold", old.Version, "/", nil).Body.String())
	rr := f.get("GET", "cold", "/", nil)
	require.Equal(t, "live", rr.Body.String(), "the preview did not become what the drop serves")
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))

	// And the other way round, over caches the live version has already filled.
	f.rebind(f.blob, 5<<20)
	require.Equal(t, "live", f.get("GET", "cold", "/", nil).Body.String())
	require.Equal(t, "old", f.onVersion("GET", "cold", old.Version, "/", nil).Body.String())
	require.Equal(t, "live", f.get("GET", "cold", "/", nil).Body.String())
}

// TestPreviewIsForManagersAndForThisDropOnly is the access rule the host now carries. A version's
// address is guessable, so it can carry no authority of its own: everything it refuses has to be
// refused the way an address that names nothing is, or the refusal itself says which versions exist.
func TestPreviewIsForManagersAndForThisDropOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"V"}, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	f.publish(t, "pm", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-pm-old", DropID: f.drop.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.drop.ID, old.ID, map[string]string{"index.html": "old"})

	// A visitor who is not a manager is told what an unknown address is told, and is never served
	// the version. The drop's own address still works for them, because seeing the drop is not what
	// they lack.
	rr := f.onVersion("GET", "pm", old.Version, "/", nil)
	require.Equal(t, 404, rr.Code)
	require.NotContains(t, rr.Body.String(), "old")
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "live", f.get("GET", "pm", "/", nil).Body.String())
	// Byte for byte what a number naming nothing gets, so a non-manager cannot tell a version that
	// exists from one that does not by the shape of the refusal.
	require.Equal(t, f.onVersion("GET", "pm", 99, "/", nil).Body.String(), rr.Body.String())
	// And which page that is, rather than only that the two agree. Both of those come from the same
	// line, so on their own they would go on agreeing with each other after that line was changed to
	// say the drop exists. The needle is the h1, which only the unknown-address arm of
	// templates/notfound.html writes; its <title> is shared with deleted, expired, failed and
	// unpublished, so pinning that would let four of those through.
	require.Contains(t, rr.Body.String(), "No drop at this address")

	// The same for an anonymous visitor, and for a signed-in visitor the store has never heard of.
	for _, who := range []string{"", "GHOST"} {
		f.visitor = asUser{who}
		f.rebind(f.blob, 5<<20)
		rr = f.onVersion("GET", "pm", old.Version, "/", nil)
		require.Equal(t, 404, rr.Code, "visitor %q", who)
		require.NotContains(t, rr.Body.String(), "old", "visitor %q", who)
	}

	// The manager's own answers from here down. A version this drop has never had is the page every
	// other refusal below has to match, so the refusals say nothing about which numbers exist.
	f.visitor = asUser{"U"}
	f.rebind(f.blob, 5<<20)
	absent := f.onVersion("GET", "pm", 99, "/", nil)
	require.Equal(t, 404, absent.Code)
	// Which page it is, not merely that the refusals below match it. absent comes from the same line
	// as the purged and pending refusals, so comparing them to it says only that one line is
	// consistent with itself: a line changed to name the drop, or to say which path was missing,
	// would leave every one of those comparisons passing. Pinning the page here pins all three,
	// since each of them is asserted equal to this body. The needle is the h1 rather than the
	// <title>, which five of the seven reasons share.
	require.Contains(t, absent.Body.String(), "No drop at this address")

	// Two drops, each with a version 1. A version number means nothing outside its drop, so what
	// keeps them apart is the scoped lookup rather than a refusal: there is no cross-site read left
	// to refuse. The foreign deploy needs objects of its own, because the point is no longer that it
	// is refused but that each host serves its own drop's deploy, and an empty one would pass either
	// way.
	other := &store.Drop{Type: store.TypeSite, ID: "S-other", Slug: "other", OwnerID: "U", CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Drops().Create(ctx, other))
	foreign := &store.Deploy{ID: "D-foreign", DropID: other.ID, Status: store.DeployLive, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, foreign))
	f.upload(t, other.ID, foreign.ID, map[string]string{"index.html": "other-live"})

	require.Equal(t, 1, foreign.Version, "the driver numbers each drop's deploys from one of its own")
	require.Equal(t, "live", f.onVersion("GET", "pm", 1, "/", nil).Body.String())
	require.Equal(t, "other-live", f.onVersion("GET", "other", foreign.Version, "/", nil).Body.String())

	// A purged version is not previewable either, and it stops being so the moment its objects go.
	require.Equal(t, "old", f.onVersion("GET", "pm", old.Version, "/", nil).Body.String(), "previewable a moment ago")
	purged := f.now
	old.PurgedAt = &purged
	require.NoError(t, f.st.Deploys().Update(ctx, old))
	rr = f.onVersion("GET", "pm", old.Version, "/", nil)
	require.Equal(t, 404, rr.Code)
	require.NotContains(t, rr.Body.String(), "old")
	require.Equal(t, absent.Body.String(), rr.Body.String(), "a purged version answers as one that never existed")

	// A pending deploy has no objects to look at, so it is not previewable either.
	lease := f.now.Add(time.Minute)
	pending := &store.Deploy{ID: "D-pm-pending", DropID: f.drop.ID, Status: store.DeployPending, Source: "api", CreatedBy: "U", CreatedAt: f.now, LeaseUntil: &lease}
	require.NoError(t, f.st.Deploys().Create(ctx, pending))
	rr = f.onVersion("GET", "pm", pending.Version, "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Equal(t, absent.Body.String(), rr.Body.String(), "so does one that has not finished")
}

// TestAVersionHostIsManagerOnlyWhateverTheDropSays is the access matrix the spec asks for, over
// every visibility and every kind of caller. A member who may read a public drop may not read its
// unpublished versions, and a status code alone does not establish the property that makes a
// guessable host safe: each refusal is compared byte for byte with the right baseline.
func TestAVersionHostIsManagerOnlyWhateverTheDropSays(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	const slug = "matrix"
	f.publish(t, slug, map[string]string{"index.html": "live"})
	kept := &store.Deploy{ID: "D-matrix-old", DropID: f.drop.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, kept))
	f.upload(t, f.drop.ID, kept.ID, map[string]string{"index.html": "old"})
	// An editor previews as the owner does; a viewer is a member with sight and no more (design
	// 2026-10-04 section 7.2).
	for _, u := range []struct{ id, email, role string }{{"E", "e@example.com", store.RoleEditor}, {"W", "w@example.com", store.RoleViewer}} {
		require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: u.id, Email: u.email, CreatedAt: f.now, LastLoginAt: f.now}))
		require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: u.email, Role: u.role, AddedBy: "U", AddedAt: f.now}))
	}

	// store.Visibility is not a type: the constants are untyped strings and Drop.Visibility is a
	// string, so the loop is over []string.
	for _, vis := range []string{store.VisibilityPublic, store.VisibilityRestricted} {
		require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, vis, f.now))
		f.drops.Invalidate(slug)
		for _, who := range []struct {
			name    string
			visitor VisitorAuth
			manager bool
		}{{"owner", asUser{"U"}, true}, {"editor", asUser{"E"}, true}, {"viewer", asUser{"W"}, false},
			{"member", asUser{"V"}, false}, {"anonymous", asUser{""}, false}} {
			f.visitor = who.visitor
			f.rebind(f.blob, 5<<20)

			baseline := f.get("GET", slug, "/", nil)
			rr := f.onVersion("GET", slug, kept.Version, "/", nil)

			if who.manager {
				require.Equal(t, 200, rr.Code, "%s/%s", vis, who.name)
				require.Equal(t, "old", rr.Body.String(), "%s/%s", vis, who.name)
				continue
			}
			require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"), "%s/%s", vis, who.name)

			if baseline.Code == 200 {
				// They may see the drop, so the drop's address is not the baseline: it serves them the
				// live page. What the version host owes them is the answer a version that never existed
				// gets, so that the refusal says nothing about which numbers this drop holds.
				missing := f.onVersion("GET", slug, 9999, "/", nil)
				require.Equal(t, 404, rr.Code, "%s/%s", vis, who.name)
				require.Equal(t, missing.Body.String(), rr.Body.String(), "%s/%s", vis, who.name)
				// Both of those are written by the same line, so their agreement survives any change
				// to it. This says which page the line writes, which is the property the matrix is
				// about: a refusal that named the drop, or said it had been deleted, would tell a
				// non-manager it exists. The h1 is the needle because the <title> is shared.
				require.Contains(t, rr.Body.String(), "No drop at this address", "%s/%s", vis, who.name)
				continue
			}
			// They were already refused the drop itself, by visibility or by not being signed in at all.
			// The version host must add nothing to what they were told: same status, same page.
			require.Equal(t, baseline.Code, rr.Code, "%s/%s", vis, who.name)
			require.Equal(t, baseline.Body.String(), rr.Body.String(), "%s/%s", vis, who.name)
		}
	}
}

// TestPreviewDoesNotReachPastTheVisibilityCheck is the security claim the host has to carry: a
// visitor who may not see the drop is refused before the deploy is looked at, and the refusal is the
// one they get for the drop itself, so a version in the address changes nothing about the answer.
func TestPreviewDoesNotReachPastTheVisibilityCheck(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"V"}, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	f.publish(t, "priv", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-priv-old", DropID: f.drop.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.drop.ID, old.ID, map[string]string{"index.html": "old"})

	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("priv")

	refused := f.get("GET", "priv", "/", nil)
	require.Equal(t, 404, refused.Code)
	require.Contains(t, refused.Body.String(), "This drop is not shared with you")

	for _, version := range []int{old.Version, 9999} {
		rr := f.onVersion("GET", "priv", version, "/", nil)
		require.Equal(t, 404, rr.Code, "version %d", version)
		require.Equal(t, refused.Body.String(), rr.Body.String(), "version %d: the address tells them nothing", version)
		require.NotContains(t, rr.Body.String(), "old", "version %d: no previewed content", version)
		require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"), "version %d", version)
	}

	// The owner of the same private drop previews it, so the refusal above is about the visitor and
	// not about the version being unreachable.
	f.visitor = asUser{"U"}
	f.rebind(f.blob, 5<<20)
	require.Equal(t, "old", f.onVersion("GET", "priv", old.Version, "/", nil).Body.String())
}

// TestPreviewIsBehindTheAnswersTheRowGivesOnItsOwn pins the other half of where the preview sits.
// A soft-deleted or expired row says everything a visitor is owed without anything else being read,
// and that includes the drop's own owner: there is nothing left to preview, so a version's host
// serves no bytes either.
func TestPreviewIsBehindTheAnswersTheRowGivesOnItsOwn(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "gone", map[string]string{"index.html": "live"})
	old := &store.Deploy{ID: "D-gone-old", DropID: f.drop.ID, Status: store.DeploySuperseded, Source: "api", CreatedBy: "U", CreatedAt: f.now}
	require.NoError(t, f.st.Deploys().Create(ctx, old))
	f.upload(t, f.drop.ID, old.ID, map[string]string{"index.html": "old"})
	require.Equal(t, "old", f.onVersion("GET", "gone", old.Version, "/", nil).Body.String(), "previewable while the drop lives")

	require.NoError(t, f.st.Drops().SoftDelete(ctx, f.drop.ID, "owner", f.now))
	f.drops.Invalidate("gone")

	rr := f.onVersion("GET", "gone", old.Version, "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "was deleted")
	require.NotContains(t, rr.Body.String(), "old")
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
}

func TestADraftOnANeverPublishedDropPreviewsAndExplainsItself(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"U"}, 5<<20)
	drop := &store.Drop{Type: store.TypeSite, ID: "S-draft", Slug: "draft", OwnerID: "U", CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Drops().Create(ctx, drop))
	fin := f.now
	d := &store.Deploy{ID: "D-draft", DropID: drop.ID, Status: store.DeployReady, Source: "api", CreatedBy: "U", CreatedAt: f.now, FinishedAt: &fin}
	require.NoError(t, f.st.Deploys().Create(ctx, d))
	f.upload(t, drop.ID, d.ID, map[string]string{"index.html": "draft"})

	rr := f.get("GET", "draft", "/", nil)
	require.Equal(t, 404, rr.Code, "nothing is published")
	require.Contains(t, rr.Body.String(), "not published yet")

	rr = f.onVersion("GET", "draft", d.Version, "/", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "draft", rr.Body.String(), "the preview runs before the nothing-serving branch")
	require.Equal(t, "D-draft", rr.Header().Get("X-Dropshelf-Preview"))
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"))

	// The drop's own address still says nothing is published, which is the point: a draft is
	// something to look at, not something the drop has started serving.
	require.Contains(t, f.get("GET", "draft", "/", nil).Body.String(), "not published yet")

	// A stranger gets the draft-only page and never the draft, whichever address they try.
	f.visitor = asUser{""}
	f.rebind(f.blob, 5<<20)
	rr = f.onVersion("GET", "draft", d.Version, "/", nil)
	require.Equal(t, 404, rr.Code)
	require.NotEqual(t, "draft", rr.Body.String(), "the page, never the draft's content")
	require.Empty(t, rr.Header().Get("X-Dropshelf-Preview"))
	// A version's address answers a stranger with the unknown-address page rather than the drop's
	// "not published yet". That is a deliberate difference from the drop's own address: the version
	// host is the thing they may not reach, and saying a draft is waiting there would be telling
	// them one exists.
	require.Contains(t, rr.Body.String(), "No drop at this address")
	require.NotContains(t, rr.Body.String(), "not published yet")
}

// TestUnpublishedIsOnlyForADraft keeps the new page honest: it is the answer for a drop whose newest
// deploy is a finished draft, and for nothing else. The three other states a drop with no pointer
// can be in each keep the answer they had before this task.
func TestUnpublishedIsOnlyForADraft(t *testing.T) {
	ctx := context.Background()
	newest := func(t *testing.T, slug string, status store.DeployStatus) *fixture {
		t.Helper()
		f := newFixture(t, asUser{"U"}, 5<<20)
		drop := &store.Drop{Type: store.TypeSite, ID: "S-" + slug, Slug: slug, OwnerID: "U", CreatedAt: f.now, UpdatedAt: f.now}
		require.NoError(t, f.st.Drops().Create(ctx, drop))
		if status != "" {
			fin := f.now
			d := &store.Deploy{ID: "D-" + slug, DropID: drop.ID, Status: status, Source: "api", CreatedBy: "U", CreatedAt: f.now, FinishedAt: &fin}
			if status == store.DeployPending {
				// The store refuses a pending deploy with no lease, since a lease is what the janitor
				// reclaims one by.
				lease := f.now.Add(time.Minute)
				d.FinishedAt, d.LeaseUntil = nil, &lease
			}
			require.NoError(t, f.st.Deploys().Create(ctx, d))
		}
		return f
	}

	rr := newest(t, "draftonly", store.DeployReady).get("GET", "draftonly", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "not published yet")

	// A drop with no deploy at all has nothing to explain and keeps the holding page, so the new
	// sentence cannot be handed to a drop that is simply empty.
	rr = newest(t, "empty", "").get("GET", "empty", "/", nil)
	require.Equal(t, 503, rr.Code)
	require.NotContains(t, rr.Body.String(), "not published yet")

	rr = newest(t, "broke", store.DeployFailed).get("GET", "broke", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "Nothing was published here")
	require.NotContains(t, rr.Body.String(), "not published yet")

	rr = newest(t, "running", store.DeployPending).get("GET", "running", "/", nil)
	require.Equal(t, 503, rr.Code)
	require.NotContains(t, rr.Body.String(), "not published yet")
}

// TestAStoredQueriesFileIsNeverServed: a version's queries file is stored with it (design 2026-11-11
// section 6.4) and still never served, on the drop's address or on a version host, to anyone.
func TestAStoredQueriesFileIsNeverServed(t *testing.T) {
	f := newFixture(t, asUser{"U"}, 5<<20)
	f.publish(t, "q", map[string]string{"index.html": "live", "_dropshelf/queries.yaml": "queries: {secret: 1}"})
	_, err := f.blob.Head(context.Background(), deploy.ObjectKey(f.drop.ID, f.live.ID, "_dropshelf/queries.yaml"))
	require.NoError(t, err, "the file is stored with its version")

	rr := f.get("GET", "q", "/_dropshelf/queries.yaml", nil)
	require.NotEqual(t, 200, rr.Code)
	require.NotContains(t, rr.Body.String(), "secret")
	rr = f.onVersion("GET", "q", f.live.Version, "/_dropshelf/queries.yaml", nil)
	require.NotEqual(t, 200, rr.Code)
	require.NotContains(t, rr.Body.String(), "secret")
}
