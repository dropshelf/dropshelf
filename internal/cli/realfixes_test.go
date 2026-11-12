package cli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The drop-cli review fixes against the real server: each test is a review finding's scenario run
// end to end, so the fake's answers in reviewfix_test.go and reviewfix2_test.go are checked against
// what the server does. The ones a real server cannot be made to give on demand (a busy commit, a
// server asking for a path outside the push) stay with the fake.

// addDraftDrop creates a drop that holds one draft and nothing live, as the dashboard's "keep as a
// draft" or an agent's unpublished write makes one, and waits for the draft to be ready.
func (s *realServer) addDraftDrop(owner, slug string, files map[string]string) {
	s.t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for p, body := range files {
		w, err := zw.Create(p)
		require.NoError(s.t, err)
		_, err = w.Write([]byte(body))
		require.NoError(s.t, err)
	}
	require.NoError(s.t, zw.Close())
	status, b := s.do(owner, "POST", s.URL+"/api/v1/drops?type=site&publish=false&slug="+slug, "application/zip", buf.Bytes())
	require.Equal(s.t, http.StatusAccepted, status, string(b))
	var got struct {
		Deploy struct {
			ID string `json:"id"`
		} `json:"deploy"`
	}
	require.NoError(s.t, json.Unmarshal(b, &got))
	deadline := time.Now().Add(20 * time.Second)
	for {
		status, b := s.do(owner, "GET", s.URL+"/api/v1/deploys/"+got.Deploy.ID, "", nil)
		require.Equal(s.t, http.StatusOK, status, string(b))
		var d struct{ Status, Error string }
		require.NoError(s.t, json.Unmarshal(b, &d))
		if d.Status == "ready" {
			return
		}
		require.Equal(s.t, "pending", d.Status, d.Error)
		require.True(s.t, time.Now().Before(deadline), "draft still %s", d.Status)
		time.Sleep(20 * time.Millisecond)
	}
}

// A folder linked while its drop held only drafts is built on nothing: once a version is published,
// push sends it to pull, and pull brings the published files in beside the folder's own.
func TestRealALinkMadeWhileOnlyDraftsExistedSyncsAfterAPublish(t *testing.T) {
	s := newRealServer(t)
	s.addDraftDrop(s.alice(), "early", map[string]string{"index.html": "alice"})
	s.bob()
	s.addEditor(s.alice(), "early", "bob@example.com")

	b := newTEnv(t)
	s.signIn(b, s.bob())
	realFiles(t, b.dir, map[string]string{"about.html": "bob"})
	require.Equal(t, ExitOK, b.run("link", "early"), b.err.String())
	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("publish", "1", "-d", "early"), a.err.String())
	require.Equal(t, "alice", s.page(s.alice(), "early", "/"))

	require.Equal(t, ExitOK, b.run("status"), b.err.String())
	require.Contains(t, b.out.String(), "v1")
	require.Equal(t, ExitConflict, b.run("push"))
	require.Contains(t, b.err.String(), "dropshelf pull")
	require.Equal(t, ExitOK, b.run("pull"), b.err.String())
	require.Equal(t, map[string]string{"index.html": "alice", "about.html": "bob"}, tree(t, b.dir))
	require.Equal(t, ExitOK, b.run("push", "--publish"), b.err.String())
	require.Equal(t, "bob", s.page(s.alice(), "early", "/about.html"))
	require.Equal(t, "alice", s.page(s.alice(), "early", "/"))
}

// A folder whose draft was made while nothing was live pulls a version published since without
// calling the files only that version holds conflicts.
func TestRealADraftBuiltOnNothingPullsAVersionPublishedSince(t *testing.T) {
	s := newRealServer(t)
	s.addDraftDrop(s.alice(), "early", map[string]string{"index.html": "first"})
	s.bob()
	s.addEditor(s.alice(), "early", "bob@example.com")

	a := newTEnv(t)
	s.signIn(a, s.alice())
	realFiles(t, a.dir, map[string]string{"index.html": "alice"})
	require.Equal(t, ExitOK, a.run("link", "early"), a.err.String())
	require.Equal(t, ExitOK, a.run("push"), a.err.String())
	require.Contains(t, a.out.String(), "draft")

	b := newTEnv(t)
	s.signIn(b, s.bob())
	realFiles(t, b.dir, map[string]string{"about.html": "bob"})
	require.Equal(t, ExitOK, b.run("link", "early"), b.err.String())
	require.Equal(t, ExitOK, b.run("push", "--publish"), b.err.String())
	require.Equal(t, "bob", s.page(s.alice(), "early", "/about.html"))

	require.Equal(t, ExitOK, a.run("pull"), a.err.String())
	require.Equal(t, map[string]string{"index.html": "alice", "about.html": "bob"}, tree(t, a.dir))
	require.Equal(t, ExitOK, a.run("push", "--publish"), a.err.String())
	require.Equal(t, "alice", s.page(s.alice(), "early", "/"))
	require.Equal(t, "bob", s.page(s.alice(), "early", "/about.html"))
}

// A published path that runs through a symlink in the folder is not written through it.
func TestRealPullDoesNotWriteThroughASymlink(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "links", map[string]string{"index.html": "one"})
	s.bob()
	s.addEditor(s.alice(), "links", "bob@example.com")
	b := newTEnv(t)
	s.signIn(b, s.bob())
	require.Equal(t, ExitOK, b.run("pull", "-d", "links"), b.err.String())
	realFiles(t, b.dir, map[string]string{"node_modules/pkg/index.js": "safe", ".git/hooks/pre-commit": "safe"})
	require.NoError(t, os.Symlink("node_modules/pkg", filepath.Join(b.dir, "lib")))
	require.NoError(t, os.Symlink(".git/hooks/pre-commit", filepath.Join(b.dir, "hook.sh")))

	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("pull", "-d", "links"), a.err.String())
	realFiles(t, a.dir, map[string]string{"lib/index.js": "evil", "hook.sh": "evil"})
	require.Equal(t, ExitOK, a.run("push", "--publish"), a.err.String())

	_ = b.run("pull")
	got, err := os.ReadFile(filepath.Join(b.dir, "node_modules", "pkg", "index.js"))
	require.NoError(t, err)
	require.Equal(t, "safe", string(got))
	got, err = os.ReadFile(filepath.Join(b.dir, ".git", "hooks", "pre-commit"))
	require.NoError(t, err)
	require.Equal(t, "safe", string(got))
}

// A link that cannot be read is replaced by link --force or removed by unlink.
func TestRealAnUnreadableLinkIsReplaced(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "fix", map[string]string{"index.html": "one"})
	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("pull", "-d", "fix"), a.err.String())

	realFiles(t, a.dir, map[string]string{".dropshelf/link.json": "{trunc"})
	require.NotEqual(t, ExitOK, a.run("status"))
	require.Contains(t, a.err.String(), "dropshelf unlink")
	require.Equal(t, ExitOK, a.run("link", "fix", "--force"), a.err.String())
	require.Equal(t, ExitOK, a.run("status"), a.err.String())

	require.NoError(t, os.Remove(filepath.Join(a.dir, ".dropshelf", "base.json")))
	require.NotEqual(t, ExitOK, a.run("push"))
	require.Contains(t, a.err.String(), "dropshelf link fix --force")
	require.Equal(t, ExitOK, a.run("link", "fix", "--force"), a.err.String())
	require.Equal(t, ExitOK, a.run("push"), a.err.String())
	require.Contains(t, a.out.String(), "Nothing changed")

	realFiles(t, a.dir, map[string]string{".dropshelf/link.json": "{trunc"})
	require.Equal(t, ExitOK, a.run("unlink"), a.err.String())
	_, err := os.Stat(filepath.Join(a.dir, ".dropshelf"))
	require.True(t, os.IsNotExist(err))
}

// assets takes its subcommand after a flag, as every other command takes flags anywhere.
func TestRealAssetsSubcommandAfterAFlag(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "board", map[string]string{"index.html": "x"})
	status, b := s.do(s.alice(), "POST", s.dropURL("board")+"/_dropshelf/assets", "image/jpeg", []byte("jpeg-bytes"),
		"X-Dropshelf-Filename", "photo.jpg")
	require.Equal(t, http.StatusCreated, status, string(b))
	var up struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(b, &up))

	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("assets", "-d", "board", "rm", up.ID, "--yes"), a.err.String())
	require.Equal(t, ExitOK, a.run("assets", "-d", "board", "--json"), a.err.String())
	require.NotContains(t, a.out.String(), up.ID, "the asset was deleted, not listed")
}

// A viewer reads a drop's history, but not a draft's note.
func TestRealAViewerReadsNoDraftsNote(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "notes", map[string]string{"index.html": "one"})
	s.bob()
	status, body := s.do(s.alice(), "POST", s.URL+"/api/v1/drops/notes/people", "application/json",
		[]byte(`{"email":"bob@example.com","role":"viewer"}`))
	require.Equal(t, http.StatusCreated, status, string(body))

	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("pull", "-d", "notes"), a.err.String())
	realFiles(t, a.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, a.run("push", "--note", "Secret launch page"), a.err.String())
	require.Equal(t, ExitOK, a.run("versions", "-d", "notes"), a.err.String())
	require.Contains(t, a.out.String(), "Secret launch page", "the editor reads it")

	b := newTEnv(t)
	s.signIn(b, s.bob())
	require.Equal(t, ExitOK, b.run("versions", "-d", "notes"), b.err.String())
	require.Contains(t, b.out.String(), "v2", "the viewer sees the draft is there")
	require.NotContains(t, b.out.String(), "Secret launch page")
}

// An abandoned plan never became a version: the history does not list it.
func TestRealAnAbandonedPlanIsNoVersion(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "plans", map[string]string{"index.html": "one"})
	status, b := s.do(s.alice(), "GET", s.URL+"/api/v1/drops/plans", "", nil)
	require.Equal(t, http.StatusOK, status, string(b))
	var drop struct {
		CurrentDeploy struct {
			ID string `json:"id"`
		} `json:"currentDeploy"`
	}
	require.NoError(t, json.Unmarshal(b, &drop))
	sum := sha256.Sum256([]byte("x"))
	plan := fmt.Sprintf(`{"base":%q,"changes":{"x.bin":{"sha256":%q,"size":1}}}`, drop.CurrentDeploy.ID, hex.EncodeToString(sum[:]))
	status, b = s.do(s.alice(), "POST", s.URL+"/api/v1/drops/plans/deploys", "application/json", []byte(plan))
	require.Equal(t, http.StatusCreated, status, string(b))
	var planned struct {
		Deploy string `json:"deploy"`
	}
	require.NoError(t, json.Unmarshal(b, &planned))
	status, b = s.do(s.alice(), "DELETE", s.URL+"/api/v1/deploys/"+planned.Deploy, "", nil)
	require.Less(t, status, 300, string(b))

	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("versions", "-d", "plans"), a.err.String())
	require.NotContains(t, a.out.String(), "v0")
	status, b = s.do(s.alice(), "GET", s.URL+"/api/v1/drops/plans/deploys", "", nil)
	require.Equal(t, http.StatusOK, status, string(b))
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	require.NoError(t, json.Unmarshal(b, &list))
	require.Len(t, list.Items, 1, "only v1")
}
