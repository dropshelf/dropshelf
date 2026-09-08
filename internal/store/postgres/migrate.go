package postgres

import (
	"context"
	"embed"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// advisoryLockKey is an arbitrary constant every replica agrees on, so they all queue on the same
// lock. It is taken with pg_advisory_xact_lock, which Postgres releases when the transaction ends.
const advisoryLockKey int64 = 7401563

// Migrate applies pending migrations in version order inside one transaction that holds
// pg_advisory_xact_lock, so concurrent replicas serialise and the second one finds nothing to do.
//
// The transaction, rather than the session, owns both the lock and the migrations. Postgres drops a
// transaction level lock on commit, on rollback and when the connection dies, so there is no unlock
// statement whose failure could leave a pooled session holding the lock while Migrate reports
// success. Returning the connection to the pool is therefore safe. It also means the whole run is
// atomic, and that the lock still works behind a transaction pooling proxy, where session level
// advisory locks outlive the work they were meant to guard.
//
// The one cost: every migration has to be runnable inside a transaction block. A future migration
// that needs CREATE INDEX CONCURRENTLY, or anything else Postgres forbids there, will have to pull
// the lock and the migrations apart again into a session lock plus per-migration transactions.
func (d *DB) Migrate(ctx context.Context) error {
	conn, err := d.db.Conn(ctx)
	if err != nil {
		return err
	}
	// Close hands the connection back to the pool rather than closing a socket, so there is no
	// failure here that Migrate's own error does not already describe.
	defer func() { _ = conn.Close() }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("postgres: begin: %w", err)
	}
	// A no-op once Commit has succeeded, and the lock release on any path that has not.
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, advisoryLockKey); err != nil {
		return fmt.Errorf("postgres: advisory lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL)`); err != nil {
		return fmt.Errorf("postgres: migrations table: %w", err)
	}
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		version, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("postgres: migration %s: bad version prefix", name)
		}
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = $1`, version).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		sqlText, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(sqlText)); err != nil {
			return fmt.Errorf("postgres: apply %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES ($1, $2)`, version, ms(time.Now())); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("postgres: commit: %w", err)
	}
	return nil
}
