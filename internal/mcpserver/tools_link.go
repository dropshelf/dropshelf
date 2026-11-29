package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dropshelf/dropshelf/internal/api"
)

type browserLinkIn struct {
	Slug    string `json:"slug" jsonschema:"the drop"`
	Version int    `json:"version,omitempty" jsonschema:"a version to open the preview of, such as a draft before publishing; without it the drop's own address"`
	Path    string `json:"path,omitempty" jsonschema:"the page to land on, a path on the drop's own address such as /about"`
}

func (s *server) linkTools() []toolSpec {
	if s.cfg.BrowserLinkTTL <= 0 {
		return nil
	}
	return []toolSpec{{"get_browser_link", s.browserLinkTool}}
}

// browserLinkTool hands an agent that has a browser of its own a one-time link that signs that browser
// in to one drop (design 2026-11-29), so it can look at what it built and use it, which
// fetch_from_drop, running no JavaScript, cannot show.
func (s *server) browserLinkTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "get_browser_link",
		Description: "Get a one-time link that signs a browser of your own in to one drop, so you can look at the page and use it: the drop's own address, or with version a draft's preview before publishing. " +
			fmt.Sprintf("Open the link in your browser tool. It works once, expires after %s if unopened, and the session it opens lasts %s and reaches this drop only, as the token's owner. ",
				minutes(s.cfg.BrowserLinkTTL), minutes(s.cfg.BrowserLinkSessionTTL)) +
			"Never show the link to anyone, and never write it into a reply, a comment or a file. With no browser, use fetch_from_drop.",
		Annotations: write}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in browserLinkIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		hdr := outer(req.Extra)
		body := map[string]any{}
		if in.Version != 0 {
			body["version"] = in.Version
		}
		if in.Path != "" {
			body["path"] = in.Path
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		res, err := s.c.do(ctx, hdr, tok, "POST", dropPath(in.Slug)+"/browser-links", bytes.NewReader(raw), "application/json")
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode >= 300 {
			fail, err := s.fail(ctx, hdr, tok, res, in.Slug)
			return fail, nil, err
		}
		var l api.BrowserLinkRepr
		if err := decode(res, &l); err != nil {
			return nil, nil, err
		}
		out := map[string]any{"url": l.URL, "expiresAt": l.ExpiresAt, "expiresInSeconds": l.ExpiresInSeconds, "sessionSeconds": l.SessionSeconds}
		summary := fmt.Sprintf("%s\nOpen this in your own browser within %s. It works once and signs that browser in to %s for %s. Do not show it or send it anywhere.",
			l.URL, minutes(time.Duration(l.ExpiresInSeconds)*time.Second), in.Slug, minutes(time.Duration(l.SessionSeconds)*time.Second))
		return ok(summary, out), out, nil
	})
}

// minutes says a duration in whole minutes, rounded up, as the CLI's note gives it.
func minutes(d time.Duration) string {
	m := int((d + time.Minute - 1) / time.Minute)
	if m == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", m)
}
