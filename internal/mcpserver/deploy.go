package mcpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dropshelf/dropshelf/internal/api"
)

// maxInline is the cap on an inline payload after decoding. A remote MCP server has nothing but the
// request to work with, and 5 MB is a build output; anything bigger is what the skill's curl recipe
// is for, and the refusal says so with the instance's own limits.
const maxInline = 5 << 20

type fileIn struct {
	Path     string `json:"path" jsonschema:"the path inside the site, index.html at the top"`
	Content  string `json:"content"`
	Encoding string `json:"encoding,omitempty" jsonschema:"utf8 (default) or base64"`
}

type deployIn struct {
	Slug       string   `json:"slug,omitempty" jsonschema:"the drop's name; omitted, one is generated. An existing drop you may edit (as its owner, an editor or an admin) is redeployed"`
	Retention  string   `json:"retention,omitempty" jsonschema:"1d to 365d, or forever; the instance default when omitted. Applies to a new drop only; on an existing drop it is not applied, the answer says so, and set_retention changes it"`
	Visibility string   `json:"visibility,omitempty" jsonschema:"public, restricted or private; public when omitted. Applies to a new drop only; on an existing drop it is not applied, the answer says so, and set_visibility changes it"`
	Name       string   `json:"name,omitempty" jsonschema:"the drop's name, at most 120 characters; omitted, the page's title names it. Applies to a new drop only; on an existing drop it is not applied, the answer says so, and describe_drop changes it, the description too"`
	Draft      bool     `json:"draft,omitempty" jsonschema:"upload without publishing; the answer carries the version and its preview address"`
	Files      []fileIn `json:"files,omitempty" jsonschema:"the site's files inline; exactly one of files or zipBase64"`
	ZipBase64  string   `json:"zipBase64,omitempty" jsonschema:"a zip of the site, base64; exactly one of files or zipBase64"`
}

// deployInput is deploy_site's input schema: the one the SDK infers from deployIn, with files a
// plain array. The SDK infers a slice as an array or null, a type union a client that takes one
// type per schema cannot read; files is optional, and leaving it out is how an agent sends none.
func deployInput() *jsonschema.Schema {
	s, err := jsonschema.For[deployIn](nil)
	if err != nil {
		panic("mcpserver: deploy_site's input schema: " + err.Error())
	}
	files := s.Properties["files"]
	files.Type, files.Types = "array", nil
	return s
}

// deployOutput is deploy_site's output schema: the drop for a published upload, or for a draft the
// version, its preview address and the drop as it stands, whose live version the draft left alone.
// Both branches are objects, which the type beside oneOf says for a client that reads only that.
// Either may carry notApplied, the inputs a redeploy did not apply.
func deployOutput(drop map[string]any) map[string]any {
	notApplied := map[string]any{"type": "array",
		"description": "inputs given for a drop that already existed, which the upload did not apply, each with the tool that changes it",
		"items": map[string]any{"type": "object", "required": []any{"input", "value", "tool"},
			"properties": map[string]any{"input": map[string]any{"type": "string"}, "value": map[string]any{"type": "string"}, "tool": map[string]any{"type": "string"}}}}
	published := map[string]any{}
	for k, v := range drop {
		published[k] = v
	}
	queries := map[string]any{"type": "array", "description": "the version's queries from _dropshelf/queries.yaml with their state; absent without the file",
		"items": portable(api.ResolvedSchema("QueryState"))}
	props := map[string]any{"notApplied": notApplied, "queries": queries}
	for k, v := range drop["properties"].(map[string]any) {
		props[k] = v
	}
	published["properties"] = props
	draft := map[string]any{"type": "object", "required": []any{"version", "previewUrl", "drop"},
		"properties": map[string]any{"version": map[string]any{"type": "integer"}, "previewUrl": map[string]any{"type": "string"}, "drop": drop, "notApplied": notApplied, "queries": queries}}
	return map[string]any{"type": "object", "oneOf": []any{published, draft}}
}

// notApplied names the inputs that shape a new drop only, when the upload was a redeploy that
// did not apply them: the text to append to the summary and the structured list, both empty when
// there is nothing to say. The API's redeploy route takes neither, and applying them with a PATCH
// after the upload would be a second write whose failure leaves a live new version beside an
// unchanged setting, which is more for an agent to untangle than a sentence naming the tool to call.
func notApplied(in deployIn, existed bool) (string, []any) {
	if !existed {
		return "", nil
	}
	var inputs, tools []string
	var list []any
	for _, f := range []struct{ input, value, tool string }{{"retention", in.Retention, "set_retention"}, {"visibility", in.Visibility, "set_visibility"}, {"name", in.Name, "describe_drop"}} {
		if f.value != "" {
			inputs, tools = append(inputs, f.input), append(tools, f.tool)
			list = append(list, map[string]any{"input": f.input, "value": f.value, "tool": f.tool})
		}
	}
	switch len(inputs) {
	case 0:
		return "", nil
	case 1:
		return fmt.Sprintf("; %s was not applied because the drop already existed: %s changes it", inputs[0], tools[0]), list
	default:
		return fmt.Sprintf("; %s were not applied because the drop already existed: %s change them",
			strings.Join(inputs, " and "), strings.Join(tools, " and ")), list
	}
}

func toolError(msg string, structured map[string]any) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}, StructuredContent: structured}
}

func invalidInput(msg string) *mcp.CallToolResult {
	return toolError(msg, map[string]any{"status": http.StatusBadRequest, "title": "invalid input"})
}

// payload turns the input into zip bytes, or a tool error the agent can act on. lim is the
// instance's own limits, which the size refusal names so the agent knows what the recipe can take.
func payload(in deployIn, lim api.LimitsRepr) ([]byte, *mcp.CallToolResult) {
	hasFiles, hasZip := len(in.Files) > 0, in.ZipBase64 != ""
	if hasFiles == hasZip {
		return nil, invalidInput("deploy_site takes exactly one of files or zipBase64")
	}
	tooBig := func(n int) *mcp.CallToolResult {
		return toolError(fmt.Sprintf("the payload is %d bytes after decoding and this tool takes at most 5 MB; zip the site and upload it with the skill's curl recipe, "+
			"which takes this instance's full limits: limits.maxZipBytes is %d and limits.maxTotalBytes is %d (see the dropshelf://instance resource)",
			n, lim.MaxZipBytes, lim.MaxTotalBytes),
			map[string]any{"status": http.StatusRequestEntityTooLarge, "title": "payload too large", "maxBytes": maxInline,
				"maxZipBytes": lim.MaxZipBytes, "maxTotalBytes": lim.MaxTotalBytes})
	}
	if hasZip {
		b, err := base64.StdEncoding.DecodeString(in.ZipBase64)
		if err != nil {
			return nil, invalidInput("zipBase64 is not valid base64: " + err.Error())
		}
		if len(b) > maxInline {
			return nil, tooBig(len(b))
		}
		return b, nil
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	total := 0
	for _, f := range in.Files {
		var content []byte
		switch strings.ToLower(f.Encoding) {
		case "", "utf8", "utf-8":
			content = []byte(f.Content)
		case "base64":
			b, err := base64.StdEncoding.DecodeString(f.Content)
			if err != nil {
				return nil, invalidInput(fmt.Sprintf("%s: not valid base64: %v", f.Path, err))
			}
			content = b
		default:
			return nil, invalidInput(fmt.Sprintf("%s: encoding must be utf8 or base64", f.Path))
		}
		total += len(content)
		if total > maxInline {
			return nil, tooBig(total)
		}
		w, err := zw.Create(f.Path)
		if err != nil {
			return nil, invalidInput(fmt.Sprintf("%s: %v", f.Path, err))
		}
		// A write to the zip writer lands in buf, which does not fail; Close below reports anything
		// the archive itself refuses.
		_, _ = w.Write(content)
	}
	if err := zw.Close(); err != nil {
		return nil, invalidInput(err.Error())
	}
	return buf.Bytes(), nil
}

func (s *server) deploySiteTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "deploy_site",
		Description: "Create a drop of type site, or upload a new version of one, and wait for it to be live. Give the site's files inline or as a base64 zip, at most 5 MB. With an existing drop you may edit the upload is a new version; with draft, it is uploaded without going live and the answer carries the version and its preview address. " +
			"Every byte here is written into the call, so: if you can run a shell and the site is on disk, use create_upload instead, which sends a zip with curl; and when you use this tool, put the files' content straight into the call rather than writing them to disk first.",
		Annotations: write, InputSchema: deployInput(), OutputSchema: deployOutput(s.drop)}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in deployIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		hdr := outer(req.Extra)
		body, fail := payload(in, s.cfg.Instance.Limits)
		if fail != nil {
			return fail, nil, nil
		}
		path, existed, fail, err := s.uploadPath(ctx, hdr, tok, in)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		accepted, fail, err := s.upload(ctx, hdr, tok, path, body, in.Slug)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		final, fail, err := s.await(ctx, hdr, tok, accepted.Deploy.ID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, err
			}
			return nil, nil, fmt.Errorf("%s but its outcome could not be read: %w; %s", accepted.named("was accepted"), err, lookFirst)
		}
		if fail != nil {
			return accepted.unknownOutcome(fail), nil, nil
		}
		status, _ := final["status"].(string)
		if status == "failed" {
			msg, _ := final["error"].(string)
			return toolError("the deploy failed: "+msg, map[string]any{"status": http.StatusUnprocessableEntity, "title": "deploy failed", "detail": msg, "deploy": final}), nil, nil
		}
		// The poll answers the drop it resolved by the deploy's stable drop id, so a rename while the
		// deploy ran, or another drop taking the old name, cannot change which drop this is. Reading
		// the drop again by name would, and its failure would hide a deploy that already happened.
		drop, _ := final["drop"].(map[string]any)
		if drop == nil {
			// The API leaves the drop out of a finished deploy only when the drop row is gone.
			return accepted.dropGone(in.Draft, status), nil, nil
		}
		slugName, _ := drop["slug"].(string)
		skipped, skippedList := notApplied(in, existed)
		if in.Draft {
			preview, fail, err := s.draftPreview(ctx, hdr, tok, slugName, accepted.Deploy.ID, accepted.Deploy.Version)
			if err != nil || fail != nil {
				return fail, nil, err
			}
			out := map[string]any{"version": accepted.Deploy.Version, "previewUrl": preview, "drop": drop}
			if skippedList != nil {
				out["notApplied"] = skippedList
			}
			if len(accepted.Queries) > 0 {
				out["queries"] = accepted.Queries
			}
			return ok(fmt.Sprintf("v%d of %s uploaded as a draft; preview at %s", accepted.Deploy.Version, slugName, preview)+queriesNote(accepted.Queries)+skipped, out), out, nil
		}
		if skippedList != nil {
			drop["notApplied"] = skippedList
		}
		if len(accepted.Queries) > 0 {
			drop["queries"] = accepted.Queries
		}
		return ok(fmt.Sprintf("%s is live at %s", slugName, drop["url"])+queriesNote(accepted.Queries)+skipped+unresolvedNote(drop), drop), drop, nil
	})
}

// uploadPath picks the route and its query, and says whether the drop already existed. A slug that names a drop the caller can see is
// redeployed, and the API decides whether they may. A slug that names nothing the caller can see is
// a create, where a taken name is a 409 with alternatives. Any other answer to the look-up is a
// refusal the agent is told about, rather than a guess that the drop is new.
func (s *server) uploadPath(ctx context.Context, hdr http.Header, tok string, in deployIn) (string, bool, *mcp.CallToolResult, error) {
	path, q := "/api/v1/drops", url.Values{}
	exists := false
	if in.Slug != "" {
		res, err := s.c.do(ctx, hdr, tok, "GET", dropPath(in.Slug), nil, "")
		if err != nil {
			return "", false, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		switch res.StatusCode {
		case http.StatusOK:
			exists = true
			// A new version names what it was built on (design 2026-11-11 section 6.9); deploy_site
			// builds on what is live now.
			var d struct {
				CurrentDeploy *struct {
					ID string `json:"id"`
				} `json:"currentDeploy"`
			}
			if err := json.NewDecoder(res.Body).Decode(&d); err == nil && d.CurrentDeploy != nil {
				q.Set("base", d.CurrentDeploy.ID)
			}
		case http.StatusNotFound:
		default:
			fail, err := s.fail(ctx, hdr, tok, res, in.Slug)
			return "", false, fail, err
		}
	}
	if exists {
		path = dropPath(in.Slug) + "/deploys"
	} else {
		// deploy_site uploads sites, so its creates name the type site.
		q.Set("type", "site")
		for k, v := range map[string]string{"slug": in.Slug, "retention": in.Retention, "visibility": in.Visibility, "name": in.Name} {
			if v != "" {
				q.Set(k, v)
			}
		}
	}
	if in.Draft {
		q.Set("publish", "false")
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return path, exists, nil, nil
}

type acceptedUpload struct {
	Deploy struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	} `json:"deploy"`
	Drop struct {
		Slug string `json:"slug"`
	} `json:"drop"`
	// Queries are the version's queries and their states, empty without a queries file.
	Queries []any `json:"queries"`
}

// lookFirst is where an agent looks when a failure after the 202 leaves the deploy's outcome
// unknown, before it uploads a second version.
const lookFirst = "get_drop or list_versions shows whether it went live, so look there rather than uploading again"

// named is the accepted upload as a sentence's subject: its version, the drop's name the 202
// gave, and the deploy id. Every failure after the 202 starts with it, because from there on the
// upload exists and an agent told only the failure would upload a second version.
func (a *acceptedUpload) named(what string) string {
	return fmt.Sprintf("v%d of %s %s (deploy %s)", a.Deploy.Version, a.Drop.Slug, what, a.Deploy.ID)
}

// reported is a tool error about the accepted upload, carrying its name, version and deploy id
// beside the failure's own status and title.
func (a *acceptedUpload) reported(msg string, structured map[string]any) *mcp.CallToolResult {
	structured["slug"], structured["version"], structured["deploy"] = a.Drop.Slug, a.Deploy.Version, a.Deploy.ID
	return toolError(msg, structured)
}

// unknownOutcome is a poll the API refused after the 202: the upload stands, and whether it went
// live is not known.
func (a *acceptedUpload) unknownOutcome(fail *mcp.CallToolResult) *mcp.CallToolResult {
	structured := map[string]any{}
	if sc, ok := fail.StructuredContent.(map[string]any); ok {
		for k, v := range sc {
			structured[k] = v
		}
	}
	return a.reported(fmt.Sprintf("%s but its outcome could not be read: %s; %s", a.named("was accepted"), resultText(fail), lookFirst), structured)
}

// dropGone is a deploy that finished, live or as a draft, whose drop the poll no longer names.
func (a *acceptedUpload) dropGone(draft bool, status string) *mcp.CallToolResult {
	what := "went live"
	if draft {
		what = "was uploaded as a draft"
	}
	detail := "the drop could not be read: the deploy's answer names no drop, which it does when the drop has been deleted"
	return a.reported(a.named(what)+" but "+detail,
		map[string]any{"status": http.StatusNotFound, "title": "no such drop", "detail": detail, "deployStatus": status})
}

// upload sends the zip and reads the 202. Any other answer is the API's refusal as a tool error:
// a taken name with its alternatives, a storage quota with its numbers, a rejected archive with the
// entry it names.
func (s *server) upload(ctx context.Context, hdr http.Header, tok, path string, body []byte, slugName string) (*acceptedUpload, *mcp.CallToolResult, error) {
	res, err := s.c.do(ctx, hdr, tok, "POST", path, bytes.NewReader(body), "application/zip")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusAccepted {
		fail, err := s.fail(ctx, hdr, tok, res, slugName)
		return nil, fail, err
	}
	var accepted acceptedUpload
	if err := decode(res, &accepted); err != nil {
		return nil, nil, err
	}
	return &accepted, nil, nil
}

// await long-polls the deploy until it is no longer pending or the context ends. Each poll asks
// the API to hold for up to 30 seconds, which the API caps at its own long-poll maximum.
func (s *server) await(ctx context.Context, hdr http.Header, tok, id string) (map[string]any, *mcp.CallToolResult, error) {
	for {
		dep, fail, err := s.getJSON(ctx, hdr, tok, "/api/v1/deploys/"+url.PathEscape(id)+"?wait=30s")
		if err != nil || fail != nil {
			return nil, fail, err
		}
		if st, _ := dep["status"].(string); st != "pending" {
			return dep, nil, nil
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// draftPreview reads a draft's own address from the versions list, where the API puts it, from the
// entry whose id is the draft's deploy id, so a list read by a name another drop has taken since
// cannot lend it another drop's address. The draft is already uploaded when this runs, so a list that cannot be read, or that gives the version
// no address, is a tool error saying the draft exists and naming it, and never a success carrying an
// address the tool does not have.
func (s *server) draftPreview(ctx context.Context, hdr http.Header, tok, slugName, deployID string, version int) (string, *mcp.CallToolResult, error) {
	uploaded := fmt.Sprintf("v%d of %s was uploaded as a draft (deploy %s)", version, slugName, deployID)
	reported := func(status int, title, detail string) *mcp.CallToolResult {
		return toolError(uploaded+" but "+detail, map[string]any{"status": status, "title": title, "detail": detail,
			"slug": slugName, "version": version, "deploy": deployID})
	}
	page, fail, err := s.readJSON(ctx, hdr, tok, dropPath(slugName)+"/deploys", slugName)
	if err != nil {
		return "", nil, fmt.Errorf("%s but its preview address could not be read: %w", uploaded, err)
	}
	if fail != nil {
		status, _ := fail.StructuredContent.(map[string]any)["status"].(int)
		return "", reported(status, "preview lookup failed", "its preview address could not be read: "+resultText(fail)), nil
	}
	items, _ := page["items"].([]any)
	for _, it := range items {
		v, _ := it.(map[string]any)
		if id, _ := v["id"].(string); id == deployID {
			if u, _ := v["previewUrl"].(string); u != "" {
				return u, nil, nil
			}
		}
	}
	return "", reported(http.StatusNotFound, "no preview address", "the versions list gives it no preview address"), nil
}

// resultText is the text of a tool result's first text block, whole.
func resultText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			return tc.Text
		}
	}
	return ""
}
