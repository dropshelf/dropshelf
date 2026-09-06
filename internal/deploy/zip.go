package deploy

import (
	"archive/zip"
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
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

// Signatures and fixed record lengths from the zip appnote, used by the pre-check below.
const (
	eocdSignature      = 0x06054b50
	eocdLen            = 22
	zip64LocSignature  = 0x07064b50
	zip64LocLen        = 20
	zip64EndSignature  = 0x06064b50
	zip64EndLen        = 56
	cdHeaderSignature  = 0x02014b50
	cdHeaderLen        = 46
	maxZipCommentBytes = 1<<16 - 1
)

// zipEnd is the part of an end of central directory record this file needs, after the zip64 record
// has replaced the 32-bit fields where one is present.
type zipEnd struct {
	records   uint64
	dirSize   uint64
	dirOffset uint64
	// endOffset is where the record that supplied the fields above starts, which is the anchor Go's
	// reader measures the central directory's real position from.
	endOffset int64
}

// directoryRecordFactor is how many central directory records the pre-check tolerates per permitted
// file. The bound is a multiple of MaxFiles and not MaxFiles itself because this check bounds
// zip.NewReader's allocation, it does not enforce the file limit: Inspect does that, on the entries
// that survive filtering. A central directory carries a record for every folder and every __MACOSX/
// companion as well as every file, and Finder writes both, so a legitimate site of 2500 files
// reaches roughly 5000 records and would be refused at the 5000 default, half the advertised limit.
// That false positive lands on ordinary users rather than attackers, which makes it worse than the
// allocation it would prevent. Four times the limit clears directory entries and __MACOSX cruft with
// room to spare while still capping the allocation at four *zip.File per permitted file.
const directoryRecordFactor = 4

// directoryRecordBudget is the record ceiling for maxFiles. It saturates rather than wrapping:
// MaxFiles is operator configuration with no ceiling of its own, and a negative budget would reject
// every upload.
func directoryRecordBudget(maxFiles int) int {
	if maxFiles > math.MaxInt/directoryRecordFactor {
		return math.MaxInt
	}
	return maxFiles * directoryRecordFactor
}

// checkDirectoryCount rejects an archive whose central directory holds more records than any deploy
// of maxFiles files could account for, which is directoryRecordBudget of them.
//
// It exists because zip.NewReader materialises a *zip.File for every record before Inspect can apply
// a single limit: a 100 MiB body that is nothing but 47-byte directory records is roughly 2.2 million
// of them, hundreds of megabytes of heap, from one request. Go's own guard only rejects a declared
// count above size/46, which that body satisfies.
//
// Nothing here validates. An archive this cannot read is left alone for zip.NewReader to reject, and
// Inspect still enforces everything it enforces today on the records that survive, MaxFiles included.
func checkDirectoryCount(r io.ReaderAt, size int64, maxFiles int) error {
	budget := directoryRecordBudget(maxFiles)
	end, ok := readZipEnd(r, size)
	if !ok {
		return nil
	}
	if end.records > uint64(budget) {
		return invalid("the zip's central directory declares %d records, past the structural ceiling of %d; an archive that large is malformed rather than merely over the %d file limit", end.records, budget, maxFiles)
	}
	// The declared count is a claim, and not the one Go's reader acts on: it appends a record for
	// every header it can parse from the start of the directory to the end of the file, and only
	// compares the count modulo 65536 afterwards. So an archive declaring twenty entries while
	// carrying two million allocates for two million. The directory is walked instead, which costs
	// one 46-byte header per record and stops one past the budget.
	//
	// Two starts are walked because Go picks between two: the directory's real position, which is the
	// end record's offset less the declared directory size, and the declared offset, which it falls
	// back to when a valid header sits there. A self extracting archive with a stub in front of it is
	// the ordinary reason the two differ.
	for _, off := range []int64{clampOffset(end.endOffset-int64(end.dirSize), size), clampOffset(int64(end.dirOffset), size)} {
		if off < 0 {
			continue
		}
		if countDirectoryRecords(r, size, off, budget) > budget {
			return invalid("the zip's central directory holds more than %d records, past the structural ceiling; an archive that large is malformed rather than merely over the %d file limit", budget, maxFiles)
		}
	}
	return nil
}

// clampOffset returns off when it names a byte of the archive, and -1 otherwise. dirSize and
// dirOffset are attacker controlled uint64s, so the int64 conversions above can land anywhere.
func clampOffset(off, size int64) int64 {
	if off < 0 || off >= size {
		return -1
	}
	return off
}

// readZipEnd locates the end of central directory record and reads the fields the pre-check needs,
// following the zip64 locator when the 16-bit count is the 0xFFFF escape. It reports false for
// anything it cannot make sense of.
func readZipEnd(r io.ReaderAt, size int64) (zipEnd, bool) {
	// The same two passes Go's reader makes: the record is 22 bytes plus a comment of up to 64 KiB,
	// and it is nearly always at the very end.
	var buf []byte
	var endOffset int64
	found := false
	for _, want := range []int64{1024, eocdLen + maxZipCommentBytes} {
		if want > size {
			want = size
		}
		if want < eocdLen {
			return zipEnd{}, false
		}
		block := make([]byte, want)
		if _, err := r.ReadAt(block, size-want); err != nil && err != io.EOF {
			return zipEnd{}, false
		}
		if p := findEOCD(block); p >= 0 {
			buf = block[p:]
			endOffset = size - want + int64(p)
			found = true
			break
		}
		if want == size {
			break
		}
	}
	if !found {
		return zipEnd{}, false
	}
	end := zipEnd{
		records:   uint64(binary.LittleEndian.Uint16(buf[10:])),
		dirSize:   uint64(binary.LittleEndian.Uint32(buf[12:])),
		dirOffset: uint64(binary.LittleEndian.Uint32(buf[16:])),
		endOffset: endOffset,
	}
	// The escapes that say the real values live in a zip64 record. Go's reader treats a failed lookup
	// as "no zip64 here" and keeps the 32-bit fields, so a genuine archive of exactly 65535 entries
	// still reads as 65535 rather than being refused.
	if end.records == 0xffff || end.dirSize == 0xffffffff || end.dirOffset == 0xffffffff {
		if z, ok := readZip64End(r, endOffset); ok {
			return z, true
		}
	}
	return end, true
}

// findEOCD returns the offset of the last end of central directory record in block whose declared
// comment length runs exactly to the end of the block, or -1.
func findEOCD(block []byte) int {
	for i := len(block) - eocdLen; i >= 0; i-- {
		if binary.LittleEndian.Uint32(block[i:]) != eocdSignature {
			continue
		}
		if int(binary.LittleEndian.Uint16(block[i+20:])) == len(block)-i-eocdLen {
			return i
		}
	}
	return -1
}

// readZip64End follows the zip64 end of central directory locator, which sits immediately before the
// end record, to the zip64 record itself.
func readZip64End(r io.ReaderAt, endOffset int64) (zipEnd, bool) {
	locOffset := endOffset - zip64LocLen
	if locOffset < 0 {
		return zipEnd{}, false
	}
	loc := make([]byte, zip64LocLen)
	if _, err := r.ReadAt(loc, locOffset); err != nil {
		return zipEnd{}, false
	}
	if binary.LittleEndian.Uint32(loc) != zip64LocSignature {
		return zipEnd{}, false
	}
	at := binary.LittleEndian.Uint64(loc[8:])
	if at > math.MaxInt64 {
		return zipEnd{}, false
	}
	rec := make([]byte, zip64EndLen)
	if _, err := r.ReadAt(rec, int64(at)); err != nil {
		return zipEnd{}, false
	}
	if binary.LittleEndian.Uint32(rec) != zip64EndSignature {
		return zipEnd{}, false
	}
	return zipEnd{
		records:   binary.LittleEndian.Uint64(rec[32:]),
		dirSize:   binary.LittleEndian.Uint64(rec[40:]),
		dirOffset: binary.LittleEndian.Uint64(rec[48:]),
		endOffset: int64(at),
	}, true
}

// countDirectoryRecords walks the central directory from off, counting records without building
// anything from them, and stops as soon as the count passes limit. A header that is short or does not
// carry the signature ends the walk, which is where Go's reader stops too.
func countDirectoryRecords(r io.ReaderAt, size, off int64, limit int) int {
	br := bufio.NewReader(io.NewSectionReader(r, off, size-off))
	hdr := make([]byte, cdHeaderLen)
	n := 0
	for {
		if _, err := io.ReadFull(br, hdr); err != nil {
			return n
		}
		if binary.LittleEndian.Uint32(hdr) != cdHeaderSignature {
			return n
		}
		// Name, extra field and comment follow the fixed header. Each length is a uint16, so the sum
		// is well under three 64 KiB blocks and cannot overflow an int on any platform Go builds for.
		skip := int(binary.LittleEndian.Uint16(hdr[28:])) + int(binary.LittleEndian.Uint16(hdr[30:])) + int(binary.LittleEndian.Uint16(hdr[32:]))
		if _, err := br.Discard(skip); err != nil {
			return n
		}
		n++
		if n > limit {
			return n
		}
	}
}
