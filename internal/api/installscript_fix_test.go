package api

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// From the review of the install scripts on main.

// recorder is a fake dropshelf that appends its name and arguments to $ARGS_LOG, one call a line,
// so a test sees exactly which binary ran and how.
func recorder(name string) []byte {
	return []byte("#!/bin/sh\nprintf '%s %s\\n' '" + name + "' \"$*\" >>\"$ARGS_LOG\"\necho 'dropshelf v1.4.2'\n")
}

func calls(t *testing.T, log string) []string {
	t.Helper()
	b, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// The installed binary itself upgrades to the newest patch and signs in, by its full path and with
// its arguments intact, whatever the install folder is called and whatever else is on the PATH; a
// binary it replaces, and another dropshelf the PATH finds first, are both named.
func TestInstallShSignsInWithTheBinaryItInstalled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	folder := fmt.Sprintf("dropshelf_v1.4.2_%s_%s", runtime.GOOS, runtime.GOARCH)
	archive := tarGz(t, folder, "dropshelf", recorder("installed"))
	srv := fakeRelease(t, "v1.4.2", folder+".tar.gz", archive, sumLine(folder+".tar.gz", archive))

	dir := t.TempDir()
	target := filepath.Join(dir, "My Tools")
	require.NoError(t, os.MkdirAll(target, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(target, "dropshelf"), []byte("#!/bin/sh\necho 'dropshelf v1.3.0'\n"), 0o755))
	other := filepath.Join(dir, "other")
	require.NoError(t, os.MkdirAll(other, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(other, "dropshelf"), recorder("other"), 0o755))
	log := filepath.Join(dir, "args.log")
	script := filepath.Join(dir, "install.sh")
	require.NoError(t, os.WriteFile(script, RenderInstallScript("install.sh", InstanceRepr{BaseURL: "https://drop.example.com", Version: "v1.4.2", MCP: MCPRepr{OAuth: true}}), 0o644))

	cmd := exec.Command(testShell(), script)
	cmd.Env = []string{"PATH=" + other + ":" + target + ":" + os.Getenv("PATH"), "HOME=" + dir, "DROPSHELF_DOWNLOAD_URL=" + srv.URL,
		"DROPSHELF_INSTALL_DIR=" + target, "DROPSHELF_LOGIN=1", "ARGS_LOG=" + log}
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	require.Equal(t, []string{"installed upgrade --instance https://drop.example.com", "installed login https://drop.example.com"}, calls(t, log), string(out))
	require.Contains(t, string(out), "Replacing dropshelf v1.3.0")
	require.Contains(t, string(out), filepath.Join(other, "dropshelf")+" comes first on your PATH")
	entries, err := os.ReadDir(target)
	require.NoError(t, err)
	require.Len(t, entries, 1, "nothing but the binary is left in the folder")
}

// A development build names no line to upgrade within, so the newest release is installed and not
// upgraded.
func TestInstallShForADevelopmentBuildDoesNotUpgrade(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for macOS and Linux")
	}
	folder := fmt.Sprintf("dropshelf_v1.5.0_%s_%s", runtime.GOOS, runtime.GOARCH)
	archive := tarGz(t, folder, "dropshelf", recorder("installed"))
	srv := fakeRelease(t, "never", folder+".tar.gz", archive, sumLine(folder+".tar.gz", archive))
	dir := t.TempDir()
	log := filepath.Join(dir, "args.log")
	script := filepath.Join(dir, "install.sh")
	require.NoError(t, os.WriteFile(script, RenderInstallScript("install.sh", InstanceRepr{BaseURL: "https://drop.example.com", Version: "dev", MCP: MCPRepr{OAuth: false}}), 0o644))
	cmd := exec.Command(testShell(), script)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DROPSHELF_DOWNLOAD_URL=" + srv.URL, "DROPSHELF_LOGIN=1", "ARGS_LOG=" + log}
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	require.Equal(t, []string{"installed login https://drop.example.com --token"}, calls(t, log), string(out))
}

// The instance's address is the operator's configuration: whatever it holds, it reaches the script
// as data, never as code to run, in either shell.
func TestInstallScriptsQuoteTheInstanceAddress(t *testing.T) {
	odd := "https://drop.example.com/$(touch pwned)`touch pwned2`'; New-Item pwned3; '"
	inst := InstanceRepr{BaseURL: odd, Version: "v1.4.2", MCP: MCPRepr{OAuth: true}}
	if runtime.GOOS != "windows" {
		folder := fmt.Sprintf("dropshelf_v1.4.2_%s_%s", runtime.GOOS, runtime.GOARCH)
		archive := tarGz(t, folder, "dropshelf", recorder("installed"))
		srv := fakeRelease(t, "v1.4.2", folder+".tar.gz", archive, sumLine(folder+".tar.gz", archive))
		dir := t.TempDir()
		script := filepath.Join(dir, "install.sh")
		require.NoError(t, os.WriteFile(script, RenderInstallScript("install.sh", inst), 0o644))
		cmd := exec.Command(testShell(), script)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DROPSHELF_DOWNLOAD_URL=" + srv.URL, "DROPSHELF_NO_LOGIN=1", "ARGS_LOG=" + filepath.Join(dir, "args.log")}
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		for _, f := range []string{"pwned", "pwned2", "pwned3"} {
			_, err := os.Stat(filepath.Join(dir, f))
			require.True(t, os.IsNotExist(err), "sh ran part of the address as a command: %s", f)
		}
		require.Contains(t, string(out), odd, "the address is printed as it is")
	}
	if pwsh, err := exec.LookPath("pwsh"); err == nil {
		dir := t.TempDir()
		script := filepath.Join(dir, "install.ps1")
		require.NoError(t, os.WriteFile(script, RenderInstallScript("install.ps1", inst), 0o644))
		cmd := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", script)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "DROPSHELF_DOWNLOAD_URL=http://127.0.0.1:1", "DROPSHELF_INSTALL_DIR="+filepath.Join(dir, "bin"), "DROPSHELF_NO_LOGIN=1", "DROPSHELF_ALLOW_ANY_OS=1")
		_, _ = cmd.CombinedOutput() // the download fails; only what ran before it matters
		_, err := os.Stat(filepath.Join(dir, "pwned3"))
		require.True(t, os.IsNotExist(err), "PowerShell ran part of the address as a command")
	}
}

// zipRunnable is a release zip whose binary keeps its executable bit, which Expand-Archive keeps on
// macOS and Linux, so a fake dropshelf.exe can run in a test there.
func zipRunnable(t *testing.T, folder, binary string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: folder + "/" + binary, Method: zip.Deflate}
	h.SetMode(0o755)
	w, err := zw.CreateHeader(h)
	require.NoError(t, err)
	_, err = w.Write(content)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func runPs1(t *testing.T, inst InstanceRepr, srvURL string, env ...string) (string, string, error) {
	t.Helper()
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("PowerShell (pwsh) is not installed")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "install.ps1")
	require.NoError(t, os.WriteFile(script, RenderInstallScript("install.ps1", inst), 0o644))
	target := filepath.Join(dir, "My Tools")
	cmd := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", script)
	cmd.Env = append(append(os.Environ(), "DROPSHELF_DOWNLOAD_URL="+srvURL, "DROPSHELF_INSTALL_DIR="+target, "ARGS_LOG="+filepath.Join(dir, "args.log")), env...)
	out, err := cmd.CombinedOutput()
	return dir, string(out), err
}

// install.ps1 is for Windows; on another system it says which script to use.
func TestInstallPs1OnAnotherSystemPointsToInstallSh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("this is the other system's case")
	}
	_, out, err := runPs1(t, InstanceRepr{BaseURL: "https://drop.example.com", Version: "v1.4.2"}, "http://127.0.0.1:1")
	require.Error(t, err, out)
	require.Contains(t, out, "curl -fsSL https://drop.example.com/install.sh | sh")
}

// The one Windows build is for x64, which Windows 11 on Arm emulates and Windows 10 on Arm does not.
func TestInstallPs1RefusesWindows10OnArm(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a system whose version reads as older than Windows 11")
	}
	_, out, err := runPs1(t, InstanceRepr{BaseURL: "https://drop.example.com", Version: "v1.4.2"}, "http://127.0.0.1:1",
		"DROPSHELF_ALLOW_ANY_OS=1", "PROCESSOR_ARCHITECTURE=ARM64")
	require.Error(t, err, out)
	require.Contains(t, out, "Windows 11")
}

// As install.sh: the installed binary upgrades and signs in by its full path; a replaced binary is
// named.
func TestInstallPs1SignsInWithTheBinaryItInstalled(t *testing.T) {
	folder := "dropshelf_v1.4.2_windows_amd64"
	archive := zipRunnable(t, folder, "dropshelf.exe", recorder("installed"))
	srv := fakeRelease(t, "v1.4.2", folder+".zip", archive, sumLine(folder+".zip", archive))
	dir, out, err := runPs1(t, InstanceRepr{BaseURL: "https://drop.example.com", Version: "v1.4.2", MCP: MCPRepr{OAuth: true}}, srv.URL,
		"DROPSHELF_ALLOW_ANY_OS=1", "DROPSHELF_LOGIN=1")
	require.NoError(t, err, out)
	require.Equal(t, []string{"installed upgrade --instance https://drop.example.com", "installed login https://drop.example.com"}, calls(t, filepath.Join(dir, "args.log")), out)
	entries, err := os.ReadDir(filepath.Join(dir, "My Tools"))
	require.NoError(t, err)
	require.Len(t, entries, 1, "nothing but the binary is left in the folder")
}
