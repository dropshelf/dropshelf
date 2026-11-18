package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// A drop with no assets says so, where a header over no rows reads as a listing that failed.
func TestAssetsSaysWhenThereAreNone(t *testing.T) {
	s := clitest.New(t)
	s.LocalHosts = true
	s.AddDrop("bare", clitest.Alice, map[string]string{"index.html": "x"})
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitOK, e.run("assets", "-d", "bare"), e.err.String())
	require.True(t, strings.HasPrefix(e.out.String(), "No assets on bare.\n"), e.out.String())
	require.NotContains(t, e.out.String(), "NAME")
	require.Equal(t, ExitOK, e.run("assets", "-d", "bare", "--json"), e.err.String())
	require.Contains(t, e.out.String(), `"items": []`)
}

func TestAssetsGetSendsTheTokenToTheDropHost(t *testing.T) {
	s, e := assetsEnv(t)
	require.Equal(t, ExitOK, e.run("assets", "get", "A1", "-d", "board"), e.err.String())
	b, err := os.ReadFile(filepath.Join(e.dir, "A1-photo.jpg"))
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

func TestAssetsPullNeedsAnOutputFolder(t *testing.T) {
	_, e := assetsEnv(t)
	require.Equal(t, ExitUsage, e.run("assets", "pull", "-d", "board"))
	require.Contains(t, e.err.String(), "-o")
	_, err := os.Stat(filepath.Join(e.dir, "assets"))
	require.True(t, os.IsNotExist(err), "nothing written into the folder")
}

func TestAssetsGetDoesNotOverwrite(t *testing.T) {
	_, e := assetsEnv(t)
	write(t, e.dir, map[string]string{"A1-photo.jpg": "mine"})
	require.Equal(t, ExitFailure, e.run("assets", "get", "A1", "-d", "board"))
	b, err := os.ReadFile(filepath.Join(e.dir, "A1-photo.jpg"))
	require.NoError(t, err)
	require.Equal(t, "mine", string(b))
}

func TestAssetsGetRefusesARedirect(t *testing.T) {
	s, e := assetsEnv(t)
	var elsewhere []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere = append(elsewhere, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte("other"))
	}))
	defer other.Close()
	s.AddAsset("board", clitest.Asset{ID: "A3", Name: "x.txt", Type: "text/plain", Bytes: []byte("x"), Redirect: other.URL + "/steal"})
	require.Equal(t, ExitFailure, e.run("assets", "get", "A3", "-d", "board"))
	require.Empty(t, elsewhere, "the token went nowhere else")
	_, err := os.Stat(filepath.Join(e.dir, "A3-x.txt"))
	require.True(t, os.IsNotExist(err))
}

func TestAssetsGetReadsOnlyTheAssetsPath(t *testing.T) {
	s, e := assetsEnv(t)
	s.AddAsset("board", clitest.Asset{ID: "A3", Name: "x.txt", Type: "text/plain", Bytes: []byte("x"), URL: "/index.html"})
	require.Equal(t, ExitFailure, e.run("assets", "get", "A3", "-d", "board"))
	require.Len(t, s.HostAuth(), 0, "no request was sent")
}

func TestAssetsGetSendsTheCLIsUserAgent(t *testing.T) {
	s, e := assetsEnv(t)
	require.Equal(t, ExitOK, e.run("assets", "get", "A1", "-o", "-", "-d", "board"), e.err.String())
	require.Equal(t, "jpeg-one", e.out.String())
	require.Len(t, s.HostAgents(), 1)
	require.True(t, strings.HasPrefix(s.HostAgents()[0], "dropshelf-cli/"), s.HostAgents()[0])
}

func TestAFailedDownloadLeavesNoFile(t *testing.T) {
	s, e := assetsEnv(t)
	s.AddAsset("board", clitest.Asset{ID: "A3", Name: "x.txt", Type: "text/plain", Bytes: []byte("half"), Truncate: true})
	require.Equal(t, ExitFailure, e.run("assets", "get", "A3", "-d", "board"))
	left, err := os.ReadDir(e.dir)
	require.NoError(t, err)
	for _, f := range left {
		require.NotContains(t, f.Name(), "x.txt", "no partial or temporary file")
	}
}

func TestAssetsRmReportsWhatItDeletedBeforeAFailure(t *testing.T) {
	_, e := assetsEnv(t)
	require.Equal(t, ExitFailure, e.run("assets", "rm", "A1", "NOPE", "A2", "-d", "board", "--yes"))
	require.Contains(t, e.err.String(), "Deleted A1 before this stop")
	require.Equal(t, ExitOK, e.run("assets", "-d", "board", "--json"))
	require.NotContains(t, e.out.String(), `"A1"`)
	require.Contains(t, e.out.String(), `"A2"`, "it stopped at the failure")
}

// Flags may come before the subcommand, as they may everywhere else.
func TestAssetsSubcommandAfterFlags(t *testing.T) {
	_, e := assetsEnv(t)
	require.Equal(t, ExitOK, e.run("assets", "-d", "board", "rm", "A1", "--yes"), e.err.String())
	require.Equal(t, ExitOK, e.run("assets", "-d", "board", "--json"))
	require.NotContains(t, e.out.String(), `"A1"`)
	require.Equal(t, ExitUsage, e.run("assets", "-d", "board", "frobnicate"))
}
