package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/docfilter"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The SQL comparator and the Go one answer the same for every operator over every pair of values
// in the shared table, whatever the database's collation: strings are compared COLLATE "C" in SQL
// and by code point in Go, and the type rank comes first on both sides.
func TestSQLAndGoComparatorsAgree(t *testing.T) {
	t.Run("the default collation", func(t *testing.T) { comparatorParity(t, open(t)) })
	// The Compose image's default collation happens to order by byte, so on its own the subtest above
	// would pass with every COLLATE "C" deleted. This one runs where the default order is not the
	// code-point order, which is the hazard design section 5.4 names.
	t.Run("an ICU en-US database", func(t *testing.T) { comparatorParity(t, icuDatabase(t)) })
}

// icuDatabase is a migrated store on a database of its own whose default collation is ICU en-US,
// dropped when the test ends.
func icuDatabase(t *testing.T) store.Store {
	base := os.Getenv("DROPSHELF_TEST_POSTGRES_URL")
	if base == "" {
		t.Skip("DROPSHELF_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := sql.Open("pgx", base)
	require.NoError(t, err)
	name := "test_icu_" + strings.ToLower(ulid.Make().String())
	_, err = admin.ExecContext(ctx, "CREATE DATABASE "+name+" LOCALE_PROVIDER icu ICU_LOCALE 'en-US' LOCALE 'C' TEMPLATE template0")
	require.NoError(t, err, "the parity guard needs a database it can create with an ICU collation")
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
		_ = admin.Close()
	})
	u, err := url.Parse(base)
	require.NoError(t, err)
	u.Path = "/" + name
	db, err := Open(u.String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Migrate(ctx))
	var order string
	require.NoError(t, db.DB().QueryRowContext(ctx, `SELECT string_agg(x, ',' ORDER BY x) FROM (VALUES ('B'), ('a')) v(x)`).Scan(&order))
	require.Equal(t, "a,B", order, "this database's own order must differ from code-point order, or the subtest guards nothing")
	return db
}

func comparatorParity(t *testing.T, s store.Store) {
	defer s.Close()
	ctx := context.Background()
	u, drop := seedUserAndDrop(t, s)
	lim := store.DocLimits{MaxCollectionsPerDrop: 5, MaxDocsPerDrop: 100, MaxBytesPerDrop: 1 << 20, MaxDocBytes: 4096}
	values := []string{`null`, `false`, `true`, `-1`, `0`, `0.5`, `1`, `1.0`, `1e3`, `"B"`, `"a"`, `"b"`, `"ä"`, `"Ä"`, `[]`, `["a"]`, `{}`, `["<"]`, `["="]`, `[1e3]`, `[1000]`, `[1.50]`, `[1.5]`, `{"bb":1,"a":2}`, `{"a":2,"bb":1}`, `["\b\u0001"]`, `["\t"]`, `["\u2028"]`, `["\u001f"]`, `[" "]`}
	var docs []*store.Doc
	for i, v := range values {
		data := json.RawMessage(fmt.Sprintf(`{"v":%s}`, v))
		if v == `null` && i == 0 {
			data = json.RawMessage(`{}`) // a missing field is the same value as null
		}
		d, err := s.Docs().Create(ctx, &store.Doc{DropID: drop.ID, Collection: "t", ID: fmt.Sprintf("d%02d", i), Data: data, CreatedBy: u.ID, UpdatedBy: u.ID, CreatedAt: T, UpdatedAt: T}, store.Actor{UserID: u.ID}, lim)
		require.NoError(t, err)
		docs = append(docs, d)
	}
	scalars := values[:14] // through `"Ä"`; `1.0` and `1` are one number on both sides
	for _, op := range []string{"eq", "ne", "gt", "gte", "lt", "lte"} {
		for _, v := range scalars {
			conds := []store.DocCond{{Field: "v", Op: op, Value: json.RawMessage(v)}}
			page, err := s.Docs().List(ctx, drop.ID, "t", store.DocQuery{Where: conds, Limit: 200})
			require.NoError(t, err)
			var sqlIDs []string
			for _, d := range page.Items {
				sqlIDs = append(sqlIDs, d.ID)
			}
			var goIDs []string
			for _, d := range docs {
				ok, err := docfilter.Match(d, conds)
				require.NoError(t, err)
				if ok {
					goIDs = append(goIDs, d.ID)
				}
			}
			require.Equal(t, goIDs, sqlIDs, "v %s %s", op, v)
		}
	}
	// And the order the SQL side sorts by is the Go order.
	page, err := s.Docs().List(ctx, drop.ID, "t", store.DocQuery{OrderBy: "v", Limit: 200})
	require.NoError(t, err)
	for i := 1; i < len(page.Items); i++ {
		a, b := &page.Items[i-1], &page.Items[i]
		fa, _ := docfilter.Fields(a)
		fb, _ := docfilter.Fields(b)
		va, vb := fa["v"], fb["v"]
		if va == nil {
			va = json.RawMessage("null")
		}
		if vb == nil {
			vb = json.RawMessage("null")
		}
		require.LessOrEqual(t, docfilter.Compare(va, vb), 0, "%s before %s", string(va), string(vb))
	}
}
