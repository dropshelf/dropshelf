package connectortest

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

// PostgresFixtureDB is the database the fixture warehouse lives in on the test Postgres.
const PostgresFixtureDB = "connector_fixture"

// PostgresFixture makes sure the test Postgres has database connector_fixture holding
// deploy/compose/warehouse-init.sql, and returns that database's admin URL. It skips without
// DROPSHELF_TEST_POSTGRES_URL. Packages run in parallel, so the work is under an advisory lock.
func PostgresFixture(t *testing.T) *url.URL {
	t.Helper()
	raw := os.Getenv("DROPSHELF_TEST_POSTGRES_URL")
	if raw == "" {
		t.Skip("DROPSHELF_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, raw)
	require.NoError(t, err)
	defer func() { _ = admin.Close(ctx) }()
	_, err = admin.Exec(ctx, `SELECT pg_advisory_lock(424242)`)
	require.NoError(t, err)
	defer func() { _, _ = admin.Exec(ctx, `SELECT pg_advisory_unlock(424242)`) }()
	var exists bool
	require.NoError(t, admin.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)`, PostgresFixtureDB).Scan(&exists))
	if !exists {
		_, err := admin.Exec(ctx, `CREATE DATABASE `+PostgresFixtureDB)
		var pgErr *pgconn.PgError
		if err != nil && (!errors.As(err, &pgErr) || pgErr.Code != "42P04") {
			require.NoError(t, err)
		}
	}
	u, err := url.Parse(raw)
	require.NoError(t, err)
	u.Path = "/" + PostgresFixtureDB
	db, err := pgx.Connect(ctx, u.String())
	require.NoError(t, err)
	defer func() { _ = db.Close(ctx) }()
	_, file, _, _ := runtime.Caller(0)
	script, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "deploy", "compose", "warehouse-init.sql"))
	require.NoError(t, err)
	_, err = db.Exec(ctx, string(script))
	require.NoError(t, err)
	return u
}

// PostgresConfig is a postgres driver config for the fixture database signed in as user.
func PostgresConfig(t *testing.T, u *url.URL, user string) json.RawMessage {
	t.Helper()
	port := 5432
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		require.NoError(t, err)
		port = n
	}
	b, err := json.Marshal(map[string]any{"host": u.Hostname(), "port": port, "database": PostgresFixtureDB, "user": user, "sslmode": "disable"})
	require.NoError(t, err)
	return b
}
