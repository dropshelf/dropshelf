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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/connector"
)

// The connector tools (connectors design 2026-10-26 section 14.3): discover what the caller may
// read, see a source's tables and columns, and try SQL before putting it in a drop's queries file.
// Each is the member route of the same name, run as the token's owner, so a source they may not use
// is unknown to them here as it is in the API.

type sourceIn struct {
	Name string `json:"name" jsonschema:"the source's name, as list_sources gives it"`
}

type runQueryIn struct {
	Source string            `json:"source" jsonschema:"the source's name, as list_sources gives it"`
	SQL    string            `json:"sql,omitempty" jsonschema:"for a database: one SELECT in the source's dialect; :name placeholders take values from params"`
	Params map[string]string `json:"params,omitempty" jsonschema:"values for the :name placeholders, as strings"`
	Tool   string            `json:"tool,omitempty" jsonschema:"for an MCP server: one of the tools the source allows, as describe_source lists them"`
	Args   map[string]any    `json:"args,omitempty" jsonschema:"the tool's arguments, as its input schema in describe_source names them"`
}

func (s *server) connectorTools() []toolSpec {
	if !s.cfg.Instance.Platform.Connectors.Enabled {
		return nil
	}
	return []toolSpec{
		{"list_sources", s.listSourcesTool},
		{"describe_source", s.describeSourceTool},
		{"run_query", s.runQueryTool},
	}
}

func sourcePath(name string) string { return "/api/v1/connectors/" + url.PathEscape(name) }

// sourceCall sends one request to a member connector route and decodes a 200, with a 404 answered
// as "no such source: <name>" and anything else as the API's problem.
func (s *server) sourceCall(ctx context.Context, hdr http.Header, tok, method, path, name string, body []byte) (map[string]any, *mcp.CallToolResult, error) {
	var rd io.Reader
	ct := ""
	if body != nil {
		rd, ct = bytes.NewReader(body), "application/json"
	}
	res, err := s.c.do(ctx, hdr, tok, method, path, rd, ct)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound && name != "" {
		return nil, toolError("no such source: "+name, map[string]any{"status": http.StatusNotFound, "title": "no such source",
			"detail": "No source by that name, or it is not one you may use; list_sources has those you may."}), nil
	}
	if res.StatusCode != http.StatusOK {
		fail, err := s.fail(ctx, hdr, tok, res, "")
		return nil, fail, err
	}
	var out map[string]any
	if err := decode(res, &out); err != nil {
		return nil, nil, err
	}
	return out, nil, nil
}

func (s *server) listSourcesTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "list_sources", Description: "The company data sources you may read from a drop. A database (kind sql) comes with its driver (the SQL dialect), your scope on it (everything, or the schemas and tables your grants name), and the grants that name you with their rules: policy (" + connector.PolicyWords() + ") and visibility (restricted: only restricted or private drops may run queries under that grant). An MCP server (kind mcp) comes with which tools a query may call (allow readonly: every tool that says it only reads; allow listed: the ones in tools; allow all: every tool, including one that writes) and whether you are connected (auth none needs no connection): its queries run with a member's own connection, so the server decides what each member sees. Call describe_source for a source's tables or tools.",
		Annotations: readOnly, OutputSchema: map[string]any{"type": "object", "required": []any{"sources"},
			"properties": map[string]any{"sources": map[string]any{"type": "array", "items": portable(api.ResolvedSchema("MemberSource"))}}}}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		out, fail, err := s.sourceCall(ctx, outer(req.Extra), tok, "GET", "/api/v1/connectors", "", nil)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		items, _ := out["sources"].([]any)
		names := make([]string, 0, len(items))
		for _, it := range items {
			if m, ok := it.(map[string]any); ok {
				n, _ := m["name"].(string)
				names = append(names, n)
			}
		}
		summary := fmt.Sprintf("%d sources you may use", len(items))
		if len(items) == 1 {
			summary = "1 source you may use"
		}
		if len(names) > 0 {
			summary += ": " + strings.Join(names, ", ")
		}
		return ok(summary, out), out, nil
	})
}

func (s *server) describeSourceTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "describe_source", Description: "What a source holds, so the query you write names real things. For a database: the tables and views your grants admit, with their columns and types; a table you may read only through a view is not listed, so read it through the view. For an MCP server: the tools a query may call, each with its description and the schema of its arguments, read with your own connection; if you are not connected the error says where to connect. No rows; run_query reads some.",
		Annotations: readOnly}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in sourceIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		out, fail, err := s.sourceCall(ctx, outer(req.Extra), tok, "GET", sourcePath(in.Name), in.Name, nil)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		if tools, isTools := out["tools"].([]any); isTools {
			return ok(fmt.Sprintf("%s: %d tools a query may call", in.Name, len(tools)), out), out, nil
		}
		rels, _ := out["relations"].([]any)
		return ok(fmt.Sprintf("%s: %d tables and views you may read", in.Name, len(rels)), out), out, nil
	})
}

func (s *server) runQueryTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "run_query", Description: "Try a query before putting it in a drop's _dropshelf/queries.yaml. On a database: one SELECT, checked as a deploy checks a drop's queries (your scope, a view's tables only through the view, read only, no denied functions), never cached, at most 100 rows; viewer parameters (:viewer_email and the like) are your own. On an MCP server: one tool the source allows, with its args, called once with your own connection; the answer's result is what the tool returned, and a source that allows all tools may run one that writes.",
		// A SELECT changes nothing, but the tool of an MCP source is the source's to allow, and one that
		// allows all tools may run a tool that writes. The hint covers the most a call can do.
		Annotations: anyRequest, OutputSchema: queryAnswerSchema()}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in runQueryIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		payload := map[string]any{"sql": in.SQL, "params": in.Params}
		if in.Tool != "" {
			if in.SQL != "" {
				return invalidInput("give sql for a database or tool for an MCP server, not both"), nil, nil
			}
			args := in.Args
			if args == nil {
				args = map[string]any{}
			}
			payload = map[string]any{"tool": in.Tool, "args": args}
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, nil, err
		}
		out, fail, err := s.sourceCall(ctx, outer(req.Extra), tok, "POST", sourcePath(in.Source)+"/run", in.Source, body)
		if err != nil || fail != nil {
			return fail, nil, err
		}
		if in.Tool != "" {
			return ok(fmt.Sprintf("%s answered on %s, with your own connection", in.Tool, in.Source), out), out, nil
		}
		rows, _ := out["rows"].([]any)
		what := "rows"
		if len(rows) == 1 {
			what = "row"
		}
		return ok(fmt.Sprintf("%d %s from %s", len(rows), what, in.Source), out), out, nil
	})
}

// queryAnswerSchema is the API's QueryAnswer with a cell spelled as one of each JSON type rather
// than the empty schema the API document uses: a json column passes through as any value, and a
// client that takes one type per schema cannot read an untyped one.
func queryAnswerSchema() map[string]any {
	s := portable(api.ResolvedSchema("QueryAnswer"))
	var cell []any
	for _, ty := range []string{"string", "number", "boolean", "null", "object", "array"} {
		cell = append(cell, map[string]any{"type": ty})
	}
	rows := s["properties"].(map[string]any)["rows"].(map[string]any)
	row := rows["items"].(map[string]any)
	row["items"] = map[string]any{"anyOf": cell, "description": "a cell: text, a number, true or false, null, or a json column's value"}
	// A tool call's result is whatever the tool returned: the same spelling, for the same reason.
	if props, ok := s["properties"].(map[string]any); ok {
		if _, has := props["result"]; has {
			props["result"] = map[string]any{"anyOf": cell, "description": "for a tool call on an MCP server: what the tool returned"}
		}
	}
	return s
}

// queriesNote is the summary's word on a version's queries, by state, empty without any: an agent
// reads that one waits for an admin without opening the dashboard.
func queriesNote(qs []any) string {
	if len(qs) == 0 {
		return ""
	}
	count := map[string]int{}
	for _, q := range qs {
		if m, ok := q.(map[string]any); ok {
			st, _ := m["state"].(string)
			count[st]++
		}
	}
	var parts []string
	for _, st := range []struct{ state, words string }{
		{"approved", "approved"}, {"pending", "waiting for an admin"}, {"denied", "denied"}, {"blocked", "blocked since its source's access changed"},
	} {
		if n := count[st.state]; n > 0 {
			noun := "queries"
			if n == 1 {
				noun = "query"
			}
			parts = append(parts, fmt.Sprintf("%d %s %s", n, noun, st.words))
		}
	}
	return "; " + strings.Join(parts, ", ")
}

// withQueries is a drop's schema with the queries property an answer may carry, items as given.
func withQueries(drop map[string]any, items map[string]any, description string) map[string]any {
	out := map[string]any{}
	for k, v := range drop {
		out[k] = v
	}
	props := map[string]any{"queries": map[string]any{"type": "array", "description": description, "items": items}}
	for k, v := range drop["properties"].(map[string]any) {
		props[k] = v
	}
	out["properties"] = props
	return out
}
