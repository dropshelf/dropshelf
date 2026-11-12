package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// dropshelf assets (design 2026-11-11 section 7.8).

func assetsEnv(t *testing.T) (*clitest.Server, *tenv) {
	t.Helper()
	s := clitest.New(t)
	s.LocalHosts = true
	s.AddDrop("board", clitest.Alice, map[string]string{"index.html": "x"})
	s.AddAsset("board", clitest.Asset{ID: "A1", Name: "photo.jpg", Type: "image/jpeg", By: "U2", Bytes: []byte("jpeg-one")})
	s.AddAsset("board", clitest.Asset{ID: "A2", Name: "photo.jpg", Type: "image/jpeg", By: "U2", Bytes: []byte("jpeg-two")})
	e := newTEnv(t)
	e.signedIn(s)
	return s, e
}

func TestAssetsListsWithUsage(t *testing.T) {
	_, e := assetsEnv(t)
	require.Equal(t, ExitOK, e.run("assets", "-d", "board"), e.err.String())
	require.Contains(t, e.out.String(), "A1  photo.jpg  image/jpeg  8     U2")
	require.Contains(t, e.out.String(), "Using 16 of 1048576 bytes")
}

func TestAssetsGetSendsTheTokenToTheDropHost(t *testing.T) {
	s, e := assetsEnv(t)
	require.Equal(t, ExitOK, e.run("assets", "get", "A1", "-d", "board"), e.err.String())
	b, err := os.ReadFile(filepath.Join(e.dir, "photo.jpg"))
	require.NoError(t, err)
	require.Equal(t, "jpeg-one", string(b))
	require.Equal(t, []string{"Bearer pat-alice"}, s.HostAuth())
}

func TestAssetsPullNamesFilesByIdAndName(t *testing.T) {
	_, e := assetsEnv(t)
	require.Equal(t, ExitOK, e.run("assets", "pull", "-o", "backup", "-d", "board"), e.err.String())
	for id, body := range map[string]string{"A1": "jpeg-one", "A2": "jpeg-two"} {
		b, err := os.ReadFile(filepath.Join(e.dir, "backup", id+"-photo.jpg"))
		require.NoError(t, err)
		require.Equal(t, body, string(b))
	}
}

func TestAssetsRmNeedsYes(t *testing.T) {
	_, e := assetsEnv(t)
	require.Equal(t, ExitUsage, e.run("assets", "rm", "A1", "-d", "board"))
	require.Equal(t, ExitOK, e.run("assets", "rm", "A1", "-d", "board", "--yes"), e.err.String())
	require.Equal(t, ExitOK, e.run("assets", "-d", "board", "--json"))
	require.NotContains(t, e.out.String(), `"A1"`)
}

func TestAssetsOffExits6(t *testing.T) {
	s, e := assetsEnv(t)
	s.AssetsOff = true
	require.Equal(t, ExitFeatureOff, e.run("assets", "-d", "board"))
}
