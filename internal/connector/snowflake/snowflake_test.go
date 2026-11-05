package snowflake

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math"
	"math/big"
	"os"
	"testing"
	"time"

	sf "github.com/snowflakedb/gosnowflake/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
)

const goodConfig = `{"account":"myorg-myaccount","user":"DROPSHELF","role":"DROPSHELF_READER","warehouse":"DROPSHELF_XS","database":"ANALYTICS"}`

func pkcs8(t *testing.T) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func TestTheDriverRegistersAsSnowflake(t *testing.T) {
	d, ok := connector.LookupDriver("snowflake")
	require.True(t, ok)
	require.Equal(t, "sql", d.Kind())
	require.Equal(t, connector.BindPositional, d.Bind(), "Snowflake binds ?")
}

func TestValidateConfigNamesTheMissingField(t *testing.T) {
	d := Driver()
	require.NoError(t, d.ValidateConfig(json.RawMessage(goodConfig)))
	for field, raw := range map[string]string{
		"account":   `{"user":"U","role":"R","warehouse":"W","database":"D"}`,
		"user":      `{"account":"A","role":"R","warehouse":"W","database":"D"}`,
		"role":      `{"account":"A","user":"U","warehouse":"W","database":"D"}`,
		"warehouse": `{"account":"A","user":"U","role":"R","database":"D"}`,
		"database":  `{"account":"A","user":"U","role":"R","warehouse":"W"}`,
	} {
		err := d.ValidateConfig(json.RawMessage(raw))
		require.ErrorContains(t, err, field+" is required", field)
	}
	require.ErrorContains(t, d.ValidateConfig(json.RawMessage(`{"account":"A","user":"U","role":"R","warehouse":"W","database":"D","password":"x"}`)), "password",
		"an unknown field is refused, a password above all: sign-in is by key pair")
}

func TestValidateSecretTakesAPKCS8RSAKeyOnly(t *testing.T) {
	d := Driver()
	require.NoError(t, d.ValidateSecret(pkcs8(t)))

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)})
	require.ErrorContains(t, d.ValidateSecret(pkcs1), "PKCS#8")

	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(ec)
	require.NoError(t, err)
	require.ErrorContains(t, d.ValidateSecret(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "RSA")

	require.Error(t, d.ValidateSecret([]byte("hunter2")), "a password is not a key")
	require.Error(t, d.ValidateSecret(nil))
}

// The session signs in with the key and carries the parameters every run relies on: a statement
// timeout, one statement per call and UTC.
func TestTheSessionConfig(t *testing.T) {
	c, err := parseConfig(json.RawMessage(goodConfig))
	require.NoError(t, err)
	key, err := parseKey(pkcs8(t))
	require.NoError(t, err)
	cfg := sessionConfig(c, key, 45*time.Second)
	require.Equal(t, "myorg-myaccount", cfg.Account)
	require.Equal(t, "DROPSHELF", cfg.User)
	require.Equal(t, "DROPSHELF_READER", cfg.Role)
	require.Equal(t, "DROPSHELF_XS", cfg.Warehouse)
	require.Equal(t, "ANALYTICS", cfg.Database)
	require.Equal(t, sf.AuthTypeJwt, cfg.Authenticator)
	require.Same(t, key, cfg.PrivateKey)
	require.Empty(t, cfg.Password)
	param := func(k string) string {
		v, ok := cfg.Params[k]
		require.True(t, ok, k)
		return *v
	}
	require.Equal(t, "45", param("STATEMENT_TIMEOUT_IN_SECONDS"))
	require.Equal(t, "1", param("MULTI_STATEMENT_COUNT"))
	require.Equal(t, "UTC", param("TIMEZONE"))
	require.Equal(t, "dropshelf-connector", cfg.Application)

	cfg = sessionConfig(c, key, 300*time.Millisecond)
	require.Equal(t, "1", *cfg.Params["STATEMENT_TIMEOUT_IN_SECONDS"], "under a second rounds up, never to 0, which is no limit")
}

func TestTheQueryTagNamesTheDropAndTheQuery(t *testing.T) {
	require.Equal(t, "dropshelf:sales-board:daily signups", queryTag(connector.RunInfo{DropSlug: "sales-board", Query: "daily signups"}))
	require.Equal(t, "dropshelf:-:run_query", queryTag(connector.RunQueryInfo))
	require.Equal(t, "dropshelf:-:check", queryTag(connector.RunInfo{}), "a check or a describe is tagged too")
}

func TestTheDenylists(t *testing.T) {
	d := Driver()
	for _, name := range []string{"result_scan", "RESULT_SCAN", "last_query_id", "system$wait", "SYSTEM$CLUSTERING_INFORMATION",
		"query_history", "query_history_by_user", "login_history", "login_history_by_user", "access_history"} {
		require.NotEmpty(t, connector.DeniedCall([]string{name}, d.DeniedFunctions()), name)
	}
	for _, name := range []string{"sum", "array_contains", "parse_json", "to_date", "result", "history"} {
		require.Empty(t, connector.DeniedCall([]string{name}, d.DeniedFunctions()), name)
	}
	rels := connector.Relations{
		{Database: "SNOWFLAKE", Schema: "ACCOUNT_USAGE", Name: "QUERY_HISTORY"},
		{Database: "ANALYTICS", Schema: "INFORMATION_SCHEMA", Name: "QUERY_HISTORY"},
		{Database: "ANALYTICS", Schema: "MARKETING", Name: "DAILY_SIGNUPS"},
	}
	require.Equal(t, rels[:2], connector.DeniedRelations(rels, d.DeniedRelations()), "the account's usage views and any database's query history")
}

func TestTypeMapping(t *testing.T) {
	for _, tc := range []struct {
		dbType string
		scale  int64
		want   connector.ColumnType
	}{
		{"FIXED", 0, connector.TypeInt}, {"NUMBER", 0, connector.TypeInt}, {"FIXED", 2, connector.TypeNumber}, {"NUMBER", 2, connector.TypeNumber},
		{"REAL", 0, connector.TypeNumber}, {"FLOAT", 0, connector.TypeNumber},
		{"TEXT", 0, connector.TypeString}, {"VARCHAR", 0, connector.TypeString},
		{"VARIANT", 0, connector.TypeJSON}, {"OBJECT", 0, connector.TypeJSON}, {"ARRAY", 0, connector.TypeJSON},
		{"TIMESTAMP_NTZ", 0, connector.TypeTimestamp}, {"TIMESTAMP_LTZ", 0, connector.TypeTimestamp}, {"TIMESTAMP_TZ", 0, connector.TypeTimestamp},
		{"DATE", 0, connector.TypeDate}, {"BOOLEAN", 0, connector.TypeBool}, {"BINARY", 0, connector.TypeBytes},
		{"TIME", 0, connector.TypeString}, {"GEOGRAPHY", 0, connector.TypeString},
	} {
		require.Equal(t, tc.want, typeOf(tc.dbType, tc.scale), "%s(%d)", tc.dbType, tc.scale)
	}
	// INFORMATION_SCHEMA.COLUMNS spells the type with its precision.
	require.Equal(t, connector.TypeInt, typeOfDeclared("NUMBER(38,0)"))
	require.Equal(t, connector.TypeNumber, typeOfDeclared("NUMBER(38,2)"))
	require.Equal(t, connector.TypeTimestamp, typeOfDeclared("TIMESTAMP_TZ(9)"))
	require.Equal(t, connector.TypeString, typeOfDeclared("VARCHAR(16777216)"))
}

func TestPortableValues(t *testing.T) {
	oslo := time.FixedZone("CEST", 2*3600)
	at := time.Date(2026, 10, 26, 10, 0, 0, 0, oslo)
	big2 := new(big.Int)
	big2.SetString("123456789012345678901234567890", 10)
	for name, tc := range map[string]struct {
		typ  connector.ColumnType
		in   any
		want any
	}{
		"null":                  {connector.TypeString, nil, nil},
		"int":                   {connector.TypeInt, int64(42), int64(42)},
		"int as text":           {connector.TypeInt, "42", int64(42)},
		"int beyond 2^53":       {connector.TypeInt, "9007199254740993", "9007199254740993"},
		"int64 beyond 2^53":     {connector.TypeInt, int64(9007199254740993), "9007199254740993"},
		"big int":               {connector.TypeInt, big2, "123456789012345678901234567890"},
		"decimal":               {connector.TypeNumber, "1234.50", "1234.50"},
		"decimal from a float":  {connector.TypeNumber, 1.5, 1.5},
		"float nan":             {connector.TypeNumber, math.NaN(), "NaN"},
		"float inf":             {connector.TypeNumber, math.Inf(1), "+Inf"},
		"bool":                  {connector.TypeBool, true, true},
		"bool as text":          {connector.TypeBool, "true", true},
		"date":                  {connector.TypeDate, time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC), "2026-10-26"},
		"timestamp in utc":      {connector.TypeTimestamp, at, at.UTC()},
		"timestamp as rfc3339":  {connector.TypeTimestamp, "2026-10-26T10:00:00+02:00", at.UTC()},
		"variant":               {connector.TypeJSON, `{"a": 1}`, json.RawMessage(`{"a": 1}`)},
		"bytes":                 {connector.TypeBytes, []byte{1, 2}, []byte{1, 2}},
		"bytes as hex":          {connector.TypeBytes, "0102", []byte{1, 2}},
		"text stays text":       {connector.TypeString, "æøå", "æøå"},
		"a time of day as text": {connector.TypeString, time.Date(0, 1, 1, 13, 30, 0, 0, time.UTC), "13:30:00"},
	} {
		got := portable(tc.typ, tc.in)
		if f, ok := tc.want.(float64); ok && math.IsNaN(f) {
			require.True(t, math.IsNaN(got.(float64)), name)
			continue
		}
		require.Equal(t, tc.want, got, name)
	}
}

func plan(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return b
}

func TestThePlanWalkReportsQualifiedRelations(t *testing.T) {
	rels, err := relationsOf(plan(t, "plan_join.json"), Driver().DeniedFunctions())
	require.NoError(t, err)
	require.Equal(t, connector.Relations{
		{Database: "ANALYTICS", Schema: "SALES", Name: "REVENUE_BY_REGION"},
		{Database: "Raw Data", Schema: "sales", Name: "region_owners"},
	}, rels, "quoted identifiers keep their case and lose their quotes")

	rels, err = relationsOf(plan(t, "plan_view.json"), Driver().DeniedFunctions())
	require.NoError(t, err)
	require.Equal(t, connector.Relations{{Database: "ANALYTICS", Schema: "MARKETING", Name: "DAILY_SIGNUPS"}}, rels, "each relation once")
}

func TestThePlanWalkRefusesWritesAndDeniedCalls(t *testing.T) {
	for _, name := range []string{"plan_insert.json", "plan_merge.json"} {
		_, err := relationsOf(plan(t, name), Driver().DeniedFunctions())
		require.ErrorIs(t, err, connector.ErrNotReadOnly, name)
	}
	_, err := relationsOf(plan(t, "plan_result_scan.json"), Driver().DeniedFunctions())
	var denied *connector.DeniedFunctionError
	require.ErrorAs(t, err, &denied)

	_, err = relationsOf([]byte(`{"Operations":[[{"id":0,"operation":"TableScan","objects":["JUST_A_NAME"]}]]}`), nil)
	require.Error(t, err, "a relation the walk cannot qualify is refused, not skipped")
	_, err = relationsOf([]byte(`not json`), nil)
	require.Error(t, err)
}

func TestErrorMapping(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, runErr(ctx, nil))
	require.ErrorIs(t, runErr(ctx, &sf.SnowflakeError{Number: 630, Message: "Statement reached its statement or warehouse timeout of 1 second(s) and was canceled."}), connector.ErrTimeout)
	require.ErrorIs(t, runErr(ctx, &sf.SnowflakeError{Number: 604, Message: "SQL execution canceled"}), connector.ErrTimeout)
	require.ErrorIs(t, runErr(ctx, connector.ErrTooManyRows), connector.ErrTooManyRows)
	done, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, runErr(done, errors.New("context canceled")), connector.ErrTimeout)

	err := runErr(ctx, &sf.SnowflakeError{Number: 904, Message: "SQL compilation error: error line 1 at position 7\ninvalid identifier 'NO_SUCH_COLUMN'"})
	var se *connector.SourceError
	require.ErrorAs(t, err, &se)
	require.Contains(t, se.Msg, "invalid identifier 'NO_SUCH_COLUMN'")
	err = runErr(ctx, errors.New("dial tcp: i/o timeout"))
	require.ErrorAs(t, err, &se)
}
