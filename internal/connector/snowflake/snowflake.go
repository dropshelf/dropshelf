// Package snowflake is the connector driver for Snowflake (design 2026-10-26 sections 6.4, 8.4 and
// 10). It registers itself as "snowflake"; the server imports it for that side effect. It signs in
// with a key pair only, as a role that can read what the data team granted and nothing else.
package snowflake

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	sf "github.com/snowflakedb/gosnowflake/v2"

	"github.com/dropshelf/dropshelf/internal/connector"
)

func init() { connector.Register(Driver()) }

// Driver is the Snowflake driver.
func Driver() connector.Driver { return &driver{} }

// Config is a source's non-secret fields; the credential is a PKCS#8 PEM private key. Database is
// the default for unqualified names, not a limit: the catalog covers every database the role reads.
type Config struct {
	Account   string `json:"account"`
	User      string `json:"user"`
	Role      string `json:"role"`
	Warehouse string `json:"warehouse"`
	Database  string `json:"database"`
}

type driver struct{}

func (d *driver) Name() string              { return "snowflake" }
func (d *driver) Kind() string              { return "sql" }
func (d *driver) Bind() connector.BindStyle { return connector.BindPositional }

// DeniedFunctions read data a plan does not show or that belongs to other queries (design section
// 8.4). RESULT_SCAN matters most: every run shares one Snowflake user, so without it one query could
// read another viewer's filtered result.
func (d *driver) DeniedFunctions() []connector.DenyRule {
	return []connector.DenyRule{
		{Name: "result_scan"}, {Name: "last_query_id"}, {Name: "system$", Prefix: true},
		{Name: "query_history", Prefix: true}, {Name: "login_history", Prefix: true}, {Name: "access_history", Prefix: true},
	}
}

// DeniedRelations are the account's usage views and any database's query history.
func (d *driver) DeniedRelations() []connector.DenyRule {
	return []connector.DenyRule{{Name: "snowflake.account_usage.", Prefix: true}, {Name: "information_schema.query_history"}}
}

func parseConfig(raw json.RawMessage) (Config, error) {
	var c Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("snowflake: config: %w", err)
	}
	for _, f := range []struct{ name, value string }{
		{"account", c.Account}, {"user", c.User}, {"role", c.Role}, {"warehouse", c.Warehouse}, {"database", c.Database},
	} {
		if strings.TrimSpace(f.value) == "" {
			return c, fmt.Errorf("snowflake: config: %s is required", f.name)
		}
	}
	return c, nil
}

func (d *driver) ValidateConfig(raw json.RawMessage) error {
	_, err := parseConfig(raw)
	return err
}

// parseKey reads the credential: an unencrypted RSA key in PKCS#8 PEM, which is what Snowflake's
// key-pair guide has an admin generate.
func parseKey(secret []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(secret)
	if block == nil {
		return nil, errors.New("snowflake: the credential is not a PEM private key")
	}
	if block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("snowflake: the key is a %s; give an unencrypted PKCS#8 key (BEGIN PRIVATE KEY)", block.Type)
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("snowflake: the key is not PKCS#8: %w", err)
	}
	rk, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("snowflake: Snowflake key-pair sign-in takes an RSA key")
	}
	return rk, nil
}

func (d *driver) ValidateSecret(secret []byte) error {
	_, err := parseKey(secret)
	return err
}

// sessionConfig is the sign-in: key-pair JWT, and the session parameters every run relies on, a
// statement timeout as the server's own limit, one statement per call, and UTC.
func sessionConfig(c Config, key *rsa.PrivateKey, timeout time.Duration) sf.Config {
	secs := int64((timeout + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	p := func(s string) *string { return &s }
	return sf.Config{
		Account: c.Account, User: c.User, Role: c.Role, Warehouse: c.Warehouse, Database: c.Database,
		Authenticator: sf.AuthTypeJwt, PrivateKey: key, Application: "dropshelf-connector",
		Params: map[string]*string{
			"STATEMENT_TIMEOUT_IN_SECONDS": p(strconv.FormatInt(secs, 10)),
			"MULTI_STATEMENT_COUNT":        p("1"),
			"TIMEZONE":                     p("UTC"),
		},
	}
}

// queryTag attributes warehouse time to a drop in Snowflake's own query history (design section
// 10.1); a check or a describe, which belongs to no run, is tagged as one.
func queryTag(info connector.RunInfo) string {
	if info.DropSlug == "" && info.Query == "" {
		return "dropshelf:-:check"
	}
	return "dropshelf:" + info.DropSlug + ":" + info.Query
}

// request is ctx carrying what every statement sends: its tag, and one statement only.
func request(ctx context.Context, info connector.RunInfo) context.Context {
	return sf.WithMultiStatement(sf.WithQueryTag(ctx, queryTag(info)), 1)
}

func (d *driver) Open(_ context.Context, raw json.RawMessage, secret []byte, o connector.OpenOptions) (connector.Source, error) {
	c, err := parseConfig(raw)
	if err != nil {
		return nil, err
	}
	key, err := parseKey(secret)
	if err != nil {
		return nil, err
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	db := sql.OpenDB(sf.NewConnector(sf.SnowflakeDriver{}, sessionConfig(c, key, timeout)))
	if o.MaxConns > 0 {
		db.SetMaxOpenConns(o.MaxConns)
		db.SetMaxIdleConns(o.MaxConns)
	}
	return &source{db: db, denied: d.DeniedFunctions()}, nil
}

type source struct {
	db     *sql.DB
	denied []connector.DenyRule
}

func (s *source) Close() error { return s.db.Close() }

func (s *source) Ping(ctx context.Context) error {
	var one int
	return runErr(ctx, s.db.QueryRowContext(request(ctx, connector.RunInfo{}), "SELECT 1").Scan(&one))
}

// Run runs one statement and hands its rows to w. The context's deadline is the run's limit, and
// gosnowflake aborts the statement in Snowflake when it passes; the session's statement timeout is
// the server's own limit should the abort not arrive.
func (s *source) Run(ctx context.Context, q connector.Prepared, args []any, lim connector.Limits, info connector.RunInfo, w connector.RowWriter) error {
	if lim.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, lim.Timeout)
		defer cancel()
	}
	rows, err := s.db.QueryContext(request(ctx, info), q.SQL, args...)
	if err != nil {
		return runErr(ctx, err)
	}
	defer func() { _ = rows.Close() }()
	cts, err := rows.ColumnTypes()
	if err != nil {
		return runErr(ctx, err)
	}
	cols := columnsOf(cts)
	if err := w.Columns(cols); err != nil {
		return err
	}
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	n := 0
	for rows.Next() {
		n++
		if lim.MaxRows > 0 && n > lim.MaxRows {
			return connector.ErrTooManyRows
		}
		if err := rows.Scan(ptrs...); err != nil {
			return runErr(ctx, err)
		}
		vals := make([]any, len(cols))
		for i, v := range raw {
			vals[i] = portable(cols[i].Type, v)
		}
		if err := w.Row(vals); err != nil {
			return err
		}
	}
	return runErr(ctx, rows.Err())
}

// Describe asks Snowflake for the statement's columns without running it.
func (s *source) Describe(ctx context.Context, q connector.Prepared) ([]connector.Column, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := s.db.QueryContext(sf.WithDescribeOnly(request(ctx, connector.RunInfo{})), q.SQL, nulls(len(q.Binds))...)
	if err != nil {
		return nil, runErr(ctx, err)
	}
	defer func() { _ = rows.Close() }()
	cts, err := rows.ColumnTypes()
	if err != nil {
		return nil, runErr(ctx, err)
	}
	return columnsOf(cts), nil
}

// nulls is n NULL arguments, for a statement that is planned or described rather than run.
func nulls(n int) []any { return make([]any, n) }

func columnsOf(cts []*sql.ColumnType) []connector.Column {
	cols := make([]connector.Column, len(cts))
	for i, ct := range cts {
		_, scale, _ := ct.DecimalSize()
		cols[i] = connector.Column{Name: ct.Name(), Type: typeOf(ct.DatabaseTypeName(), scale)}
	}
	return cols
}

// Snowflake's error numbers for a statement stopped by its timeout and for one cancelled.
const (
	errStatementTimeout = 630
	errCancelled        = 604
)

// runErr maps what a run can end in to the connector's errors: a statement stopped by its timeout,
// a cancelled one or an expired context as ErrTimeout, Snowflake's own messages as a SourceError.
func runErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	for _, e := range []error{connector.ErrTooManyRows, connector.ErrTooLarge, connector.ErrNotReadOnly} {
		if errors.Is(err, e) {
			return err
		}
	}
	var se *sf.SnowflakeError
	if errors.As(err, &se) && (se.Number == errStatementTimeout || se.Number == errCancelled) {
		return connector.ErrTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		return connector.ErrTimeout
	}
	if errors.As(err, &se) {
		return &connector.SourceError{Msg: se.Message}
	}
	var srcErr *connector.SourceError
	if errors.As(err, &srcErr) {
		return err
	}
	return &connector.SourceError{Msg: err.Error()}
}
