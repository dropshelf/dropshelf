package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	ignore "github.com/sabhiram/go-gitignore"
)

// What a push leaves out (design 2026-11-11 section 7.5).

// Skip is a path the scan left out, and why.
type Skip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Tree is a folder's files as a push sees them.
type Tree struct {
	Files   FileList
	Skipped []Skip
}

// ignoredNames are left out wherever they are, as the dashboard leaves them out.
var ignoredNames = map[string]string{".DS_Store": "system file", "Thumbs.db": "system file", ".git": "version control", "node_modules": "dependencies"}

// ignoreFile is the folder's own list of patterns, in .gitignore syntax.
const ignoreFile = ".dropshelfignore"

// leftOut says why a path (slash-separated, relative) is left out, or "".
func leftOut(p string, isDir bool, patterns *ignore.GitIgnore) string {
	segs := strings.Split(p, "/")
	if segs[0] == linkDir {
		return "the folder's link"
	}
	for i, s := range segs {
		if why, ok := ignoredNames[s]; ok {
			return why
		}
		if strings.HasPrefix(s, ".") && (i != 0 || s != ".well-known") {
			return "dotfile"
		}
	}
	if patterns != nil {
		q := p
		if isDir {
			q += "/"
		}
		if patterns.MatchesPath(q) {
			return ignoreFile
		}
	}
	return ""
}

// ScanTree reads a folder's files with forward-slash paths and their hashes. A path left out that
// base holds is carried from base as it is, so it is never a change or a removal (section 7.5). Two
// paths equal but for case are refused: they are one file on most machines.
func ScanTree(dir string, base FileList) (*Tree, error) {
	// The folder itself may be reached through a symlink (a linked project folder, /tmp on macOS);
	// the walk starts from where it really is.
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	patterns, err := ignorePatterns(dir)
	if err != nil {
		return nil, err
	}
	t := &Tree{Files: FileList{}}
	var paths []string
	err = filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if full == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		p := filepath.ToSlash(rel)
		if d.Type()&fs.ModeSymlink != 0 {
			t.Skipped = append(t.Skipped, Skip{p, "symlink"})
			return nil
		}
		if why := leftOut(p, d.IsDir(), patterns); why != "" {
			t.Skipped = append(t.Skipped, Skip{p, why})
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			t.Skipped = append(t.Skipped, Skip{p, "not a regular file"})
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	folded := map[string]string{}
	for _, p := range paths {
		k := strings.ToLower(p)
		if other, ok := folded[k]; ok {
			return nil, failure("%s and %s differ only by case, and are one file on most machines; rename one", other, p)
		}
		folded[k] = p
	}
	if err := hashAll(dir, paths, t.Files); err != nil {
		return nil, err
	}
	// What the rules leave out but the version holds is carried over as it is.
	for _, s := range t.Skipped {
		for bp, ref := range base {
			if bp == s.Path || strings.HasPrefix(bp, s.Path+"/") {
				if _, ok := t.Files[bp]; !ok {
					t.Files[bp] = ref
				}
			}
		}
	}
	for bp, ref := range base {
		if _, ok := t.Files[bp]; ok {
			continue
		}
		if why := leftOut(bp, false, patterns); why != "" {
			t.Files[bp] = ref
		}
	}
	sort.Slice(t.Skipped, func(i, j int) bool { return t.Skipped[i].Path < t.Skipped[j].Path })
	return t, nil
}

// hashAll hashes the files with a small pool of workers.
func hashAll(dir string, paths []string, out FileList) error {
	var mu sync.Mutex
	var first error
	work := make(chan string)
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), 8) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range work {
				ref, err := hashFile(filepath.Join(dir, filepath.FromSlash(p)))
				mu.Lock()
				if err != nil && first == nil {
					first = fmt.Errorf("%s: %w", p, err)
				}
				out[p] = ref
				mu.Unlock()
			}
		}()
	}
	for _, p := range paths {
		work <- p
	}
	close(work)
	wg.Wait()
	return first
}

func hashFile(full string) (FileRef, error) {
	f, err := os.Open(full)
	if err != nil {
		return FileRef{}, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return FileRef{}, err
	}
	return FileRef{SHA256: hex.EncodeToString(h.Sum(nil)), Size: n}, nil
}

// Diff is what a folder changed against its base.
type Diff struct {
	Added    []string `json:"added"`
	Modified []string `json:"modified"`
	Removed  []string `json:"removed"`
}

// Empty says nothing changed.
func (d Diff) Empty() bool { return len(d.Added)+len(d.Modified)+len(d.Removed) == 0 }

// Compare is local against base.
func Compare(base, local FileList) Diff {
	d := Diff{Added: []string{}, Modified: []string{}, Removed: []string{}}
	for p, ref := range local {
		b, ok := base[p]
		switch {
		case !ok:
			d.Added = append(d.Added, p)
		case b.SHA256 != ref.SHA256:
			d.Modified = append(d.Modified, p)
		}
	}
	for p := range base {
		if _, ok := local[p]; !ok {
			d.Removed = append(d.Removed, p)
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Modified)
	sort.Strings(d.Removed)
	return d
}

// cleanPath is a version path from what a person typed, or an error.
func cleanPath(p string) (string, error) {
	p = path.Clean(filepath.ToSlash(p))
	if p == "." || strings.HasPrefix(p, "../") || p == ".." || strings.HasPrefix(p, "/") {
		return "", errors.New("give a path inside the folder")
	}
	return p, nil
}

// ignorePatterns is the folder's .dropshelfignore, nil when it has none.
func ignorePatterns(dir string) (*ignore.GitIgnore, error) {
	if _, err := os.Stat(filepath.Join(dir, ignoreFile)); err != nil {
		return nil, nil
	}
	p, err := ignore.CompileIgnoreFile(filepath.Join(dir, ignoreFile))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ignoreFile, err)
	}
	return p, nil
}

// keptOut drops the paths a push leaves out: a pull or checkout does not write them (section 7.5),
// and never anything under .dropshelf/.
func keptOut(dir string, paths []string) []string {
	patterns, _ := ignorePatterns(dir)
	var out []string
	for _, p := range paths {
		if leftOut(p, false, patterns) == "" {
			out = append(out, p)
		}
	}
	return out
}
