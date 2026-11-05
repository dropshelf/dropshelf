package snowflake

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// Check plans q without running it and reports the relations the plan reads (design section 8.4):
// EXPLAIN USING JSON, whose table scans name each relation as database.schema.table after views,
// CTEs and the search path are resolved.
func (s *source) Check(ctx context.Context, q connector.Prepared) (connector.Relations, error) {
	if err := connector.ReadOnlyShape(q.SQL); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var plan string
	if err := s.db.QueryRowContext(request(ctx, connector.RunInfo{}), "EXPLAIN USING JSON "+q.SQL, nulls(len(q.Binds))...).Scan(&plan); err != nil {
		return nil, runErr(ctx, err)
	}
	return relationsOf([]byte(plan), s.denied)
}

// writes are the plan operations that change data. Anything else reads.
var writes = []string{"insert", "update", "delete", "merge", "multitableinsert", "unload", "copy", "createtable", "truncate"}

// relationsOf walks an EXPLAIN USING JSON answer: every relation a node's objects name, each once,
// ErrNotReadOnly for any node that writes, and a DeniedFunctionError for a denied call in any
// expression. An object the walk cannot read as database.schema.table refuses the plan rather than
// being skipped, since a relation the check does not see is one the scope does not limit.
func relationsOf(b []byte, denied []connector.DenyRule) (connector.Relations, error) {
	var plan struct {
		Operations [][]struct {
			Operation   string   `json:"operation"`
			Objects     []string `json:"objects"`
			Expressions []string `json:"expressions"`
		} `json:"Operations"`
	}
	if err := json.Unmarshal(b, &plan); err != nil {
		return nil, fmt.Errorf("snowflake: reading the plan: %w", err)
	}
	seen := map[connector.Relation]bool{}
	var out connector.Relations
	for _, step := range plan.Operations {
		for _, node := range step {
			op := strings.ToLower(node.Operation)
			for _, w := range writes {
				if strings.HasPrefix(op, w) {
					return nil, connector.ErrNotReadOnly
				}
			}
			var called []string
			for _, e := range node.Expressions {
				called = append(called, connector.CalledFunctions(e)...)
			}
			if call := connector.DeniedCall(called, denied); call != "" {
				return nil, &connector.DeniedFunctionError{Name: call}
			}
			for _, o := range node.Objects {
				parts := splitIdent(o)
				if len(parts) != 3 {
					return nil, &connector.SourceError{Msg: fmt.Sprintf("the plan reads %s, which dropshelf cannot name as database.schema.table", o)}
				}
				r := connector.Relation{Database: parts[0], Schema: parts[1], Name: parts[2]}
				if !seen[r] {
					seen[r] = true
					out = append(out, r)
				}
			}
		}
	}
	return out, nil
}

// splitIdent splits a dotted Snowflake name into its parts: a quoted part keeps its case and loses
// its quotes, with "" read as one quote.
func splitIdent(s string) []string {
	var parts []string
	var cur strings.Builder
	quoted := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' && quoted && i+1 < len(s) && s[i+1] == '"':
			cur.WriteByte('"')
			i++
		case c == '"':
			quoted = !quoted
		case c == '.' && !quoted:
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(parts, cur.String())
}

// quoteIdent quotes a name for SQL, keeping its case.
func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }
