package mcpserver

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

func toolListed(t *testing.T, h *harness, name string) bool {
	t.Helper()
	res, err := h.session(t, "alice").ListTools(context.Background(), nil)
	require.NoError(t, err)
	for _, tool := range res.Tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func TestGetBrowserLinkIsListedOnlyWhenLinksAreOn(t *testing.T) {
	require.False(t, toolListed(t, newHarness(t), "get_browser_link"))
	require.True(t, toolListed(t, newHarnessOpts(t, harnessOpts{links: true}), "get_browser_link"))
}

func TestGetBrowserLinkAnswersALink(t *testing.T) {
	h := newHarnessOpts(t, harnessOpts{links: true})
	h.seed(t, "alice", "lunch", map[string]string{"index.html": "<h1>lunch</h1>"})
	s := h.session(t, "alice")
	res := call(t, s, "get_browser_link", map[string]any{"slug": "lunch", "path": "/about"})
	require.False(t, res.IsError, text(res))
	out := res.StructuredContent.(map[string]any)
	link := out["url"].(string)
	require.True(t, strings.HasPrefix(link, "https://drop.example.com/auth/link?code=odl_"), link)
	require.EqualValues(t, 3600, out["sessionSeconds"])
	require.EqualValues(t, 3600, out["expiresInSeconds"])
	require.NotEmpty(t, out["expiresAt"])
	require.True(t, strings.HasPrefix(text(res), link+"\n"), "the link on a line of its own first")
	require.Contains(t, text(res), "Open this in your own browser within 60 minutes. It works once and signs that browser in to lunch for 60 minutes. Do not show it or send it anywhere.")

	u, err := url.Parse(link)
	require.NoError(t, err)
	row, err := h.st.BrowserLinks().Redeem(context.Background(), auth.HashToken(u.Query().Get("code")), h.now)
	require.NoError(t, err)
	require.Equal(t, "/about", row.Path, "the path reached the API")
	require.Equal(t, "ALICE", row.UserID)
}

func TestGetBrowserLinkToAVersionNeedsAnEditor(t *testing.T) {
	h := newHarnessOpts(t, harnessOpts{links: true})
	h.seed(t, "alice", "lunch", map[string]string{"index.html": "<h1>lunch</h1>"})
	d, err := h.st.Drops().GetBySlug(context.Background(), "lunch")
	require.NoError(t, err)
	require.NoError(t, h.st.Grants().Add(context.Background(), &store.Grant{DropID: d.ID, Email: "bob@example.com", Role: store.RoleViewer, AddedBy: "ALICE", AddedAt: h.now}))
	res := call(t, h.session(t, "bob"), "get_browser_link", map[string]any{"slug": "lunch", "version": 1})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "Only the drop's owner, an editor or an admin can open a version.")

	res = call(t, h.session(t, "alice"), "get_browser_link", map[string]any{"slug": "lunch", "version": 1})
	require.False(t, res.IsError, text(res))
}

func TestFetchFromDropPointsToGetBrowserLink(t *testing.T) {
	h := newHarnessOpts(t, harnessOpts{links: true, drops: http.NotFoundHandler()})
	res, err := h.session(t, "alice").ListTools(context.Background(), nil)
	require.NoError(t, err)
	for _, tool := range res.Tools {
		if tool.Name == "fetch_from_drop" {
			require.Contains(t, tool.Description, "With a browser of your own, get_browser_link signs it in instead.")
			return
		}
	}
	t.Fatal("fetch_from_drop not listed")
}

// The description says the lifetimes this instance is set to, not the defaults.
func TestGetBrowserLinkDescribesThisInstancesLifetimes(t *testing.T) {
	s := &server{cfg: Config{BrowserLinkTTL: 15 * time.Minute, BrowserLinkSessionTTL: 2 * time.Hour}}
	var desc string
	for _, spec := range s.tools() {
		if spec.name == "get_browser_link" {
			srv := mcp.NewServer(&mcp.Implementation{Name: "t"}, nil)
			spec.register(srv)
			desc = registeredDescription(t, srv, "get_browser_link")
		}
	}
	require.Contains(t, desc, "expires after 15 minutes if unopened, and the session it opens lasts 120 minutes")
	require.Empty(t, (&server{}).linkTools(), "no tool with links off")
}

// registeredDescription lists srv's tools through an in-process client and answers name's description.
func registeredDescription(t *testing.T, srv *mcp.Server, name string) string {
	t.Helper()
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	require.NoError(t, err)
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()
	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	for _, tool := range res.Tools {
		if tool.Name == name {
			return tool.Description
		}
	}
	return ""
}
