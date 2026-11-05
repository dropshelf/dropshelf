package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// Check plans q without running it and reports the relations the plan reads (design section 8.4).
// The planner resolves views, CTEs, aliases and the search path, which is why the scope is checked
// against its answer and never against the SQL text.
func (s *source) Check(ctx context.Context, q connector.Prepared) (connector.Relations, error) {
	if err := connector.ReadOnlyShape(q.SQL); err != nil {
		return nil, err
	}
	var plan []byte
	err := s.readOnly(ctx, 30*time.Second, func(tx pgx.Tx) error {
		var version int
		if err := tx.QueryRow(ctx, `SELECT current_setting('server_version_num')::int`).Scan(&version); err != nil {
			return err
		}
		if version >= 160000 && !s.legacy {
			// The simple protocol, because GENERIC_PLAN takes $n placeholders that are not this
			// statement's parameters. ReadOnlyShape has made sure there is one statement.
			var err error
			plan, err = simple(ctx, tx, "EXPLAIN (VERBOSE, FORMAT JSON, GENERIC_PLAN) "+q.SQL)
			return err
		}
		name := "dropshelf_check_" + strconv.FormatInt(time.Now().UnixNano(), 36)
		if _, err := simple(ctx, tx, "PREPARE "+name+" AS "+q.SQL); err != nil {
			return err
		}
		defer func() {
			_, _ = simple(context.WithoutCancel(ctx), tx, "DEALLOCATE "+name)
		}()
		var n int
		if err := tx.QueryRow(ctx, `SELECT cardinality(parameter_types) FROM pg_prepared_statements WHERE name = $1`, name).Scan(&n); err != nil {
			return err
		}
		nulls := make([]string, n)
		for i := range nulls {
			nulls[i] = "NULL"
		}
		// A custom plan would fold the NULLs in and prune whole scans, so the plan is forced
		// generic, which keeps the parameters as parameters (Postgres 12 and later).
		if _, err := simple(ctx, tx, "SET LOCAL plan_cache_mode = force_generic_plan"); err != nil {
			return err
		}
		exec := "EXPLAIN (VERBOSE, FORMAT JSON) EXECUTE " + name
		if n > 0 {
			exec += "(" + strings.Join(nulls, ", ") + ")"
		}
		var err error
		plan, err = simple(ctx, tx, exec)
		return err
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "25006" { // read_only_sql_transaction
			return nil, connector.ErrNotReadOnly
		}
		return nil, runErr(ctx, err)
	}
	return relationsOf(plan, s.denied)
}

// simple sends sql as a simple query on the transaction's connection, untouched: pgx's own simple
// protocol would read $1 as an argument it was not given. It returns the first column of the first
// row, which is the plan for an EXPLAIN.
func simple(ctx context.Context, tx pgx.Tx, sql string) ([]byte, error) {
	results, err := tx.Conn().PgConn().Exec(ctx, sql).ReadAll()
	if err != nil {
		return nil, err
	}
	for _, r := range results {
		if r.Err != nil {
			return nil, r.Err
		}
		if len(r.Rows) > 0 && len(r.Rows[0]) > 0 {
			return r.Rows[0][0], nil
		}
	}
	return nil, nil
}

// relationsOf walks an EXPLAIN (FORMAT JSON) answer: every node that reads a relation, and
// ErrNotReadOnly for any node that writes.
func relationsOf(b []byte, denied []connector.DenyRule) (connector.Relations, error) {
	var top []struct {
		Plan map[string]any `json:"Plan"`
	}
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, fmt.Errorf("postgres: reading the plan: %w", err)
	}
	seen := map[connector.Relation]bool{}
	var out connector.Relations
	var walk func(node map[string]any) error
	walk = func(node map[string]any) error {
		if node["Node Type"] == "ModifyTable" {
			return connector.ErrNotReadOnly
		}
		if op, ok := node["Operation"].(string); ok && op != "Select" {
			return connector.ErrNotReadOnly
		}
		if call := deniedIn(node, denied); call != "" {
			return &connector.DeniedFunctionError{Name: call}
		}
		if name, ok := node["Relation Name"].(string); ok {
			r := connector.Relation{Schema: fmt.Sprint(node["Schema"]), Name: name}
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
		children, _ := node["Plans"].([]any)
		for _, c := range children {
			if m, ok := c.(map[string]any); ok {
				if err := walk(m); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, t := range top {
		if err := walk(t.Plan); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// deniedIn is the first denied function a plan node calls: in a function scan's own name, or in any
// of its expressions (Output, Filter, conditions), which VERBOSE prints as SQL text.
func deniedIn(node map[string]any, rules []connector.DenyRule) string {
	if len(rules) == 0 {
		return ""
	}
	var names []string
	if fn, ok := node["Function Name"].(string); ok {
		names = append(names, strings.ToLower(fn))
	}
	for key, v := range node {
		if key == "Plans" {
			continue
		}
		switch x := v.(type) {
		case string:
			names = append(names, connector.CalledFunctions(x)...)
		case []any:
			for _, e := range x {
				if s, ok := e.(string); ok {
					names = append(names, connector.CalledFunctions(s)...)
				}
			}
		}
	}
	return connector.DeniedCall(names, rules)
}
