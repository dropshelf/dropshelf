package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type problem struct {
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	// Code names a refusal the caller acts on by more than reading it, and ConnectURL is where to
	// connect when that is what it asks.
	Code       string `json:"code,omitempty"`
	ConnectURL string `json:"connectUrl,omitempty"`
}

func decode(res *http.Response, v any) error { return json.NewDecoder(res.Body).Decode(v) }

// fail turns a non-2xx API answer into a tool error. The text is the problem's title and detail,
// which the agents guide tells an agent to read first. Two answers get more.
//
// A 404 on a call whose path names a drop and nothing narrower is reported as "no such drop",
// never as a permission answer, because the API does not distinguish the two and this layer must
// not start to. slugName is that drop, and empty for any other call: a 404 on a viewer or a
// version under a drop that exists is the API's own answer, not a claim that the drop is missing.
//
// A 409 on a taken name carries the free alternatives the availability check gives the dashboard,
// so the agent picks one without a second round trip.
//
// The caller closes res.Body.
func (s *server) fail(ctx context.Context, hdr http.Header, tok string, res *http.Response, slugName string) (*mcp.CallToolResult, error) {
	var p problem
	if err := decode(res, &p); err != nil || p.Title == "" {
		// An empty body or one that is not a problem document still has a status, and the agent is
		// told that rather than handed an empty message.
		p = problem{Title: fmt.Sprintf("%d %s", res.StatusCode, http.StatusText(res.StatusCode)), Detail: p.Detail}
	}
	structured := map[string]any{"status": res.StatusCode, "title": p.Title, "detail": p.Detail}
	if p.Code != "" {
		structured["code"] = p.Code
	}
	if p.ConnectURL != "" {
		structured["connectUrl"] = p.ConnectURL
	}
	msg := p.Title
	if p.Detail != "" {
		msg += ": " + p.Detail
	}
	switch {
	case res.StatusCode == http.StatusNotFound && slugName != "":
		msg = "no such drop: " + slugName
		structured["title"] = "no such drop"
	case res.StatusCode == http.StatusConflict && p.Title == "Slug taken" && slugName != "":
		avail, failRes, err := s.getJSON(ctx, hdr, tok, "/api/v1/slugs/"+url.PathEscape(slugName))
		if err != nil {
			return nil, err
		}
		if failRes == nil {
			if sugg, ok := avail["suggestions"]; ok {
				structured["suggestions"] = sugg
				msg += fmt.Sprintf(" (free alternatives: %v)", sugg)
			}
		}
	}
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}, StructuredContent: structured}, nil
}
