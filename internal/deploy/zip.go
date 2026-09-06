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
		if strings.HasPrefix(name, ReservedPrefix) {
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
		if strings.HasPrefix(p, ReservedPrefix) {
			return nil, invalid("entry %q: the %s prefix is reserved", f.name, ReservedPrefix)
		}
		if seen[p] {
			return nil, invalid("path %q appears twice in the zip", p)
		}
		seen[p] = true
		insp.TotalDeclared += f.size
		if insp.TotalDeclared > limits.MaxTotalBytes {
			return nil, invalid("uncompressed total exceeds the limit of %d bytes", limits.MaxTotalBytes)
		}
		insp.Entries = append(insp.Entries, Entry{Path: p, DeclaredSize: f.size, Index: f.idx})
	}
	return insp, nil
}
