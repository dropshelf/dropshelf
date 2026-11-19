package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// dropshelf fetch: the drop's own address, as the signed-in member, without a browser.

func fetchEnv(t *testing.T) (*realServer, *tenv) {
	t.Helper()
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "<h1>Team lunch</h1>", "about.html": "<p>About</p>"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("link", "lunch"), e.err.String())
	return s, e
}

func TestFetchReadsAPageAndTheVisitor(t *testing.T) {
	_, e := fetchEnv(t)
	require.Equal(t, ExitOK, e.run("fetch"), e.err.String())
	require.Equal(t, "<h1>Team lunch</h1>", e.out.String(), "the page as the drop serves it, and nothing else on stdout")
	require.Equal(t, ExitOK, e.run("fetch", "/about.html"), e.err.String())
	require.Equal(t, "<p>About</p>", e.out.String())

	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/me"), e.err.String())
	var me struct {
		Email   string
		CanEdit bool
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &me))
	require.Equal(t, "alice@example.com", me.Email)
	require.True(t, me.CanEdit, "the owner")
}

func TestFetchWritesWhatThePageWouldWrite(t *testing.T) {
	_, e := fetchEnv(t)
	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/db/items", "--data", `{"text":"Tag the release"}`), e.err.String())
	var doc struct{ ID, Text string }
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &doc))
	require.Equal(t, "Tag the release", doc.Text)
	require.NotEmpty(t, doc.ID)

	e.stdin = `{"done":true}`
	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/db/items/"+doc.ID, "-X", "PATCH", "--data", "-"), e.err.String())
	require.Contains(t, e.out.String(), `"done":true`)
	require.Contains(t, e.out.String(), `"text":"Tag the release"`, "a patch merges")

	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/db/items", "--json"), e.err.String())
	var got struct {
		Status      int
		ContentType string
		Body        string
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &got))
	require.Equal(t, 200, got.Status)
	require.Contains(t, got.Body, doc.ID)

	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/db/items/"+doc.ID, "-X", "delete"), e.err.String())
	require.Equal(t, ExitOK, e.run("db", "find", "items"), e.err.String())
	require.Empty(t, e.out.String())
}

func TestFetchUploadsAFile(t *testing.T) {
	_, e := fetchEnv(t)
	require.NoError(t, os.WriteFile(filepath.Join(e.dir, "..", "photo.png"), []byte("\x89PNG\r\n\x1a\nnot really"), 0o644))
	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/assets", "--file", "../photo.png"), e.err.String())
	var a struct{ ID, Name, Type string }
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &a))
	require.Equal(t, "photo.png", a.Name)
	require.NotEmpty(t, a.ID)
	require.Equal(t, ExitOK, e.run("assets"), e.err.String())
	require.Contains(t, e.out.String(), a.ID)
}

func TestFetchAVersionsPreview(t *testing.T) {
	_, e := fetchEnv(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1>Team lunch on Thursday</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Thursday"), e.err.String())
	require.Equal(t, ExitOK, e.run("fetch", "/", "--version", "2"), e.err.String())
	require.Equal(t, "<h1>Team lunch on Thursday</h1>", e.out.String(), "the draft")
	require.Equal(t, ExitOK, e.run("fetch", "/"), e.err.String())
	require.Equal(t, "<h1>Team lunch</h1>", e.out.String(), "the live drop is untouched")
	require.Equal(t, ExitOK, e.run("fetch", "/", "--version", "1"), e.err.String())
	require.Equal(t, "<h1>Team lunch</h1>", e.out.String(), "the live version is the drop's own address")
	require.NotEqual(t, ExitOK, e.run("fetch", "/", "--version", "9"))
}

func TestFetchSaysWhatWasRefused(t *testing.T) {
	s, e := fetchEnv(t)
	require.Equal(t, ExitFailure, e.run("fetch", "/nope.html"))
	require.Contains(t, e.err.String(), "GET /nope.html answered 404")

	// Another member may open the drop and may not change Alice's document: the refusal's own words
	// are the body, and the exit code says it failed.
	s.makePublic(s.alice(), "lunch")
	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/db/items", "--data", `{"text":"mine"}`), e.err.String())
	var doc struct{ ID string }
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &doc))
	bob := newTEnv(t)
	s.signIn(bob, s.bob())
	require.Equal(t, ExitFailure, bob.run("fetch", "/_dropshelf/db/items/"+doc.ID, "-d", "lunch", "-X", "PATCH", "--data", `{"x":1}`))
	require.Contains(t, bob.out.String(), "Only the creator")
	require.Contains(t, bob.err.String(), "answered 403")
	require.Equal(t, ExitFailure, bob.run("fetch", "/_dropshelf/db/items/"+doc.ID, "-d", "lunch", "-X", "PATCH", "--data", `{"x":1}`, "--json"))
	var failed struct {
		Error struct {
			Details struct{ Status int }
		}
	}
	require.NoError(t, json.Unmarshal(bob.out.Bytes(), &failed), bob.out.String())
	require.Equal(t, 403, failed.Error.Details.Status)
}

// -i shows the status and the headers, and a write that answers no body is said to have worked.
func TestFetchShowsTheStatusAndSaysWhenAWriteWorked(t *testing.T) {
	_, e := fetchEnv(t)
	require.Equal(t, ExitOK, e.run("fetch", "/about.html", "-i"), e.err.String())
	require.Regexp(t, `^HTTP/1\.1 200 OK\n`, e.out.String())
	require.Regexp(t, `(?m)^Content-Type: text/html`, e.out.String())
	require.True(t, strings.HasSuffix(e.out.String(), "\n\n<p>About</p>"), e.out.String())

	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/db/items", "--data", `{"text":"x"}`), e.err.String())
	var doc struct{ ID string }
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &doc))
	require.Empty(t, e.err.String(), "an answer with a body needs no note")
	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/db/items/"+doc.ID, "-X", "DELETE"), e.err.String())
	require.Empty(t, e.out.String())
	require.Equal(t, "DELETE /_dropshelf/db/items/"+doc.ID+" answered 204 No Content.\n", e.err.String())

	require.Equal(t, ExitOK, e.run("fetch", "/about.html", "--json"), e.err.String())
	var got struct {
		Status  int
		Headers map[string]string
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &got))
	require.Contains(t, got.Headers["Content-Type"], "text/html")
}

// -o keeps an answer in a file, and a refusal never replaces what the file held.
func TestFetchSavesOnlyWhatWasAskedFor(t *testing.T) {
	_, e := fetchEnv(t)
	require.Equal(t, ExitOK, e.run("fetch", "/about.html", "-o", "../about.html"), e.err.String())
	require.Empty(t, e.out.String())
	b, err := os.ReadFile(filepath.Join(e.dir, "..", "about.html"))
	require.NoError(t, err)
	require.Equal(t, "<p>About</p>", string(b))
	require.Equal(t, ExitFailure, e.run("fetch", "/nope.html", "-o", "../about.html"))
	b, err = os.ReadFile(filepath.Join(e.dir, "..", "about.html"))
	require.NoError(t, err)
	require.Equal(t, "<p>About</p>", string(b), "a 404 did not replace it")
}

// --json carries a text body as it is and leaves out one that is not text, where JSON would mangle it.
func TestFetchJSONLeavesOutABodyThatIsNotText(t *testing.T) {
	_, e := fetchEnv(t)
	require.NoError(t, os.WriteFile(filepath.Join(e.dir, "..", "photo.png"), []byte("\x89PNG\r\n\x1a\n\xff\xfe"), 0o644))
	require.Equal(t, ExitOK, e.run("fetch", "/_dropshelf/assets", "--file", "../photo.png"), e.err.String())
	var a struct{ URL string }
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &a))
	require.Equal(t, ExitOK, e.run("fetch", a.URL, "--json"), e.err.String())
	var got map[string]any
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &got))
	require.NotContains(t, got, "body")
	require.Contains(t, got["bodyOmitted"], "-o")
}

// A drop whose first push is still a draft has nothing at its own address yet: fetch says how to
// read the draft.
func TestFetchOnADropWithNoLiveVersionPointsAtTheDraft(t *testing.T) {
	s := newRealServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	realFiles(t, e.dir, map[string]string{"index.html": "<h1>Draft</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--type", "site", "--slug", "later", "--draft", "--note", "One"), e.err.String())
	require.Equal(t, ExitFailure, e.run("fetch", "/"))
	require.Contains(t, e.err.String(), "no live version yet")
	require.Contains(t, e.err.String(), "--version N")
	require.Equal(t, ExitOK, e.run("fetch", "/", "--version", "1"), e.err.String())
	require.Equal(t, "<h1>Draft</h1>", e.out.String())
}

// The sign-in goes to the drop's own address and nowhere else.
func TestFetchTakesOnlyAPathOnTheDrop(t *testing.T) {
	_, e := fetchEnv(t)
	for _, bad := range []string{"http://evil.example/x", "//evil.example/x", "about.html", "evil.example"} {
		require.Equal(t, ExitUsage, e.run("fetch", bad), bad)
	}
	require.Equal(t, ExitUsage, e.run("fetch", "/", "-H", "Authorization: Bearer other"))
	require.Equal(t, ExitUsage, e.run("fetch", "/", "-H", "Host: evil.example"))
	require.Equal(t, ExitUsage, e.run("fetch", "/", "--data", "{}", "--file", "x"))
	require.Equal(t, ExitUsage, e.run("fetch", "/", "/again"))

	out := newTEnv(t)
	require.NotEqual(t, ExitOK, out.run("fetch", "/", "-d", "lunch", "--instance", "http://drop.example.invalid"), "not signed in: nothing is sent")
}
