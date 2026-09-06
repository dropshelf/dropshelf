package deploy

import (
	"archive/zip"
	"fmt"
	"math"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Limits struct {
	MaxFiles      int
	MaxFileBytes  int64
	MaxTotalBytes int64
}

// ValidationError is a user-facing rejection. It maps to HTTP 422.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

type Entry struct {
	Path         string
	DeclaredSize int64
	Index        int
}

type Inspection struct {
	Entries       []Entry
	TotalDeclared int64
	StrippedRoot  string
}

// reservedName is ReservedPrefix without its trailing slash. A file sitting on that exact name
// occupies the directory the deploy's own manifest has to go in, which is the very thing the
// reserved prefix exists to prevent, so it is rejected too.
var reservedName = strings.TrimSuffix(ReservedPrefix, "/")

func usesReservedName(p string) bool {
	return p == reservedName || strings.HasPrefix(p, ReservedPrefix)
}

var ignoredBasenames = map[string]bool{".DS_Store": true, "Thumbs.db": true}

func ignored(name string) bool {
	if strings.HasPrefix(name, "__MACOSX/") {
		return true
	}
	return ignoredBasenames[path.Base(name)]
}

// checkPath enforces the per-segment rules from spec section 9.1 step 3 on a raw zip entry name.
func checkPath(name string) error {
	if !utf8.ValidString(name) {
		return invalid("entry %q: name is not valid UTF-8", name)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || unicode.Is(unicode.Cc, r) {
			return invalid("entry %q: name contains a control character", name)
		}
	}
	if strings.HasPrefix(name, "/") {
		return invalid("entry %q: leading / is not allowed", name)
	}
	if strings.Contains(name, "\\") {
		return invalid("entry %q: backslash is not allowed, use /", name)
	}
	if len(name) >= 2 && name[1] == ':' && unicode.IsLetter(rune(name[0])) {
		return invalid("entry %q: drive letters are not allowed", name)
	}
	for _, seg := range strings.Split(name, "/") {
		switch seg {
		case "":
			return invalid("entry %q: empty path segment", name)
		case ".", "..":
			return invalid("entry %q: %s segments are not allowed", name, seg)
		}
	}
	if len(name) > maxPathBytes {
		return invalid("entry %q: path is too long (%d bytes, max %d)", name[:40]+"...", len(name), maxPathBytes)
	}
	return nil
}

// Inspect reads the central directory and applies every structural check. It never inflates anything.
func Inspect(zr *zip.Reader, limits Limits) (*Inspection, error) {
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
		if usesReservedName(name) {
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
	if !strip {
		root = ""
	}

	insp := &Inspection{StrippedRoot: root}
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		p := f.name
		if root != "" {
			p = strings.TrimPrefix(p, root+"/")
		}
		if usesReservedName(p) {
			return nil, invalid("entry %q: the %s prefix is reserved", f.name, ReservedPrefix)
		}
		// Duplicates are byte-exact by design. "A.txt" next to "a.txt", and the NFC and NFD spellings
		// of one name, are distinct keys on S3, distinct manifest entries and distinct paths to the
		// case-sensitive serve lookup, so rejecting them would refuse deploys that are legal end to
		// end. Only the fs driver, a dev convenience, can fold them together on a case-insensitive or
		// normalising filesystem. Do not "fix" this into a case-folded comparison.
		if seen[p] {
			return nil, invalid("path %q appears twice in the zip", p)
		}
		seen[p] = true
		// Subtract rather than add: the declared sizes are attacker controlled and the limits are
		// operator configuration with no ceiling, so `TotalDeclared + size` can wrap past the limit
		// into a negative number. Both operands are non-negative and the running total never exceeds
		// MaxTotalBytes, so the difference below cannot overflow either.
		if f.size > limits.MaxTotalBytes-insp.TotalDeclared {
			return nil, invalid("uncompressed total exceeds the limit of %d bytes", limits.MaxTotalBytes)
		}
		insp.TotalDeclared += f.size
		insp.Entries = append(insp.Entries, Entry{Path: p, DeclaredSize: f.size, Index: f.idx})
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
