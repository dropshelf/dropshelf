package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRunVersion(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"version"}, &out, &errb)
	require.Equal(t, 0, code)
	require.Contains(t, out.String(), "dropshelf dev")
}

func TestRunUnknownCommand(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"bogus"}, &out, &errb)
	require.Equal(t, 2, code)
	require.Contains(t, errb.String(), "unknown command")
}

func TestRunNoArguments(t *testing.T) {
	var out, errb bytes.Buffer
	require.Equal(t, 2, run(nil, &out, &errb))
	require.Contains(t, errb.String(), "usage: dropshelf")
}

func TestRunMigrateAndServeFlags(t *testing.T) {
	var out, errb bytes.Buffer
	require.Equal(t, 2, run([]string{"serve", "--config"}, &out, &errb), "missing flag value is a usage error")
	dir := t.TempDir()
	cfg := filepath.Join(dir, "c.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte("server:\n  baseDomain: drop.localhost\n  publicBaseURL: http://drop.localhost:8080\ndatabase: { driver: sqlite, url: file:"+filepath.Join(dir, "o.db")+" }\nstorage: { driver: fs, fs: { root: "+filepath.Join(dir, "b")+" } }\nauth: { provider: none }\n"), 0o600))
	require.Equal(t, 0, run([]string{"migrate", "--config", cfg}, &out, &errb), errb.String())
	require.Contains(t, out.String(), "migrations applied")
}

func TestRunOpenAPI(t *testing.T) {
	var out, errb bytes.Buffer
	require.Equal(t, 0, run([]string{"openapi"}, &out, &errb), errb.String())
	require.Contains(t, out.String(), "openapi: 3.1.0")
	require.Contains(t, out.String(), "/api/v1/sites/{slug}/deploys")
}

func TestRunMigrateReportsAConfigError(t *testing.T) {
	var out, errb bytes.Buffer
	require.Equal(t, 1, run([]string{"migrate", "--config", filepath.Join(t.TempDir(), "missing.yaml")}, &out, &errb))
	require.Contains(t, errb.String(), "config:")
}
