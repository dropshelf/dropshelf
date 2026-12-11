package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// jsonBody encodes a request body. The type is a map of strings because every body a tool sends is
// one, and json.Marshal cannot fail on that type, so there is no error to return.
func jsonBody(v map[string]string) *bytes.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

// patchDrop sends one PATCH and answers the drop. A 404 names slugName, the drop as the agent
// called it. conflictName is the name a 409 on a taken name looks up free alternatives for, which
// for a rename is the new one; it is empty for a change that cannot take a name.
func (s *server) patchDrop(ctx context.Context, hdr http.Header, tok, slugName string, body map[string]string, conflictName string) (*mcp.CallToolResult, any, error) {
	res, err := s.c.do(ctx, hdr, tok, "PATCH", dropPath(slugName), jsonBody(body), "application/json")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		name := slugName
		if res.StatusCode == http.StatusConflict && conflictName != "" {
			name = conflictName
		}
		fail, err := s.fail(ctx, hdr, tok, res, name)
		return fail, nil, err
	}
	var drop map[string]any
	if err := decode(res, &drop); err != nil {
		return nil, nil, err
	}
	return ok(fmt.Sprintf("%s updated", drop["slug"]), drop), drop, nil
}

type renameIn struct {
	Slug    string `json:"slug" jsonschema:"the drop's current name"`
	NewSlug string `json:"newSlug" jsonschema:"the new name; 1 to 53 lowercase letters, digits and hyphens"`
}

func (s *server) renameDropTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "rename_drop", Description: "Rename a drop. The old address stops answering at once. A taken name is refused with free alternatives. The owner, an editor or an admin may do this.",
		Annotations: write, OutputSchema: s.drop}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in renameIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		return s.patchDrop(ctx, outer(req.Extra), tok, in.Slug, map[string]string{"slug": in.NewSlug}, in.NewSlug)
	})
}

type updateIn struct {
	Slug        string  `json:"slug" jsonschema:"the drop's name, the first label of its address"`
	Name        *string `json:"name,omitempty" jsonschema:"at most 120 characters; an empty string clears it; omit to leave it"`
	Description *string `json:"description,omitempty" jsonschema:"at most 1000 characters, newlines allowed; an empty string clears it; omit to leave it"`
	Retention   string  `json:"retention,omitempty" jsonschema:"how long the drop lives from now: 1d to 365d, or forever; omit to leave it"`
}

// updateInput is update_drop's input schema: the one the SDK infers from updateIn, with the two
// optional text fields plain strings. The SDK infers a pointer as a string or null, a type union a
// client that takes one type per schema cannot read; leaving a field out is how an agent keeps it.
func updateInput() *jsonschema.Schema {
	sc, err := jsonschema.For[updateIn](nil)
	if err != nil {
		panic("mcpserver: update_drop's input schema: " + err.Error())
	}
	for _, k := range []string{"name", "description"} {
		sc.Properties[k].Type, sc.Properties[k].Types = "string", nil
	}
	return sc
}

func (s *server) updateDropTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "update_drop", Description: "Change a drop's name, description or retention; give the ones to change. The name and description are the words the dashboard shows for it (the address is rename_drop's), and each is taken from the page's title and meta description until set. Retention is how long the drop lives, and the clock restarts from now. The owner, an editor or an admin may do this; an editor may not make the drop end sooner. Who can open the drop is share_drop's.",
		Annotations: idempotent, InputSchema: updateInput(), OutputSchema: s.drop}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in updateIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		body := map[string]string{}
		if in.Name != nil {
			body["name"] = *in.Name
		}
		if in.Description != nil {
			body["description"] = *in.Description
		}
		if in.Retention != "" {
			body["retention"] = in.Retention
		}
		if len(body) == 0 {
			return toolError("nothing to change: give a name, a description or a retention", map[string]any{"status": http.StatusBadRequest, "title": "nothing to change"}), nil, nil
		}
		return s.patchDrop(ctx, outer(req.Extra), tok, in.Slug, body, "")
	})
}

// sharePerson is one person share_drop adds, with a role of their own, so a viewer and an editor go
// in one call.
type sharePerson struct {
	Email string `json:"email" jsonschema:"a bare address; the person need not have signed in yet"`
	Role  string `json:"role,omitempty" jsonschema:"viewer or editor; omit to add a viewer, or to keep the role of someone already added"`
}

type shareIn struct {
	Slug       string        `json:"slug" jsonschema:"the drop's name, the first label of its address"`
	Visibility string        `json:"visibility,omitempty" jsonschema:"public, restricted, or private (the owner and admins alone); omit to leave it"`
	Add        []sharePerson `json:"add,omitempty" jsonschema:"the people to share the drop with, each with a role of their own"`
	Remove     []string      `json:"remove,omitempty" jsonschema:"addresses to take off the drop, as the answer's items show them"`
}

// sharing answers who can open a drop after a call: its visibility beside the people list. The
// list's path names the drop and nothing narrower, so its 404 is no such drop.
//
// absent are the addresses a remove named that the drop did not have: said in the answer, so a
// mistyped address does not read as someone taken off.
func (s *server) sharing(ctx context.Context, hdr http.Header, tok, slugName, visibility string, absent []string) (*mcp.CallToolResult, any, error) {
	page, fail, err := s.readJSON(ctx, hdr, tok, dropPath(slugName)+"/people", slugName)
	if err != nil || fail != nil {
		return fail, nil, err
	}
	if visibility == "" {
		drop, fail, err := s.readJSON(ctx, hdr, tok, dropPath(slugName), slugName)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		visibility, _ = drop["visibility"].(string)
	}
	page["visibility"] = visibility
	items, _ := page["items"].([]any)
	msg := fmt.Sprintf("%s is %s, shared with %d people", slugName, visibility, len(items))
	if len(absent) > 0 {
		page["notOnDrop"] = absent
		msg += "; not removed, because the drop was not shared with them: " + strings.Join(absent, ", ")
	}
	return ok(msg, page), page, nil
}

// afterChanges puts what a share_drop call had already changed in front of the refusal that stopped
// it: the changes stand, and an agent that reads only the refusal would think nothing happened.
func afterChanges(fail *mcp.CallToolResult, done []string) *mcp.CallToolResult {
	if fail == nil || len(done) == 0 || len(fail.Content) == 0 {
		return fail
	}
	if tc, isText := fail.Content[0].(*mcp.TextContent); isText {
		tc.Text = "already changed and kept: " + strings.Join(done, ", ") + ". Then refused: " + tc.Text
	}
	return fail
}

// shareInput is share_drop's input schema: the one the SDK infers from shareIn, with the two lists
// plain arrays. The SDK infers a slice as an array or null, a type union a client that takes one
// type per schema cannot read.
func shareInput() *jsonschema.Schema {
	sc, err := jsonschema.For[shareIn](nil)
	if err != nil {
		panic("mcpserver: share_drop's input schema: " + err.Error())
	}
	for _, k := range []string{"add", "remove"} {
		sc.Properties[k].Type, sc.Properties[k].Types = "array", nil
	}
	return sc
}

func (s *server) shareDropTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "share_drop", Description: "Who can open a drop, read or changed in one call. visibility is every member (public), the owner, admins and the people added to it (restricted), or the owner and admins alone (private). add shares it with people, each as a viewer (may open a restricted drop) or an editor (may also deploy, publish, rename and manage its data); adding someone already added changes their role when one is given. remove takes addresses off, and the answer names any the drop was not shared with. Changes are made in that order, visibility, remove, add, and a refusal stops there, names the earlier ones, and they are kept. The answer is the drop's visibility and everyone it is shared with, each a viewer or an editor; with only the slug, nothing changes. Only the owner or an admin may do this.",
		Annotations: destructive, InputSchema: shareInput()}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in shareIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		hdr := outer(req.Extra)
		visibility := ""
		var done, absent []string
		if in.Visibility != "" {
			res, err := s.c.do(ctx, hdr, tok, "PATCH", dropPath(in.Slug), jsonBody(map[string]string{"visibility": in.Visibility}), "application/json")
			if err != nil {
				return nil, nil, err
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode >= 300 {
				fail, err := s.fail(ctx, hdr, tok, res, in.Slug)
				return fail, nil, err
			}
			var drop map[string]any
			if err := decode(res, &drop); err != nil {
				return nil, nil, err
			}
			visibility, _ = drop["visibility"].(string)
			done = append(done, "visibility is "+visibility)
		}
		for _, email := range in.Remove {
			res, err := s.c.do(ctx, hdr, tok, "DELETE", dropPath(in.Slug)+"/people/"+url.PathEscape(email), nil, "")
			if err != nil {
				return nil, nil, err
			}
			// A 404 is either an address the drop does not have, which is where a repeated remove ends
			// up, or a drop that does not exist. The list that follows tells the two apart: it answers
			// no such drop for the second.
			if res.StatusCode >= 300 && res.StatusCode != http.StatusNotFound {
				fail, err := s.fail(ctx, hdr, tok, res, "")
				_ = res.Body.Close()
				return afterChanges(fail, done), nil, err
			}
			if res.StatusCode == http.StatusNotFound {
				absent = append(absent, email)
			} else {
				done = append(done, "removed "+email)
			}
			_ = res.Body.Close()
		}
		for _, person := range in.Add {
			body := map[string]string{"email": person.Email}
			if person.Role != "" {
				body["role"] = person.Role
			}
			res, err := s.c.do(ctx, hdr, tok, "POST", dropPath(in.Slug)+"/people", jsonBody(body), "application/json")
			if err != nil {
				return nil, nil, err
			}
			// Adding an address already there is an update, not a conflict, so every refusal reaches the
			// agent: a bad address or role, the 200-person cap, a drop that is not there.
			if res.StatusCode >= 300 {
				fail, err := s.fail(ctx, hdr, tok, res, in.Slug)
				_ = res.Body.Close()
				return afterChanges(fail, done), nil, err
			}
			_ = res.Body.Close()
			done = append(done, "added "+person.Email)
		}
		return s.sharing(ctx, hdr, tok, in.Slug, visibility, absent)
	})
}

type publishIn struct {
	Slug    string `json:"slug" jsonschema:"the drop's name, the first label of its address"`
	Version int    `json:"version" jsonschema:"the version number from list_versions"`
}

// noVersion is the tool error for a version number the drop does not keep.
func noVersion(slugName string, version int) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("%s has no version %d", slugName, version)}},
		StructuredContent: map[string]any{"status": http.StatusNotFound, "title": "no such version"}}
}

func (s *server) publishVersionTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "publish_version", Description: "Make a kept version the live one, older or newer than the current, such as the draft an upload ticket made. The drop's address serves it at once, and the drop's retention counts again from now, so expiresAt moves. A version still being uploaded is waited for first. The owner, an editor or an admin may do this. " +
		"A draft goes live only if nothing was published after the version it was built on; otherwise the refusal says who published, when, and which files changed: read those files with read_drop_files as the live version has them, adapt your change, and write again with base set to the live version. After two refusals, tell the person.",
		Annotations: write, OutputSchema: s.drop}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in publishIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		hdr := outer(req.Extra)
		// The route names the deploy id; the agent knows the number. Resolve it through the list,
		// whose 404 is the drop's.
		page, fail, err := s.readJSON(ctx, hdr, tok, dropPath(in.Slug)+"/deploys", in.Slug)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		items, _ := page["items"].([]any)
		id, status := "", ""
		for _, it := range items {
			v, _ := it.(map[string]any)
			if n, _ := v["version"].(float64); n == float64(in.Version) {
				id, _ = v["id"].(string)
				status, _ = v["status"].(string)
			}
		}
		if id == "" {
			return noVersion(in.Slug, in.Version), nil, nil
		}
		// A version an upload ticket has just sent is still being written when the agent gets to this
		// call: curl's answer comes back as soon as the rows exist. Wait for it here rather than hand
		// the agent the API's "a deploy is in progress" to retry on.
		var failure string
		if status == "pending" {
			dep, fail, err := s.await(ctx, hdr, tok, id)
			if err != nil || fail != nil {
				return fail, nil, err
			}
			status, _ = dep["status"].(string)
			failure, _ = dep["error"].(string)
		}
		// A failed upload is said to be one, with its reason, rather than left to the API's "only a
		// ready version can be published", which reads as if the agent picked the wrong number.
		if status == "failed" {
			msg := fmt.Sprintf("v%d of %s failed to upload and cannot be published", in.Version, in.Slug)
			if failure != "" {
				msg += ": " + failure
			}
			return toolError(msg+". Fix the site and upload it again; the live version is unchanged.",
				map[string]any{"status": http.StatusConflict, "title": "upload failed", "detail": failure, "slug": in.Slug, "version": in.Version}), nil, nil
		}
		// The API's publish requires a declared media type from a session but not from a bearer;
		// declaring JSON with no body is harmless either way.
		res, err := s.c.do(ctx, hdr, tok, "POST", dropPath(in.Slug)+"/deploys/"+url.PathEscape(id)+"/publish", nil, "application/json")
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		// The list has just shown the drop, so a 404 here is the version, trimmed from the history
		// in between.
		if res.StatusCode == http.StatusNotFound {
			return noVersion(in.Slug, in.Version), nil, nil
		}
		if res.StatusCode >= 300 {
			// Something was published after this draft was started (design 2026-11-11 section 6.6):
			// the refusal says who, when, and which files, which is what the agent needs to bring
			// those changes in and write again.
			if res.StatusCode == http.StatusConflict {
				b, _ := io.ReadAll(res.Body)
				var refusal map[string]any
				if json.Unmarshal(b, &refusal) == nil && refusal["title"] == "Live version moved on" {
					detail, _ := refusal["detail"].(string)
					return toolError(fmt.Sprintf("v%d of %s was not published: %s. Read the files under changed with read_drop_files as the live version has them, adapt, and write again with base set to the live version; after two refusals, tell the person",
						in.Version, in.Slug, detail), refusal), nil, nil
				}
				res.Body = io.NopCloser(bytes.NewReader(b))
			}
			fail, err := s.fail(ctx, hdr, tok, res, "")
			return fail, nil, err
		}
		var drop map[string]any
		if err := decode(res, &drop); err != nil {
			return nil, nil, err
		}
		return ok(fmt.Sprintf("%s now serves v%d", in.Slug, in.Version), drop), drop, nil
	})
}

func (s *server) deleteDropTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "delete_drop", Description: "Delete a drop. The name is free at once and the files go on the next cleanup pass. Refused while a deploy is running. Only the owner or an admin may do this.",
		Annotations: destructive}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in slugIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		hdr := outer(req.Extra)
		res, err := s.c.do(ctx, hdr, tok, "DELETE", dropPath(in.Slug), nil, "")
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode >= 300 {
			fail, err := s.fail(ctx, hdr, tok, res, in.Slug)
			return fail, nil, err
		}
		out := map[string]any{"deleted": in.Slug}
		return ok(fmt.Sprintf("%s deleted", in.Slug), out), out, nil
	})
}
