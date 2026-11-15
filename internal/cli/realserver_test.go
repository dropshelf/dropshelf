package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/auth/authtest"
	srvconfig "github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/server"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/postgres"
)

// The CLI against the real server: the whole application dropshelf-server runs, built in process on
// a Postgres schema of its own and a temporary folder for storage, signed in through the same OIDC
// wiring production uses. The fake in clitest stays for what it is good at, answers on demand that a
// real server cannot be made to give (a lost commit, a hash that changes in flight); these tests hold
// the CLI to what the server actually does, so the fake cannot drift from it unnoticed.
//
// Assertions go through the CLI and the public API only, never through the fake's introspection.

const realDomain = "drop.localhost"

// realServer is one running instance and the members signed in to it.
type realServer struct {
	t      *testing.T
	URL    string       // the control plane, http://drop.localhost:<port>
	port   string       // the listener's port, which every drop's host shares
	HTTP   *http.Client // reaches the listener under any host name
	st     store.Store
	tokens map[string]string // a member's personal access token, by email
	iss    *authtest.Issuer  // the organisation's sign-in, for a test that signs in in a browser
}

// realOptions changes the instance's configuration before it starts: small limits make the paths
// that only large sites reach run in an ordinary test.
type realOptions func(*srvconfig.Config)

func newRealServer(t *testing.T, opts ...realOptions) *realServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	base := "http://" + realDomain + ":" + port

	dir := t.TempDir()
	dbURL := lifecycletest.PostgresURL(t)
	c, err := srvconfig.Parse([]byte(`
server:
  baseDomain: `+realDomain+`
  publicBaseURL: `+base+`
  spoolDir: `+filepath.Join(dir, "spool")+`
database:
  driver: postgres
  url: `+dbURL+`
storage:
  driver: fs
  fs: { root: `+filepath.Join(dir, "blobs")+` }
cache:
  dir: `+filepath.Join(dir, "cache")+`
auth:
  provider: none
platform:
  db: { enabled: true }
  assets: { enabled: true }
log: { level: error, format: text }
`), func(string) (string, bool) { return "", false })
	require.NoError(t, err)
	// Sign-in as production has it: OIDC sessions for browsers, bearer tokens for the CLI, and no
	// request without either.
	iss := authtest.New(t)
	c.Auth.Provider = "oidc"
	c.Auth.OIDC = iss.Config()
	c.Auth.Session.Secrets = []string{"0123456789abcdef0123456789abcdef"}
	c.Auth.Session.TTL = srvconfig.Duration(time.Hour)
	for _, o := range opts {
		o(c)
	}
	require.NoError(t, srvconfig.Validate(c))
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	app, err := server.Build(oidc.ClientContext(context.Background(), iss.Client()), c, quiet)
	require.NoError(t, err)
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 10 * time.Second}}
	srv.Start()
	t.Cleanup(func() {
		srv.Close()
		require.NoError(t, app.Close())
	})

	st, err := postgres.Open(dbURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	addr := ln.Addr().String()
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}}}
	return &realServer{t: t, URL: base, port: port, HTTP: hc, st: st, tokens: map[string]string{}, iss: iss}
}

// token is a personal access token for the member with this email, the member made on first use.
func (s *realServer) token(email, name string) string {
	s.t.Helper()
	if tok, ok := s.tokens[email]; ok {
		return tok
	}
	ctx := context.Background()
	now := time.Now()
	u := &store.User{ID: ulid.Make().String(), Email: email, Name: name, CreatedAt: now}
	require.NoError(s.t, s.st.Users().Create(ctx, u))
	plain, hash, prefix, err := auth.NewToken()
	require.NoError(s.t, err)
	require.NoError(s.t, s.st.Tokens().Create(ctx, &store.Token{ID: ulid.Make().String(), UserID: u.ID, Name: "cli test",
		TokenHash: hash, Prefix: prefix, ExpiresAt: now.Add(24 * time.Hour), CreatedAt: now}))
	s.tokens[email] = plain
	return plain
}

func (s *realServer) alice() string { return s.token("alice@example.com", "Alice") }
func (s *realServer) bob() string   { return s.token("bob@example.com", "Bob") }

// dropURL is a drop's own address.
func (s *realServer) dropURL(slug string) string {
	return "http://" + slug + "." + realDomain + ":" + s.port
}

// do sends one request as the member holding tok and answers the status and body.
func (s *realServer) do(tok, method, url, contentType string, body []byte, hdr ...string) (int, []byte) {
	s.t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	require.NoError(s.t, err)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := s.HTTP.Do(req)
	require.NoError(s.t, err)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	require.NoError(s.t, err)
	return res.StatusCode, b
}

// addDrop creates a drop from files through the zip route, as its owner, and waits for it to go live.
func (s *realServer) addDrop(owner, slug string, files map[string]string) {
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
	status, b := s.do(owner, "POST", s.URL+"/api/v1/drops?type=site&slug="+slug, "application/zip", buf.Bytes())
	require.Equal(s.t, http.StatusAccepted, status, string(b))
	var got struct {
		Deploy struct {
			ID string `json:"id"`
		} `json:"deploy"`
	}
	require.NoError(s.t, json.Unmarshal(b, &got))
	s.waitLive(owner, got.Deploy.ID)
}

func (s *realServer) waitLive(tok, deployID string) {
	s.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		status, b := s.do(tok, "GET", s.URL+"/api/v1/deploys/"+deployID, "", nil)
		require.Equal(s.t, http.StatusOK, status, string(b))
		var d struct{ Status, Error string }
		require.NoError(s.t, json.Unmarshal(b, &d))
		if d.Status == "live" {
			return
		}
		require.NotEqual(s.t, "failed", d.Status, d.Error)
		require.True(s.t, time.Now().Before(deadline), "deploy %s still %s", deployID, d.Status)
		time.Sleep(20 * time.Millisecond)
	}
}

// addEditor gives the member with this email edit rights on the drop. The member must exist first: a
// grant by email to someone who has never signed in is resolved at their sign-in, which members
// made in the store skip.
func (s *realServer) addEditor(owner, slug, email string) {
	s.t.Helper()
	_, ok := s.tokens[email]
	require.True(s.t, ok, "make %s a member before adding them", email)
	status, b := s.do(owner, "POST", s.URL+"/api/v1/drops/"+slug+"/people", "application/json",
		[]byte(fmt.Sprintf(`{"email":%q,"role":"editor"}`, email)))
	require.Equal(s.t, http.StatusCreated, status, string(b))
}

// page is what the drop's live address serves at path, fetched as the member holding tok.
func (s *realServer) page(tok, slug, path string) string {
	s.t.Helper()
	status, b := s.do(tok, "GET", s.dropURL(slug)+path, "", nil)
	require.Equal(s.t, http.StatusOK, status, string(b))
	return string(b)
}

// signIn makes e a machine signed in to the real instance as the member holding tok.
func (s *realServer) signIn(e *tenv, tok string) {
	s.t.Helper()
	e.http = s.HTTP
	e.stdin = tok + "\n"
	require.Equal(s.t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	e.stdin = ""
}

// realFiles writes files into dir.
func realFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}
}

// tree is a folder's files and their contents, leaving out the CLI's own .dropshelf/.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == linkDir {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			got[filepath.ToSlash(rel)] = string(b)
		}
		return nil
	}))
	return got
}

func TestRealFirstPushCreatesTheDropAndServesIt(t *testing.T) {
	s := newRealServer(t)
	a := newTEnv(t)
	s.signIn(a, s.alice())
	realFiles(t, a.dir, map[string]string{"index.html": "<h1>One</h1>", "css/site.css": "h1{}"})
	require.Equal(t, ExitOK, a.run("push", "--type", "site", "--slug", "first", "--note", "First version"), a.err.String())
	require.Contains(t, a.out.String(), "v1 of first is live")
	require.Equal(t, "<h1>One</h1>", s.page(s.alice(), "first", "/"))
	require.Equal(t, "h1{}", s.page(s.alice(), "first", "/css/site.css"))

	// Nothing changed: the second push sends nothing.
	require.Equal(t, ExitOK, a.run("push"), a.err.String())
	require.Contains(t, a.out.String(), "Nothing changed")
}

func TestRealAPushIsADraftUntilPublished(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "site", map[string]string{"index.html": "one", "app.js": "run()"})
	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("checkout", "1", "-d", "site", "."), a.err.String())
	require.Equal(t, map[string]string{"index.html": "one", "app.js": "run()"}, tree(t, a.dir))

	realFiles(t, a.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, a.run("push", "--note", "Fixed the title"), a.err.String())
	require.Contains(t, a.out.String(), "v2 of site is a draft")
	require.Equal(t, "one", s.page(s.alice(), "site", "/"), "the draft is not live")

	require.Equal(t, ExitOK, a.run("versions", "-d", "site"), a.err.String())
	require.Contains(t, a.out.String(), "Fixed the title")

	require.Equal(t, ExitOK, a.run("publish"), a.err.String())
	require.Equal(t, "two", s.page(s.alice(), "site", "/"))
	require.Equal(t, "run()", s.page(s.alice(), "site", "/app.js"), "the unchanged file was carried")
}

func TestRealTwoWriters(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "pair", map[string]string{"index.html": "page", "data.js": "1"})
	s.bob()
	s.addEditor(s.alice(), "pair", "bob@example.com")

	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("pull", "-d", "pair"), a.err.String())
	realFiles(t, a.dir, map[string]string{"index.html": "A was here"})
	require.Equal(t, ExitOK, a.run("push", "--note", "A's heading"), a.err.String())

	b := newTEnv(t)
	s.signIn(b, s.bob())
	require.Equal(t, ExitOK, b.run("pull", "-d", "pair"), b.err.String())
	realFiles(t, b.dir, map[string]string{"data.js": "2"})
	require.Equal(t, ExitOK, b.run("push", "--publish", "--note", "B's data"), b.err.String())

	// A's draft no longer sits on the live version: publishing it is refused, naming B.
	require.Equal(t, ExitConflict, a.run("publish"))
	require.Contains(t, a.err.String()+a.out.String(), "Bob")
	require.Equal(t, "page", s.page(s.alice(), "pair", "/"), "nothing of A's went live")

	// Pull brings B's file in and keeps A's change; then A publishes both.
	require.Equal(t, ExitOK, a.run("pull"), a.err.String())
	require.Equal(t, map[string]string{"index.html": "A was here", "data.js": "2"}, tree(t, a.dir))
	require.Equal(t, ExitOK, a.run("push", "--publish", "--note", "Both"), a.err.String())
	require.Equal(t, "A was here", s.page(s.alice(), "pair", "/"))
	require.Equal(t, "2", s.page(s.alice(), "pair", "/data.js"))
}

func TestRealPullStopsOnAConflictAndTheirsSettlesIt(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "clash", map[string]string{"index.html": "base"})
	s.bob()
	s.addEditor(s.alice(), "clash", "bob@example.com")
	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("pull", "-d", "clash"), a.err.String())
	b := newTEnv(t)
	s.signIn(b, s.bob())
	require.Equal(t, ExitOK, b.run("pull", "-d", "clash"), b.err.String())

	realFiles(t, b.dir, map[string]string{"index.html": "bob's"})
	require.Equal(t, ExitOK, b.run("push", "--publish"), b.err.String())
	realFiles(t, a.dir, map[string]string{"index.html": "alice's"})

	require.Equal(t, ExitConflict, a.run("pull"))
	require.Contains(t, a.out.String()+a.err.String(), "index.html")
	require.Equal(t, "alice's", tree(t, a.dir)["index.html"], "a conflicted pull writes nothing")

	require.Equal(t, ExitOK, a.run("pull", "--theirs", "index.html"), a.err.String())
	require.Equal(t, "bob's", tree(t, a.dir)["index.html"])
	require.Equal(t, ExitOK, a.run("push"), a.err.String())
	require.Contains(t, a.out.String(), "Nothing changed")
}

func TestRealRoundTripKeepsEveryFile(t *testing.T) {
	s := newRealServer(t)
	a := newTEnv(t)
	s.signIn(a, s.alice())
	files := map[string]string{
		"index.html":           "<p>home</p>",
		"empty.txt":            "",
		"deep/a/b/c/page.html": "deep",
		"naïve café.html":      "unicode",
		"img/logo.bin":         string([]byte{0, 1, 2, 255, 254, 0, 10, 13}),
		".well-known/ok.txt":   "kept",
	}
	realFiles(t, a.dir, files)
	realFiles(t, a.dir, map[string]string{".env": "SECRET=1", ".git/HEAD": "ref"})
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(a.dir, "outside")))
	require.Equal(t, ExitOK, a.run("push", "--type", "site", "--slug", "round"), a.err.String())
	require.Contains(t, a.err.String(), "Left out")

	b := newTEnv(t)
	s.signIn(b, s.alice())
	require.Equal(t, ExitOK, b.run("checkout", "1", "-d", "round", "."), b.err.String())
	require.Equal(t, files, tree(t, b.dir), "every file comes back as it was pushed, and nothing left out")
}

func TestRealManyFilesGoUnderTheInstancesZipCap(t *testing.T) {
	s := newRealServer(t, func(c *srvconfig.Config) { c.Deploy.MaxZipBytes = srvconfig.Bytes(zipBudget + 1<<20) })
	a := newTEnv(t)
	s.signIn(a, s.alice())
	files := map[string]string{"index.html": "x"}
	for i := range 30 {
		b := make([]byte, 1<<20)
		for j := range b {
			b[j] = byte(i*31 + j*7 + j/251)
		}
		files[fmt.Sprintf("img/%02d.bin", i)] = string(b)
	}
	realFiles(t, a.dir, files)
	require.Equal(t, ExitOK, a.run("push", "--type", "site", "--slug", "big"), a.err.String())
	require.Contains(t, a.out.String(), "v1 of big is live")
	require.Equal(t, files["img/29.bin"], s.page(s.alice(), "big", "/img/29.bin"))
}

func TestRealDatabaseRoundTrip(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "votes", map[string]string{"index.html": "x"})
	a := newTEnv(t)
	s.signIn(a, s.alice())

	a.stdin = `{"choice":"pizza","count":9007199254740993}`
	require.Equal(t, ExitOK, a.run("db", "put", "ballots", "b1", "-d", "votes"), a.err.String())
	a.stdin = `{"choice":"tacos"}`
	require.Equal(t, ExitOK, a.run("db", "put", "ballots", "b2", "-d", "votes"), a.err.String())
	a.stdin = ""

	require.Equal(t, ExitOK, a.run("db", "get", "ballots", "b1", "-d", "votes"), a.err.String())
	require.Contains(t, a.out.String(), "9007199254740993", "a large number keeps every digit")
	require.Equal(t, ExitOK, a.run("db", "find", "ballots", "-d", "votes", "--where", "choice==tacos", "--json"), a.err.String())
	require.Contains(t, a.out.String(), `"b2"`)
	require.NotContains(t, a.out.String(), `"b1"`)
	require.Equal(t, ExitOK, a.run("db", "-d", "votes"), a.err.String())
	require.Contains(t, a.out.String(), "ballots")

	backup := t.TempDir()
	require.Equal(t, ExitOK, a.run("db", "export", "--all", "-o", backup, "-d", "votes"), a.err.String())
	require.Equal(t, ExitOK, a.run("db", "wipe", "ballots", "--yes", "-d", "votes"), a.err.String())
	require.Equal(t, ExitFailure, a.run("db", "get", "ballots", "b1", "-d", "votes"))
	require.Equal(t, ExitOK, a.run("db", "import", backup, "--yes", "-d", "votes"), a.err.String())
	require.Equal(t, ExitOK, a.run("db", "get", "ballots", "b1", "-d", "votes"), a.err.String())
	require.Contains(t, a.out.String(), "9007199254740993")

	// A write that names a stale rev is refused and writes nothing.
	a.stdin = `{"choice":"sushi"}`
	require.Equal(t, ExitConflict, a.run("db", "put", "ballots", "b2", "--rev", "99", "-d", "votes"))
	a.stdin = ""
}

func TestRealAssets(t *testing.T) {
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
	require.Equal(t, ExitOK, a.run("assets", "-d", "board"), a.err.String())
	require.Contains(t, a.out.String(), "photo.jpg")

	require.Equal(t, ExitOK, a.run("assets", "get", up.ID, "-d", "board"), a.err.String())
	got, err := os.ReadFile(filepath.Join(a.dir, up.ID+"-photo.jpg"))
	require.NoError(t, err)
	require.Equal(t, "jpeg-bytes", string(got))

	out := t.TempDir()
	require.Equal(t, ExitOK, a.run("assets", "pull", "-o", out, "-d", "board"), a.err.String())
	got, err = os.ReadFile(filepath.Join(out, up.ID+"-photo.jpg"))
	require.NoError(t, err)
	require.Equal(t, "jpeg-bytes", string(got))

	require.Equal(t, ExitOK, a.run("assets", "rm", up.ID, "--yes", "-d", "board"), a.err.String())
	require.Equal(t, ExitOK, a.run("assets", "-d", "board", "--json"), a.err.String())
	require.NotContains(t, a.out.String(), up.ID)
}

func TestRealAViewerCannotPush(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "mine", map[string]string{"index.html": "alice's"})
	b := newTEnv(t)
	s.signIn(b, s.bob())
	realFiles(t, b.dir, map[string]string{"index.html": "bob's"})
	code := b.run("link", "mine")
	require.NotEqual(t, ExitOK, code, "bob may not see the drop's files")
	require.Equal(t, "alice's", s.page(s.alice(), "mine", "/"))
}

func TestRealWithoutASignInNothingIsSent(t *testing.T) {
	s := newRealServer(t)
	e := newTEnv(t)
	e.http = s.HTTP
	realFiles(t, e.dir, map[string]string{"index.html": "x"})
	require.Equal(t, ExitSignIn, e.run("push", "--type", "site", "--slug", "nope", "--instance", s.URL), e.err.String())
	require.Contains(t, e.err.String(), "not signed in")
	status, _ := s.do(s.alice(), "GET", s.URL+"/api/v1/drops/nope", "", nil)
	require.Equal(t, http.StatusNotFound, status)
	require.True(t, strings.HasPrefix(s.URL, "http://"+realDomain))
}

func TestRealVersionReadsTheInstancesVersion(t *testing.T) {
	s := newRealServer(t)
	a := newTEnv(t)
	s.signIn(a, s.alice())
	require.Equal(t, ExitOK, a.run("version"), a.err.String())
	require.Contains(t, a.out.String(), s.URL+" runs dev", "a test build of the server is version dev")
}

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
