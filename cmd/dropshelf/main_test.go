package main

import (
	"bytes"
	"errors"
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

// failingWriter is a stdout that cannot be written: a full disk, or a closed pipe.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

// make openapi redirects stdout into api/openapi.yaml. A write that fails halfway leaves a truncated
// document, so it has to be a nonzero exit and a message, not a silent success.
func TestRunOpenAPIReportsAFailedWrite(t *testing.T) {
	var errb bytes.Buffer
	require.Equal(t, 1, run([]string{"openapi"}, failingWriter{}, &errb))
	require.Contains(t, errb.String(), "no space left on device")
}

func TestRunMigrateReportsAConfigError(t *testing.T) {
	var out, errb bytes.Buffer
	require.Equal(t, 1, run([]string{"migrate", "--config", filepath.Join(t.TempDir(), "missing.yaml")}, &out, &errb))
	require.Contains(t, errb.String(), "config:")
}

func TestRunBackup(t *testing.T) {
	var out, errb bytes.Buffer
	dir := t.TempDir()
	cfg := filepath.Join(dir, "c.yaml")
	require.NoError(t, os.WriteFile(cfg, []byte("server:\n  baseDomain: drop.localhost\n  publicBaseURL: http://drop.localhost:8080\ndatabase: { driver: sqlite, url: file:"+filepath.Join(dir, "o.db")+" }\nstorage: { driver: fs, fs: { root: "+filepath.Join(dir, "b")+" } }\nauth: { provider: none }\n"), 0o600))
	require.Equal(t, 0, run([]string{"migrate", "--config", cfg}, &out, &errb), errb.String())
	errb.Reset()
	require.Equal(t, 2, run([]string{"backup", "--config", cfg}, &out, &errb), "the path is required")
	require.Contains(t, errb.String(), "usage: dropshelf backup", "a usage error, not an unknown command")
	out.Reset()
	require.Equal(t, 0, run([]string{"backup", "--config", cfg, filepath.Join(dir, "copy.db")}, &out, &errb), errb.String())
	require.Contains(t, out.String(), "backup written to")
	require.FileExists(t, filepath.Join(dir, "copy.db"))
}
