package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listDropsIn struct {
	All    bool   `json:"all,omitempty" jsonschema:"every drop on the instance; admins only"`
	Query  string `json:"query,omitempty" jsonschema:"a substring of the name"`
	Type   string `json:"type,omitempty" jsonschema:"only drops of this type (site); all drops when omitted"`
	Limit  int    `json:"limit,omitempty" jsonschema:"page size, 1 to 200; 50 when omitted"`
	Cursor string `json:"cursor,omitempty" jsonschema:"the nextCursor of the previous page, for the page after it"`
}

type slugIn struct {
	Slug string `json:"slug" jsonschema:"the drop's name, the first label of its address"`
}

func dropPath(slugName string) string { return "/api/v1/drops/" + url.PathEscape(slugName) }

func (s *server) listDropsTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "list_drops", Description: "The caller's own drops, newest update first, one page at a time. With all, every drop (admins only). A page with more after it carries nextCursor; pass it back as cursor for the next.",
		Annotations: readOnly, OutputSchema: s.dropPage}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in listDropsIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		q := url.Values{}
		if in.All {
			q.Set("all", "true")
		}
		if in.Query != "" {
			q.Set("q", in.Query)
		}
		if in.Type != "" {
			q.Set("type", in.Type)
		}
		// The API checks the range and the cursor, and its 400 is the tool error.
		if in.Limit != 0 {
			q.Set("limit", strconv.Itoa(in.Limit))
		}
		if in.Cursor != "" {
			q.Set("cursor", in.Cursor)
		}
		page, fail, err := s.getJSON(ctx, outer(req.Extra), tok, "/api/v1/drops?"+q.Encode())
		if err != nil || fail != nil {
			return fail, nil, err
		}
		items, _ := page["items"].([]any)
		summary := fmt.Sprintf("%d drops", len(items))
		if next, _ := page["nextCursor"].(string); next != "" {
			summary += "; more with cursor " + next
		}
		return ok(summary, page), page, nil
	})
}

func (s *server) getDropTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "get_drop", Description: "One drop: its address, owner, visibility, retention, expiry and current version, and for its owner and editors the live version's queries with their state.",
		Annotations: readOnly, OutputSchema: s.dropRead}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in slugIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		hdr := outer(req.Extra)
		drop, fail, err := s.dropFor(ctx, hdr, tok, in.Slug)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		note := ""
		if s.cfg.Instance.Platform.Connectors.Enabled {
			// A viewer's 404 here is not the drop's absence: they see the drop and not its queries.
			if qs, fail, err := s.getJSON(ctx, hdr, tok, dropPath(in.Slug)+"/queries"); err == nil && fail == nil {
				if items, _ := qs["queries"].([]any); len(items) > 0 {
					drop["queries"] = items
					note = queriesNote(items)
				}
			}
		}
		return ok(fmt.Sprintf("%s at %s", in.Slug, drop["url"])+note+unresolvedNote(drop), drop), drop, nil
	})
}

// dropFor reads one drop, with the 404 answered as "no such drop: <slug>".
func (s *server) dropFor(ctx context.Context, hdr http.Header, tok, slugName string) (map[string]any, *mcp.CallToolResult, error) {
	return s.readJSON(ctx, hdr, tok, dropPath(slugName), slugName)
}

func (s *server) listVersionsTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "list_versions", Description: "Every version of a drop, newest first, with its status, whether it is live, and its preview address when it can be looked at.",
		Annotations: readOnly}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in slugIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		page, fail, err := s.readJSON(ctx, outer(req.Extra), tok, dropPath(in.Slug)+"/deploys", in.Slug)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		items, _ := page["items"].([]any)
		return ok(fmt.Sprintf("%d versions of %s", len(items), in.Slug), page), page, nil
	})
}

func (s *server) listPeopleTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "list_people", Description: "The people a drop is shared with, each a viewer or an editor. Owner and admins only.", Annotations: readOnly}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in slugIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		// The people list names the drop and nothing narrower: its only 404 is the drop's.
		page, fail, err := s.readJSON(ctx, outer(req.Extra), tok, dropPath(in.Slug)+"/people", in.Slug)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		items, _ := page["items"].([]any)
		return ok(fmt.Sprintf("%d people on %s", len(items), in.Slug), page), page, nil
	})
}

// noArgs is the input of a tool that takes nothing; the SDK derives an empty object schema from it.
type noArgs struct{}

// platformGuideTool hands over the platform guide as the dropshelf://docs/platform resource itself,
// embedded in the result, so there is one document with one source (api.RenderPlatformGuide) and
// the tool is only the way to it every host's model will take. It declares no output schema on
// purpose: a host shows the model a tool's structured content in place of its text when there is
// both, and when this tool answered the instance's limits as structured content, Claude Code passed
// the model those limits and never the guide. The limits are in the guide, and in
// dropshelf://instance for a program that wants them as data.
func (s *server) platformGuideTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "get_platform_guide", Description: "How a drop on this instance can know who its visitor is and store and sync data: the platform guide rendered with this instance's switches and limits, returned as the dropshelf://docs/platform resource. Call it before building a drop that uses /_dropshelf/ APIs.",
		Annotations: readOnly}
	mcp.AddTool(srv, t, func(context.Context, *mcp.CallToolRequest, noArgs) (*mcp.CallToolResult, any, error) {
		// The pointer comes first for a host that drops embedded resources, so the model still learns
		// where the guide is. Claude Code passes the resource's text on, which is checked live.
		pointer := &mcp.TextContent{Text: "The platform guide follows as the resource " + platformGuideURI + ". If it is not shown, read that resource, or GET " +
			strings.TrimSuffix(s.cfg.PublicBaseURL, "/") + "/docs/platform.md. It is the full reference; its short start, five patterns and the rules that bite, is the resource " + skillStartURI + "."}
		return &mcp.CallToolResult{Content: []mcp.Content{pointer, &mcp.EmbeddedResource{Resource: s.platformGuide()}}}, nil, nil
	})
}
