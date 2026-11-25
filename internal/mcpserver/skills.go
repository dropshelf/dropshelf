package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dropshelf/dropshelf/internal/api"
)

// The MCP Skills extension (SEP-2640, design section 10) on the pinned SDK's custom methods:
// skills/list and skills/get answer one skill, dropshelf, whose three files are ordinary resources
// with digests computed once from the bytes served. When the SDK's own skills package lands, its
// AddHandlers replaces the two handlers here and nothing on the wire changes.
const (
	skillsExtension = "io.modelcontextprotocol/skills"
	skillURI        = "skill://dropshelf/SKILL.md"
	skillRefURI     = "skill://dropshelf/references/platform.md"
	skillStartURI   = "skill://dropshelf/references/platform-patterns.md"
	skillTTLMs      = 300000
)

// skillFile is one row of the manifest: URI, sha256 digest and byte size of the bytes served.
type skillFile struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

// skillEntry is what skills/list and skills/get answer: the SKILL.md URI, every frontmatter field,
// and the complete manifest.
type skillEntry struct {
	URI         string            `json:"uri"`
	Frontmatter map[string]string `json:"frontmatter"`
	Resources   []skillFile       `json:"resources"`
}

type skillsListParams struct {
	mcp.ParamsBase
	Cursor string `json:"cursor,omitempty"` // accepted and ignored: there is one skill and one page
}

type skillsListResult struct {
	mcp.ResultBase
	ResultType string       `json:"resultType"`
	Skills     []skillEntry `json:"skills"`
	mcp.Cacheable
}

type skillsGetParams struct {
	mcp.ParamsBase
	URI string `json:"uri"`
}

type skillsGetResult struct {
	mcp.ResultBase
	ResultType string     `json:"resultType"`
	Skill      skillEntry `json:"skill"`
	mcp.Cacheable
}

// skillFiles are the three files served, bytes fixed at startup. SKILL.md is the frontmatter composed
// from api.SkillDescription plus the agents guide, which is the repository's
// skills/dropshelf/SKILL.md byte for byte (the parity test holds the frontmatter to those two
// fields); the references are the platform patterns, the same on every instance, and the platform
// guide rendered for this one.
func (s *server) skillFiles() map[string][]byte {
	head := "---\nname: dropshelf\ndescription: " + api.SkillDescription + "\n---\n"
	return map[string][]byte{
		skillURI:      append([]byte(head), s.cfg.AgentsGuide...),
		skillStartURI: api.PlatformPatternsMCP(),
		skillRefURI:   s.cfg.PlatformGuide,
	}
}

// digest is the manifest's form of a file's SHA-256.
func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (s *server) skillEntry(files map[string][]byte) skillEntry {
	return skillEntry{
		URI:         skillURI,
		Frontmatter: map[string]string{"name": "dropshelf", "description": api.SkillDescription},
		Resources: []skillFile{
			{URI: skillURI, Digest: digest(files[skillURI]), Size: len(files[skillURI])},
			{URI: skillStartURI, Digest: digest(files[skillStartURI]), Size: len(files[skillStartURI])},
			{URI: skillRefURI, Digest: digest(files[skillRefURI]), Size: len(files[skillRefURI])},
		},
	}
}

// skills registers the three files as resources and the two methods. The capability itself is
// declared in New, on the ServerOptions, because the SDK reads capabilities from there.
func (s *server) skills(srv *mcp.Server) {
	files := s.skillFiles()
	entry := s.skillEntry(files)
	for uri, b := range files {
		srv.AddResource(&mcp.Resource{URI: uri, Name: uri, MIMEType: "text/markdown", Description: "A file of the dropshelf skill, as skills/list lists it."},
			func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return contents(uri, "text/markdown", string(b)), nil
			})
	}
	cache := mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: "public"}
	// AddReceivingCustomMethod fails only for a name that shadows a standard method, which these
	// two are not, so a failure here is a programming error rather than a condition to handle.
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	must(mcp.AddReceivingCustomMethod(srv, "skills/list", func(context.Context, *mcp.ServerSession, *skillsListParams) (*skillsListResult, error) {
		return &skillsListResult{ResultType: "complete", Skills: []skillEntry{entry}, Cacheable: cache}, nil
	}))
	must(mcp.AddReceivingCustomMethod(srv, "skills/get", func(_ context.Context, _ *mcp.ServerSession, p *skillsGetParams) (*skillsGetResult, error) {
		// The SDK hands a request with no params member over as nil, and the handler runs in the
		// SDK's own goroutine, beyond any HTTP recover, so a dereference here would end the process.
		uri := ""
		if p != nil {
			uri = p.URI
		}
		if uri != skillURI {
			// Invalid params with the URI in the data, as the extension specifies: the host stops
			// loading rather than verifying an entry that is not there.
			data, _ := json.Marshal(map[string]string{"uri": uri})
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("unknown skill: %s", uri), Data: data}
		}
		return &skillsGetResult{ResultType: "complete", Skill: entry, Cacheable: cache}, nil
	}))
}
