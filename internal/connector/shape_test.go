package connector

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadOnlyShape(t *testing.T) {
	for _, ok := range []string{
		"SELECT 1",
		"  -- a comment\n  select day from t",
		"/* c */ (SELECT 1) UNION (SELECT 2)",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"SELECT 1;",
		"SELECT 1 ;  \n -- trailing\n",
		"SELECT ';' AS semi, \"a;b\" FROM t -- ;",
		"SELECT $q$;$q$",
		"SELECT '(delete' FROM t",
		"SELECT a FROM t FOR UPDATE",
		`SELECT E'a;\'b' FROM t`,
		"SELECT 1 /* /* ; */ ; */ FROM t",
	} {
		require.NoError(t, ReadOnlyShape(ok), ok)
	}
	for _, bad := range []string{
		"INSERT INTO t VALUES (1)",
		"UPDATE t SET a = 1 RETURNING a",
		"CREATE TABLE x AS SELECT 1",
		"SELECT 1; SELECT 2",
		"SELECT 1; DROP TABLE t",
		"EXPLAIN ANALYZE SELECT 1",
		"",
		"-- only a comment",
		"SELECT 1 /* ; */ ; DELETE FROM t",
		"WITH x AS (DELETE FROM t RETURNING *) SELECT * FROM x",
		"WITH x AS ( insert into t values (1) returning 1) SELECT 1",
		"WITH x AS (UPDATE t SET a = 1 RETURNING a) SELECT 1",
		"WITH x AS (MERGE INTO t USING s ON true WHEN MATCHED THEN DELETE) SELECT 1",
		`SELECT E'\''; DELETE FROM t`,
		`SELECT e'\\'; DELETE FROM t; SELECT ''`,
	} {
		require.ErrorIs(t, ReadOnlyShape(bad), ErrNotReadOnly, bad)
	}
}

func TestDollarTagsFollowIdentifierRules(t *testing.T) {
	require.Equal(t, "$$", dollarTag("$$ x $$"))
	require.Equal(t, "$tag_1$", dollarTag("$tag_1$ x"))
	require.Equal(t, "", dollarTag("$1$ x"), "a tag cannot start with a digit")
}
