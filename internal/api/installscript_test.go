package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The instance serves /install.sh and /install.ps1: a member pastes one short line, and the script
// installs the CLI release that matches this instance, checks it against the release's SHA256SUMS,
// and signs in (agent onboarding, by hand). The binaries stay on the project's releases.

func installScript(t *testing.T, name, version string, oauth bool) string {
	t.Helper()
	inst := InstanceRepr{BaseURL: "https://drop.example.com", Version: version, MCP: MCPRepr{OAuth: oauth}}
	return string(RenderInstallScript(name, inst))
}

func TestInstallScriptsNameTheInstanceAndItsRelease(t *testing.T) {
	for _, name := range []string{"install.sh", "install.ps1"} {
		s := installScript(t, name, "v1.4.2", true)
		require.Contains(t, s, "https://drop.example.com", name)
		require.Contains(t, s, "v1.4.2", name)
		require.Contains(t, s, "https://github.com/dropshelf/dropshelf/releases", name)
		require.Contains(t, s, "DROPSHELF_DOWNLOAD_URL", name)
		require.Contains(t, s, "DROPSHELF_INSTALL_DIR", name)
		require.Contains(t, s, "SHA256SUMS", name)
		require.NotContains(t, s, "--token", "%s: OAuth on signs in through the browser", name)
		require.NotContains(t, installScript(t, name, "v1.4.2", false), "login https://drop.example.com\"\n", name)
		require.Contains(t, installScript(t, name, "v1.4.2", false), "--token", name)
		require.NotContains(t, s, "—", name)
	}
}

func TestInstallScriptsAreServedTheSameToEveryone(t *testing.T) {
	h, err := Docs("https://drop.example.com", InstanceRepr{BaseURL: "https://drop.example.com", Version: "v1.4.2"})
	require.NoError(t, err)
	for _, p := range []string{"/install.sh", "/install.ps1"} {
		require.Contains(t, DiscoveryPaths, p)
		a, b := httptest.NewRecorder(), httptest.NewRecorder()
		h.ServeHTTP(a, httptest.NewRequest("GET", "https://drop.example.com"+p, nil))
		r := httptest.NewRequest("GET", "https://drop.example.com"+p, nil)
		r.Header.Set("Authorization", "Bearer anything")
		h.ServeHTTP(b, r)
		require.Equal(t, 200, a.Code, p)
		require.Equal(t, "text/plain; charset=utf-8", a.Header().Get("Content-Type"), p)
		require.Equal(t, a.Body.String(), b.Body.String(), p)
	}
	miss := httptest.NewRecorder()
	h.ServeHTTP(miss, httptest.NewRequest("GET", "https://drop.example.com/nope", nil))
	require.Contains(t, miss.Body.String(), "/install.sh")
	require.Contains(t, miss.Body.String(), "/install.ps1")
}

// fakeRelease serves a release in the project's layout: <base>/download/<tag>/<file> and
// <base>/latest/download/<file>, with one archive and SHA256SUMS.
func fakeRelease(t *testing.T, tag, archive string, body []byte, sums string) *httptest.Server {
	t.Helper()
	files := map[string][]byte{archive: body, "SHA256SUMS": []byte(sums)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, prefix := range []string{"/download/" + tag + "/", "/latest/download/"} {
			if name, ok := strings.CutPrefix(r.URL.Path, prefix); ok {
				if b, ok := files[name]; ok {
					_, _ = w.Write(b)
					return
				}
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func sumLine(name string, b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]) + "  " + name + "\n"
}

// tarGz is a release archive as make cli-dist builds it: a folder named like the archive, holding
// the binary and the licence.
func tarGz(t *testing.T, folder, binary string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, b := range map[string][]byte{folder + "/" + binary: content, folder + "/LICENSE": []byte("licence")} {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(b))}))
		_, err := tw.Write(b)
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

func zipOfRelease(t *testing.T, folder, binary string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, b := range map[string][]byte{folder + "/" + binary: content, folder + "/LICENSE": []byte("licence")} {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write(b)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// runSh runs the rendered install.sh with sh, against the fake release, into a fresh home.
func runSh(t *testing.T, version string, oauth bool, srv *httptest.Server) (string, string, error) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "install.sh")
	require.NoError(t, os.WriteFile(script, []byte(installScript(t, "install.sh", version, oauth)), 0o644))
	home := filepath.Join(dir, "home")
	require.NoError(t, os.MkdirAll(home, 0o755))
	cmd := exec.Command(testShell(), script)
	cmd.Env = []string{"PATH=" + pathWithout("dropshelf"), "HOME=" + home, "DROPSHELF_DOWNLOAD_URL=" + srv.URL, "DROPSHELF_NO_LOGIN=1"}
	out, err := cmd.CombinedOutput()
	return home, string(out), err
}

// testShell is the shell install.sh is run with: sh, or another POSIX shell named by
// DROPSHELF_TEST_SH, such as dash, which Debian and Ubuntu run as sh.
func testShell() string {
	if s := os.Getenv("DROPSHELF_TEST_SH"); s != "" {
		return s
	}
	return "sh"
}

func shPlatform() (string, string) {
	return runtime.GOOS, runtime.GOARCH
}

func TestInstallShInstallsTheInstancesReleaseAndChecksIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	goos, goarch := shPlatform()
	folder := fmt.Sprintf("dropshelf_v1.4.2_%s_%s", goos, goarch)
	bin := []byte("#!/bin/sh\necho 'dropshelf v1.4.2'\n")
	archive := tarGz(t, folder, "dropshelf", bin)
	srv := fakeRelease(t, "v1.4.2", folder+".tar.gz", archive, sumLine(folder+".tar.gz", archive))

	home, out, err := runSh(t, "v1.4.2", true, srv)
	require.NoError(t, err, out)
	got, err := os.ReadFile(filepath.Join(home, ".local", "bin", "dropshelf"))
	require.NoError(t, err, out)
	require.Equal(t, bin, got)
	_, err = os.Stat(filepath.Join(home, ".local", "bin", "LICENSE"))
	require.True(t, os.IsNotExist(err), "only the binary is installed")
	require.Contains(t, out, "dropshelf login https://drop.example.com", "without a terminal it says how to sign in")
	require.Contains(t, out, "not on your PATH")
}

func TestInstallShRefusesAnArchiveThatDoesNotMatchItsChecksum(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	goos, goarch := shPlatform()
	folder := fmt.Sprintf("dropshelf_v1.4.2_%s_%s", goos, goarch)
	archive := tarGz(t, folder, "dropshelf", []byte("#!/bin/sh\necho evil\n"))
	srv := fakeRelease(t, "v1.4.2", folder+".tar.gz", archive, sumLine(folder+".tar.gz", []byte("what was published")))

	home, out, err := runSh(t, "v1.4.2", true, srv)
	require.Error(t, err, out)
	require.Contains(t, out, "checksum")
	_, err = os.Stat(filepath.Join(home, ".local", "bin", "dropshelf"))
	require.True(t, os.IsNotExist(err), "nothing is installed")
}

func TestInstallShForADevelopmentBuildInstallsTheNewestRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	goos, goarch := shPlatform()
	folder := fmt.Sprintf("dropshelf_v1.5.0_%s_%s", goos, goarch)
	bin := []byte("#!/bin/sh\necho 'dropshelf v1.5.0'\n")
	archive := tarGz(t, folder, "dropshelf", bin)
	other := "0000000000000000000000000000000000000000000000000000000000000000  dropshelf_v1.5.0_plan9_mips.tar.gz\n"
	srv := fakeRelease(t, "never", folder+".tar.gz", archive, other+sumLine(folder+".tar.gz", archive))

	home, out, err := runSh(t, "dev", true, srv)
	require.NoError(t, err, out)
	got, err := os.ReadFile(filepath.Join(home, ".local", "bin", "dropshelf"))
	require.NoError(t, err, out)
	require.Equal(t, bin, got)
}

func TestInstallPs1InstallsTheInstancesReleaseAndChecksIt(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("PowerShell (pwsh) is not installed")
	}
	folder := "dropshelf_v1.4.2_windows_amd64"
	exe := []byte("MZ not really a program")
	archive := zipOfRelease(t, folder, "dropshelf.exe", exe)
	run := func(sums string) (string, string, error) {
		srv := fakeRelease(t, "v1.4.2", folder+".zip", archive, sums)
		dir := t.TempDir()
		script := filepath.Join(dir, "install.ps1")
		require.NoError(t, os.WriteFile(script, []byte(installScript(t, "install.ps1", "v1.4.2", true)), 0o644))
		target := filepath.Join(dir, "bin")
		cmd := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", script)
		cmd.Env = append(os.Environ(), "DROPSHELF_DOWNLOAD_URL="+srv.URL, "DROPSHELF_INSTALL_DIR="+target, "DROPSHELF_NO_LOGIN=1", "DROPSHELF_ALLOW_ANY_OS=1")
		out, err := cmd.CombinedOutput()
		return target, string(out), err
	}

	target, out, err := run(sumLine(folder+".zip", archive))
	require.NoError(t, err, out)
	got, err := os.ReadFile(filepath.Join(target, "dropshelf.exe"))
	require.NoError(t, err, out)
	require.Equal(t, exe, got)
	require.Contains(t, out, "dropshelf.exe' login https://drop.example.com")

	target, out, err = run(sumLine(folder+".zip", []byte("what was published")))
	require.Error(t, err, out)
	require.Contains(t, out, "checksum")
	_, err = os.Stat(filepath.Join(target, "dropshelf.exe"))
	require.True(t, os.IsNotExist(err), "nothing is installed")
}

// pathWithout is this process's PATH without the folders in the developer's home that hold name, so
// a dropshelf installed there does not change what the script under test says about the PATH. A
// system folder stays even when it holds one, since the script needs curl and tar from it.
func pathWithout(name string) string {
	home, _ := os.UserHomeDir()
	var keep []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		_, err := os.Stat(filepath.Join(dir, name))
		if err == nil && home != "" && strings.HasPrefix(dir, home+string(filepath.Separator)) {
			continue
		}
		keep = append(keep, dir)
	}
	return strings.Join(keep, string(os.PathListSeparator))
}
