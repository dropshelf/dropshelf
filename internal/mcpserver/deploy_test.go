package mcpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func TestDeploySiteFromFilesWaitsAndAnswersTheDrop(t *testing.T) {
	h := newHarness(t)
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "hello", "retention": "30d",
		"files": []map[string]any{{"path": "index.html", "content": "<h1>hi</h1>"}, {"path": "img.png", "content": base64.StdEncoding.EncodeToString([]byte{1, 2, 3}), "encoding": "base64"}}})
	require.False(t, res.IsError, text(res))
	drop := res.StructuredContent.(map[string]any)
	require.Equal(t, "https://hello.drop.example.com", drop["url"])
	require.Equal(t, "30d", drop["retention"])
	cur := drop["currentDeploy"].(map[string]any)
	require.Equal(t, "live", cur["status"])
	require.Equal(t, float64(2), cur["fileCount"])
	require.Equal(t, "mcp", cur["source"])
	require.Contains(t, text(res), "https://hello.drop.example.com")
}

func TestDeploySiteRedeploysAnExistingDropAndUploadsADraft(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "again", map[string]string{"index.html": "one"})
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "again", "files": []map[string]any{{"path": "index.html", "content": "two"}}})
	require.False(t, res.IsError, text(res))
	require.Equal(t, float64(2), res.StructuredContent.(map[string]any)["currentDeploy"].(map[string]any)["version"])

	res = call(t, alice, "deploy_site", map[string]any{"slug": "again", "draft": true, "files": []map[string]any{{"path": "index.html", "content": "three"}}})
	require.False(t, res.IsError, text(res))
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, float64(3), sc["version"])
	require.Equal(t, "https://v3--again.drop.example.com", sc["previewUrl"])
	require.Equal(t, float64(2), sc["drop"].(map[string]any)["currentDeploy"].(map[string]any)["version"], "the live version is unchanged")
}

func TestDeploySiteRefusesAmbiguousAndOversizedInput(t *testing.T) {
	h := newHarness(t)
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"files": []map[string]any{{"path": "index.html", "content": "x"}}, "zipBase64": "UEsFBgAAAAAAAAAAAAAAAAAAAAAAAA=="})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "exactly one of files or zipBase64")

	res = call(t, alice, "deploy_site", map[string]any{})
	require.True(t, res.IsError)

	big := strings.Repeat("a", 5<<20+1)
	res = call(t, alice, "deploy_site", map[string]any{"files": []map[string]any{{"path": "big.txt", "content": big}}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "5 MB")
	require.Contains(t, text(res), "curl", "the message points at the skill's recipe for anything bigger")
	// The instance's own limits are named, with the harness's values, so the agent knows what the
	// recipe can take before it tries (M7).
	require.Contains(t, text(res), fmt.Sprintf("limits.maxZipBytes is %d", 6<<20))
	require.Contains(t, text(res), fmt.Sprintf("limits.maxTotalBytes is %d", 8<<20))
	require.Equal(t, float64(413), res.StructuredContent.(map[string]any)["status"])
}

func TestDeploySiteReportsAFailedDeploy(t *testing.T) {
	h := newHarness(t)
	alice := h.session(t, "alice")
	// A zip with a symlink is refused by the server's inspection before the 202, as a 422.
	res := call(t, alice, "deploy_site", map[string]any{"zipBase64": base64.StdEncoding.EncodeToString(zipWithSymlink(t))})
	require.True(t, res.IsError)
	require.Equal(t, float64(422), res.StructuredContent.(map[string]any)["status"])
}

// A 4.5 MB inline file is under the tool's 5 MB cap, and its JSON request is over the SDK's default
// 4 MiB body limit, so it reaches the tool only because New raises that limit (M6).
func TestDeploySiteTakesAnInlineFileNearTheCap(t *testing.T) {
	h := newHarness(t)
	alice := h.session(t, "alice")
	n := 9 << 19 // 4.5 MiB
	res := call(t, alice, "deploy_site", map[string]any{"slug": "large", "files": []map[string]any{{"path": "index.html", "content": strings.Repeat("a", n)}}})
	require.False(t, res.IsError, text(res))
	cur := res.StructuredContent.(map[string]any)["currentDeploy"].(map[string]any)
	require.Equal(t, "live", cur["status"])
	require.Equal(t, float64(n), cur["totalBytes"])
}

func TestDeploySiteFromAZipGeneratesAName(t *testing.T) {
	h := newHarness(t)
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"zipBase64": base64.StdEncoding.EncodeToString(zipBytes(t, map[string]string{"index.html": "z"}))})
	require.False(t, res.IsError, text(res))
	drop := res.StructuredContent.(map[string]any)
	require.NotEmpty(t, drop["slug"])
	require.Equal(t, "live", drop["currentDeploy"].(map[string]any)["status"])
}

// The per-member byte quota refuses the upload with a problem naming the numbers, and the agent
// reads those numbers rather than a generic refusal.
func TestDeploySiteSurfacesTheStorageQuota(t *testing.T) {
	h := newHarness(t)
	h.svc.MaxLiveBytesPerUser = 10
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "quota", "files": []map[string]any{{"path": "index.html", "content": strings.Repeat("q", 100)}}})
	require.True(t, res.IsError)
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, float64(403), sc["status"])
	require.Equal(t, "Storage quota reached", sc["title"])
	require.Contains(t, text(res), "Your storage quota is 10 bytes and 0 are in use")
}

// Another member's public drop is visible, so the tool redeploys it, and the API refuses the
// redeploy as a permission answer rather than the tool creating a second drop under the name.
func TestDeploySiteLeavesTheRedeployDecisionToTheAPI(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "bob", "bobs", map[string]string{"index.html": "b"})
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "bobs", "files": []map[string]any{{"path": "index.html", "content": "a"}}})
	require.True(t, res.IsError)
	require.Equal(t, float64(403), res.StructuredContent.(map[string]any)["status"])
	require.NotContains(t, text(res), "no such drop")
}

// The endpoint is bearer-only, so the SDK's DNS rebinding guard, which refuses a localhost request
// with a foreign Host header, is off: behind a proxy the Host is the instance's public name (M6).
func TestServerAnswersAPublicHostOnALocalAddress(t *testing.T) {
	h := newHarness(t)
	hc := &http.Client{Transport: hostTransport{host: "drop.example.com", next: headerTransport{name: "alice", next: http.DefaultTransport}}}
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: h.srv.URL, HTTPClient: hc}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	res := call(t, s, "list_drops", map[string]any{})
	require.False(t, res.IsError, text(res))
}

type hostTransport struct {
	host string
	next http.RoundTripper
}

func (h hostTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = h.host
	return h.next.RoundTrip(r)
}

// zipWithSymlink is an archive whose one entry is a symlink, which the server's inspection refuses.
func zipWithSymlink(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fh := &zip.FileHeader{Name: "index.html", Method: zip.Store}
	fh.SetMode(os.ModeSymlink | 0o777)
	w, err := zw.CreateHeader(fh)
	require.NoError(t, err)
	_, err = w.Write([]byte("/etc/passwd"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// overriding answers the requests pattern (a ServeMux pattern) matches with answer and hands every
// other request to the API, for a harness whose API has one bad route.
func overriding(pattern string, answer http.HandlerFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		mux := http.NewServeMux()
		mux.Handle("/", next)
		mux.HandleFunc(pattern, answer)
		return mux
	}
}

func writeBody(w http.ResponseWriter, status int, contentType, body string) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// A draft is uploaded before its preview address is read, so a versions list that cannot be read
// is a tool error that says the draft exists, names it, and carries the list's status, never a
// success with an empty address.
func TestDeploySiteReportsADraftWhosePreviewCannotBeRead(t *testing.T) {
	h := newHarnessWrapped(t, overriding("GET /api/v1/drops/{slug}/deploys", func(w http.ResponseWriter, r *http.Request) {
		writeBody(w, http.StatusInternalServerError, "application/problem+json", `{"title":"Internal error","status":500}`)
	}))
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "prev", "draft": true, "files": []map[string]any{{"path": "index.html", "content": "d"}}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "v1 of prev was uploaded as a draft (deploy ")
	require.Contains(t, text(res), "its preview address could not be read: Internal error")
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, float64(500), sc["status"])
	require.Equal(t, "preview lookup failed", sc["title"])
	require.Equal(t, float64(1), sc["version"])
	id, _ := sc["deploy"].(string)
	require.NotEmpty(t, id)
	dep, err := h.st.Deploys().Get(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, store.DeployReady, dep.Status, "the draft the error names is really there")
}

// A versions list that answers but gives the draft no address is reported, not papered over.
func TestDeploySiteReportsADraftTheVersionsListGivesNoPreview(t *testing.T) {
	h := newHarnessWrapped(t, overriding("GET /api/v1/drops/{slug}/deploys", func(w http.ResponseWriter, r *http.Request) {
		writeBody(w, http.StatusOK, "application/json", `{"items":[{"id":"OTHER","version":1}]}`)
	}))
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "nopreview", "draft": true, "files": []map[string]any{{"path": "index.html", "content": "d"}}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "v1 of nopreview was uploaded as a draft (deploy ")
	require.Contains(t, text(res), "the versions list gives it no preview address")
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, float64(404), sc["status"])
	require.Equal(t, "no preview address", sc["title"])
}

// A deploy the API accepted with a 202 and then reports as failed while it is polled answers the
// deploy's own error text and the deploy itself.
func TestDeploySiteReportsADeployThatFailsAfterAcceptance(t *testing.T) {
	h := newHarnessWrapped(t, overriding("GET /api/v1/deploys/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeBody(w, http.StatusOK, "application/json", `{"id":"`+r.PathValue("id")+`","status":"failed","error":"the files could not be stored","version":1}`)
	}))
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "late", "files": []map[string]any{{"path": "index.html", "content": "l"}}})
	require.True(t, res.IsError)
	require.Equal(t, "the deploy failed: the files could not be stored", text(res))
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, float64(422), sc["status"])
	require.Equal(t, "deploy failed", sc["title"])
	require.Equal(t, "the files could not be stored", sc["detail"])
	dep := sc["deploy"].(map[string]any)
	require.Equal(t, "failed", dep["status"])
	require.NotEmpty(t, dep["id"])
}

// afterCreate passes every request to the API, and once the create has been answered, answers the
// requests pattern matches with answer: the route breaks after the upload, not before it.
func afterCreate(pattern string, answer http.HandlerFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		var created atomic.Bool
		broken := http.NewServeMux()
		broken.Handle("/", next)
		broken.HandleFunc(pattern, answer)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if created.Load() {
				broken.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
			if r.Method == http.MethodPost && r.URL.Path == "/api/v1/drops" {
				created.Store(true)
			}
		})
	}
}

// The deploy poll answers the drop by its stable id, so the tool answers from it: a drop read by
// name after the deploy went live, which fails here, is not needed, and its failure cannot turn a
// live deploy into a plain error an agent would retry.
func TestDeploySiteAnswersALiveDeployWhenTheDropCannotBeReadByName(t *testing.T) {
	h := newHarnessWrapped(t, afterCreate("GET /api/v1/drops/{slug}", func(w http.ResponseWriter, r *http.Request) {
		writeBody(w, http.StatusInternalServerError, "application/problem+json", `{"title":"Internal error","status":500}`)
	}))
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "readfail", "files": []map[string]any{{"path": "index.html", "content": "r"}}})
	require.False(t, res.IsError, text(res))
	drop := res.StructuredContent.(map[string]any)
	require.Equal(t, "readfail", drop["slug"])
	require.Equal(t, "live", drop["currentDeploy"].(map[string]any)["status"])
}

// A rename while the deploy runs, and another member taking the old name, leave the answer on the
// drop that was deployed: the poll resolves it by id, where a read by the old name would answer
// "no such drop" or the other member's drop.
func TestDeploySiteAnswersTheDeployedDropAfterARename(t *testing.T) {
	var h *harness
	var once sync.Once
	h = newHarnessWrapped(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/deploys/") {
				once.Do(func() {
					h.apiCall(t, "alice", "PATCH", "/api/v1/drops/before", jsonReader(t, map[string]any{"slug": "after"}), "application/json", 200)
					h.apiCall(t, "bob", "POST", "/api/v1/drops?type=site&slug=before", bytesReader(zipBytes(t, map[string]string{"index.html": "bob"})), "application/zip", 202)
				})
			}
			next.ServeHTTP(w, r)
		})
	})
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "before", "files": []map[string]any{{"path": "index.html", "content": "alice"}}})
	require.False(t, res.IsError, text(res))
	drop := res.StructuredContent.(map[string]any)
	require.Equal(t, "after", drop["slug"])
	require.Equal(t, "ALICE", drop["owner"].(map[string]any)["id"])
	require.Equal(t, "after is live at https://after.drop.example.com", text(res))
}

// A deploy the poll reports live with no drop, which the API answers when the drop row is gone, is
// a tool error that says the deploy went live and names it, never "no such drop" alone.
func TestDeploySiteReportsALiveDeployWhoseDropIsGone(t *testing.T) {
	h := newHarnessWrapped(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/api/v1/deploys/") {
				next.ServeHTTP(w, r)
				return
			}
			rec := httptest.NewRecorder()
			next.ServeHTTP(rec, r)
			var dep map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &dep))
			delete(dep, "drop")
			b, _ := json.Marshal(dep)
			writeBody(w, rec.Code, "application/json", string(b))
		})
	})
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "gone", "files": []map[string]any{{"path": "index.html", "content": "g"}}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "v1 of gone went live (deploy ")
	require.Contains(t, text(res), "the drop could not be read")
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, "gone", sc["slug"])
	require.Equal(t, float64(1), sc["version"])
	require.NotEmpty(t, sc["deploy"])
	require.Equal(t, "live", sc["deployStatus"])
}

// A poll that fails after the 202 leaves the upload accepted and its outcome unknown, and the tool
// error says so and names the deploy, so the agent looks before it uploads a second version.
func TestDeploySiteReportsAnAcceptedUploadWhosePollFails(t *testing.T) {
	h := newHarnessWrapped(t, overriding("GET /api/v1/deploys/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeBody(w, http.StatusInternalServerError, "application/problem+json", `{"title":"Internal error","status":500}`)
	}))
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "unknown", "files": []map[string]any{{"path": "index.html", "content": "u"}}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "v1 of unknown was accepted (deploy ")
	require.Contains(t, text(res), "its outcome could not be read: Internal error")
	require.Contains(t, text(res), "get_drop")
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, float64(500), sc["status"])
	require.Equal(t, "unknown", sc["slug"])
	require.Equal(t, float64(1), sc["version"])
	require.NotEmpty(t, sc["deploy"])
}

// The draft's preview is the one on the versions entry with the draft's deploy id: a list that
// holds another deploy under the same version number, which is what another drop under the name
// would answer, lends it no address.
func TestDeploySiteTakesADraftsPreviewOnlyFromItsOwnDeploy(t *testing.T) {
	h := newHarnessWrapped(t, overriding("GET /api/v1/drops/{slug}/deploys", func(w http.ResponseWriter, r *http.Request) {
		writeBody(w, http.StatusOK, "application/json", `{"items":[{"id":"OTHER","version":1,"previewUrl":"https://v1--someone-else.drop.example.com"}]}`)
	}))
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "mine-draft", "draft": true, "files": []map[string]any{{"path": "index.html", "content": "d"}}})
	require.True(t, res.IsError, text(res))
	require.NotContains(t, text(res), "someone-else")
	require.Contains(t, text(res), "the versions list gives it no preview address")
}

// hangUpTransport sends every request under hangUp's context, so cancelling it drops the agent's
// connection mid-call the way a client that goes away does, beneath anything the MCP client says.
type hangUpTransport struct {
	hangUp context.Context
	next   http.RoundTripper
}

func (h hangUpTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return h.next.RoundTrip(r.WithContext(h.hangUp))
}

// An agent that hangs up while deploy_site waits cancels the API request the tool is making, so the
// poll and the work behind it stop rather than run on for a caller who is gone.
func TestAClientThatHangsUpCancelsTheInProcessAPIRequest(t *testing.T) {
	reached, cancelled := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h := newHarnessWrapped(t, overriding("GET /api/v1/deploys/{id}", func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(reached) })
		select {
		case <-r.Context().Done():
			close(cancelled)
		case <-time.After(10 * time.Second):
		}
	}))
	hangUpCtx, hangUp := context.WithCancel(context.Background())
	hc := &http.Client{Transport: hangUpTransport{hangUp: hangUpCtx, next: headerTransport{name: "alice", next: http.DefaultTransport}}}
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: h.srv.URL, HTTPClient: hc, MaxRetries: -1}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	errc := make(chan error, 1)
	go func() {
		_, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "deploy_site",
			Arguments: map[string]any{"slug": "hangup", "files": []map[string]any{{"path": "index.html", "content": "h"}}}})
		errc <- err
	}()
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the tool never polled the deploy")
	}
	hangUp()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("the in-process API request was not cancelled when the agent hung up")
	}
	require.Error(t, <-errc)
}

// Retention and visibility shape a new drop only. On a redeploy they are not applied, and the
// answer says so and names the tools that change them, rather than a success that reads as if the
// drop were now private.
func TestDeploySiteSaysRetentionAndVisibilityWereNotAppliedOnARedeploy(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "kept", map[string]string{"index.html": "one"})
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "kept", "visibility": "restricted", "retention": "30d",
		"files": []map[string]any{{"path": "index.html", "content": "two"}}})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "kept is live at https://kept.drop.example.com; retention and visibility were not applied because the drop already existed: set_retention and set_visibility change them", text(res))
	drop := res.StructuredContent.(map[string]any)
	require.Equal(t, "public", drop["visibility"], "the redeploy left the visibility alone")
	require.Equal(t, []any{
		map[string]any{"input": "retention", "value": "30d", "tool": "set_retention"},
		map[string]any{"input": "visibility", "value": "restricted", "tool": "set_visibility"},
	}, drop["notApplied"])

	res = call(t, alice, "deploy_site", map[string]any{"slug": "kept", "draft": true, "visibility": "restricted",
		"files": []map[string]any{{"path": "index.html", "content": "three"}}})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "; visibility was not applied because the drop already existed: set_visibility changes it")
	require.Equal(t, []any{map[string]any{"input": "visibility", "value": "restricted", "tool": "set_visibility"}},
		res.StructuredContent.(map[string]any)["notApplied"])

	res = call(t, alice, "deploy_site", map[string]any{"slug": "fresh", "visibility": "restricted", "files": []map[string]any{{"path": "index.html", "content": "f"}}})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "restricted", res.StructuredContent.(map[string]any)["visibility"])
	require.NotContains(t, res.StructuredContent.(map[string]any), "notApplied", "a new drop takes both")
	require.NotContains(t, text(res), "not applied")
}

const pageWithMeta = `<!doctype html><html><head><title>Lunch vote</title><meta name="description" content="Where we eat on Friday"></head><body></body></html>`

// A name given to deploy_site names a new drop; the page's description fills in beside it. On a
// redeploy the name is not applied, and the answer names describe_drop as the tool that changes it
// (design 2026-10-18 section 2).
func TestDeploySiteTakesANameForANewDropOnly(t *testing.T) {
	h := newHarness(t)
	alice := h.session(t, "alice")
	res := call(t, alice, "deploy_site", map[string]any{"slug": "lunch", "name": "Team lunch", "files": []map[string]any{{"path": "index.html", "content": pageWithMeta}}})
	require.False(t, res.IsError, text(res))
	drop := res.StructuredContent.(map[string]any)
	require.Equal(t, "Team lunch", drop["name"])
	require.Equal(t, "Where we eat on Friday", drop["description"])

	res = call(t, alice, "deploy_site", map[string]any{"slug": "lunch", "name": "Other", "files": []map[string]any{{"path": "index.html", "content": "two"}}})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "; name was not applied because the drop already existed: describe_drop changes it")
	drop = res.StructuredContent.(map[string]any)
	require.Equal(t, "Team lunch", drop["name"])
	require.Equal(t, []any{map[string]any{"input": "name", "value": "Other", "tool": "describe_drop"}}, drop["notApplied"])
}
