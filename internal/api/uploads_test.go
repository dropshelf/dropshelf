package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func (f *fixture) ticket(t *testing.T, user, body string) map[string]any {
	t.Helper()
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/upload-tickets", user: user, body: body})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	return out
}

// uploadWith presents a ticket the way the agent's curl does: no session, no bearer token, no Origin.
func (f *fixture) uploadWith(t *testing.T, ticket, contentType, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	hdr := map[string]string{}
	if ticket != "" {
		hdr[UploadTicketHeader] = ticket
	}
	return f.doWithHeaders(t, call{method: "POST", path: UploadPath, body: body, contentType: contentType, noOrigin: true}, hdr)
}

func site(t *testing.T, title string) string {
	return zipOf(t, map[string]string{"index.html": "<h1>" + title + "</h1>"})
}

// TestAnUploadTicketMakesADraftThatOnlyThePublishMakesLive is the flow an agent with a shell follows:
// a ticket once the site is built, the zip sent with curl, and publish_version.
func TestAnUploadTicketMakesADraftThatOnlyThePublishMakesLive(t *testing.T) {
	f := newFixture(t)
	tk := f.ticket(t, "alice", `{"slug": "lunch-vote", "retention": "30d", "visibility": "restricted"}`)
	secret := tk["ticket"].(string)
	require.True(t, strings.HasPrefix(secret, "odu_"))
	require.Equal(t, "X-Dropshelf-Upload", tk["header"])
	require.Equal(t, origin+"/api/v1/uploads", tk["uploadUrl"])
	require.Equal(t, true, tk["newDrop"])
	require.Equal(t, f.now.Add(10*time.Minute).Format(time.RFC3339), tk["expiresAt"])

	rr, out := f.uploadWith(t, secret, "application/zip", site(t, "v1"))
	require.Equal(t, 202, rr.Code, rr.Body.String())
	id := out["deploy"].(map[string]any)["id"].(string)
	f.svc.Wait()
	dep, err := f.st.Deploys().Get(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, store.DeployReady, dep.Status, "a ticket upload is a draft")
	drop, err := f.st.Drops().GetBySlug(context.Background(), "lunch-vote")
	require.NoError(t, err)
	require.Equal(t, "ALICE", drop.OwnerID, "made as the member who asked for the ticket")
	require.Equal(t, store.VisibilityRestricted, drop.Visibility)
	require.Equal(t, 30, *drop.RetentionDays)
	require.Nil(t, drop.CurrentDeployID, "nothing is live until it is published")

	rr, _ = f.uploadWith(t, secret, "application/zip", site(t, "again"))
	require.Equal(t, 401, rr.Code, "a ticket works once")
	ups, err := f.st.Deploys().ListByDrop(context.Background(), drop.ID)
	require.NoError(t, err)
	require.Len(t, ups, 1, "and the refused second upload made nothing")

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/lunch-vote/deploys/" + id + "/publish", user: "alice", contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())

	// A second version: the ticket names the existing drop, and retention is left alone.
	tk = f.ticket(t, "alice", `{"slug": "lunch-vote", "retention": "7d"}`)
	require.Equal(t, false, tk["newDrop"])
	require.Equal(t, []any{"retention"}, tk["notApplied"])
	rr, out = f.uploadWith(t, tk["ticket"].(string), "application/zip", site(t, "v2"))
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
	v2, err := f.st.Deploys().Get(context.Background(), out["deploy"].(map[string]any)["id"].(string))
	require.NoError(t, err)
	require.Equal(t, store.DeployReady, v2.Status)
	require.Equal(t, 2, v2.Version)
	drop, err = f.st.Drops().GetBySlug(context.Background(), "lunch-vote")
	require.NoError(t, err)
	require.Equal(t, id, *drop.CurrentDeployID, "the new version waits for its publish; v1 keeps serving")
	require.Equal(t, 30, *drop.RetentionDays)
}

// Everything the upload would refuse without looking at the zip is refused before a ticket exists.
func TestAnUploadTicketIsRefusedWhenTheUploadWouldBe(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "alices")
	for name, tc := range map[string]struct {
		user, body string
		status     int
	}{
		"no slug":              {"alice", `{}`, 400},
		"not json":             {"alice", `slug=x`, 400},
		"invalid name":         {"alice", `{"slug": "Not A Name"}`, 400},
		"reserved name":        {"alice", `{"slug": "admin"}`, 409},
		"someone else's":       {"bob", `{"slug": "alices"}`, 409},
		"bad retention":        {"alice", `{"slug": "fresh", "retention": "5x"}`, 400},
		"bad visibility":       {"alice", `{"slug": "fresh", "visibility": "secret"}`, 400},
		"no credential at all": {"", `{"slug": "fresh"}`, 401},
	} {
		rr, _ := f.do(t, call{method: "POST", path: "/api/v1/upload-tickets", user: tc.user, body: tc.body})
		require.Equal(t, tc.status, rr.Code, "%s: %s", name, rr.Body.String())
	}
	// The admin manages any drop, so an admin's ticket for it is issued.
	f.ticket(t, "admin", `{"slug": "alices"}`)
}

// A request refused for what it sent is not charged a ticket; one refused for the ticket is.
func TestAnUploadTicketIsSpentOnlyByAnUpload(t *testing.T) {
	f := newFixture(t)
	secret := f.ticket(t, "alice", `{"slug": "careful"}`)["ticket"].(string)

	rr, _ := f.uploadWith(t, "", "application/zip", site(t, "x"))
	require.Equal(t, 401, rr.Code, "no ticket")
	rr, _ = f.uploadWith(t, "odp_not-a-ticket", "application/zip", site(t, "x"))
	require.Equal(t, 401, rr.Code, "a personal access token is not a ticket")
	rr, _ = f.uploadWith(t, secret, "application/json", `{}`)
	require.Equal(t, 415, rr.Code, "the wrong media type")
	rr, _ = f.uploadWith(t, secret, "application/zip", site(t, "x"))
	require.Equal(t, 202, rr.Code, "and the ticket is still good after it: %s", rr.Body.String())
	f.svc.Wait()
}

func TestAnUploadTicketExpires(t *testing.T) {
	f := newFixture(t)
	secret := f.ticket(t, "alice", `{"slug": "late"}`)["ticket"].(string)
	f.now = f.now.Add(UploadTicketTTL)
	rr, _ := f.uploadWith(t, secret, "application/zip", site(t, "x"))
	require.Equal(t, 401, rr.Code)
	require.Contains(t, rr.Body.String(), "create_upload")
}

func TestAnUploadTicketDiesWithItsMembersAccess(t *testing.T) {
	f := newFixture(t)
	secret := f.ticket(t, "alice", `{"slug": "cut-off"}`)["ticket"].(string)
	now := f.now
	require.NoError(t, f.st.Users().SetDisabled(context.Background(), "ALICE", &now))
	rr, _ := f.uploadWith(t, secret, "application/zip", site(t, "x"))
	require.Equal(t, 401, rr.Code)
	_, err := f.st.Drops().GetBySlug(context.Background(), "cut-off")
	require.ErrorIs(t, err, store.ErrNotFound)

	require.NoError(t, f.st.Users().SetDisabled(context.Background(), "ALICE", nil))
	rr, _ = f.uploadWith(t, secret, "application/zip", site(t, "x"))
	require.Equal(t, 401, rr.Code, "the refusal spent the ticket; access coming back does not revive it")
}

// The ticket's header is a credential for one route and nothing else.
func TestAnUploadTicketOpensNoOtherRoute(t *testing.T) {
	f := newFixture(t)
	secret := f.ticket(t, "alice", `{"slug": "narrow"}`)["ticket"].(string)
	for _, path := range []string{"/api/v1/me", "/api/v1/drops"} {
		rr, _ := f.doWithHeaders(t, call{method: "GET", path: path, noOrigin: true}, map[string]string{UploadTicketHeader: secret})
		require.Equal(t, 401, rr.Code, path)
	}
	// With an Origin the CSRF check passes, so it is authentication that refuses: the ticket is no
	// credential here.
	rr, _ := f.doWithHeaders(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=narrow", body: site(t, "x"), contentType: "application/zip"},
		map[string]string{UploadTicketHeader: secret})
	require.Equal(t, 401, rr.Code, "not even the create route the upload runs on")
	_, err := f.st.Drops().GetBySlug(context.Background(), "narrow")
	require.ErrorIs(t, err, store.ErrNotFound)
}

// The upload's event is the drop.draft of the create it runs, and it names the member who asked for
// the ticket, so an upload made with a ticket reads in the logs like any other draft of theirs.
func TestAnUploadWithATicketEmitsTheDraftEventAsItsMember(t *testing.T) {
	f, buf := eventFixture(t)
	secret := f.ticket(t, "alice", `{"slug": "logged"}`)["ticket"].(string)
	buf.Reset()
	rr, _ := f.uploadWith(t, secret, "application/zip", site(t, "x"))
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var e map[string]any
		if json.Unmarshal([]byte(line), &e) == nil && e["msg"] == "event" {
			events = append(events, e)
		}
	}
	require.Len(t, events, 1, buf.String())
	require.Equal(t, "drop.draft", events[0]["event"])
	require.Equal(t, "ALICE", events[0]["actor"])
	require.Equal(t, "logged", events[0]["target"])
	require.NotEmpty(t, events[0]["details"].(map[string]any)["ticket"], "the draft names the ticket that made it")
}

// A ticket for an existing drop is bound to that drop, not to its name: deleted or renamed in
// between, the upload is refused rather than landing somewhere the agent did not mean.
func TestABoundTicketRefusesADropThatChanged(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "moving")
	renamed := f.ticket(t, "alice", `{"slug": "moving"}`)["ticket"].(string)
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/moving", user: "alice", body: `{"slug": "moved"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	f.deployDrop(t, "bob", "moving")
	rr, _ = f.uploadWith(t, renamed, "application/zip", site(t, "x"))
	require.Equal(t, 409, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "Drop changed")

	// The case binding exists for: an admin may manage every drop, so a ticket that followed the name
	// would land in whichever drop holds it now.
	f.deployDrop(t, "alice", "shifting")
	adminTicket := f.ticket(t, "admin", `{"slug": "shifting"}`)["ticket"].(string)
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/shifting", user: "alice", body: `{"slug": "shifted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	f.deployDrop(t, "bob", "shifting")
	rr, _ = f.uploadWith(t, adminTicket, "application/zip", site(t, "x"))
	require.Equal(t, 409, rr.Code, "an admin's ticket does not follow the name: %s", rr.Body.String())
	bobs, err := f.st.Drops().GetBySlug(context.Background(), "shifting")
	require.NoError(t, err)
	deps, err := f.st.Deploys().ListByDrop(context.Background(), bobs.ID)
	require.NoError(t, err)
	require.Len(t, deps, 1, "nothing landed in Bob's drop")

	// The same owner renaming the drop and making a new one under the old name is a different drop too.
	f.deployDrop(t, "alice", "again")
	sameOwner := f.ticket(t, "alice", `{"slug": "again"}`)["ticket"].(string)
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/again", user: "alice", body: `{"slug": "again-old"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	f.deployDrop(t, "alice", "again")
	rr, _ = f.uploadWith(t, sameOwner, "application/zip", site(t, "x"))
	require.Equal(t, 409, rr.Code, rr.Body.String())
	rr, _ = f.uploadWith(t, sameOwner, "application/zip", site(t, "x"))
	require.Equal(t, 401, rr.Code, "a drop-changed refusal spends the ticket")

	f.deployDrop(t, "alice", "going")
	deleted := f.ticket(t, "alice", `{"slug": "going"}`)["ticket"].(string)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/going", user: "alice"})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	rr, _ = f.uploadWith(t, deleted, "application/zip", site(t, "x"))
	require.Equal(t, 409, rr.Code, "a deleted drop is not recreated with defaults: %s", rr.Body.String())
	_, err = f.st.Drops().GetBySlug(context.Background(), "going")
	require.ErrorIs(t, err, store.ErrNotFound)
}

// A ticket for a new drop whose name another member takes before the upload is refused, never turned
// into an upload to their drop.
func TestANewDropTicketRefusesANameTakenSince(t *testing.T) {
	f := newFixture(t)
	secret := f.ticket(t, "admin", `{"slug": "contested", "visibility": "restricted"}`)["ticket"].(string)
	f.deployDrop(t, "bob", "contested")
	rr, _ := f.uploadWith(t, secret, "application/zip", site(t, "x"))
	require.Equal(t, 409, rr.Code, rr.Body.String())
	drop, err := f.st.Drops().GetBySlug(context.Background(), "contested")
	require.NoError(t, err)
	deps, err := f.st.Deploys().ListByDrop(context.Background(), drop.ID)
	require.NoError(t, err)
	require.Len(t, deps, 1, "nothing was uploaded into Bob's drop, even with an admin's ticket")
}

// An admin may upload a draft to a member's drop, as the redeploy route allows; it stays the member's.
func TestAnAdminTicketUploadsADraftToAMembersDrop(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "theirs")
	secret := f.ticket(t, "admin", `{"slug": "theirs"}`)["ticket"].(string)
	rr, _ := f.uploadWith(t, secret, "application/zip", site(t, "v2"))
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
	drop, err := f.st.Drops().GetBySlug(context.Background(), "theirs")
	require.NoError(t, err)
	require.Equal(t, "ALICE", drop.OwnerID)
}

// The ticket decides the drop and how it is made; nothing in the upload's own query or headers can
// change it, publish it, or claim where it came from.
func TestAnUploadCannotOverrideItsTicket(t *testing.T) {
	f := newFixture(t)
	secret := f.ticket(t, "alice", `{"slug": "pinned", "visibility": "restricted"}`)["ticket"].(string)
	rr, out := f.doWithHeaders(t, call{method: "POST", path: UploadPath + "?publish=true&slug=elsewhere&visibility=public&type=other&retention=forever",
		body: site(t, "x"), contentType: "application/zip", noOrigin: true},
		map[string]string{UploadTicketHeader: secret, ClientHeader: MCPClientPrefix + "spoofed"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
	drop, err := f.st.Drops().GetBySlug(context.Background(), "pinned")
	require.NoError(t, err)
	require.Equal(t, store.VisibilityRestricted, drop.Visibility)
	require.NotNil(t, drop.RetentionDays, "retention is the ticket's default, not the query's forever")
	require.Nil(t, drop.CurrentDeployID, "still a draft")
	_, err = f.st.Drops().GetBySlug(context.Background(), "elsewhere")
	require.ErrorIs(t, err, store.ErrNotFound)
	dep, err := f.st.Deploys().Get(context.Background(), out["deploy"].(map[string]any)["id"].(string))
	require.NoError(t, err)
	require.Equal(t, "web", dep.Source, "where the ticket was asked for (a session), not what the upload's header claims")
}

// An upload refused for what it sent gives the ticket back, so the agent fixes the zip and retries.
func TestARefusedUploadKeepsItsTicket(t *testing.T) {
	f := newFixture(t)
	secret := f.ticket(t, "alice", `{"slug": "retry"}`)["ticket"].(string)
	rr, _ := f.uploadWith(t, secret, "application/zip", "")
	require.Equal(t, 400, rr.Code, "an empty body: %s", rr.Body.String())
	rr, _ = f.uploadWith(t, secret, "application/zip", "this is not a zip")
	require.Equal(t, 422, rr.Code, rr.Body.String())
	rr, _ = f.uploadWith(t, secret, "application/zip", site(t, "fixed"))
	require.Equal(t, 202, rr.Code, "the same ticket after both refusals: %s", rr.Body.String())
	f.svc.Wait()
	rr, _ = f.uploadWith(t, secret, "application/zip", site(t, "again"))
	require.Equal(t, 401, rr.Code, "and spent by the accepted one")
}

// A refusal from the deploy service itself, here a deploy of the same drop still running, hands the
// ticket back too: the agent was told to retry, and the retry works.
func TestAnUploadRefusedForADeployInFlightKeepsItsTicket(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "busy")
	secret := f.ticket(t, "alice", `{"slug": "busy"}`)["ticket"].(string)
	release := f.bl.Hold("")
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/busy/deploys?type=site", user: "alice",
		body: site(t, "in flight"), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, f.bl.Arrived(ctx))

	rr, _ = f.uploadWith(t, secret, "application/zip", site(t, "mine"))
	require.Equal(t, 409, rr.Code, rr.Body.String())
	release()
	f.svc.Wait()
	rr, _ = f.uploadWith(t, secret, "application/zip", site(t, "mine"))
	require.Equal(t, 202, rr.Code, "the same ticket once the other deploy finished: %s", rr.Body.String())
	f.svc.Wait()
}

// A declared size over the limit is refused before the ticket is redeemed.
func TestAnOversizedUploadKeepsItsTicket(t *testing.T) {
	f := newFixture(t)
	secret := f.ticket(t, "alice", `{"slug": "huge"}`)["ticket"].(string)
	req := httptest.NewRequest("POST", origin+UploadPath, strings.NewReader("x"))
	req.Header.Set(UploadTicketHeader, secret)
	req.Header.Set("Content-Type", "application/zip")
	req.ContentLength = f.deps.MaxZipBytes + 1
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	require.Equal(t, 413, rr.Code, rr.Body.String())
	rr, _ = f.uploadWith(t, secret, "application/zip", site(t, "small"))
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
}

// A member at their drop limit is not issued a ticket for a new drop.
func TestANewDropTicketRespectsTheDropLimit(t *testing.T) {
	f := newFixture(t)
	f.svc.MaxDropsPerUser = 1
	f.deployDrop(t, "alice", "only")
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/upload-tickets", user: "alice", body: `{"slug": "another"}`})
	require.Equal(t, 403, rr.Code, rr.Body.String())
	f.ticket(t, "alice", `{"slug": "only"}`) // a new version of an existing drop counts no new drop
}
