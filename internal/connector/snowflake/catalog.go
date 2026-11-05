package snowflake

import (
	"context"
	"database/sql"
	"strings"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// Catalog lists every table and view the role can read, in every database it can see (design
// section 6.6), with columns and types, and for each view the relations it reads. It never reads rows.
func (s *source) Catalog(ctx context.Context) (connector.Catalog, error) {
	ctx = request(ctx, connector.RunInfo{})
	dbs, err := s.databases(ctx)
	if err != nil {
		return connector.Catalog{}, runErr(ctx, err)
	}
	var cat connector.Catalog
	for _, db := range dbs {
		rels, err := s.relationsIn(ctx, db)
		if err != nil {
			return connector.Catalog{}, runErr(ctx, err)
		}
		cat.Relations = append(cat.Relations, rels...)
	}
	s.dependencies(ctx, &cat)
	return cat, nil
}

// databases is SHOW DATABASES, less Snowflake's own, whose usage views the driver denies anyway.
func (s *source) databases(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SHOW DATABASES")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names, err := column(rows, "name")
	if err != nil {
		return nil, err
	}
	out := names[:0]
	for _, n := range names {
		if !strings.EqualFold(n, "SNOWFLAKE") {
			out = append(out, n)
		}
	}
	return out, nil
}

// column reads one named column of every row of a SHOW command, whose columns vary by edition.
func column(rows *sql.Rows, name string) ([]string, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	at := -1
	for i, c := range cols {
		if strings.EqualFold(c, name) {
			at = i
		}
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	var out []string
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		if at >= 0 && vals[at] != nil {
			out = append(out, text(vals[at]))
		}
	}
	return out, rows.Err()
}

// relationsIn reads one database's INFORMATION_SCHEMA, which shows only what the role may read.
func (s *source) relationsIn(ctx context.Context, db string) ([]connector.CatalogRelation, error) {
	q := `SELECT t.table_schema, t.table_name, t.table_type, c.column_name, c.data_type, COALESCE(c.numeric_scale, 0)
FROM ` + quoteIdent(db) + `.information_schema.tables t
JOIN ` + quoteIdent(db) + `.information_schema.columns c
  ON c.table_catalog = t.table_catalog AND c.table_schema = t.table_schema AND c.table_name = t.table_name
WHERE t.table_schema <> 'INFORMATION_SCHEMA'
ORDER BY t.table_schema, t.table_name, c.ordinal_position`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []connector.CatalogRelation
	for rows.Next() {
		var schema, name, kind, col, typ string
		var scale int64
		if err := rows.Scan(&schema, &name, &kind, &col, &typ, &scale); err != nil {
			return nil, err
		}
		r := connector.Relation{Database: db, Schema: schema, Name: name}
		if len(out) == 0 || out[len(out)-1].Relation != r {
			out = append(out, connector.CatalogRelation{Relation: r, View: strings.Contains(strings.ToUpper(kind), "VIEW")})
		}
		last := &out[len(out)-1]
		last.Columns = append(last.Columns, connector.Column{Name: col, Type: typeOf(typ, scale)})
	}
	return out, rows.Err()
}

// dependencies fills each view's DependsOn: from OBJECT_DEPENDENCIES where the role can read it,
// else from the view's own plan, which names its base tables (design section 8.4 leaves the choice
// to a test account). OBJECT_DEPENDENCIES lags by up to hours, so a view it does not list yet is
// planned too. A view whose relations cannot be read keeps none, so a query through it reads
// outside a scope that names only the view, which is the safe way to be wrong.
func (s *source) dependencies(ctx context.Context, cat *connector.Catalog) {
	deps, err := s.objectDependencies(ctx)
	for i := range cat.Relations {
		v := &cat.Relations[i]
		if !v.View {
			continue
		}
		if d, ok := deps[v.Relation]; err == nil && ok {
			v.DependsOn = d
			continue
		}
		rels, perr := s.Check(ctx, connector.Prepared{SQL: "SELECT * FROM " + quoteIdent(v.Database) + "." + quoteIdent(v.Schema) + "." + quoteIdent(v.Name)})
		if perr == nil {
			v.DependsOn = rels
		}
	}
}

func (s *source) objectDependencies(ctx context.Context) (map[connector.Relation][]connector.Relation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT referencing_database, referencing_schema, referencing_object_name,
       referenced_database, referenced_schema, referenced_object_name
FROM snowflake.account_usage.object_dependencies WHERE referencing_object_domain = 'VIEW'`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[connector.Relation][]connector.Relation{}
	for rows.Next() {
		var a, b connector.Relation
		if err := rows.Scan(&a.Database, &a.Schema, &a.Name, &b.Database, &b.Schema, &b.Name); err != nil {
			return nil, err
		}
		out[a] = append(out[a], b)
	}
	return out, rows.Err()
}
