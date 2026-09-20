// Package postgres implements store.Store on PostgreSQL 14 or later through pgx and database/sql.
// Query strings are the driver's own; the SQLite driver is not shared, the conformance suite in
// internal/store/storetest is what the two have in common.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver

	"github.com/dropshelf/dropshelf/internal/store"
)

// querier is satisfied by *sql.DB and *sql.Tx.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type scanner interface{ Scan(dest ...any) error }

// DB implements store.Store. Inside Tx, q is the transaction.
type DB struct {
	db *sql.DB
	q  querier
	tx *sql.Tx
}

// Open connects and pings. The URL is passed to pgx as is, so sslmode, search_path and every other
// libpq parameter work.
func Open(url string) (*DB, error) {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, fmt.Errorf("postgres: open: %w", err)
	}
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		// The ping failure is what Open reports; a pool that also fails to close adds nothing to it.
		_ = db.Close()
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}
	return &DB{db: db, q: db}, nil
}

func (d *DB) Users() store.UserRepo          { return &users{q: d.q} }
func (d *DB) Identities() store.IdentityRepo { return &identities{q: d.q} }

// Sites tells the repository whether it is transaction-scoped, because SiteRepo.Update and
// SiteRepo.LockOwner may only run inside a transaction. d.tx is non-nil exactly for the store Tx
// hands its callback.
func (d *DB) Sites() store.SiteRepo { return &sites{q: d.q, inTx: d.tx != nil} }

func (d *DB) Deploys() store.DeployRepo { return &deploys{q: d.q} }
func (d *DB) Tokens() store.TokenRepo   { return &tokens{q: d.q} }
func (d *DB) Grants() store.GrantRepo   { return &grants{q: d.q} }
func (d *DB) Social() store.SocialRepo  { return &social{q: d.q} }

// Tx runs fn in a transaction at the default READ COMMITTED level, which the claim queries rely on.
// A nested call reuses the enclosing transaction. A panicking callback is rolled back and re-panicked.
func (d *DB) Tx(ctx context.Context, fn func(tx store.Store) error) error {
	if d.tx != nil {
		return fn(d)
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("postgres: begin: %w", err)
	}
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

// savepointName is the one name this driver's savepoints take. Postgres lets the same name be
// established more than once and resolves ROLLBACK TO and RELEASE against the most recent, so a
// nested Savepoint behaves like the stack it is without the names having to be generated.
const savepointName = "dropshelf_sp"

// Savepoint is why store.Store has the method: on this driver a failed statement aborts the whole
// transaction, so a retry loop around an insert needs a boundary to roll back to. The rollback is
// what makes the transaction usable again, so a rollback that itself fails is reported alongside
// fn's error rather than hidden behind it, because the caller's next attempt is not going to work.
func (d *DB) Savepoint(ctx context.Context, fn func(tx store.Store) error) error {
	if d.tx == nil {
		return store.ErrOutsideTx
	}
	if _, err := d.q.ExecContext(ctx, "SAVEPOINT "+savepointName); err != nil {
		return fmt.Errorf("postgres: savepoint: %w", err)
	}
	if err := fn(d); err != nil {
		if _, rerr := d.q.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+savepointName); rerr != nil {
			return errors.Join(err, fmt.Errorf("postgres: rollback to savepoint: %w", rerr))
		}
		// Rolling back to a savepoint leaves it established, so a retry would stack a second one of
		// the same name. The scope is over either way, so it is released here too.
		if _, rerr := d.q.ExecContext(ctx, "RELEASE SAVEPOINT "+savepointName); rerr != nil {
			return errors.Join(err, fmt.Errorf("postgres: release savepoint: %w", rerr))
		}
		return err
	}
	if _, err := d.q.ExecContext(ctx, "RELEASE SAVEPOINT "+savepointName); err != nil {
		return fmt.Errorf("postgres: release savepoint: %w", err)
	}
	return nil
}

func (d *DB) Ping(ctx context.Context) error {
	var one int
	return d.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

func (d *DB) Close() error { return d.db.Close() }

// Backup exists so the backup subcommand can type-assert for it on any store. Postgres has its own
// tooling, and pretending otherwise would give operators a worse copy than pg_dump makes.
func (d *DB) Backup(ctx context.Context, path string) error {
	return errors.New("postgres: use pg_dump or a managed snapshot; dropshelf backup is for sqlite")
}

// isUnique detects unique-constraint violations, SQLSTATE 23505.
func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// isVersionConflict is a violation of deploys_site_version specifically. isUnique cannot tell the
// constraints apart, and the two mean opposite things: one is a user-facing state, the other is a
// broken invariant that has to reach a log.
func isVersionConflict(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "deploys_site_version"
}

func notFoundIfNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	return err
}

// affected reports whether a conditional write fired. A zero count is the condition not holding,
// which is a fact the caller acts on rather than an error, so it is kept apart from
// affectedOrNotFound below.
func affected(res sql.Result) (bool, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func affectedOrNotFound(res sql.Result) error {
	ok, err := affected(res)
	if err != nil {
		return err
	}
	if !ok {
		return store.ErrNotFound
	}
	return nil
}

// ms truncates to millisecond precision, the SQLite driver's precision, so both drivers store the
// same instant for the same input and the keyset cursor built from updated_at compares exactly.
func ms(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }

func msPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ms(*t)
}

func timePtr(nt sql.NullTime) *time.Time {
	if !nt.Valid {
		return nil
	}
	t := nt.Time.UTC()
	return &t
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullStrPtr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}
