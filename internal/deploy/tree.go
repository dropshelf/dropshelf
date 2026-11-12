package deploy

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// Tree is the files of a version being made: a zip as it arrived, or, for a version made from
// changed files, the objects already in place (design 2026-11-11 section 6.8). The inspection and the
// upload read a version only through it, so both ways of making a version are held to one set of
// checks.
type Tree interface {
	// Entries is every file with its path and declared size, in a stable order. The queries file is
	// one of them.
	Entries() []Entry
	// Open reads one file by its path.
	Open(ctx context.Context, path string) (io.ReadCloser, error)
}

// errNoSuchPath is a path a tree does not hold.
func errNoSuchPath(p string) error { return fmt.Errorf("deploy: %q is not in this version", p) }

// zipTree is a zip after its structural checks, its paths with the single root folder stripped.
type zipTree struct {
	zr      *zip.Reader
	entries []Entry
	index   map[string]int
	root    string
}

func (z *zipTree) Entries() []Entry { return z.entries }

func (z *zipTree) Open(_ context.Context, p string) (io.ReadCloser, error) {
	i, ok := z.index[p]
	if !ok {
		return nil, errNoSuchPath(p)
	}
	return z.zr.File[i].Open()
}

// ZipTree reads the central directory and applies every check that is about the zip format or about
// a raw entry name: names, encryption, compression, symlinks and file modes, the per-file and file
// count limits in the archive's own order, and the single root folder strip. It never inflates
// anything.
func ZipTree(zr *zip.Reader, limits Limits) (Tree, error) {
	type raw struct {
		name string
		size int64
		idx  int
	}
	var files []raw
	for i, f := range zr.File {
		name := f.Name
		if strings.HasSuffix(name, "/") || f.FileInfo().IsDir() {
			continue
		}
		if ignored(name) {
			continue
		}
		if err := checkPath(name); err != nil {
			return nil, err
		}
		if usesReservedName(name) && name != connector.QueriesPath {
			return nil, invalid("entry %q: the %s prefix is reserved", name, ReservedPrefix)
		}
		if f.Flags&0x1 != 0 {
			return nil, invalid("entry %q is encrypted; encrypted zips are not supported", name)
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return nil, invalid("entry %q uses compression method %d; only Store and Deflate are supported", name, f.Method)
		}
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return nil, invalid("entry %q is a symlink; symlinks are not allowed", name)
		}
		if mode&os.ModeType != 0 {
			return nil, invalid("entry %q is not a regular file", name)
		}
		// The declared size is attacker controlled and a zip64 header can carry any uint64, so the
		// limit is compared before the conversion. Converting first would turn a size above
		// math.MaxInt64 into a negative number that passes every check.
		if f.UncompressedSize64 > math.MaxInt64 || int64(f.UncompressedSize64) > limits.MaxFileBytes {
			return nil, invalid("entry %q is %d bytes, which exceeds the per-file limit of %d bytes", name, f.UncompressedSize64, limits.MaxFileBytes)
		}
		files = append(files, raw{name: name, size: int64(f.UncompressedSize64), idx: i})
	}
	if len(files) == 0 {
		return nil, invalid("zip contains no files")
	}
	if len(files) > limits.MaxFiles {
		return nil, invalid("%d files exceeds the limit of %d", len(files), limits.MaxFiles)
	}

	// Root folder stripping: every path shares one first segment and nothing sits at the root.
	root := ""
	strip := true
	for _, f := range files {
		i := strings.IndexByte(f.name, '/')
		if i < 0 {
			strip = false
			break
		}
		if root == "" {
			root = f.name[:i]
		} else if f.name[:i] != root {
			strip = false
			break
		}
	}
	// The reserved folder is never a site's root: a zip of nothing but _dropshelf/queries.yaml has no
	// site in it, and the file must never become one of its pages.
	if !strip || root == reservedName {
		root = ""
	}

	z := &zipTree{zr: zr, index: make(map[string]int, len(files)), root: root}
	for _, f := range files {
		p := f.name
		if root != "" {
			p = strings.TrimPrefix(p, root+"/")
		}
		// Duplicates are byte-exact by design. "A.txt" next to "a.txt", and the NFC and NFD spellings
		// of one name, are distinct keys on S3, distinct manifest entries and distinct paths to the
		// case-sensitive serve lookup, so rejecting them would refuse deploys that are legal end to
		// end. Only the fs driver, a dev convenience, can fold them together on a case-insensitive or
		// normalising filesystem. Do not "fix" this into a case-folded comparison.
		if _, dup := z.index[p]; dup {
			return nil, invalid("path %q appears twice in the zip", p)
		}
		if usesReservedName(p) && p != connector.QueriesPath {
			return nil, invalid("entry %q: the %s prefix is reserved", f.name, ReservedPrefix)
		}
		z.index[p] = f.idx
		z.entries = append(z.entries, Entry{Path: p, DeclaredSize: f.size})
	}
	return z, nil
}

// InspectTree applies the checks that are about a version's paths and sizes, whatever it came from:
// path rules, the per-file, count and total limits, the reserved prefix, and the one-file,
// one-directory rule. A zip has already passed the first three in ZipTree, in the archive's order and
// in its raw names, so they never fire here for one.
func InspectTree(t Tree, limits Limits) (*Inspection, error) {
	noun := "version"
	insp := &Inspection{}
	if z, ok := t.(*zipTree); ok {
		noun = "zip"
		insp.StrippedRoot = z.root
	}
	all := t.Entries()
	if len(all) == 0 {
		return nil, invalid("%s contains no files", noun)
	}
	if len(all) > limits.MaxFiles {
		return nil, invalid("%d files exceeds the limit of %d", len(all), limits.MaxFiles)
	}
	_, isZip := t.(*zipTree)
	seen := make(map[string]bool, len(all))
	for _, e := range all {
		// A zip's names were checked as they are in the archive; once its root is stripped a segment
		// can read differently ("c:" under "site/"), and the zip path never refused that.
		if !isZip {
			if err := checkPath(e.Path); err != nil {
				return nil, err
			}
		}
		if e.DeclaredSize < 0 || e.DeclaredSize > limits.MaxFileBytes {
			return nil, invalid("entry %q is %d bytes, which exceeds the per-file limit of %d bytes", e.Path, e.DeclaredSize, limits.MaxFileBytes)
		}
		if e.Path != connector.QueriesPath && usesReservedName(e.Path) {
			return nil, invalid("entry %q: the %s prefix is reserved", e.Path, ReservedPrefix)
		}
		if seen[e.Path] {
			return nil, invalid("path %q appears twice in the %s", e.Path, noun)
		}
		seen[e.Path] = true
		// Subtract rather than add: the declared sizes are attacker controlled and the limits are
		// operator configuration with no ceiling, so `TotalDeclared + size` can wrap past the limit
		// into a negative number. Both operands are non-negative and the running total never exceeds
		// MaxTotalBytes, so the difference below cannot overflow either. The queries file counts: it
		// is stored with the version (design 2026-11-11 section 6.4).
		if e.DeclaredSize > limits.MaxTotalBytes-insp.TotalDeclared {
			return nil, invalid("uncompressed total exceeds the limit of %d bytes", limits.MaxTotalBytes)
		}
		insp.TotalDeclared += e.DeclaredSize
		if e.Path == connector.QueriesPath {
			insp.HasQueries = true
			continue
		}
		insp.Entries = append(insp.Entries, e)
	}

	if len(insp.Entries) == 0 {
		return nil, invalid("%s contains no files besides %s", noun, connector.QueriesPath)
	}

	// No folder tree holds both "a" and "a/b", so an archive whose paths do is crafted or corrupt. The
	// two keys would coexist on S3, but on a filesystem driver the second write has to create a
	// directory where a regular file already sits and fails with ENOTDIR, after every other object has
	// been uploaded. Rejecting here keeps the manifest a well-formed tree on every driver.
	for _, e := range insp.Entries {
		for i := 0; i < len(e.Path); i++ {
			if e.Path[i] == '/' && seen[e.Path[:i]] {
				return nil, invalid("path %q is both a file and a directory holding %q", e.Path[:i], e.Path)
			}
		}
	}
	return insp, nil
}
