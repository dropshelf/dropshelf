package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// errorDoc decodes stdout as exactly one JSON document and answers its "error" object.
func errorDoc(t *testing.T, out string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(out))
	var doc map[string]any
	require.NoError(t, dec.Decode(&doc), "stdout: %q", out)
	_, err := dec.Token()
	require.ErrorIs(t, err, io.EOF, "exactly one JSON document on stdout: %q", out)
	e, ok := doc["error"].(map[string]any)
	require.True(t, ok, "an error document: %q", out)
	return e
}

func TestJSONErrorIsOneDocumentOnStdout(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitFailure, e.run("get", "nosuch", "--json"))
	doc := errorDoc(t, e.out.String())
	require.Equal(t, "failure", doc["code"])
	require.Equal(t, float64(1), doc["exit"])
	require.NotEmpty(t, doc["message"])
	require.NotContains(t, doc["message"], "dropshelf: ")
	require.NotContains(t, doc, "details", "no details when there are none")
	require.Contains(t, e.err.String(), "dropshelf: ", "people watching still get the line")
}

func TestJSONPullConflictCarriesDetails(t *testing.T) {
	_, e := twoVersions(t)
	write(t, e.dir, map[string]string{"data.js": "mine"})
	require.Equal(t, ExitConflict, e.run("pull", "--json"))
	doc := errorDoc(t, e.out.String())
	require.Equal(t, "conflict", doc["code"])
	require.Equal(t, float64(4), doc["exit"])
	require.Equal(t, []any{"data.js"}, doc["details"].(map[string]any)["conflicts"])
}

// publishFirst is a transport that publishes Bob's version just before the push's commit, so the
// commit is held: something was published after the check push made.
type publishFirst struct {
	s    *clitest.Server
	base string
	done bool
}

func (p *publishFirst) RoundTrip(r *http.Request) (*http.Response, error) {
	if !p.done && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/commit") {
		p.done = true
		p.s.AddVersion("site", p.base, clitest.Bob, "Bob's", map[string]string{"index.html": "bob"}, true)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestJSONHeldPushPrintsOneDocument(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	e.http = &http.Client{Transport: &publishFirst{s: s, base: v1.ID}}
	require.Equal(t, ExitConflict, e.run("push", "--publish", "--json"), e.err.String())
	doc := errorDoc(t, e.out.String())
	require.Equal(t, "conflict", doc["code"])
	details := doc["details"].(map[string]any)
	require.Contains(t, details, "version")
	require.Contains(t, details, "previewUrl")
	require.Contains(t, details, "held")
}

func TestJSONUsageBeforeTheFlag(t *testing.T) {
	e := newTEnv(t)
	require.Equal(t, ExitUsage, e.run("push", "--nosuch", "--json"))
	require.Equal(t, "usage", errorDoc(t, e.out.String())["code"])
}

func TestJSONHelpIsNotAnError(t *testing.T) {
	e := newTEnv(t)
	require.Equal(t, ExitOK, e.run("push", "-h", "--json"))
	require.False(t, bytes.Contains(e.out.Bytes(), []byte(`"error"`)), e.out.String())
}

func TestErrorCodes(t *testing.T) {
	for exit, code := range map[int]string{ExitFailure: "failure", ExitUsage: "usage", ExitSignIn: "sign_in",
		ExitConflict: "conflict", ExitLimit: "limit", ExitFeatureOff: "feature_off"} {
		require.Equal(t, code, errorCode(exit))
	}
	require.True(t, jsonRequested([]string{"push", "--json"}))
	require.True(t, jsonRequested([]string{"-json", "push"}))
	require.True(t, jsonRequested([]string{"push", "--json=true"}))
	require.False(t, jsonRequested([]string{"push", "--json=false"}))
	require.False(t, jsonRequested([]string{"push", "--", "--json"}))
}

func TestJSONDbRmConflictPrintsOneDocument(t *testing.T) {
	_, e := dbEnv(t)
	write(t, e.dir, map[string]string{"stale.jsonl": `{"id":"b2","rev":1}` + "\n"})
	require.Equal(t, ExitConflict, e.run("db", "rm", "ballots", "--from", "stale.jsonl", "-d", "votes", "--json", "--yes"), e.err.String())
	doc := errorDoc(t, e.out.String())
	require.Equal(t, "conflict", doc["code"])
	require.Contains(t, doc["details"].(map[string]any), "report")
}

// An agent that puts --json first still gets a document, which says where the flag goes.
func TestJSONFlagBeforeTheCommand(t *testing.T) {
	e := newTEnv(t)
	require.Equal(t, ExitUsage, e.run("--json", "get", "x"))
	doc := errorDoc(t, e.out.String())
	require.Equal(t, "usage", doc["code"])
	require.Contains(t, doc["message"], "after the command")
}
