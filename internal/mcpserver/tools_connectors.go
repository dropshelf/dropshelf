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
	Params map[string]string `json:"params,omitempty" jsonschema:"for sql: values for the :name placeholders, as strings"`
	Tool   string            `json:"tool,omitempty" jsonschema:"for an MCP server: one of the tools the source allows, as describe_source lists them"`
	Args   map[string]any    `json:"args,omitempty" jsonschema:"the tool's arguments, as its input schema in describe_source names them"`
	Path   string            `json:"path,omitempty" jsonschema:"for an API: the call's path, added to the source's base address, such as /repos/acme/site/issues"`
	Method string            `json:"method,omitempty" jsonschema:"for an API: GET (the default) or POST"`
	Query  json.RawMessage   `json:"query,omitempty" jsonschema:"for an API: the call's query string, as an object of names and values; a list repeats the name"`
	Body   json.RawMessage   `json:"body,omitempty" jsonschema:"for an API: the JSON body of a POST, as an object"`
	Pick   string            `json:"pick,omitempty" jsonschema:"for an API: a dotted path into the answer, such as data.items; the rest is dropped"`
	Fields []string          `json:"fields,omitempty" jsonschema:"for an API: the keys to keep of the answer, or of each item of a list"`
}

// runQueryInput is run_query's input with its list spelled as one type, which every client reads.
func runQueryInput() *jsonschema.Schema {
	s, err := jsonschema.For[runQueryIn](nil)
	if err != nil {
		panic("mcpserver: run_query's input schema: " + err.Error())
	}
	f := s.Properties["fields"]
	f.Type, f.Types = "array", nil
	// Passed on as they arrive. A whole number wider than 2^53 is rounded before it reaches a tool,
	// as every tool's arguments are.
	for _, k := range []string{"query", "body"} {
		p := s.Properties[k]
		s.Properties[k] = &jsonschema.Schema{Type: "object", Description: p.Description}
	}
	return s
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
	// Numbers are kept as they were written: an id wider than a float holds is not rounded on
	// its way to the agent.
	var out map[string]any
	dec := json.NewDecoder(res.Body)
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, nil, err
	}
	return out, nil, nil
}

func (s *server) listSourcesTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "list_sources", Description: "The company data sources you may read from a drop. A database (kind sql) comes with its driver (the SQL dialect), your scope on it (everything, or the schemas and tables your grants name), and the grants that name you with their rules: policy (" + connector.PolicyWords() + ") and visibility (restricted: only restricted or private drops may run queries under that grant). An MCP server (kind mcp) comes with which tools a query may call (allow readonly: every tool that says it only reads; allow listed: the ones in tools; allow all: every tool, including one that writes) and whether you are connected (auth none needs no connection): its queries run with a member's own connection, so the server decides what each member sees. An API (kind http) comes with its base address, the admin's note, a link to its documentation, and your scope on it: the methods and path patterns your grants name (* is one path segment, ** at the end is everything below); its calls run with the source's own credential. Call describe_source for a source's tables, tools or paths.",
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
	t := &mcp.Tool{Name: "describe_source", Description: "What a source holds, so the query you write names real things. For a database: the tables and views your grants admit, with their columns and types; a table you may read only through a view is not listed, so read it through the view. For an MCP server: the tools a query may call, each with its description and the schema of its arguments, read with your own connection; if you are not connected the error says where to connect. For an API: its base address, the admin's note, a link to its documentation, and the methods and paths your grants admit; read the documentation for what each path answers. No rows; run_query reads some.",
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
		if base, isAPI := out["baseUrl"].(string); isAPI {
			scope, _ := out["scope"].(map[string]any)
			paths, _ := scope["scope"].([]any)
			may := fmt.Sprintf("%d paths you may call", len(paths))
			if len(paths) == 1 {
				may = "1 path you may call"
			}
			if all, _ := scope["all"].(bool); all {
				may = "every path with GET"
				if len(paths) > 0 {
					may += fmt.Sprintf(", and %d more your grants name", len(paths))
				}
			}
			return ok(fmt.Sprintf("%s: an API at %s, %s", in.Name, base, may), out), out, nil
		}
		if tools, isTools := out["tools"].([]any); isTools {
			return ok(fmt.Sprintf("%s: %d tools a query may call", in.Name, len(tools)), out), out, nil
		}
		rels, _ := out["relations"].([]any)
		return ok(fmt.Sprintf("%s: %d tables and views you may read", in.Name, len(rels)), out), out, nil
	})
}

func (s *server) runQueryTool(srv *mcp.Server) {
	t := &mcp.Tool{Name: "run_query", Description: "Try a query before putting it in a drop's _dropshelf/queries.yaml. On a database: one SELECT, checked as a deploy checks a drop's queries (your scope, a view's tables only through the view, read only, no denied functions), never cached, at most 100 rows; viewer parameters (:viewer_email and the like) are your own. On an MCP server: one tool the source allows, with its args, called once with your own connection; the answer's result is what the tool returned, and a source that allows all tools may run one that writes. On an API: one call, a path with an optional method, query, body, pick and fields, sent once with the source's credential and never cached; a GET runs on any path your grants cover, a POST only where a grant of yours covers it and serves new queries at once; the answer's result is what the API returned after pick and fields, and a failure's detail ends with what the API said. Write an id wider than 2^53 as a string, or in the path: a number that wide is rounded on the way here.",
		// A SELECT changes nothing, but the tool of an MCP source is the source's to allow, and one that
		// allows all tools may run a tool that writes. The hint covers the most a call can do.
		Annotations: anyRequest, InputSchema: runQueryInput(), OutputSchema: queryAnswerSchema()}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in runQueryIn) (*mcp.CallToolResult, any, error) {
		tok, err := token(req)
		if err != nil {
			return nil, nil, err
		}
		payload := map[string]any{"sql": in.SQL, "params": in.Params}
		given := 0
		for _, set := range []bool{in.SQL != "", in.Tool != "", in.Path != ""} {
			if set {
				given++
			}
		}
		if given > 1 {
			return invalidInput("give one of sql, tool or path: sql for a database, tool for an MCP server, path for an API"), nil, nil
		}
		// What belongs to another way of asking is refused, never dropped: the call sent without
		// it would be another call than the one that was meant.
		call := in.Method != "" || len(in.Query) > 0 || len(in.Body) > 0 || in.Pick != "" || len(in.Fields) > 0
		switch {
		case call && in.Path == "":
			return invalidInput("method, query, body, pick and fields go with path, for a call on an API"), nil, nil
		case len(in.Args) > 0 && in.Tool == "":
			return invalidInput("args goes with tool, for an MCP server: a call on an API takes query and body"), nil, nil
		case len(in.Params) > 0 && in.Tool != "":
			return invalidInput("params are for sql: a tool takes its values in args"), nil, nil
		}
		if in.Path != "" {
			if len(in.Params) > 0 {
				return invalidInput("params are for sql: a call's values are written out in path, query and body"), nil, nil
			}
			payload = map[string]any{"path": in.Path}
			if in.Method != "" {
				payload["method"] = in.Method
			}
			if len(in.Query) > 0 {
				payload["query"] = in.Query
			}
			if len(in.Body) > 0 {
				payload["body"] = in.Body
			}
			if in.Pick != "" {
				payload["pick"] = in.Pick
			}
			if len(in.Fields) > 0 {
				payload["fields"] = in.Fields
			}
		}
		if in.Tool != "" {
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
		if in.Path != "" {
			method := in.Method
			if method == "" {
				method = "GET"
			}
			return ok(fmt.Sprintf("%s %s answered on %s", method, in.Path, in.Source), out), out, nil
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
			props["result"] = map[string]any{"anyOf": cell, "description": "for a tool call on an MCP server: what the tool returned; for a call on an API: its answer, after pick and fields"}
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
