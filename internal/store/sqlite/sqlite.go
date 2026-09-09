// Package sqlite implements store.Store on modernc.org/sqlite (pure Go, no cgo).
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/dropshelf/dropshelf/internal/store"
)

// querier is satisfied by *sql.DB and *sql.Tx.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// DB implements store.Store. Inside Tx, q is the transaction.
type DB struct {
	db *sql.DB
	q  querier
	tx *sql.Tx
}

const pragmas = "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_txlock=immediate"

// Open connects to a file: URL and applies the pragmas from spec section 8.
func Open(url string) (*DB, error) {
	if !strings.HasPrefix(url, "file:") {
		return nil, fmt.Errorf("sqlite: url must start with file:, got %q", url)
	}
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	db, err := sql.Open("sqlite", url+sep+pragmas)
	if err != nil {
		return nil, fmt.Errorf("sqlite: open: %w", err)
	}
	db.SetMaxOpenConns(4)
	if err := db.Ping(); err != nil {
		// The ping failure is what Open reports; a pool that also fails to close adds nothing to it.
		_ = db.Close()
		return nil, fmt.Errorf("sqlite: ping: %w", err)
	}
	return &DB{db: db, q: db}, nil
}

func (d *DB) Users() store.UserRepo          { return &users{q: d.q} }
func (d *DB) Identities() store.IdentityRepo { return &identities{q: d.q} }

// Sites tells the repository whether it is transaction-scoped, because SiteRepo.Update may only run
// inside a transaction. d.tx is non-nil exactly for the store Tx hands its callback.
func (d *DB) Sites() store.SiteRepo { return &sites{q: d.q, inTx: d.tx != nil} }

func (d *DB) Deploys() store.DeployRepo { return &deploys{q: d.q} }

func (d *DB) Tokens() store.TokenRepo { return &tokens{q: d.q} }

// Tx runs fn in a transaction. A nested call inside a transaction reuses it.
func (d *DB) Tx(ctx context.Context, fn func(tx store.Store) error) error {
	if d.tx != nil {
		return fn(d)
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: begin: %w", err)
	}
	// A panicking callback must not leave the transaction open, its connection would never
	// return to a pool capped at 4 and the store would deadlock after four panics.
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()
	scoped := &DB{db: d.db, q: tx, tx: tx}
	if err := fn(scoped); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (d *DB) Ping(ctx context.Context) error {
	var one int
	return d.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

func (d *DB) Close() error { return d.db.Close() }

// Backup is spec 13.4: VACUUM INTO writes a consistent copy while the server keeps running. The
// destination must not exist; SQLite refuses to overwrite, which is the safe default for a backup.
func (d *DB) Backup(ctx context.Context, path string) error {
	if _, err := d.db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return fmt.Errorf("sqlite: backup to %s: %w", path, err)
	}
	return nil
}

// isUnique detects UNIQUE and PRIMARY KEY violations from modernc's error text.
func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func notFoundIfNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

func affectedOrNotFound(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}
