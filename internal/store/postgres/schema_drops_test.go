package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

// TestTheSchemaIsNamedForDrops is design 2026-10-02 sections 4.1 and 6 against a migrated schema:
// the record is a drop with a type the database requires and checks, every table, index and
// constraint is named for drops, and a live slug is unique.
func TestTheSchemaIsNamedForDrops(t *testing.T) {
	db := newSchema(t)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))

	_, err := db.db.ExecContext(ctx, `INSERT INTO users (id, email, created_at, last_login_at) VALUES ('U', 'u@example.com', now(), now())`)
	require.NoError(t, err)
	_, err = db.db.ExecContext(ctx, `INSERT INTO drops (id, slug, owner_id, type, created_at, updated_at) VALUES ('S', 'blog', 'U', 'site', now(), now())`)
	require.NoError(t, err)

	pgErr := func(err error) *pgconn.PgError {
		t.Helper()
		var pg *pgconn.PgError
		require.ErrorAs(t, err, &pg)
		return pg
	}
	_, err = db.db.ExecContext(ctx, `INSERT INTO drops (id, slug, owner_id, created_at, updated_at) VALUES ('N', 'new', 'U', now(), now())`)
	require.Equal(t, "23502", pgErr(err).Code, "an insert without a type fails at the database: not_null_violation")
	require.Equal(t, "type", pgErr(err).ColumnName)
	_, err = db.db.ExecContext(ctx, `INSERT INTO drops (id, slug, owner_id, type, created_at, updated_at) VALUES ('N', 'new', 'U', 'bogus', now(), now())`)
	require.Equal(t, "23514", pgErr(err).Code, "a type the schema does not know fails at the database: check_violation")
	require.Equal(t, "drops_type_check", pgErr(err).ConstraintName)
	_, err = db.db.ExecContext(ctx, `INSERT INTO drops (id, slug, owner_id, type, created_at, updated_at) VALUES ('N2', 'blog', 'U', 'site', now(), now())`)
	require.Equal(t, "23505", pgErr(err).Code, "a live slug is taken once")
	require.Equal(t, "drops_slug_live", pgErr(err).ConstraintName)
	// One slug namespace (design 4.2 rule 1): the index is on the slug alone, never on (type, slug),
	// which a duplicate of the same type could not tell apart.
	var def string
	require.NoError(t, db.db.QueryRowContext(ctx, `SELECT pg_get_indexdef('drops_slug_live'::regclass)`).Scan(&def))
	require.True(t, strings.HasSuffix(def, "(slug) WHERE (deleted_at IS NULL)"), def)

	// The names the code refers to (postgres.go matches deploys_drop_version), checked by name rather
	// than by the absence of "site", so a wrong name fails here too.
	for _, name := range []string{"drops_pkey", "drops_slug_live", "drops_type_check", "deploys_drop_id_fkey",
		"deploys_drop_version", "drop_comments_drop", "drop_grants_pkey", "drop_likes_pkey", "drop_comment_reactions_pkey", "drop_bookmarks_user",
		"docs_drop_collection_created", "db_usage_drop_id_fkey"} {
		var n int
		require.NoError(t, db.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM pg_class c JOIN pg_namespace s ON s.oid = c.relnamespace
			WHERE s.nspname = current_schema() AND c.relname = $1)
			+ (SELECT COUNT(*) FROM pg_constraint k JOIN pg_namespace s ON s.oid = k.connamespace
			WHERE s.nspname = current_schema() AND k.conname = $1)`, name).Scan(&n))
		require.NotZero(t, n, name)
	}

	var left []string
	rows, err := db.db.QueryContext(ctx, `SELECT c.relname FROM pg_class c JOIN pg_namespace s ON s.oid = c.relnamespace
		WHERE s.nspname = current_schema() AND c.relname LIKE '%site%'
		UNION ALL SELECT k.conname FROM pg_constraint k JOIN pg_namespace s ON s.oid = k.connamespace
		WHERE s.nspname = current_schema() AND k.conname LIKE '%site%'
		UNION ALL SELECT a.attrelid::regclass::text || '.' || a.attname FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace s ON s.oid = c.relnamespace WHERE s.nspname = current_schema() AND a.attname LIKE '%site%' AND NOT a.attisdropped`)
	require.NoError(t, err)
	for rows.Next() {
		var n string
		require.NoError(t, rows.Scan(&n))
		left = append(left, n)
	}
	require.NoError(t, rows.Err())
	require.Empty(t, left, "no table, column, index or constraint is named after sites")
}

// TestNotificationsHaveAnIndexForEveryCascade: deleting a comment or a drop finds the notifications
// that point at it through an index, not a scan of every member's notifications.
func TestNotificationsHaveAnIndexForEveryCascade(t *testing.T) {
	db := newSchema(t)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	// pg_index by this schema's table alone: pg_indexes reads every schema's catalog, and the suite's
	// parallel tests drop their schemas while such a query runs.
	for _, col := range []string{"drop_id", "comment_id", "source_id", "read_at"} {
		var n int
		require.NoError(t, db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_index
			WHERE indrelid = 'notifications'::regclass AND pg_get_indexdef(indexrelid) LIKE '%(' || $1 || ')%'`, col).Scan(&n))
		require.Equal(t, 1, n, "an index on notifications(%s)", col)
	}
}
