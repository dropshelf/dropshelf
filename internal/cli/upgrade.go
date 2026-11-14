package cli

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/compat"
	"github.com/dropshelf/dropshelf/internal/release"
)

// dropshelf upgrade (versioning addendum): replaces this binary with a released one, by default the
// newest release in the instance's minor line, since the CLI and the server are released together,
// tested as a pair, and a patch never breaks the API (docs/versioning.md).
// Nothing is replaced until the download has been checked three ways: SHA256SUMS is signed by a key
// compiled into this CLI (package release), the archive matches SHA256SUMS, and the new binary runs
// and reports the version asked for. The new binary is written beside the old one and renamed over
// it, so an interrupted upgrade leaves the old one working.

func init() {
	commands["upgrade"] = command{(*app).upgrade, "install the newest release of the instance's line: upgrade [--to vX.Y.Z | --latest] [--check] [--yes]"}
}

const (
	// defaultDownloadURL is where releases are published (release.DownloadURL). DROPSHELF_DOWNLOAD_URL
	// names a mirror with the same layout, for a network that cannot reach it.
	defaultDownloadURL = release.DownloadURL
	maxDownloadBytes   = 100 << 20
	maxBinaryBytes     = 200 << 20
)

func (a *app) upgrade(args []string) error {
	fs := a.flags("upgrade")
	to := fs.String("to", "", "a released version to install instead of the instance's")
	latest := fs.Bool("latest", false, "the newest release instead of the newest in the instance's line")
	check := fs.Bool("check", false, "only say whether another version would be installed; exits 1 when one would")
	yes := fs.Bool("yes", false, "install an older version without asking")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if *to != "" && *latest {
		return usage("upgrade takes --to or --latest, not both")
	}
	if a.env.Getenv("CI") != "" && !*check {
		return a.out(map[string]any{"upgraded": false, "reason": "ci"},
			"In CI, dropshelf upgrade does nothing: pin the CLI's version in the job instead, so a run is repeatable.")
	}
	base := a.downloadBase()
	if len(release.TrustedKeys) == 0 {
		return failure("this build trusts no release signing key, so it cannot check a download: install a release from %s", base)
	}

	target, why, err := a.upgradeTarget(base, *to, *latest)
	if err != nil {
		return err
	}
	current := a.env.Version
	if current == target {
		what := target
		if why != "" {
			what = why
		}
		return a.out(map[string]any{"current": current, "target": target, "upgraded": false}, fmt.Sprintf("dropshelf %s is already %s.", current, what))
	}
	cur, curReleased := compat.Parse(current)
	tgt, _ := compat.Parse(target)
	down := curReleased && tgt.Less(cur)
	if *check {
		found := map[string]any{"current": current, "target": target, "available": true}
		if !a.json {
			_ = a.out(found, fmt.Sprintf("dropshelf %s is available%s; this is %s. dropshelf upgrade installs it.", target, parenthesised(why), current))
		}
		return detailed(&exitError{code: ExitFailure, msg: "this CLI is not " + target}, found)
	}

	exe, err := a.executable()
	if err != nil {
		return err
	}
	if by, cmd := packageManager(exe); by != "" {
		return failure("dropshelf at %s was installed by %s, which keeps it up to date: run %s", exe, by, cmd)
	}
	if down && !*yes {
		if !a.env.IsTerminal {
			return usage("%s is older than this CLI (%s); run it again with --yes to install it", target, current)
		}
		_, _ = fmt.Fprintf(a.env.Stderr, "dropshelf %s is newer than %s%s. Replace it with %s? [y/N] ", current, target, parenthesised(why), target)
		answer, _ := a.input().ReadString('\n')
		if s := strings.ToLower(strings.TrimSpace(answer)); s != "y" && s != "yes" {
			return a.out(map[string]any{"current": current, "target": target, "upgraded": false}, "Nothing was changed.")
		}
	}
	binary, err := a.fetchRelease(base, target)
	if err != nil {
		return err
	}
	if err := a.replaceExecutable(exe, binary, target); err != nil {
		return err
	}
	if !down {
		a.refreshSkillsWith(exe)
	}
	verb := "Upgraded"
	if down {
		verb = "Downgraded"
	}
	text := fmt.Sprintf("%s dropshelf from %s to %s", verb, current, target)
	if why != "" {
		text += ", " + why
	}
	return a.out(map[string]any{"from": current, "to": target, "path": exe, "upgraded": true}, text+".")
}

func parenthesised(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// upgradeTarget is the version to install and why it is that one: --to; the newest release; or, by
// default, the newest release in the instance's minor line. A patch never breaks the API, so the
// newest patch of the instance's line is the CLI tested against it, and a CLI fix shipped in a patch
// reaches members whose instance has not moved. With no instance, the newest release.
func (a *app) upgradeTarget(base, to string, latest bool) (string, string, error) {
	if to != "" {
		if _, ok := compat.Parse(to); !ok {
			return "", "", usage("--to takes a released version such as v1.2.3, not %q", to)
		}
		return to, "", nil
	}
	index, err := a.releaseIndex(base)
	if err != nil {
		return "", "", err
	}
	newest := func() (string, string, error) {
		if len(index) == 0 {
			return "", "", errors.New("the release list names no release")
		}
		return index[len(index)-1], "the newest release", nil
	}
	if latest {
		return newest()
	}
	instance, err := a.instanceURL()
	if err != nil {
		return newest()
	}
	c, _, err := a.client()
	if err == nil {
		_, err = c.Instance(a.ctx)
	}
	// The version header arrives on a refusal too, so a CLI the instance turns away can still match it.
	a.seen.mu.Lock()
	server := a.seen.server
	a.seen.mu.Unlock()
	if server == "" {
		return "", "", fmt.Errorf("could not read %s's version: %w", instance, err)
	}
	sv, ok := compat.Parse(server)
	if !ok {
		return "", "", usage("%s runs %s, which no release made: pass --to vX.Y.Z or --latest", instance, server)
	}
	best := newestInLine(index, sv)
	if best == "" || best == server {
		// A pre-release instance, or a line the list does not hold: its own version.
		return server, "the instance's version", nil
	}
	return best, fmt.Sprintf("the newest release in the instance's v%d.%d line", sv.Major, sv.Minor), nil
}

// newestInLine is the newest of index in line's major and minor, or "" when it holds none.
func newestInLine(index []string, line compat.Version) string {
	best, bestV := "", compat.Version{}
	for _, s := range index {
		v, _ := compat.Parse(s)
		if v.Major == line.Major && v.Minor == line.Minor && (best == "" || bestV.Less(v)) {
			best, bestV = s, v
		}
	}
	return best
}

// downloadBase is where releases are fetched from: DROPSHELF_DOWNLOAD_URL, or the project's releases.
func (a *app) downloadBase() string {
	if b := strings.TrimRight(a.env.Getenv("DROPSHELF_DOWNLOAD_URL"), "/"); b != "" {
		return b
	}
	return defaultDownloadURL
}

// releaseIndex is every released version, oldest first, from the newest release's RELEASES, checked
// against that release's signed SHA256SUMS.
func (a *app) releaseIndex(base string) ([]string, error) { return a.releaseIndexCtx(a.ctx, base) }

func (a *app) releaseIndexCtx(ctx context.Context, base string) ([]string, error) {
	dir := base + "/latest/download/"
	sums, err := a.fetchCtx(ctx, dir+"SHA256SUMS")
	if err != nil {
		return nil, fmt.Errorf("the release list: %w", err)
	}
	sig, err := a.fetchCtx(ctx, dir+"SHA256SUMS.sig")
	if err != nil {
		return nil, fmt.Errorf("the release list has no signature: %w", err)
	}
	if err := release.Verify(sums, sig, release.TrustedKeys); err != nil {
		return nil, failure("the release list: %v; nothing was replaced", err)
	}
	list, err := a.fetchCtx(ctx, dir+"RELEASES")
	if err != nil {
		return nil, fmt.Errorf("the release list: %w", err)
	}
	if !listed(sums, "RELEASES", list) {
		return nil, failure("RELEASES does not match SHA256SUMS; nothing was replaced (a release published meanwhile can cause this: try again)")
	}
	return release.ParseIndex(list), nil
}

// listed says sums names file with body's SHA-256.
func listed(sums []byte, file string, body []byte) bool {
	sum := sha256.Sum256(body)
	want := hex.EncodeToString(sum[:])
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && f[1] == file {
			return f[0] == want
		}
	}
	return false
}

// fetchRelease downloads version's archive for this platform, checks it, and answers the binary in it.
func (a *app) fetchRelease(base, version string) ([]byte, error) {
	dir := base + "/download/" + version + "/"
	sums, err := a.fetch(dir + "SHA256SUMS")
	if err != nil {
		return nil, fmt.Errorf("the %s release: %w", version, err)
	}
	sig, err := a.fetch(dir + "SHA256SUMS.sig")
	if err != nil {
		return nil, fmt.Errorf("the %s release has no signature: %w", version, err)
	}
	if err := release.Verify(sums, sig, release.TrustedKeys); err != nil {
		return nil, failure("the %s release: %v; nothing was replaced", version, err)
	}
	ext := "tar.gz"
	if runtime.GOOS == "windows" {
		ext = "zip"
	}
	name := fmt.Sprintf("dropshelf_%s_%s_%s", version, runtime.GOOS, runtime.GOARCH)
	archive := name + "." + ext
	if !bytes.Contains(sums, []byte("  "+archive+"\n")) {
		return nil, failure("the %s release has no archive for %s/%s", version, runtime.GOOS, runtime.GOARCH)
	}
	body, err := a.fetch(dir + archive)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", archive, err)
	}
	if !listed(sums, archive, body) {
		return nil, failure("%s does not match SHA256SUMS; nothing was replaced", archive)
	}
	bin := "dropshelf"
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	return extract(body, ext, name+"/"+bin)
}

// fetch is one GET, of at most maxDownloadBytes. No credential is sent: a release is public.
func (a *app) fetch(url string) ([]byte, error) { return a.fetchCtx(a.ctx, url) }

func (a *app) fetchCtx(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", compat.UserAgentPrefix+a.env.Version)
	res, err := a.env.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", url, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxDownloadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxDownloadBytes {
		return nil, fmt.Errorf("%s is over %d bytes", url, maxDownloadBytes)
	}
	return b, nil
}

// extract is the one file at path in a tar.gz or zip archive.
func extract(archive []byte, ext, path string) ([]byte, error) {
	if ext == "zip" {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if f.Name == path {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer func() { _ = rc.Close() }()
				return readCapped(rc)
			}
		}
		return nil, fmt.Errorf("the archive holds no %s", path)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("the archive holds no %s", path)
		}
		if err != nil {
			return nil, err
		}
		if h.Name == path && h.Typeflag == tar.TypeReg {
			return readCapped(tr)
		}
	}
}

func readCapped(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxBinaryBytes+1))
	if err == nil && len(b) > maxBinaryBytes {
		err = fmt.Errorf("the binary is over %d bytes", maxBinaryBytes)
	}
	return b, err
}

// executable is the path this CLI runs from, symlinks followed, so the file replaced is the real one.
func (a *app) executable() (string, error) {
	get := a.env.Executable
	if get == nil {
		get = os.Executable
	}
	exe, err := get()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

// packageManager names the package manager that installed exe, and the command that upgrades it
// there, or nothing for a binary installed by hand.
func packageManager(exe string) (by, cmd string) {
	p := filepath.ToSlash(exe)
	lower := strings.ToLower(p)
	switch {
	case strings.Contains(p, "/Cellar/") || strings.Contains(lower, "/homebrew/") || strings.Contains(lower, "/linuxbrew/"):
		return "Homebrew", "brew upgrade dropshelf"
	case strings.Contains(lower, "/scoop/"):
		return "Scoop", "scoop update dropshelf"
	case strings.HasPrefix(p, "/nix/store/"):
		return "Nix", "your Nix configuration's upgrade"
	}
	switch filepath.Dir(p) {
	case "/usr/bin", "/bin", "/usr/sbin", "/sbin":
		return "the system's package manager", "its upgrade command"
	}
	return "", ""
}

// replaceExecutable puts binary at exe once it has run and reported version: written beside exe and
// renamed over it, so exe is the old binary or the new one and never a part of either.
func (a *app) replaceExecutable(exe string, binary []byte, version string) error {
	dir := filepath.Dir(exe)
	f, err := os.CreateTemp(dir, ".dropshelf-upgrade-*")
	if err != nil {
		return failure("cannot write beside %s (%v): run it again with sudo, or install %s by hand", exe, err, version)
	}
	tmp := f.Name()
	replaced := false
	defer func() {
		if !replaced {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(binary); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, tmp, "--version").Output()
	if err != nil || !strings.HasPrefix(string(out), "dropshelf "+version+" ") {
		return failure("the downloaded binary does not report %s; nothing was replaced", version)
	}
	if runtime.GOOS == "windows" {
		// A running program cannot be overwritten on Windows, but it can be renamed: the old one is
		// moved aside, and removed by the next upgrade.
		old := exe + ".old"
		_ = os.Remove(old)
		if err := os.Rename(exe, old); err != nil {
			return err
		}
		if err := os.Rename(tmp, exe); err != nil {
			_ = os.Rename(old, exe)
			return err
		}
		replaced = true
		return nil
	}
	if err := os.Rename(tmp, exe); err != nil {
		return err
	}
	replaced = true
	return nil
}

// refreshSkillsWith has the CLI just installed refresh the dropshelf-cli skill copies an older CLI
// wrote: only the new binary carries the new skill. A binary without the skills command (exit 2,
// one from before it) has nothing to refresh; any other failure is one line and leaves the upgrade
// as it is (CLI skills design).
func (a *app) refreshSkillsWith(exe string) {
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "skills", "upgrade")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		_, _ = a.env.Stderr.Write(out.Bytes())
	case errors.As(err, &exit) && exit.ExitCode() == ExitUsage:
	default:
		a.note("The dropshelf-cli skill could not be refreshed (%v); dropshelf skills upgrade tries again.", err)
	}
}
