package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dropshelf/dropshelf/internal/api"
)

// createUploadIn names the drop a ticket uploads to, and for a new drop how it is made.
type createUploadIn struct {
	Slug       string `json:"slug" jsonschema:"the drop to create, or an existing site you may edit (as its owner, an editor or an admin) to upload a new version of"`
	Retention  string `json:"retention,omitempty" jsonschema:"for a new drop: whole days as Nd, or forever; the instance default when omitted"`
	Visibility string `json:"visibility,omitempty" jsonschema:"for a new drop: public, restricted or private; public when omitted"`
	Base       string `json:"base,omitempty" jsonschema:"for an existing drop that has been live: the version your files are built on, by its id or its number, the one you last wrote or read"`
	Note       string `json:"note" jsonschema:"one line, at most 200 characters: what this version changes and which comment or request it answers"`
	Type       string `json:"type,omitempty" jsonschema:"for a new drop: its type, such as site; required to create one"`
}

// uploadTicketOutput is create_upload's answer. It carries the ticket and, because a host may show
// the model this structured content instead of the text, the command and the next step as well.
func uploadTicketOutput() map[string]any {
	str := func(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
	return map[string]any{"type": "object", "required": []any{"ticket", "header", "uploadUrl", "slug", "newDrop", "expiresAt", "command", "next"},
		"properties": map[string]any{
			"ticket":     str("The secret, sent in the header named by header. Works once, until expiresAt."),
			"header":     str("Always X-Dropshelf-Upload."),
			"uploadUrl":  str("Where to POST the zip."),
			"slug":       str("The drop the ticket uploads to."),
			"newDrop":    map[string]any{"type": "boolean", "description": "Whether the upload will create the drop."},
			"expiresAt":  str("Ten minutes after the ticket was issued."),
			"notApplied": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "retention or visibility given for an existing drop, which an upload never changes."},
			"command":    str("The shell command that uploads. Replace SITE_DIR with the folder holding the built site, index.html at its top."),
			"next":       str("What to do with the upload's answer."),
		}}
}

// createUploadTool is the fast path for an agent with a shell (design 2026-10-03, uploads). A tool
// call carries only what the model writes into it, so write_drop_files costs the model every byte of the
// site; with a ticket the zip goes from disk with curl, and the call is a few hundred bytes.
//
// The description says to ask for a ticket only once the site is built, because a ticket lives ten
// minutes: an agent that asked first and built afterwards would find it expired.
func (s *server) createUploadTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "create_upload",
		Description: "Get a one-time ticket to upload a site you have built on disk with curl, instead of writing its files into write_drop_files. " +
			"Call this only when the site is finished and you are about to upload, never as a first step or before building: the ticket works for one upload and expires ten minutes after it is issued. " +
			"Run the command in the answer from the site's folder; it leaves dotfiles such as .git and .env out. The upload is a draft, for a new drop too (write_drop_files puts a new drop live at once); then call publish_version with the slug and the version the upload answered to publish it. " +
			"note says what the version changes; base, for a drop that has been live, is the version your files are built on. If you cannot run a shell, use write_drop_files instead.",
		Annotations: write, OutputSchema: uploadTicketOutput()}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in createUploadIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		hdr := outer(req.Extra)
		if strings.TrimSpace(in.Note) == "" {
			return invalidInput("note is required: say in one line what this version changes and which comment or request it answers"), nil, nil
		}
		// A new drop needs its type (design 2026-11-11 section 8.2): a ticket never makes one by default.
		if in.Type == "" {
			res, err := s.c.do(ctx, hdr, tok, "GET", dropPath(in.Slug), nil, "")
			if err != nil {
				return nil, nil, err
			}
			_ = res.Body.Close()
			if res.StatusCode == http.StatusNotFound {
				return invalidInput("no drop is named " + in.Slug + "; to create it give its type, such as site"), nil, nil
			}
		}
		base := in.Base
		if in.Slug != "" {
			id, fail, err := s.baseID(ctx, hdr, tok, in.Slug, in.Base)
			if err != nil || fail != nil {
				return fail, nil, err
			}
			base = id
		}
		body := map[string]any{"slug": in.Slug, "retention": in.Retention, "visibility": in.Visibility, "base": base, "note": in.Note}
		if in.Type != "" {
			body["type"] = in.Type
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		res, err := s.c.do(ctx, hdr, tok, "POST", "/api/v1/upload-tickets", bytes.NewReader(raw), "application/json")
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode >= 300 {
			// A taken name comes back with free alternatives, as from write_drop_files.
			fail, err := s.fail(ctx, hdr, tok, res, in.Slug)
			return fail, nil, err
		}
		var ticket api.UploadTicketRepr
		if err := decode(res, &ticket); err != nil {
			return nil, nil, err
		}
		// Dotfiles stay out, so a site folder that is also a repository does not publish its .git or .env.
		command := fmt.Sprintf("cd SITE_DIR && zip -qr - . -x '.*' -x '*/.*' | curl -sS -X POST %s -H %s -H 'Content-Type: application/zip' --data-binary @-",
			strconv.Quote(ticket.UploadURL), strconv.Quote(ticket.Header+": "+ticket.Ticket))
		next := fmt.Sprintf("A 202 answer is a draft: call publish_version with slug %q and version deploy.version from it to publish it. "+
			"The deploy is still pending in that answer, so its fileCount and totalBytes read 0 until it finishes; publish_version waits for it. "+
			"A 401 means the ticket is used or expired: call create_upload again, once you are ready to upload.", ticket.Slug)
		out := map[string]any{"ticket": ticket.Ticket, "header": ticket.Header, "uploadUrl": ticket.UploadURL, "slug": ticket.Slug,
			"newDrop": ticket.NewDrop, "expiresAt": ticket.ExpiresAt, "command": command, "next": next}
		if len(ticket.NotApplied) > 0 {
			out["notApplied"] = ticket.NotApplied
		}
		summary := fmt.Sprintf("Upload ticket for %s, valid once until %s. Run from the site's folder:\n%s\n%s",
			ticket.Slug, ticket.ExpiresAt.Format("15:04:05 MST"), command, next)
		return ok(summary, out), out, nil
	})
}
