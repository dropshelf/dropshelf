package mcpserver

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/api"
)

func skillsClient(t *testing.T) *mcp.Client {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	require.NoError(t, mcp.AddSendingCustomMethod[*skillsListParams, *skillsListResult](c, "skills/list"))
	require.NoError(t, mcp.AddSendingCustomMethod[*skillsGetParams, *skillsGetResult](c, "skills/get"))
	return c
}

// SEP-2640 as design section 10 takes it: the capability is declared, the one entry carries its
// frontmatter and a complete manifest, every file's digest and size are those of the bytes
// resources/read returns, and get answers the same entry by URI.
func TestSkillsAreListedAndVerifiable(t *testing.T) {
	h := newHarness(t)
	s := h.sessionWith(t, skillsClient(t), "alice")
	ctx := context.Background()
	caps := s.InitializeResult().Capabilities
	require.Contains(t, caps.Extensions, skillsExtension)
	require.NotNil(t, caps.Resources, "the extension rides on the resources capability")

	list, err := mcp.CallCustomMethod[*skillsListParams, *skillsListResult](ctx, s, "skills/list", &skillsListParams{})
	require.NoError(t, err)
	require.Equal(t, "complete", list.ResultType)
	require.Equal(t, 300000, list.TTLMs)
	require.Equal(t, "public", list.CacheScope)
	require.Len(t, list.Skills, 1)
	entry := list.Skills[0]
	require.Equal(t, skillURI, entry.URI)
	require.Equal(t, map[string]string{"name": "dropshelf", "description": api.SkillDescription}, entry.Frontmatter)
	require.Len(t, entry.Resources, 3)
	require.Equal(t, skillURI, entry.Resources[0].URI)
	require.Equal(t, skillStartURI, entry.Resources[1].URI, "the short start comes before the full reference")
	require.Equal(t, skillRefURI, entry.Resources[2].URI)
	for _, f := range entry.Resources {
		r, err := s.ReadResource(ctx, &mcp.ReadResourceParams{URI: f.URI})
		require.NoError(t, err, f.URI)
		require.Equal(t, "text/markdown", r.Contents[0].MIMEType)
		b := []byte(r.Contents[0].Text)
		require.Equal(t, f.Size, len(b), f.URI)
		require.Equal(t, f.Digest, digest(b), f.URI)
	}
	ref, err := s.ReadResource(ctx, &mcp.ReadResourceParams{URI: skillRefURI})
	require.NoError(t, err)
	require.Contains(t, ref.Contents[0].Text, "# platform", "the reference is the rendered guide, this instance's copy")
	start, err := s.ReadResource(ctx, &mcp.ReadResourceParams{URI: skillStartURI})
	require.NoError(t, err)
	require.Contains(t, start.Contents[0].Text, "# Platform patterns", "the short start is served as it is")

	got, err := mcp.CallCustomMethod[*skillsGetParams, *skillsGetResult](ctx, s, "skills/get", &skillsGetParams{URI: skillURI})
	require.NoError(t, err)
	require.Equal(t, entry, got.Skill)
	require.Equal(t, "complete", got.ResultType)

	_, err = mcp.CallCustomMethod[*skillsGetParams, *skillsGetResult](ctx, s, "skills/get", &skillsGetParams{URI: "skill://nope/SKILL.md"})
	var jerr *jsonrpc.Error
	require.ErrorAs(t, err, &jerr)
	require.EqualValues(t, jsonrpc.CodeInvalidParams, jerr.Code)
	require.Contains(t, jerr.Message, "unknown skill: skill://nope/SKILL.md")
}

// The served SKILL.md is the repository's, byte for byte: the frontmatter is composed from the one
// constant the parity test checks, and the body is the embedded agents guide.
func TestTheServedSkillFileIsTheRepositoryFile(t *testing.T) {
	repo, err := os.ReadFile("../../skills/dropshelf/SKILL.md")
	require.NoError(t, err)
	s := &server{cfg: Config{AgentsGuide: api.AgentsGuide(), PlatformGuide: []byte("x")}}
	require.Equal(t, string(repo), string(s.skillFiles()[skillURI]))
}

// A skills/get with no params member reaches the handler with a nil params pointer, since the SDK
// registers custom methods as taking missing params; it is an unknown skill like any other, never a
// dereference in the SDK's own goroutine, which no HTTP recover covers and which would end the
// process. The typed client always sends params, so the request is written by hand.
func TestSkillsGetWithoutParamsIsInvalidParams(t *testing.T) {
	h := newHarness(t)
	hc := &http.Client{Transport: headerTransport{name: "alice", next: http.DefaultTransport}}
	req, err := http.NewRequest("POST", h.srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"skills/get"}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := hc.Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), `"code":-32602`, string(body))
	require.Contains(t, string(body), "unknown skill", string(body))
}
