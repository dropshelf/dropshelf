package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The review loop's tools (design 2026-10-24 section 7). Their flags are named for the case that is
// not the default, because an input is a Go struct whose schema the SDK infers and an omitted bool is
// false: reply_to_comment with only a body replies and leaves the comment as it is, and list_comments
// with only a slug lists what is still unresolved.

type listCommentsIn struct {
	Slug   string `json:"slug" jsonschema:"the drop's name, the first label of its address"`
	All    bool   `json:"all,omitempty" jsonschema:"include resolved comments; only unresolved ones when omitted"`
	Limit  int    `json:"limit,omitempty" jsonschema:"page size, 1 to 200; 50 when omitted"`
	Cursor string `json:"cursor,omitempty" jsonschema:"the nextCursor of the previous page, for the page after it"`
}

type addCommentIn struct {
	Slug          string `json:"slug" jsonschema:"the drop's name, the first label of its address"`
	Body          string `json:"body" jsonschema:"the comment, plain text; for a change request, one concrete thing to fix and where on the page"`
	ChangeRequest bool   `json:"change_request,omitempty" jsonschema:"make it a change request: something to fix, which shows as open until someone resolves it; a plain comment when omitted"`
}

type replyIn struct {
	Slug      string `json:"slug" jsonschema:"the drop's name, the first label of its address"`
	CommentID string `json:"comment_id" jsonschema:"the top-level comment to answer: its number on the drop (as people write #4, give 4) or its id, as list_comments shows them"`
	Body      string `json:"body,omitempty" jsonschema:"the reply, plain text; say what changed and in which version. Omit to resolve or reopen without a reply"`
	Resolve   bool   `json:"resolve,omitempty" jsonschema:"also mark the comment resolved, for a change request this reply says is fixed; the comment stays open when omitted"`
	Reopen    bool   `json:"reopen,omitempty" jsonschema:"reopen a resolved change request, when the fix did not hold"`
}

func commentPath(slugName, id string) string {
	return dropPath(slugName) + "/comments/" + url.PathEscape(id)
}

func (s *server) listCommentsTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "list_comments", Description: "A drop's comments, oldest first, each with its replies, its number on the drop (people write #4), the version it was written on and who resolved it. A change request (changeRequest true) asks for a fix; the rest is conversation. Only open change requests unless all is set. Read them before changing a drop: fix the change requests and leave the rest alone. Each comment's reactions (thumbsup, heart and so on) are how people agreed or acknowledged it; they are not change requests.",
		Annotations: readOnly}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in listCommentsIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		q := url.Values{}
		if !in.All {
			q.Set("openChangeRequests", "true")
		}
		if in.Cursor != "" {
			q.Set("cursor", in.Cursor)
		}
		// The API checks the range, and its 400 is the tool error.
		if in.Limit != 0 {
			q.Set("limit", strconv.Itoa(in.Limit))
		}
		page, fail, err := s.readJSON(ctx, outer(req.Extra), tok, dropPath(in.Slug)+"/comments?"+q.Encode(), in.Slug)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		items, _ := page["items"].([]any)
		what := "comment"
		if !in.All {
			what = "open change request"
		}
		if len(items) != 1 {
			what += "s"
		}
		// A page that is not the last says so, so its count is not read as the drop's.
		next, _ := page["nextCursor"].(string)
		where := in.Slug
		if next != "" {
			where = "this page of " + in.Slug
		}
		summary := fmt.Sprintf("%d %s on %s", len(items), what, where)
		if next != "" {
			summary += "; more with cursor " + next
		}
		return ok(summary, page), page, nil
	})
}

// addCommentTool writes a top-level comment, which is how an agent that reviewed a drop leaves what
// it found where the next person, or the next agent's list_comments, reads it. A pin on the page is
// placed in the dashboard or with the CLI: it needs the page's rendered layout, which no tool has.
func (s *server) addCommentTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "add_comment", Description: "Write a comment on a drop, as the token's owner; anyone who can open the drop may. With change_request it asks for a fix: it counts as open until resolved, and list_comments shows it to whoever changes the drop next. One comment per thing to fix. To answer, resolve or reopen a comment that is already there, use reply_to_comment.",
		Annotations: write}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in addCommentIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		hdr := outer(req.Extra)
		body, _ := json.Marshal(map[string]any{"body": in.Body, "changeRequest": in.ChangeRequest})
		res, err := s.c.do(ctx, hdr, tok, "POST", dropPath(in.Slug)+"/comments", bytes.NewReader(body), "application/json")
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusCreated {
			fail, err := s.fail(ctx, hdr, tok, res, in.Slug)
			return fail, nil, err
		}
		var out map[string]any
		if err := decode(res, &out); err != nil {
			return nil, nil, err
		}
		what := "comment"
		if in.ChangeRequest {
			what = "change request"
		}
		if n, ok := out["number"].(float64); ok {
			what += fmt.Sprintf(" #%d", int(n))
		}
		return ok(fmt.Sprintf("%s written on %s", what, in.Slug), out), out, nil
	})
}

func (s *server) replyToCommentTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "reply_to_comment", Description: "Answer a top-level comment on a drop, as the token's owner: reply with body, mark a change request resolved with resolve, or reopen one with reopen. After a deploy that fixes what a change request asked for, say what changed and pass resolve in the same call: the answer is the reply, with the comment it resolved as resolvedComment. resolve or reopen without a body answers the comment itself. Only a change request is resolved; other comments are conversation. The owner, an editor, an admin or the comment's author may resolve or reopen, and its author is told.",
		Annotations: write}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in replyIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		if in.Resolve && in.Reopen {
			return toolError("resolve and reopen are opposites: give one", map[string]any{"status": http.StatusBadRequest, "title": "resolve and reopen"}), nil, nil
		}
		if in.Body == "" && !in.Resolve && !in.Reopen {
			return toolError("nothing to do: give a body, resolve or reopen", map[string]any{"status": http.StatusBadRequest, "title": "nothing to do"}), nil, nil
		}
		hdr := outer(req.Extra)
		// The state change goes first: it is the step that is refused, for a comment that is no change
		// request or a caller who may not, and nothing is written before that refusal. It is also the
		// step that is safe to repeat, so a call sent again after a failed reply leaves one reply.
		method, done, key := "PUT", "resolved", "resolvedComment"
		if in.Reopen {
			method, done, key = "DELETE", "reopened", "reopenedComment"
		}
		var parent map[string]any
		if in.Resolve || in.Reopen {
			state, err := s.c.do(ctx, hdr, tok, method, commentPath(in.Slug, in.CommentID)+"/resolved", nil, "application/json")
			if err != nil {
				return nil, nil, err
			}
			defer func() { _ = state.Body.Close() }()
			if state.StatusCode != http.StatusOK {
				fail, err := s.fail(ctx, hdr, tok, state, "")
				if err != nil {
					return nil, nil, err
				}
				if tc, isText := fail.Content[0].(*mcp.TextContent); isText && in.Body != "" {
					tc.Text = "the comment was not " + done + ", and no reply was written: " + tc.Text
				}
				return fail, nil, nil
			}
			if err := decode(state, &parent); err != nil {
				return nil, nil, err
			}
		}
		var out map[string]any
		if in.Body != "" {
			res, err := s.c.do(ctx, hdr, tok, "POST", dropPath(in.Slug)+"/comments", jsonBody(map[string]string{"body": in.Body, "parentId": in.CommentID}), "application/json")
			if err != nil {
				return nil, nil, err
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusCreated {
				fail, err := s.fail(ctx, hdr, tok, res, "")
				if err != nil {
					return nil, nil, err
				}
				if tc, isText := fail.Content[0].(*mcp.TextContent); isText && parent != nil {
					tc.Text = "the comment is " + done + ", and the reply was not written: " + tc.Text
				}
				return fail, nil, nil
			}
			if err := decode(res, &out); err != nil {
				return nil, nil, err
			}
			// A reply has no number of its own: only a top-level comment is numbered.
			if out["number"] == nil {
				delete(out, "number")
			}
			if parent == nil {
				return ok(fmt.Sprintf("replied on %s", in.Slug), out), out, nil
			}
		}
		// With no reply, the answer is the comment itself.
		if out == nil {
			return ok(fmt.Sprintf("comment %s on %s", done, in.Slug), parent), parent, nil
		}
		// The reply's own resolved is null, as any reply's is. What the agent asked is the state of the
		// comment it answered, so that comment goes into the answer.
		on := map[string]any{}
		for _, k := range []string{"id", "number", "changeRequest", "resolved"} {
			on[k] = parent[k]
		}
		out[key] = on
		which := "the comment"
		if n, isNum := parent["number"].(float64); isNum {
			which = fmt.Sprintf("comment #%d", int(n))
		}
		return ok(fmt.Sprintf("replied on %s, and %s is %s", in.Slug, which, done), out), out, nil
	})
}

// unresolvedNote is the sentence write_drop_files and get_drop end with when the drop has unresolved
// comments, so an agent that touches a drop learns there is feedback waiting (design 2026-10-24
// section 7.1), and nothing when there is none.
func unresolvedNote(drop map[string]any) string {
	social, _ := drop["social"].(map[string]any)
	n, _ := social["openChangeRequests"].(float64)
	switch {
	case n == 1:
		return " 1 open change request on this drop; list_comments reads them."
	case n > 1:
		return fmt.Sprintf(" %d open change requests on this drop; list_comments reads them.", int(n))
	}
	return ""
}
