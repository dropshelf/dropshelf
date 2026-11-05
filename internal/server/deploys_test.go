package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/obs"
)

// The verb builds the deploy service through the same function the server does, so the limits,
// the retention rules and the slug rules a demo deploy meets are the instance's.
func TestNewDeployServiceCarriesTheConfiguration(t *testing.T) {
	cfg := config.Default()
	cfg.Database.URL = lifecycletest.PostgresURL(t)
	cfg.Storage.Driver = "fs"
	cfg.Storage.FS.Root = t.TempDir()
	cfg.Server.SpoolDir = t.TempDir()
	cfg.Slugs.Reserved = []string{"taken"}
	st := lifecycletest.Postgres(t)
	bl, err := OpenBlob(context.Background(), cfg)
	require.NoError(t, err)
	svc := NewDeployService(cfg, st, bl, time.Now, slog.New(slog.NewTextHandler(io.Discard, nil)), obs.NewMetrics(nil), nil)
	t.Cleanup(svc.Wait)
	require.Equal(t, cfg.Server.SpoolDir, svc.SpoolDir)
	require.Equal(t, int64(cfg.Deploy.MaxZipBytes), svc.MaxZipBytes)
	require.Equal(t, cfg.Deploy.MaxFiles, svc.Limits.MaxFiles)
	require.Equal(t, cfg.Limits.MaxDropsPerUser, svc.MaxDropsPerUser)
	require.Error(t, svc.Slugs.Check("taken"), "the instance's reserved names")
	require.NotNil(t, svc.Blob)
	require.NotNil(t, svc.Uploader)
}
