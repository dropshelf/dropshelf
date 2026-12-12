package serve

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The comments widget on a drop's own address: the page it is added to, the script, and the routes it
// calls, which hand each request to the control plane's comment handlers.

const commentsPage = "<!doctype html><html><head><title>t</title></head><body><p>March</p></body></html>"

var topLevel = map[string]string{"Sec-Fetch-Dest": "document"}

// withComments turns the widget on, wired to the real API handlers over the fixture's store, as the
// server wires it.
func (f *fixture) withComments(t *testing.T) *fixture {
	t.Helper()
	f.withPlatform(false)
	f.plat.Cfg.CommentsEnabled = true
	f.plat.Cfg.CommentWritesPerMinutePerMember = 30
	f.plat.commentLimiter = newWriteLimiter(30, f.nowFn)
	ops := api.NewCommentHandlers(api.Deps{Store: f.st, Now: f.nowFn, Log: f.log, MaxCommentBytes: 4096,
		DropURL: func(slug string) string { return "https://" + slug + ".drop.example.com" }})
	f.plat.Comments = &CommentOps{List: ops.List, Add: ops.Add, Edit: ops.Edit, Delete: ops.Delete,
		Resolve: ops.Resolve, Reopen: ops.Reopen, React: ops.React, Unreact: ops.Unreact}
	f.rebind(f.blob, 5<<20)
	return f
}

func TestTheWidgetIsAddedToATopLevelPageOnly(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "drop", map[string]string{"index.html": commentsPage, "app.js": "let x = 1", "logo.bin": "\x00\x01\xff"})

	rr := f.platform("GET", "drop", "/", "ALICE", "", topLevel)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, strings.Replace(commentsPage, "<head>", "<head>"+commentsTag, 1), rr.Body.String())
	require.Equal(t, "Sec-Fetch-Dest", rr.Header().Get("Vary"))
	require.True(t, strings.HasSuffix(rr.Header().Get("ETag"), `-c`+commentsVersion+`"`), rr.Header().Get("ETag"))
	require.Equal(t, "private, no-cache", rr.Header().Get("Cache-Control"))
	require.Equal(t, "text/html; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "", rr.Header().Get("Accept-Ranges"))
	require.Equal(t, len(rr.Body.String()), mustAtoi(t, rr.Header().Get("Content-Length")))

	head := f.platform("HEAD", "drop", "/", "ALICE", "", topLevel)
	require.Equal(t, rr.Header().Get("Content-Length"), head.Header().Get("Content-Length"))
	require.Zero(t, head.Body.Len())

	// A browser that says it is framing the page gets the dashboard's pins and never the widget, so a
	// page in the viewer carries one panel, and a browser that says nothing gets the page as it is.
	framedPage := f.platform("GET", "drop", "/", "ALICE", "", framed)
	require.Contains(t, framedPage.Body.String(), "pins.js")
	require.NotContains(t, framedPage.Body.String(), "comments.js")
	for name, hdr := range map[string]map[string]string{"no header": nil, "empty": {"Sec-Fetch-Dest": ""}, "image": {"Sec-Fetch-Dest": "image"}, "script": {"Sec-Fetch-Dest": "script"}} {
		plain := f.platform("GET", "drop", "/", "ALICE", "", hdr)
		require.Equal(t, commentsPage, plain.Body.String(), name)
		require.NotContains(t, plain.Header().Get("ETag"), "-c", name)
	}

	// Only HTML is touched: other files keep their bytes and their validators, even when asked for as
	// a document.
	js := f.platform("GET", "drop", "/app.js", "ALICE", "", topLevel)
	require.Equal(t, "let x = 1", js.Body.String())
	require.Empty(t, js.Header().Get("Vary"))
	require.NotContains(t, js.Header().Get("ETag"), "-c")
	bin := f.platform("GET", "drop", "/logo.bin", "ALICE", "", topLevel)
	require.Equal(t, "\x00\x01\xff", bin.Body.String())
}

func TestTheWidgetPagesKeepTheirValidatorsApart(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "drop", map[string]string{"index.html": commentsPage})
	plain := f.platform("GET", "drop", "/", "ALICE", "", nil).Header().Get("ETag")
	widget := f.platform("GET", "drop", "/", "ALICE", "", topLevel).Header().Get("ETag")
	require.NotEqual(t, plain, widget)

	rr := f.platform("GET", "drop", "/", "ALICE", "", map[string]string{"Sec-Fetch-Dest": "document", "If-None-Match": widget})
	require.Equal(t, 304, rr.Code)
	rr = f.platform("GET", "drop", "/", "ALICE", "", map[string]string{"Sec-Fetch-Dest": "document", "If-None-Match": plain})
	require.Equal(t, 200, rr.Code, "the plain page's ETag does not vouch for the widget's copy")
	require.Contains(t, rr.Body.String(), "comments.js")
	rr = f.platform("GET", "drop", "/", "ALICE", "", map[string]string{"Sec-Fetch-Dest": "iframe", "If-None-Match": widget})
	require.Equal(t, 200, rr.Code, "nor does it vouch for the framed page")
	require.NotContains(t, rr.Body.String(), "comments.js")
	rr = f.platform("GET", "drop", "/", "ALICE", "", map[string]string{"Sec-Fetch-Dest": "document", "Range": "bytes=0-9"})
	require.Equal(t, 200, rr.Code)
	require.Contains(t, rr.Body.String(), "</html>", "a range of a changed page is the whole page")
}

func TestTheWidgetIsOffByDefaultAndNotOnPreviewsOr404s(t *testing.T) {
	off := newFixture(t, nil, 5<<20).withPlatform(false)
	off.publish(t, "drop", map[string]string{"index.html": commentsPage})
	require.Equal(t, commentsPage, off.platform("GET", "drop", "/", "ALICE", "", topLevel).Body.String())
	require.Equal(t, 404, off.platform("GET", "drop", CommentsScriptPath, "", "", nil).Code, "no script while it is off")
	require.Equal(t, 404, off.platform("GET", "drop", "/_dropshelf/comments", "ALICE", "", nil).Code)
	require.Equal(t, 404, off.platform("POST", "drop", "/_dropshelf/comments", "ALICE", `{"body":"hi"}`, nil).Code)

	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "drop", map[string]string{"index.html": commentsPage, "404.html": "<html><head></head>gone</html>"})
	preview := f.platformOnVersion("GET", "drop", f.live.Version, "/", "U", "", topLevel)
	require.Equal(t, 200, preview.Code)
	require.NotContains(t, preview.Body.String(), "comments.js", "a version's preview")
	require.Equal(t, 404, f.platformOnVersion("GET", "drop", f.live.Version, "/_dropshelf/comments", "U", "", nil).Code, "no comments on a preview host")
	custom := f.platform("GET", "drop", "/missing", "ALICE", "", topLevel)
	require.Equal(t, 404, custom.Code)
	require.NotContains(t, custom.Body.String(), "comments.js")
}

func TestTheWidgetScriptNeedsNoCredential(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "drop", map[string]string{"index.html": commentsPage})
	rr := f.platform("GET", "drop", CommentsScriptPath, "", "", nil)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "text/javascript; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, `"`+commentsVersion+`"`, rr.Header().Get("ETag"))
	require.Equal(t, "public, max-age=300", rr.Header().Get("Cache-Control"))
	require.Equal(t, string(commentsScript), rr.Body.String())
	require.Equal(t, 304, f.platform("GET", "drop", CommentsScriptPath, "", "", map[string]string{"If-None-Match": `"` + commentsVersion + `"`}).Code)
}

func commentJSON(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &m), body)
	return m
}

func TestCommentsFromTheDropHostAreTheControlPlanesComments(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "drop", map[string]string{"index.html": commentsPage})

	// ALICE posts a change request. The author is the visitor, whatever the body says.
	rr := f.platform("POST", "drop", "/_dropshelf/comments", "ALICE", `{"body":"The title is too small.","changeRequest":true,"userId":"BOB"}`, nil)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	cr := commentJSON(t, rr.Body.String())
	require.Equal(t, "Alice", cr["author"].(map[string]any)["name"])
	require.EqualValues(t, 1, cr["number"])
	require.Equal(t, true, cr["changeRequest"])
	crID := cr["id"].(string)

	// BOB replies, and a reply is never a change request.
	rr = f.platform("POST", "drop", "/_dropshelf/comments", "BOB", `{"body":"On it.","parentId":"`+crID+`"}`, nil)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	replyID := commentJSON(t, rr.Body.String())["id"].(string)
	require.Equal(t, 400, f.platform("POST", "drop", "/_dropshelf/comments", "BOB", `{"body":"x","parentId":"`+crID+`","changeRequest":true}`, nil).Code)
	require.Equal(t, 400, f.platform("POST", "drop", "/_dropshelf/comments", "BOB", `{"body":"   "}`, nil).Code, "an empty comment")

	// The dashboard's own store holds exactly that thread.
	page, err := f.st.Social().ListComments(context.Background(), "S-drop", store.ListOptions{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, "ALICE", page.Items[0].UserID)
	require.Len(t, page.Items[0].Replies, 1)
	require.Equal(t, "BOB", page.Items[0].Replies[0].UserID)
	require.Equal(t, "", page.Items[0].Replies[0].Via)

	list := f.platform("GET", "drop", "/_dropshelf/comments?limit=100", "BOB", "", nil)
	require.Equal(t, 200, list.Code)
	var got struct {
		Items []struct {
			ID      string
			Replies []struct{ ID string }
		}
	}
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &got))
	require.Len(t, got.Items, 1)
	require.Equal(t, replyID, got.Items[0].Replies[0].ID)
	require.Equal(t, "no-store", list.Header().Get("Cache-Control"))

	// Resolving a change request is its author's, or anyone who may edit the drop. BOB may do neither.
	resolved := "/_dropshelf/comments/" + crID + "/resolved"
	rr = f.platform("PUT", "drop", resolved, "BOB", `{}`, nil)
	require.Equal(t, 403, rr.Code, rr.Body.String())
	require.Equal(t, 200, f.platform("PUT", "drop", resolved, "U", `{}`, nil).Code, "the owner")
	rr = f.platform("DELETE", "drop", resolved, "BOB", "", nil)
	require.Equal(t, 403, rr.Code, "reopening is as narrow")
	require.Equal(t, 200, f.platform("DELETE", "drop", resolved, "ALICE", "", nil).Code, "the author reopens")
	require.Equal(t, 200, f.platform("PUT", "drop", resolved, "ALICE", `{}`, nil).Code, "and resolves")
	require.Equal(t, 400, f.platform("PUT", "drop", "/_dropshelf/comments/"+replyID+"/resolved", "U", `{}`, nil).Code, "a reply is not resolved")

	// Deleting is the author's or an admin's: the owner moderates by resolving, never by removing.
	require.Equal(t, 403, f.platform("DELETE", "drop", "/_dropshelf/comments/"+replyID, "U", "", nil).Code)
	require.Equal(t, 403, f.platform("DELETE", "drop", "/_dropshelf/comments/"+replyID, "ALICE", "", nil).Code)
	require.Equal(t, 204, f.platform("DELETE", "drop", "/_dropshelf/comments/"+replyID, "ADMIN", "", nil).Code, "the admin flag comes from the user row")
	require.Equal(t, 204, f.platform("DELETE", "drop", "/_dropshelf/comments/"+crID, "ALICE", "", nil).Code)
	page, err = f.st.Social().ListComments(context.Background(), "S-drop", store.ListOptions{})
	require.NoError(t, err)
	require.Empty(t, page.Items)
}

func TestCommentsStayOnTheirOwnDrop(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "one", map[string]string{"index.html": commentsPage})
	f.publish(t, "two", map[string]string{"index.html": commentsPage})

	rr := f.platform("POST", "one", "/_dropshelf/comments", "ALICE", `{"body":"on one","changeRequest":true}`, nil)
	require.Equal(t, 201, rr.Code)
	id := commentJSON(t, rr.Body.String())["id"].(string)

	// Another drop's host cannot reach it by id, to read, change, resolve, react to or delete it.
	require.Equal(t, 404, f.platform("PUT", "two", "/_dropshelf/comments/"+id+"/resolved", "U", `{}`, nil).Code)
	require.Equal(t, 404, f.platform("PATCH", "two", "/_dropshelf/comments/"+id, "ALICE", `{"body":"moved"}`, nil).Code)
	require.Equal(t, 404, f.platform("DELETE", "two", "/_dropshelf/comments/"+id, "ADMIN", "", nil).Code)
	require.Equal(t, 404, f.platform("PUT", "two", "/_dropshelf/comments/"+id+"/reactions/%F0%9F%91%8D", "BOB", `{}`, nil).Code)
	require.Equal(t, 400, f.platform("POST", "two", "/_dropshelf/comments", "BOB", `{"body":"reply","parentId":"`+id+`"}`, nil).Code, "a reply cannot cross over")
	list := f.platform("GET", "two", "/_dropshelf/comments", "BOB", "", nil)
	require.Equal(t, 200, list.Code)
	require.NotContains(t, list.Body.String(), "on one")

	// A body cannot name another drop either: the drop is the host's.
	require.Equal(t, 201, f.platform("POST", "two", "/_dropshelf/comments", "BOB", `{"body":"on two","slug":"one","dropId":"S-one"}`, nil).Code)
	page, err := f.st.Social().ListComments(context.Background(), "S-one", store.ListOptions{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, "on one", page.Items[0].Body)
}

func TestCommentsFollowTheDropsVisibility(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "drop", map[string]string{"index.html": commentsPage})
	require.Equal(t, 201, f.platform("POST", "drop", "/_dropshelf/comments", "ALICE", `{"body":"hello"}`, nil).Code)
	f.setVisibility(t, "drop", store.VisibilityRestricted)

	// BOB has no grant, so the drop does not exist for him, and neither do its comments.
	for name, rr := range map[string]int{
		"list": f.platform("GET", "drop", "/_dropshelf/comments", "BOB", "", nil).Code,
		"add":  f.platform("POST", "drop", "/_dropshelf/comments", "BOB", `{"body":"let me in"}`, nil).Code,
	} {
		require.Equal(t, 404, rr, name)
	}
	page, err := f.st.Social().ListComments(context.Background(), "S-drop", store.ListOptions{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1, "nothing was written")

	// No sign-in is a problem a script can read, not a redirect to a login page.
	rr := f.platform("GET", "drop", "/_dropshelf/comments", "", "", nil)
	require.Equal(t, 401, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))

	require.NoError(t, f.st.Drops().SoftDelete(context.Background(), "S-drop", "user", f.now))
	f.drops.Invalidate("drop")
	require.Equal(t, 404, f.platform("GET", "drop", "/_dropshelf/comments", "U", "", nil).Code, "a deleted drop")
}

func TestCommentWritesRefuseACrossSiteOrWronglyTypedRequest(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "drop", map[string]string{"index.html": commentsPage})
	count := func() int {
		page, err := f.st.Social().ListComments(context.Background(), "S-drop", store.ListOptions{})
		require.NoError(t, err)
		return len(page.Items)
	}
	body := `{"body":"forged"}`
	cases := map[string]map[string]string{
		"another site's origin":      {"Origin": "https://evil.example"},
		"the dashboard's origin":     {"Origin": "https://drop.example.com"},
		"another drop's origin":      {"Origin": "https://other.drop.example.com"},
		"a cross-site fetch":         {"Sec-Fetch-Site": "cross-site"},
		"a same-site fetch":          {"Sec-Fetch-Site": "same-site"},
		"a form post":                {"Content-Type": "application/x-www-form-urlencoded"},
		"a text post, a simple form": {"Content-Type": "text/plain"},
	}
	for name, hdr := range cases {
		rr := f.platform("POST", "drop", "/_dropshelf/comments", "ALICE", body, hdr)
		require.Contains(t, []int{403, 415}, rr.Code, name)
	}
	require.Zero(t, count(), "none of them wrote a comment")
	// The same request from the drop's own page is let through.
	require.Equal(t, 201, f.platform("POST", "drop", "/_dropshelf/comments", "ALICE", body, nil).Code)
	require.Equal(t, 1, count())
}

func TestCommentWritesHaveTheirOwnRate(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "drop", map[string]string{"index.html": commentsPage})
	f.plat.commentLimiter = newWriteLimiter(2, f.nowFn)
	for range 2 {
		require.Equal(t, 201, f.platform("POST", "drop", "/_dropshelf/comments", "ALICE", `{"body":"x"}`, nil).Code)
	}
	rr := f.platform("POST", "drop", "/_dropshelf/comments", "ALICE", `{"body":"x"}`, nil)
	require.Equal(t, 429, rr.Code)
	require.NotEmpty(t, rr.Header().Get("Retry-After"))
	require.Equal(t, 201, f.platform("POST", "drop", "/_dropshelf/comments", "BOB", `{"body":"x"}`, nil).Code, "another member's allowance")
	require.Equal(t, 200, f.platform("GET", "drop", "/_dropshelf/comments", "ALICE", "", nil).Code, "reading is not counted")
}

const pinAnchor = `{"path":"/","selector":"body > p:nth-of-type(1)","tag":"p","text":"March","box":{"x":0.1,"y":120,"w":0.5,"h":24},"width":1280,"point":{"x":0.25,"y":0.5}}`

func TestAPinnedCommentFromTheDropHostKeepsItsAnchor(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "one", map[string]string{"index.html": commentsPage})
	f.publish(t, "two", map[string]string{"index.html": commentsPage})

	rr := f.platform("POST", "one", "/_dropshelf/comments", "ALICE", `{"body":"Too small.","changeRequest":true,"anchor":`+pinAnchor+`}`, nil)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	posted := commentJSON(t, rr.Body.String())
	require.JSONEq(t, pinAnchor, mustJSON(t, posted["anchor"]))

	page, err := f.st.Social().ListComments(context.Background(), "S-one", store.ListOptions{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.JSONEq(t, pinAnchor, string(page.Items[0].Anchor))
	require.Equal(t, "ALICE", page.Items[0].UserID)

	list := f.platform("GET", "one", "/_dropshelf/comments?limit=100", "BOB", "", nil)
	require.Equal(t, 200, list.Code)
	var got struct {
		Items []struct {
			ID     string
			Anchor json.RawMessage
		}
	}
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &got))
	require.Len(t, got.Items, 1)
	require.Equal(t, posted["id"], got.Items[0].ID)
	require.JSONEq(t, pinAnchor, string(got.Items[0].Anchor))

	other := f.platform("GET", "two", "/_dropshelf/comments?limit=100", "BOB", "", nil)
	require.Equal(t, 200, other.Code)
	require.NotContains(t, other.Body.String(), "Too small.")
	require.NotContains(t, other.Body.String(), "nth-of-type")

	rr = f.platform("POST", "two", "/_dropshelf/comments", "BOB", `{"body":"Same spot.","anchor":{"path":"/","selector":"#title","tag":"h1","text":""}}`, nil)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	onTwo, err := f.st.Social().ListComments(context.Background(), "S-two", store.ListOptions{})
	require.NoError(t, err)
	require.Len(t, onTwo.Items, 1)
	require.JSONEq(t, `{"path":"/","selector":"#title","tag":"h1","text":""}`, string(onTwo.Items[0].Anchor))
	still, err := f.st.Social().ListComments(context.Background(), "S-one", store.ListOptions{})
	require.NoError(t, err)
	require.Len(t, still.Items, 1)
	require.JSONEq(t, pinAnchor, string(still.Items[0].Anchor))
}

func TestTheDropHostRejectsBadAnchorsAndPinnedReplies(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withComments(t)
	f.publish(t, "drop", map[string]string{"index.html": commentsPage})
	count := func() int {
		page, err := f.st.Social().ListComments(context.Background(), "S-drop", store.ListOptions{})
		require.NoError(t, err)
		n := 0
		for _, c := range page.Items {
			n += 1 + len(c.Replies)
		}
		return n
	}

	for name, anchor := range map[string]string{
		"no selector":         `{"path":"/","tag":"p","text":""}`,
		"empty selector":      `{"path":"/","selector":"","tag":"p","text":""}`,
		"path not rooted":     `{"path":"about","selector":"p","tag":"p","text":""}`,
		"bad tag":             `{"path":"/","selector":"p","tag":"P ","text":""}`,
		"box without width":   `{"path":"/","selector":"p","tag":"p","text":"","box":{"x":0,"y":0,"w":1,"h":1}}`,
		"width without box":   `{"path":"/","selector":"p","tag":"p","text":"","width":1280}`,
		"point out of range":  `{"path":"/","selector":"p","tag":"p","text":"","point":{"x":1.5,"y":0.5}}`,
		"another drop's id":   `{"path":"/","selector":"p","tag":"p","text":"","dropId":"S-other"}`,
		"control character":   `{"path":"/","selector":"p\nq","tag":"p","text":""}`,
		"selector over limit": `{"path":"/","selector":"` + strings.Repeat("a", 513) + `","tag":"p","text":""}`,
		"not an object":       `"p"`,
	} {
		rr := f.platform("POST", "drop", "/_dropshelf/comments", "ALICE", `{"body":"x","anchor":`+anchor+`}`, nil)
		require.Equal(t, 400, rr.Code, name+": "+rr.Body.String())
	}
	require.Zero(t, count(), "none of them wrote a comment")

	rr := f.platform("POST", "drop", "/_dropshelf/comments", "ALICE", `{"body":"top"}`, nil)
	require.Equal(t, 201, rr.Code, rr.Body.String())
	parent := commentJSON(t, rr.Body.String())["id"].(string)
	rr = f.platform("POST", "drop", "/_dropshelf/comments", "BOB", `{"body":"reply","parentId":"`+parent+`","anchor":`+pinAnchor+`}`, nil)
	require.Equal(t, 400, rr.Code, "a reply cannot be pinned")
	require.Equal(t, 1, count())
	require.Equal(t, 201, f.platform("POST", "drop", "/_dropshelf/comments", "BOB", `{"body":"reply","parentId":"`+parent+`","anchor":null}`, nil).Code, "a null anchor is no anchor")
	require.Equal(t, 2, count())
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	n := 0
	for _, r := range s {
		require.True(t, r >= '0' && r <= '9', s)
		n = n*10 + int(r-'0')
	}
	return n
}
