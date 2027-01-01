package clitest

import "net/http"

// Source is an MCP server the fake instance connects.
type Source struct {
	Name      string
	Connected bool
	Tools     []string
	// Allow is the source's allow rule; empty is every read-only tool, which all of Tools are.
	Allow string
	// Listed are the tools a drop may call when Allow is listed.
	Listed []string
	// Down makes its tools answer 502, as a server that cannot be reached does.
	Down bool
	// Kind is the source's kind as the instance names it; empty is an MCP server. Another name is a
	// kind this CLI may not know, which the instance lists with nothing an MCP server has.
	Kind string
	// NoDetail makes a source of such a kind answer a 409 when it is described, as an instance does
	// for a kind it has nothing to describe with.
	NoDetail bool
}

func (s *Server) routeSources() {
	s.Mux.HandleFunc("GET /api/v1/connectors", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.Member(r); !ok {
			Problem(w, http.StatusUnauthorized, "Unauthorized", "Log in or present a bearer token.", nil)
			return
		}
		if s.SourcesOff {
			Problem(w, http.StatusNotFound, "Not found", "This instance does not enable connectors.", nil)
			return
		}
		list := []map[string]any{}
		if len(s.Sources) > 0 {
			list = append(list, map[string]any{"name": "warehouse", "kind": "sql", "driver": "postgres", "grants": []any{}, "scope": map[string]any{}})
		}
		for _, x := range s.Sources {
			if x.Kind != "" {
				list = append(list, map[string]any{"name": x.Name, "kind": x.Kind, "driver": x.Kind, "grants": []any{}, "scope": map[string]any{}})
				continue
			}
			v := map[string]any{"name": x.Name, "kind": "mcp", "driver": "mcp", "connected": x.Connected, "auth": "token", "grants": []any{}, "scope": map[string]any{}}
			if x.Allow != "" {
				v["allow"], v["tools"] = x.Allow, x.Listed
			}
			list = append(list, v)
		}
		JSON(w, http.StatusOK, map[string]any{"sources": list})
	})
	s.Mux.HandleFunc("GET /api/v1/connectors/{name}", func(w http.ResponseWriter, r *http.Request) {
		for _, x := range s.Sources {
			if x.Name != r.PathValue("name") {
				continue
			}
			if x.Kind != "" && x.Down {
				Problem(w, http.StatusBadGateway, "Bad gateway", "The server cannot be reached.", nil)
				return
			}
			if x.Kind != "" && x.NoDetail {
				Problem(w, http.StatusConflict, "No catalog", "This source has no catalog.", nil)
				return
			}
			if x.Kind != "" {
				JSON(w, http.StatusOK, map[string]any{"name": x.Name, "kind": x.Kind, "driver": x.Kind})
				return
			}
			if x.Down || !x.Connected {
				Problem(w, http.StatusBadGateway, "Bad gateway", "The server cannot be reached.", nil)
				return
			}
			tools := []map[string]any{}
			for _, t := range x.Tools {
				tools = append(tools, map[string]any{"name": t, "readOnly": true, "inputSchema": map[string]any{"type": "object"}})
			}
			JSON(w, http.StatusOK, map[string]any{"name": x.Name, "kind": "mcp", "driver": "mcp", "tools": tools})
			return
		}
		Problem(w, http.StatusNotFound, "Not found", "No such source.", nil)
	})
}
