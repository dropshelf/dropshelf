package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
	"github.com/dropshelf/dropshelf/internal/release"
)

// dropshelf upgrade (versioning addendum): to the instance's version by default, from a signed
// release, replacing the binary in place.

// script is a stand-in for a dropshelf binary of version v: it prints what --version prints.
func script(v string) string {
	return fmt.Sprintf("#!/bin/sh\necho 'dropshelf %s (abc1234) %s/%s'\n", v, runtime.GOOS, runtime.GOARCH)
}

// releases is a fake download site laid out as GitHub's: <base>/download/<tag>/<file>, and
// <base>/latest/download/<file> for the newest.
type releases struct {
	srv    *httptest.Server
	files  map[string]map[string][]byte // tag -> file -> bytes
	latest string
	stable []string // every release published so far, for each release's RELEASES
	pub    string
	priv   string
	gets   []string
}

func newReleases(t *testing.T) *releases {
	t.Helper()
	r := &releases{files: map[string]map[string][]byte{}}
	var err error
	r.pub, r.priv, err = release.GenerateKey()
	require.NoError(t, err)
	trusted := release.TrustedKeys
	t.Cleanup(func() { release.TrustedKeys = trusted })
	release.TrustedKeys = []string{r.pub}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.gets = append(r.gets, req.URL.Path)
		parts := strings.Split(strings.TrimPrefix(req.URL.Path, "/"), "/")
		var tag, file string
		switch {
		case len(parts) == 3 && parts[0] == "download":
			tag, file = parts[1], parts[2]
		case len(parts) == 3 && parts[0] == "latest" && parts[1] == "download":
			tag, file = r.latest, parts[2]
		default:
			http.NotFound(w, req)
			return
		}
		b, ok := r.files[tag][file]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func archiveName(v string) string {
	return fmt.Sprintf("dropshelf_%s_%s_%s.tar.gz", v, runtime.GOOS, runtime.GOARCH)
}

// publish adds a release of version v whose binary is body, signed with key (the trusted one when
// empty), and makes it the latest.
func (r *releases) publish(t *testing.T, v, body, key string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	dir := strings.TrimSuffix(archiveName(v), ".tar.gz")
	for name, content := range map[string]string{dir + "/dropshelf": body, dir + "/LICENSE": "Apache-2.0"} {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}))
		_, err := tw.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	sum := sha256.Sum256(buf.Bytes())
	if !strings.Contains(v, "-") {
		r.stable = append(r.stable, v)
	}
	index := []byte(strings.Join(release.Index(r.stable, v), "\n") + "\n")
	isum := sha256.Sum256(index)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + archiveName(v) + "\n" +
		strings.Repeat("0", 64) + "  dropshelf_" + v + "_plan9_386.tar.gz\n" +
		hex.EncodeToString(isum[:]) + "  RELEASES\n")
	if key == "" {
		key = r.priv
	}
	priv, err := release.ParsePrivateKey(key)
	require.NoError(t, err)
	r.files[v] = map[string][]byte{archiveName(v): buf.Bytes(), "SHA256SUMS": sums, "SHA256SUMS.sig": release.Sign(sums, priv), "RELEASES": index}
	r.latest = v
}

// installed is a dropshelf binary of version v at a path of the test's, as the running executable.
func installed(t *testing.T, e *tenv, v, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in binaries are shell scripts")
	}
	require.NoError(t, os.MkdirAll(dir, 0o755))
	exe := filepath.Join(dir, "dropshelf")
	require.NoError(t, os.WriteFile(exe, []byte(script(v)), 0o755))
	e.version = v
	e.executable = exe
	return exe
}

func upgradeEnv(t *testing.T, cli, instance string) (*releases, *tenv, string) {
	t.Helper()
	r := newReleases(t)
	s := clitest.New(t)
	s.InstanceVersion = instance
	e := newTEnv(t)
	e.signedIn(s)
	e.vars["DROPSHELF_DOWNLOAD_URL"] = r.srv.URL
	exe := installed(t, e, cli, filepath.Join(t.TempDir(), "bin"))
	return r, e, exe
}

func contents(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

func TestUpgradeTakesTheNewestPatchOfTheInstancesLine(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	r.publish(t, "v1.3.2", script("v1.3.2"), "")
	r.publish(t, "v1.4.0", script("v1.4.0"), "")
	require.Equal(t, ExitOK, e.run("upgrade"), e.err.String())
	require.Contains(t, e.out.String(), "Upgraded dropshelf from v1.2.0 to v1.3.2, the newest release in the instance's v1.3 line.")
	require.Equal(t, script("v1.3.2"), contents(t, exe), "a CLI fix in a patch reaches a v1.3.0 instance's members; v1.4.0 does not")
	left, err := os.ReadDir(filepath.Dir(exe))
	require.NoError(t, err)
	require.Len(t, left, 1, "no temporary file left beside it")
}

func TestUpgradeWhenAlreadyNewestInTheLineDoesNothing(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.3.2", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	r.publish(t, "v1.3.2", script("v1.3.2"), "")
	require.Equal(t, ExitOK, e.run("upgrade"), e.err.String())
	require.Contains(t, e.out.String(), "dropshelf v1.3.2 is already the newest release in the instance's v1.3 line.")
	for _, g := range r.gets {
		require.NotContains(t, g, ".tar.gz", "no archive downloaded")
	}
	require.Equal(t, script("v1.3.2"), contents(t, exe))
}

func TestUpgradeToTheInstancesOwnVersionWhenItIsTheOnlyOne(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	require.Equal(t, ExitOK, e.run("upgrade"), e.err.String())
	require.Contains(t, e.out.String(), "to v1.3.0, the instance's version.")
	require.Equal(t, script("v1.3.0"), contents(t, exe))
}

// A patch backported to an older line after a newer minor shipped is the latest upload, but not the
// newest release: --latest reads the list, not the upload order.
func TestLatestIsTheHighestReleaseNotTheLastPublished(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	r.publish(t, "v1.4.0", script("v1.4.0"), "")
	r.publish(t, "v1.3.5", script("v1.3.5"), "")
	require.Equal(t, ExitOK, e.run("upgrade", "--latest"), e.err.String())
	require.Equal(t, script("v1.4.0"), contents(t, exe))
}

func TestUpgradeWithNoInstanceTakesTheNewestRelease(t *testing.T) {
	r := newReleases(t)
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	r.publish(t, "v1.4.0", script("v1.4.0"), "")
	e := newTEnv(t)
	e.vars["DROPSHELF_DOWNLOAD_URL"] = r.srv.URL
	exe := installed(t, e, "v1.2.0", filepath.Join(t.TempDir(), "bin"))
	require.Equal(t, ExitOK, e.run("upgrade"), e.err.String())
	require.Contains(t, e.out.String(), "to v1.4.0, the newest release.")
	require.Equal(t, script("v1.4.0"), contents(t, exe))
}

func TestATamperedReleaseListIsRefused(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	r.files["v1.3.0"]["RELEASES"] = []byte("v1.3.0\nv1.3.9\n")
	require.Equal(t, ExitFailure, e.run("upgrade"))
	require.Contains(t, e.err.String(), "RELEASES does not match SHA256SUMS")
	require.Equal(t, script("v1.2.0"), contents(t, exe))
}

func TestUpgradeCheckReportsAndChangesNothing(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.3.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	r.publish(t, "v1.3.1", script("v1.3.1"), "")
	require.Equal(t, ExitFailure, e.run("upgrade", "--check"))
	require.Contains(t, e.out.String(), "dropshelf v1.3.1 is available (the newest release in the instance's v1.3 line)")
	require.Equal(t, script("v1.3.0"), contents(t, exe))
	for _, g := range r.gets {
		require.NotContains(t, g, ".tar.gz", "no archive downloaded")
	}
}

func TestUpgradeLatestAndTo(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	r.publish(t, "v1.4.0", script("v1.4.0"), "")
	require.Equal(t, ExitOK, e.run("upgrade", "--latest"), e.err.String())
	require.Equal(t, script("v1.4.0"), contents(t, exe))
	e.version = "v1.4.0"
	require.Equal(t, ExitUsage, e.run("upgrade", "--to", "v1.3.0"), "a downgrade without a terminal needs --yes")
	require.Contains(t, e.err.String(), "--yes")
	require.Equal(t, script("v1.4.0"), contents(t, exe))
	require.Equal(t, ExitOK, e.run("upgrade", "--to", "v1.3.0", "--yes"), e.err.String())
	require.Contains(t, e.out.String(), "Downgraded dropshelf from v1.4.0 to v1.3.0.")
	require.Equal(t, script("v1.3.0"), contents(t, exe))
}

func TestADowngradeToMatchTheInstanceAsksFirst(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.4.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	e.terminal, e.stdin = true, "n\n"
	require.Equal(t, ExitOK, e.run("upgrade"), e.err.String())
	require.Equal(t, script("v1.4.0"), contents(t, exe), "answered no")
	e.stdin = "y\n"
	require.Equal(t, ExitOK, e.run("upgrade"), e.err.String())
	require.Equal(t, script("v1.3.0"), contents(t, exe))
}

func TestATamperedArchiveIsRefused(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	a := r.files["v1.3.0"][archiveName("v1.3.0")]
	a[len(a)-1] ^= 0xff
	require.Equal(t, ExitFailure, e.run("upgrade"))
	require.Contains(t, e.err.String(), "does not match SHA256SUMS")
	require.Equal(t, script("v1.2.0"), contents(t, exe))
}

func TestAReleaseSignedByAnotherKeyIsRefused(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	_, other, err := release.GenerateKey()
	require.NoError(t, err)
	r.publish(t, "v1.3.0", script("v1.3.0"), other)
	require.Equal(t, ExitFailure, e.run("upgrade"))
	require.Contains(t, e.err.String(), "not signed by a key this CLI trusts")
	require.Equal(t, script("v1.2.0"), contents(t, exe))
}

func TestABinaryThatIsNotTheVersionIsRefused(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v9.9.9"), "")
	require.Equal(t, ExitFailure, e.run("upgrade"))
	require.Contains(t, e.err.String(), "does not report v1.3.0")
	require.Equal(t, script("v1.2.0"), contents(t, exe))
	left, err := os.ReadDir(filepath.Dir(exe))
	require.NoError(t, err)
	require.Len(t, left, 1)
}

func TestAPackageManagersInstallIsLeftToIt(t *testing.T) {
	r, e, _ := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	exe := installed(t, e, "v1.2.0", filepath.Join(t.TempDir(), "Cellar", "dropshelf", "1.2.0", "bin"))
	require.Equal(t, ExitFailure, e.run("upgrade"))
	require.Contains(t, e.err.String(), "brew upgrade dropshelf")
	require.Equal(t, script("v1.2.0"), contents(t, exe))
}

func TestUpgradeDoesNothingInCI(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	e.vars["CI"] = "true"
	require.Equal(t, ExitOK, e.run("upgrade"), e.err.String())
	require.Contains(t, e.out.String(), "pin")
	require.Equal(t, script("v1.2.0"), contents(t, exe))
}

func TestABuildThatTrustsNoKeyRefuses(t *testing.T) {
	r, e, exe := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	release.TrustedKeys = nil
	require.Equal(t, ExitFailure, e.run("upgrade"))
	require.Contains(t, e.err.String(), "trusts no release signing key")
	require.Equal(t, script("v1.2.0"), contents(t, exe))
}

// start.md upgrades a fresh install before any sign-in, naming the instance: that alone must target
// the instance's line, not the newest release (design 2026-11-12, agent onboarding).
func TestUpgradeNamingTheInstanceNeedsNoSignIn(t *testing.T) {
	r := newReleases(t)
	r.publish(t, "v1.3.0", script("v1.3.0"), "")
	r.publish(t, "v1.3.2", script("v1.3.2"), "")
	r.publish(t, "v1.4.0", script("v1.4.0"), "")
	s := clitest.New(t)
	s.InstanceVersion = "v1.3.0"
	e := newTEnv(t) // never signed in, no folder link, no DROPSHELF_URL
	e.vars["DROPSHELF_DOWNLOAD_URL"] = r.srv.URL
	exe := installed(t, e, "v1.2.0", filepath.Join(t.TempDir(), "bin"))
	require.Equal(t, ExitOK, e.run("upgrade", "--instance", s.URL), e.err.String())
	require.Equal(t, script("v1.3.2"), contents(t, exe), "the instance's line, not the newest release")
}

// recordingScript is a release binary that also appends its arguments to $ARGS_LOG, one call a line;
// exitOnSkills makes it answer "skills" with exit 2, as a CLI from before the command does.
func recordingScript(v string, exitOnSkills bool) string {
	s := "#!/bin/sh\necho \"$*\" >>\"$ARGS_LOG\"\n"
	if exitOnSkills {
		s += "[ \"$1\" = skills ] && { echo 'dropshelf: unknown command \"skills\"' >&2; exit 2; }\n"
	}
	return s + fmt.Sprintf("echo 'dropshelf %s (abc1234) %s/%s'\n", v, runtime.GOOS, runtime.GOARCH)
}

func argsLog(t *testing.T) string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "args.log")
	t.Setenv("ARGS_LOG", log)
	return log
}

// The new binary carries the new skill, so it is the one that refreshes the copies (CLI skills design).
func TestUpgradeRefreshesSkillsWithTheNewBinary(t *testing.T) {
	log := argsLog(t)
	r, e, _ := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", recordingScript("v1.3.0", false), "")
	require.Equal(t, ExitOK, e.run("upgrade"), e.err.String())
	require.Contains(t, contents(t, log), "skills upgrade\n")
}

func TestADowngradeLeavesSkillsAlone(t *testing.T) {
	log := argsLog(t)
	r, e, _ := upgradeEnv(t, "v1.3.2", "v1.3.0")
	r.publish(t, "v1.3.0", recordingScript("v1.3.0", false), "")
	require.Equal(t, ExitOK, e.run("upgrade", "--to", "v1.3.0", "--yes"), e.err.String())
	require.NotContains(t, contents(t, log), "skills")
}

func TestAnOldBinaryWithoutSkillsIsSilent(t *testing.T) {
	argsLog(t)
	r, e, _ := upgradeEnv(t, "v1.2.0", "v1.3.0")
	r.publish(t, "v1.3.0", recordingScript("v1.3.0", true), "")
	require.Equal(t, ExitOK, e.run("upgrade"), e.err.String())
	require.NotContains(t, e.err.String(), "unknown command")
	require.NotContains(t, e.err.String(), "skill")
}
