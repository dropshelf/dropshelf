// Package postgres is the connector driver for PostgreSQL (design 2026-10-26 sections 6.4, 8.4 and
// 10). It registers itself as "postgres"; the server imports it for that side effect.
package postgres

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dropshelf/dropshelf/internal/connector"
)

func init() { connector.Register(Driver()) }

// Driver is the Postgres driver.
func Driver() connector.Driver { return &driver{} }

// Config is a source's non-secret fields; the credential is the password.
type Config struct {
	Host     string `json:"host"`
	Port     int    `json:"port,omitempty"`
	Database string `json:"database"`
	User     string `json:"user"`
	// SSLMode is one of disable, require, verify-ca and verify-full; empty is verify-full.
	SSLMode string `json:"sslmode,omitempty"`
	// RootCert is the PEM of the certificate authority to trust, when it is not a public one.
	RootCert string `json:"rootCert,omitempty"`
}

type driver struct {
	// forceLegacyExplain makes Check take the path servers before 16 need, for its test.
	forceLegacyExplain bool
}

func (d *driver) Name() string              { return "postgres" }
func (d *driver) Kind() string              { return "sql" }
func (d *driver) Bind() connector.BindStyle { return connector.BindNumbered }

// DeniedFunctions read data a plan does not show: SQL in a string, other databases, files, large
// objects and settings (design section 8.4). The role stays the limit for everything else.
func (d *driver) DeniedFunctions() []connector.DenyRule {
	return []connector.DenyRule{
		{Name: "query_to_", Prefix: true}, {Name: "table_to_", Prefix: true}, {Name: "schema_to_", Prefix: true},
		{Name: "database_to_", Prefix: true}, {Name: "cursor_to_", Prefix: true}, {Name: "dblink", Prefix: true},
		{Name: "pg_read_file"}, {Name: "pg_read_binary_file"}, {Name: "pg_ls_", Prefix: true}, {Name: "pg_stat_file"},
		{Name: "lo_", Prefix: true}, {Name: "current_setting"},
	}
}

func (d *driver) DeniedRelations() []connector.DenyRule { return nil }

func parseConfig(raw json.RawMessage) (Config, error) {
	var c Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("postgres: config: %w", err)
	}
	switch {
	case c.Host == "":
		return c, errors.New("postgres: config: host is required")
	case c.Database == "":
		return c, errors.New("postgres: config: database is required")
	case c.User == "":
		return c, errors.New("postgres: config: user is required")
	case c.Port < 0 || c.Port > 65535:
		return c, fmt.Errorf("postgres: config: port %d is not a port", c.Port)
	}
	if c.Port == 0 {
		c.Port = 5432
	}
	switch c.SSLMode {
	case "":
		c.SSLMode = "verify-full"
	case "disable", "require", "verify-ca", "verify-full":
	default:
		return c, fmt.Errorf("postgres: config: sslmode %q is not one of disable, require, verify-ca, verify-full", c.SSLMode)
	}
	if c.RootCert != "" && !x509.NewCertPool().AppendCertsFromPEM([]byte(c.RootCert)) {
		return c, errors.New("postgres: config: rootCert is not a PEM certificate")
	}
	return c, nil
}

func (d *driver) ValidateConfig(raw json.RawMessage) error {
	_, err := parseConfig(raw)
	return err
}

func (d *driver) ValidateSecret(secret []byte) error {
	if len(secret) == 0 {
		return errors.New("postgres: the password is empty")
	}
	return nil
}

func (d *driver) Open(ctx context.Context, raw json.RawMessage, secret []byte, o connector.OpenOptions) (connector.Source, error) {
	c, err := parseConfig(raw)
	if err != nil {
		return nil, err
	}
	q := url.Values{"sslmode": {c.SSLMode}, "application_name": {"dropshelf-connector"}}
	s := &source{legacy: d.forceLegacyExplain, denied: d.DeniedFunctions()}
	if c.RootCert != "" {
		// pgx reads a root certificate from a file; the file lives as long as the pool.
		f, err := os.CreateTemp("", "dropshelf-connector-ca-*.pem")
		if err != nil {
			return nil, err
		}
		s.caFile = f.Name()
		_, werr := f.WriteString(c.RootCert)
		if cerr := f.Close(); werr != nil || cerr != nil {
			_ = os.Remove(s.caFile)
			return nil, errors.Join(werr, cerr)
		}
		q.Set("sslrootcert", s.caFile)
	}
	u := url.URL{Scheme: "postgres", User: url.UserPassword(c.User, string(secret)), Host: net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
		Path: "/" + c.Database, RawQuery: q.Encode()}
	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		s.removeCA()
		return nil, fmt.Errorf("postgres: %w", err)
	}
	if o.MaxConns > 0 {
		cfg.MaxConns = int32(o.MaxConns)
	}
	cfg.ConnConfig.ConnectTimeout = 10 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		s.removeCA()
		return nil, fmt.Errorf("postgres: %w", err)
	}
	s.pool = pool
	return s, nil
}

type source struct {
	pool   *pgxpool.Pool
	denied []connector.DenyRule
	caFile string
	legacy bool
}

func (s *source) removeCA() {
	if s.caFile != "" {
		_ = os.Remove(s.caFile)
	}
}

func (s *source) Close() error {
	if s.pool != nil {
		s.pool.Close()
	}
	s.removeCA()
	return nil
}

func (s *source) Ping(ctx context.Context) error { return sourceErr(s.pool.Ping(ctx)) }

// readOnly runs fn in a read-only transaction with a statement timeout, UTC and ISO dates, and rolls
// it back: nothing a run does is ever kept.
func (s *source) readOnly(ctx context.Context, timeout time.Duration, fn func(pgx.Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return sourceErr(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	ms := timeout.Milliseconds()
	if ms <= 0 {
		ms = 1
	}
	// standard_conforming_strings makes '...' mean what connector's lexer reads it as, whatever the
	// source's default; bytea_output is what the value conversion decodes.
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d; SET LOCAL TimeZone = 'UTC'; SET LOCAL DateStyle = 'ISO, YMD'; "+
		"SET LOCAL standard_conforming_strings = on; SET LOCAL bytea_output = 'hex'", ms),
		pgx.QueryExecModeSimpleProtocol); err != nil {
		return sourceErr(err)
	}
	return fn(tx)
}

func (s *source) Run(ctx context.Context, q connector.Prepared, args []any, lim connector.Limits, _ connector.RunInfo, w connector.RowWriter) error {
	ctx, cancel := context.WithTimeout(ctx, lim.Timeout+2*time.Second)
	defer cancel()
	err := s.readOnly(ctx, lim.Timeout, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, q.SQL, append([]any{pgx.QueryResultFormats{pgx.TextFormatCode}}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var cols []connector.Column
		wrote := false
		n := 0
		for rows.Next() {
			if !wrote {
				cols = columnsOf(rows.FieldDescriptions())
				if err := w.Columns(cols); err != nil {
					return err
				}
				wrote = true
			}
			n++
			if lim.MaxRows > 0 && n > lim.MaxRows {
				return connector.ErrTooManyRows
			}
			raw := rows.RawValues()
			vals := make([]any, len(raw))
			for i, b := range raw {
				vals[i] = portable(rows.FieldDescriptions()[i].DataTypeOID, b)
			}
			if err := w.Row(vals); err != nil {
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if !wrote {
			return w.Columns(columnsOf(rows.FieldDescriptions()))
		}
		return nil
	})
	return runErr(ctx, err)
}

func (s *source) Describe(ctx context.Context, q connector.Prepared) ([]connector.Column, error) {
	var cols []connector.Column
	err := s.readOnly(ctx, 30*time.Second, func(tx pgx.Tx) error {
		name := "dropshelf_describe_" + strconv.FormatInt(time.Now().UnixNano(), 36)
		sd, err := tx.Conn().Prepare(ctx, name, q.SQL)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Conn().Deallocate(context.WithoutCancel(ctx), name) }()
		cols = columnsOf(sd.Fields)
		return nil
	})
	return cols, runErr(ctx, err)
}

// runErr maps what a run can end in to the connector's errors: the source's own messages as a
// SourceError, a cancelled statement or an expired context as ErrTimeout.
func runErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	for _, e := range []error{connector.ErrTooManyRows, connector.ErrTooLarge, connector.ErrNotReadOnly} {
		if errors.Is(err, e) {
			return err
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "57014" {
		return connector.ErrTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		return connector.ErrTimeout
	}
	return sourceErr(err)
}

func sourceErr(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return &connector.SourceError{Msg: pgErr.Message}
	}
	var se *connector.SourceError
	if errors.As(err, &se) {
		return err
	}
	return &connector.SourceError{Msg: err.Error()}
}

func columnsOf(fds []pgconn.FieldDescription) []connector.Column {
	cols := make([]connector.Column, len(fds))
	for i, fd := range fds {
		cols[i] = connector.Column{Name: fd.Name, Type: typeOfOID(fd.DataTypeOID)}
	}
	return cols
}

// Type OIDs from pg_type; anything else is text.
const (
	oidBool        = 16
	oidBytea       = 17
	oidInt8        = 20
	oidInt2        = 21
	oidInt4        = 23
	oidJSON        = 114
	oidFloat4      = 700
	oidFloat8      = 701
	oidDate        = 1082
	oidTimestamp   = 1114
	oidTimestamptz = 1184
	oidNumeric     = 1700
	oidJSONB       = 3802
)

func typeOfOID(oid uint32) connector.ColumnType {
	switch oid {
	case oidBool:
		return connector.TypeBool
	case oidBytea:
		return connector.TypeBytes
	case oidInt2, oidInt4, oidInt8:
		return connector.TypeInt
	case oidFloat4, oidFloat8, oidNumeric:
		return connector.TypeNumber
	case oidDate:
		return connector.TypeDate
	case oidTimestamp, oidTimestamptz:
		return connector.TypeTimestamp
	case oidJSON, oidJSONB:
		return connector.TypeJSON
	}
	return connector.TypeString
}

func typeOfName(name string) connector.ColumnType {
	switch name {
	case "bool":
		return connector.TypeBool
	case "bytea":
		return connector.TypeBytes
	case "int2", "int4", "int8":
		return connector.TypeInt
	case "float4", "float8", "numeric":
		return connector.TypeNumber
	case "date":
		return connector.TypeDate
	case "timestamp", "timestamptz":
		return connector.TypeTimestamp
	case "json", "jsonb":
		return connector.TypeJSON
	}
	return connector.TypeString
}

// maxSafe is the largest integer JavaScript represents exactly.
const maxSafe = 1<<53 - 1

// portable turns a value in text format into what the runtime encodes (design section 9): integers
// in JavaScript's safe range as int64 and beyond it as strings, every numeric and every float that
// is not finite as a string, dates as YYYY-MM-DD, timestamps as UTC times, JSON as raw JSON and
// bytes as bytes.
func portable(oid uint32, b []byte) any {
	if b == nil {
		return nil
	}
	s := string(b)
	switch oid {
	case oidBool:
		return s == "t"
	case oidInt2, oidInt4, oidInt8:
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n > maxSafe || n < -maxSafe {
			return s
		}
		return n
	case oidNumeric:
		return s
	case oidFloat4, oidFloat8:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return s
		}
		return f
	case oidTimestamptz, oidTimestamp:
		// The session is UTC, so a timestamp with a zone arrives in UTC; a timestamp without one is
		// read as a UTC wall clock, which is the only instant it can be presented as.
		for _, layout := range []string{"2006-01-02 15:04:05.999999-07", "2006-01-02 15:04:05.999999-07:00", "2006-01-02 15:04:05.999999"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC()
			}
		}
		return s
	case oidJSON, oidJSONB:
		return json.RawMessage(b)
	case oidBytea:
		if strings.HasPrefix(s, `\x`) {
			if out, err := hex.DecodeString(s[2:]); err == nil {
				return out
			}
		}
		return b
	}
	return s
}
