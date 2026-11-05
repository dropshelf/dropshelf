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

	"github.com/dropshelf/dropshelf/internal/connector"
)

type Limits struct {
	MaxFiles      int
	MaxFileBytes  int64
	MaxTotalBytes int64
	// QuotaBytes bounds the running uncompressed total for this upload alone: the owner's remaining
	// storage quota at admission. Zero means no quota bound. It is checked beside MaxTotalBytes and
	// answers with its own message, because "the instance's limit" and "your quota" are different
	// things to fix.
	//
	// It is a defensive belt rather than the check that refuses: the declared total was already
	// held to this budget before the 202, and inflate stops every entry at its declared size, so the
	// running total cannot pass the declared one. It stays so that the bound holds even if either of
	// those ever changes.
	QuotaBytes int64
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
	// QueriesIndex is the zip.File index of _dropshelf/queries.yaml, the one path under the reserved
	// prefix a deploy may carry, or -1. It is never an Entry: it is read, never stored or served
	// (connectors design 2026-10-26 section 8.1).
	QueriesIndex int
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

	insp := &Inspection{StrippedRoot: root, QueriesIndex: -1}
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		p := f.name
		if root != "" {
			p = strings.TrimPrefix(p, root+"/")
		}
		if p == connector.QueriesPath {
			if insp.QueriesIndex >= 0 {
				return nil, invalid("path %q appears twice in the zip", p)
			}
			insp.QueriesIndex = f.idx
			continue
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

	if len(insp.Entries) == 0 {
		return nil, invalid("zip contains no files besides %s", connector.QueriesPath)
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

// Signatures and fixed record lengths, matching archive/zip's own (struct.go:38-49) name for name so
// the port below can be read against it.
const (
	eocdLen           = 22         // directoryEndLen; the end record's own signature is matched byte by byte below
	zip64LocSignature = 0x07064b50 // directory64LocSignature
	zip64LocLen       = 20         // directory64LocLen
	zip64EndSignature = 0x06064b50 // directory64EndSignature
	zip64EndLen       = 56         // directory64EndLen
	cdHeaderSignature = 0x02014b50 // directoryHeaderSignature
	cdHeaderLen       = 46         // directoryHeaderLen
)

// zipEnd is the part of an end of central directory record this file needs, after the zip64 record
// has replaced the 32-bit fields where one is present.
type zipEnd struct {
	records   uint64
	dirSize   uint64
	dirOffset uint64
	// endOffset is where the record that supplied the fields above starts, which is the anchor Go's
	// reader measures the central directory's real position from. Like Go's directoryEndOffset it moves
	// to the zip64 record when one applies (reader.go:611).
	endOffset int64
}

// directoryRecordFactor is how many central directory records the pre-check tolerates per permitted
// file. The bound is a multiple of MaxFiles and not MaxFiles itself because this check bounds
// zip.NewReader's allocation, it does not enforce the file limit: Inspect does that, on the entries
// that survive filtering. A central directory carries a record for every folder and every __MACOSX/
// companion as well as every file, and Finder writes both, so a legitimate drop of 2500 files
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
// An archive whose end record this cannot locate is rejected rather than passed through. The guard
// only bounds what it can read, so "cannot read it" and "cannot bound it" are the same statement, and
// letting such a body reach zip.NewReader is the allocation this exists to prevent. Everything
// readZipEnd refuses, Go's readDirectoryEnd refuses too, so nothing readable is lost by rejecting.
//
// Past the allocation bound nothing here validates: Inspect still enforces everything it enforces
// today on the records that survive filtering, MaxFiles included.
func checkDirectoryCount(r io.ReaderAt, size int64, maxFiles int) error {
	budget := directoryRecordBudget(maxFiles)
	end, ok := readZipEnd(r, size)
	if !ok {
		return invalid("the zip's end of central directory record could not be read; the body is not a readable zip archive")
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
	// Two starts are walked because Go picks between two (reader.go:624-642): the directory's real
	// position, which is the end record's offset less the declared directory size, and the declared
	// offset, which it falls back to when a valid header sits there. A self extracting archive with a
	// stub in front of it is the ordinary reason the two differ. Walking both is a superset of the one
	// Go settles on, so whichever it picks is bounded.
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

// readZipEnd locates the end of central directory record and reads the fields the pre-check needs. It
// is a port of archive/zip's readDirectoryEnd (go1.26, src/archive/zip/reader.go:568-645) and has to
// stay one. This guard exists to bound what zip.NewReader allocates, so every shape it reads
// differently from that parser is a bypass: a record the guard cannot see but Go can leaves Go free to
// materialise the whole directory, and fields the guard reads from somewhere Go does not send its walk
// somewhere harmless while Go reads the real thing. Where Go is lenient this is equally lenient, and
// where Go errors this reports false, which checkDirectoryCount turns into a rejection.
//
// It reports false only for archives Go's reader rejects outright, so nothing readable is refused.
func readZipEnd(r io.ReaderAt, size int64) (zipEnd, bool) {
	if size < 0 { // NewReader refuses a negative size before it gets here (reader.go:108-110).
		return zipEnd{}, false
	}
	// reader.go:569-588: look for the signature in the last 1 KiB, then in the last 65 KiB. The second
	// block is 65*1024 and not the 22+0xffff a comment can occupy: a record whose comment starts before
	// that window is one Go does not find either, and finding it here would refuse archives Go opens.
	var buf []byte
	var endOffset int64
	for i, bLen := range []int64{1024, 65 * 1024} {
		if bLen > size {
			bLen = size
		}
		block := make([]byte, int(bLen))
		if _, err := r.ReadAt(block, size-bLen); err != nil && err != io.EOF {
			return zipEnd{}, false
		}
		if p := findSignatureInBlock(block); p >= 0 {
			buf = block[p:]
			endOffset = size - bLen + int64(p)
			break
		}
		if i == 1 || bLen == size {
			return zipEnd{}, false
		}
	}

	// reader.go:590-605. The comment length check is Go's, and findSignatureInBlock has already
	// guaranteed the comment fits, so it can only fire if the two ever drift apart.
	if int(binary.LittleEndian.Uint16(buf[20:])) > len(buf)-eocdLen {
		return zipEnd{}, false
	}
	end := zipEnd{
		records:   uint64(binary.LittleEndian.Uint16(buf[10:])),
		dirSize:   uint64(binary.LittleEndian.Uint32(buf[12:])),
		dirOffset: uint64(binary.LittleEndian.Uint32(buf[16:])),
		endOffset: endOffset,
	}

	// reader.go:607-617, the values that mean the file can be a zip64 file. The escape Go tests dirSize
	// against is 0xffff and not the 0xffffffff the field's width would suggest. That reads like a slip
	// in the standard library, but the guard has to fire exactly where the parser fires, so it is
	// reproduced verbatim: an EOCD with dirSize 0xffff sends Go to the zip64 record, and a guard that
	// waited for 0xffffffff would keep the 32-bit fields Go has already discarded.
	//
	// A locator that is absent or unusable leaves the 32-bit fields standing (findZip64End reports -1
	// with no error), so a genuine archive of exactly 65535 entries still reads as 65535. A locator that
	// is usable but names something that is not a zip64 record is a hard error, here as there.
	if end.records == 0xffff || end.dirSize == 0xffff || end.dirOffset == 0xffffffff {
		p, err := findZip64End(r, end.endOffset)
		if err == nil && p >= 0 {
			end.endOffset = p
			err = readZip64End(r, p, &end)
		}
		if err != nil {
			return zipEnd{}, false
		}
	}

	// reader.go:619-622.
	if end.dirSize > math.MaxInt64 || end.dirOffset > math.MaxInt64 {
		return zipEnd{}, false
	}
	// reader.go:624-629. Go computes baseOffset as endOffset-dirSize-dirOffset and then range checks
	// baseOffset+dirOffset, which is endOffset-dirSize exactly: the two's complement wrap in the
	// intermediate cancels, and endOffset-dirSize is representable because endOffset is at most size and
	// dirSize is at most MaxInt64. That value is the directory's real position and the first of the two
	// starts walked above, so an archive Go refuses here is one the guard would have nothing to bound.
	if o := end.endOffset - int64(end.dirSize); o < 0 || o >= size {
		return zipEnd{}, false
	}
	return end, true
}

// findSignatureInBlock returns the offset of the last end of central directory record in block, or -1.
// Ported from archive/zip's findSignatureInBlock (reader.go:697-713). Two properties are load bearing
// and easy to get wrong: the last signature in the block wins outright, and its comment only has to
// fit (n+eocdLen+i <= len(block)) rather than run exactly to the end, which is what lets a single
// trailing byte past a normal EOCD hide the record from a stricter reader while Go still finds it. A
// truncated comment on that last signature ends the search rather than falling back to an earlier one.
func findSignatureInBlock(block []byte) int {
	for i := len(block) - eocdLen; i >= 0; i-- {
		if block[i] == 'P' && block[i+1] == 'K' && block[i+2] == 0x05 && block[i+3] == 0x06 { // 0x06054b50, little endian
			n := int(block[i+eocdLen-2]) | int(block[i+eocdLen-1])<<8
			if n+eocdLen+i > len(block) {
				return -1 // truncated comment, which Info-ZIP and Go both stop on rather than skip
			}
			return i
		}
	}
	return -1
}

// findZip64End returns the offset of the zip64 end of central directory record named by the locator
// immediately before the end record, -1 when there is no usable locator, or an error. Ported from
// archive/zip's findDirectory64End (reader.go:650-671), disk checks included: a locator whose zip64
// record is not on disk 0, or that declares anything but one disk in total, is not a valid zip64 file
// and is ignored, leaving the EOCD's 32-bit fields in force. Skipping those checks is a bypass, since
// it lets a decoy record the parser never reads supply the count the guard tests.
func findZip64End(r io.ReaderAt, endOffset int64) (int64, error) {
	locOffset := endOffset - zip64LocLen
	if locOffset < 0 {
		return -1, nil // no need to look for a header outside the file
	}
	buf := make([]byte, zip64LocLen)
	if _, err := r.ReadAt(buf, locOffset); err != nil {
		return -1, err
	}
	if binary.LittleEndian.Uint32(buf) != zip64LocSignature {
		return -1, nil
	}
	if binary.LittleEndian.Uint32(buf[4:]) != 0 { // disk with the start of the zip64 end record
		return -1, nil
	}
	p := binary.LittleEndian.Uint64(buf[8:])       // offset of the zip64 end of central directory record
	if binary.LittleEndian.Uint32(buf[16:]) != 1 { // total number of disks
		return -1, nil
	}
	// Go converts without a range check, and the two outcomes are both deliberate: an offset past
	// MaxInt64 turns negative and the caller's p >= 0 test reads it as "no zip64 record", leaving the
	// 32-bit fields in force, while an in-range offset past the end of the file is left for ReadAt to
	// reject as the hard error it is.
	return int64(p), nil
}

// readZip64End overwrites end's counts and offsets from the zip64 end of central directory record at
// offset. Ported from archive/zip's readDirectory64End (reader.go:675-695), which reads the fixed 56
// bytes and neither consults nor validates the record's own declared size.
func readZip64End(r io.ReaderAt, offset int64, end *zipEnd) error {
	buf := make([]byte, zip64EndLen)
	if _, err := r.ReadAt(buf, offset); err != nil {
		return err
	}
	if binary.LittleEndian.Uint32(buf) != zip64EndSignature {
		return zip.ErrFormat
	}
	// The record's size, version and version needed occupy bytes 4..16 and the disk numbers and this
	// disk's count 16..32, none of which Go acts on.
	end.records = binary.LittleEndian.Uint64(buf[32:])
	end.dirSize = binary.LittleEndian.Uint64(buf[40:])
	end.dirOffset = binary.LittleEndian.Uint64(buf[48:])
	return nil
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
