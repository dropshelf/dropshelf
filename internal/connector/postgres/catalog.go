package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// Catalog lists every table and view the role may SELECT, with columns, and for each view the
// relations it reads, followed through views the role cannot read itself (design section 6.5).
func (s *source) Catalog(ctx context.Context) (connector.Catalog, error) {
	var cat connector.Catalog
	err := s.readOnly(ctx, 30*time.Second, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT n.nspname, c.relname, c.relkind IN ('v', 'm'), a.attname, t.typname
			FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
			JOIN pg_type t ON t.oid = a.atttypid
			WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND n.nspname NOT IN ('pg_catalog', 'information_schema')
				AND n.nspname NOT LIKE 'pg_toast%' AND has_schema_privilege(n.oid, 'USAGE')
				-- A table read through column grants is read all the same, with those columns: the
				-- view rule must see it (final review, Fable 2).
				AND has_column_privilege(c.oid, a.attnum, 'SELECT')
			ORDER BY n.nspname, c.relname, a.attnum`)
		if err != nil {
			return err
		}
		index := map[connector.Relation]int{}
		for rows.Next() {
			var schema, name, col, typ string
			var view bool
			if err := rows.Scan(&schema, &name, &view, &col, &typ); err != nil {
				rows.Close()
				return err
			}
			r := connector.Relation{Schema: schema, Name: name}
			i, ok := index[r]
			if !ok {
				i = len(cat.Relations)
				index[r] = i
				cat.Relations = append(cat.Relations, connector.CatalogRelation{Relation: r, View: view})
			}
			cat.Relations[i].Columns = append(cat.Relations[i].Columns, connector.Column{Name: col, Type: typeOfName(typ)})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		deps, err := tx.Query(ctx, `WITH RECURSIVE dep(view_oid, ref_oid) AS (
				SELECT r.ev_class, d.refobjid FROM pg_rewrite r
				JOIN pg_depend d ON d.classid = 'pg_rewrite'::regclass AND d.objid = r.oid AND d.refclassid = 'pg_class'::regclass
				WHERE d.refobjid <> r.ev_class
			UNION
				SELECT dep.view_oid, d.refobjid FROM dep JOIN pg_rewrite r ON r.ev_class = dep.ref_oid
				JOIN pg_depend d ON d.classid = 'pg_rewrite'::regclass AND d.objid = r.oid AND d.refclassid = 'pg_class'::regclass
				WHERE d.refobjid <> r.ev_class)
			SELECT DISTINCT vn.nspname, v.relname, tn.nspname, t.relname FROM dep
			JOIN pg_class v ON v.oid = dep.view_oid JOIN pg_namespace vn ON vn.oid = v.relnamespace
			JOIN pg_class t ON t.oid = dep.ref_oid JOIN pg_namespace tn ON tn.oid = t.relnamespace
			WHERE v.relkind IN ('v', 'm') AND t.relkind IN ('r', 'p', 'v', 'm', 'f')`)
		if err != nil {
			return err
		}
		defer deps.Close()
		for deps.Next() {
			var vs, vn, ts, tn string
			if err := deps.Scan(&vs, &vn, &ts, &tn); err != nil {
				return err
			}
			if i, ok := index[connector.Relation{Schema: vs, Name: vn}]; ok {
				cat.Relations[i].DependsOn = append(cat.Relations[i].DependsOn, connector.Relation{Schema: ts, Name: tn})
			}
		}
		return deps.Err()
	})
	return cat, runErr(ctx, err)
}
