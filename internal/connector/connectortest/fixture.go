// Package connectortest is the conformance suite every connector driver passes (design 2026-10-26
// section 12), as internal/blob/blobtest is for blob drivers. A driver's own test builds a Fixture
// against a database that holds deploy/compose/warehouse-init.sql, and calls Run.
package connectortest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// Fixture is one driver against the fixture warehouse, signed in as a role that can read
// marketing.* and sales.revenue_by_region and sales.region_owners, and nothing else.
type Fixture struct {
	Driver   connector.Driver
	Config   json.RawMessage
	Secret   []byte
	Database string // set on Snowflake, empty on Postgres
	// SQL holds the dialect statements the suite needs: "sleep" (runs about two seconds) and
	// "viewer_list" (month, region and revenue of sales.revenue_by_region where region is in
	// :viewer_regions, a list-valued visitor parameter the suite registers).
	SQL map[string]string
	// Rel names a fixture relation as the database spells it: marketing.daily_signups on Postgres,
	// DB.MARKETING.DAILY_SIGNUPS on Snowflake.
	Rel func(schema, name string) connector.Relation
	// Types is what SELECT * FROM marketing.all_types answers: its columns and its one row, as the
	// driver's portable values.
	Types TypesWant
	// OpenConnections counts the role's connections to the fixture database; nil skips the test that
	// pools are reused.
	OpenConnections func(ctx context.Context) (int, error)
}

type TypesWant struct {
	Columns []connector.Column
	Row     []any
}

// Collector is a RowWriter that keeps what it is handed. Budget, when positive, makes Row fail with
// ErrTooLarge once the rows' printed size passes it, the way the runtime's encoder does.
type Collector struct {
	Cols   []connector.Column
	Rows   [][]any
	Budget int
	used   int
}

func (c *Collector) Columns(cols []connector.Column) error {
	c.Cols = cols
	return nil
}

func (c *Collector) Row(vals []any) error {
	if c.Budget > 0 {
		c.used += len(fmt.Sprint(vals))
		if c.used > c.Budget {
			return connector.ErrTooLarge
		}
	}
	c.Rows = append(c.Rows, append([]any(nil), vals...))
	return nil
}

// names is the columns' names lowercased, so a suite compares Postgres and Snowflake alike.
func (c *Collector) names() []string {
	out := make([]string, len(c.Cols))
	for i, col := range c.Cols {
		out[i] = strings.ToLower(col.Name)
	}
	return out
}
