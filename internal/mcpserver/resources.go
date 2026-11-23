package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dropshelf/dropshelf/internal/api"
)

const dropsURIPrefix = "dropshelf://drops/"

// resources are what an agent reads rather than calls: the guide, the instance's rules, and a
// drop by name so an agent can reference one without a tool call.
func (s *server) resources(srv *mcp.Server) {
	srv.AddResource(&mcp.Resource{URI: "dropshelf://docs/agents", Name: "agents guide", MIMEType: "text/markdown",
		Description: "How to deploy, redeploy, publish, share and delete drops on this instance."},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return contents("dropshelf://docs/agents", "text/markdown", string(s.cfg.AgentsGuide)), nil
		})
	srv.AddResource(&mcp.Resource{URI: "dropshelf://instance", Name: "instance", MIMEType: "application/json",
		Description: "The instance's rules: retention presets, upload and storage limits, how many versions a drop keeps, and which platform APIs drops may use."},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			// The same answer GET /api/v1/instance gives, features read now. InstanceRepr is plain
			// strings, numbers, booleans and string lists, so marshalling cannot fail.
			in := s.cfg.Instance
			in.Features = api.Features()
			instance, _ := json.Marshal(in)
			return contents("dropshelf://instance", "application/json", string(instance)), nil
		})
	// The platform guide, rendered for this instance: the same bytes get_platform_guide hands over when asked for all of it,
	// for a host that routes resources to the model (design section 9).
	srv.AddResource(&mcp.Resource{URI: platformGuideURI, Name: "platform guide", MIMEType: "text/markdown",
		Description: "How a drop on this instance can know who its visitor is and store and sync data, with this instance's switches and limits."},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{s.platformGuide()}}, nil
		})
	srv.AddResourceTemplate(&mcp.ResourceTemplate{URITemplate: dropsURIPrefix + "{slug}", Name: "drop", MIMEType: "application/json",
		Description: "One drop's metadata, as get_drop answers it."}, s.readDrop)
	s.typeGuideResources(srv)
}

// platformGuideURI names the platform guide wherever this server hands it over: the resource, and
// get_platform_guide with section all, which embeds the same contents.
const platformGuideURI = "dropshelf://docs/platform"

// platformGuide is the guide's one rendering as resource contents, for the resource and the tool.
func (s *server) platformGuide() *mcp.ResourceContents {
	return &mcp.ResourceContents{URI: platformGuideURI, MIMEType: "text/markdown", Text: string(s.cfg.PlatformGuide)}
}

// readDrop answers dropshelf://drops/{slug} with the drop get_drop would answer. A drop that does
// not exist, or that the caller may not see, is resource-not-found with the message "no such drop",
// the same answer the tools give, since the API does not distinguish the two.
func (s *server) readDrop(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	tok, err := resourceToken(req)
	if err != nil {
		return nil, err
	}
	uri := req.Params.URI
	slugName := strings.TrimPrefix(uri, dropsURIPrefix)
	if slugName == "" || strings.Contains(slugName, "/") {
		return nil, noSuchDrop(uri, slugName)
	}
	hdr := outer(req.Extra)
	res, err := s.c.do(ctx, hdr, tok, "GET", dropPath(slugName), nil, "")
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return nil, noSuchDrop(uri, slugName)
	}
	if res.StatusCode >= 300 {
		// fail gives the same text a tool would, the problem's title and detail or the bare status.
		failed, err := s.fail(ctx, hdr, tok, res, slugName)
		if err != nil {
			return nil, err
		}
		return nil, errors.New(resultText(failed))
	}
	var drop map[string]any
	if err := decode(res, &drop); err != nil {
		return nil, err
	}
	// A map decoded from JSON marshals back without error.
	b, _ := json.Marshal(drop)
	return contents(uri, "application/json", string(b)), nil
}

func contents(uri, mimeType, text string) *mcp.ReadResourceResult {
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: mimeType, Text: text}}}
}

// noSuchDrop is resource-not-found as the specification spells it (invalid params, with the URI in
// the data, which is what the SDK's own ResourceNotFoundError sends), so a client can tell a missing
// drop from a failed read, with the message the tools use.
func noSuchDrop(uri, slugName string) error {
	data, _ := json.Marshal(map[string]string{"uri": uri})
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("no such drop: %s", slugName), Data: data}
}
