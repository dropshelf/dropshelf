package deploy

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type zfile struct {
	name   string
	body   string
	mode   os.FileMode
	flags  uint16
	method uint16
}

func buildZipBytes(t *testing.T, files ...zfile) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	zw.RegisterCompressor(12, func(w io.Writer) (io.WriteCloser, error) { return nopCloser{w}, nil })
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		if f.method != 0 {
			h.Method = f.method
		}
		if f.mode != 0 {
			h.SetMode(f.mode)
		}
		h.Flags |= f.flags
		w, err := zw.CreateHeader(h)
		require.NoError(t, err)
		_, err = w.Write([]byte(f.body))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func buildZip(t *testing.T, files ...zfile) *zip.Reader {
	t.Helper()
	raw := buildZipBytes(t, files...)
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	return zr
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

var lim = Limits{MaxFiles: 100, MaxFileBytes: 1 << 20, MaxTotalBytes: 10 << 20}

func paths(insp *Inspection) []string {
	out := make([]string, len(insp.Entries))
	for i, e := range insp.Entries {
		out[i] = e.Path
	}
	return out
}

func TestInspectHappyPath(t *testing.T) {
	zr := buildZip(t, zfile{name: "index.html", body: "<h1>"}, zfile{name: "assets/app.js", body: "1;"}, zfile{name: "notes..old.txt", body: "x"})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"index.html", "assets/app.js", "notes..old.txt"}, paths(insp))
	require.Equal(t, int64(7), insp.TotalDeclared)
	require.Equal(t, "", insp.StrippedRoot)
}

func TestInspectStripsSingleRootFolder(t *testing.T) {
	zr := buildZip(t, zfile{name: "dist/"}, zfile{name: "dist/index.html", body: "a"}, zfile{name: "dist/css/x.css", body: "b"},
		zfile{name: "__MACOSX/dist/._index.html", body: "junk"}, zfile{name: "dist/.DS_Store", body: "junk"})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"index.html", "css/x.css"}, paths(insp))
	require.Equal(t, "dist", insp.StrippedRoot)
}

func TestInspectDoesNotStripWhenRootHasFiles(t *testing.T) {
	zr := buildZip(t, zfile{name: "dist/index.html", body: "a"}, zfile{name: "README.md", body: "b"})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"dist/index.html", "README.md"}, paths(insp))
}

// The directory-prefix rule rejects an archive where one path is an ancestor of another. A real
// folder tree never has that shape, so sibling files and nested directories must still pass: this
// pins the rule as narrow, not as "anything that shares a prefix".
func TestInspectAcceptsNestedDirectoriesAndSiblings(t *testing.T) {
	zr := buildZip(t,
		zfile{name: "index.html", body: "a"}, zfile{name: "about.html", body: "b"},
		zfile{name: "assets/"}, zfile{name: "assets/app.js", body: "c"}, zfile{name: "assets/app.js.map", body: "d"},
		zfile{name: "assets/css/"}, zfile{name: "assets/css/site.css", body: "e"},
		zfile{name: "assets/css/site.css.map", body: "f"}, zfile{name: "assets/img/logo.svg", body: "g"})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		"index.html", "about.html", "assets/app.js", "assets/app.js.map",
		"assets/css/site.css", "assets/css/site.css.map", "assets/img/logo.svg",
	}, paths(insp))
}

// A directory entry usually announces itself with a trailing slash, but a zip writer may instead
// only set the directory bit in the mode. Such an entry is skipped rather than rejected, so an entry
// can vanish through this path; pin it so the skip stays deliberate.
func TestInspectSkipsDirectoryModeWithoutTrailingSlash(t *testing.T) {
	zr := buildZip(t, zfile{name: "index.html", body: "a"}, zfile{name: "assets", mode: os.ModeDir | 0o755})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)
	require.Equal(t, []string{"index.html"}, paths(insp))
}

func TestInspectRejections(t *testing.T) {
	cases := map[string]struct {
		files []zfile
		lim   Limits
		want  string
	}{
		"traversal":     {[]zfile{{name: "a/../b.txt", body: "x"}}, lim, `"a/../b.txt": .. segments are not allowed`},
		"dot segment":   {[]zfile{{name: "./a.txt", body: "x"}}, lim, `"./a.txt": . segments are not allowed`},
		"leading slash": {[]zfile{{name: "/etc/passwd", body: "x"}}, lim, "leading / is not allowed"},
		"backslash":     {[]zfile{{name: "a\\b.txt", body: "x"}}, lim, "backslash is not allowed, use /"},
		"drive letter":  {[]zfile{{name: "C:/x.txt", body: "x"}}, lim, "drive letters are not allowed"},
		"nul":           {[]zfile{{name: "a\x00b", body: "x"}}, lim, "name contains a control character"},
		"control char":  {[]zfile{{name: "a\x07b", body: "x"}}, lim, "name contains a control character"},
		"invalid utf8":  {[]zfile{{name: "a\xffb", body: "x"}}, lim, "name is not valid UTF-8"},
		"empty segment": {[]zfile{{name: "a//b", body: "x"}}, lim, "empty path segment"},

		"reserved":                  {[]zfile{{name: "_dropshelf/x", body: "x"}}, lim, "the _dropshelf/ prefix is reserved"},
		"reserved after strip":      {[]zfile{{name: "root/_dropshelf/x", body: "x"}}, lim, "the _dropshelf/ prefix is reserved"},
		"reserved bare name":        {[]zfile{{name: "_dropshelf", body: "x"}}, lim, "the _dropshelf/ prefix is reserved"},
		"reserved bare after strip": {[]zfile{{name: "dist/_dropshelf", body: "x"}}, lim, "the _dropshelf/ prefix is reserved"},

		"file over directory": {[]zfile{{name: "a", body: "x"}, {name: "a/b", body: "y"}}, lim,
			`path "a" is both a file and a directory holding "a/b"`},
		"file over deep directory": {[]zfile{{name: "index.html", body: "i"}, {name: "x/y", body: "a"}, {name: "x/y/z", body: "b"}}, lim,
			`path "x/y" is both a file and a directory holding "x/y/z"`},

		"symlink":        {[]zfile{{name: "link", body: "target", mode: os.ModeSymlink | 0o777}}, lim, "is a symlink; symlinks are not allowed"},
		"named pipe":     {[]zfile{{name: "fifo", body: "x", mode: os.ModeNamedPipe | 0o644}}, lim, `"fifo" is not a regular file`},
		"encrypted":      {[]zfile{{name: "a", body: "x", flags: 0x1}}, lim, "is encrypted; encrypted zips are not supported"},
		"bad method":     {[]zfile{{name: "a", body: "x", method: 12}}, lim, "uses compression method 12; only Store and Deflate are supported"},
		"too many files": {[]zfile{{name: "a", body: "x"}, {name: "b", body: "x"}}, Limits{MaxFiles: 1, MaxFileBytes: 100, MaxTotalBytes: 100}, "2 files exceeds the limit of 1"},
		"file too big":   {[]zfile{{name: "a", body: strings.Repeat("x", 11)}}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 100}, "exceeds the per-file limit of 10 bytes"},
		"total too big":  {[]zfile{{name: "a", body: "12345"}, {name: "b", body: "12345"}}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 8}, "uncompressed total exceeds the limit of 8 bytes"},
		"duplicate":      {[]zfile{{name: "a", body: "x"}, {name: "a", body: "y"}}, lim, `path "a" appears twice in the zip`},
		"empty zip":      {nil, lim, "zip contains no files"},
		"only ignored":   {[]zfile{{name: ".DS_Store", body: "x"}}, lim, "zip contains no files"},
		"long path":      {[]zfile{{name: strings.Repeat("a", 965), body: "x"}}, lim, "path is too long (965 bytes, max 964)"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Inspect(buildZip(t, c.files...), c.lim)
			var ve *ValidationError
			require.ErrorAs(t, err, &ve, "expected a ValidationError")
			require.Contains(t, ve.Msg, c.want)
		})
	}
}

type lie struct {
	name     string
	body     string
	declared uint64
}

// buildLyingZip64 writes a zip whose central directory declares each entry's uncompressed size
// through a zip64 extra field while the entry really holds its body. archive/zip's writer never
// emits that combination, so the 32 bit size fields are patched afterwards to make the reader
// consult the extra field. A declared size above math.MaxInt64 is what makes a naive int64
// conversion go negative and slip past the per-file limit; two sizes at math.MaxInt64 are what make
// a naive running sum wrap past the total limit.
func buildLyingZip64(t *testing.T, lies ...lie) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, l := range lies {
		var extra [12]byte
		binary.LittleEndian.PutUint16(extra[0:], 0x0001) // zip64 extended information field
		binary.LittleEndian.PutUint16(extra[2:], 8)      // one uint64 of payload: the uncompressed size
		binary.LittleEndian.PutUint64(extra[4:], l.declared)
		w, err := zw.CreateHeader(&zip.FileHeader{Name: l.name, Method: zip.Deflate, Extra: extra[:]})
		require.NoError(t, err)
		_, err = w.Write([]byte(l.body))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())

	raw := buf.Bytes()
	// The end of central directory record is the last 22 bytes when there is no archive comment, and
	// it holds the offset of the central directory. Offset 24 within a central directory header is
	// the 32 bit uncompressed size, which must be maxed out for the zip64 extra to be read. Headers
	// are variable length, so each one's name, extra and comment lengths locate the next one.
	eocd := len(raw) - 22
	require.Equal(t, []byte("PK\x05\x06"), raw[eocd:eocd+4])
	off := int(binary.LittleEndian.Uint32(raw[eocd+16:]))
	for range lies {
		require.Equal(t, []byte("PK\x01\x02"), raw[off:off+4])
		binary.LittleEndian.PutUint32(raw[off+24:], ^uint32(0))
		off += 46 + int(binary.LittleEndian.Uint16(raw[off+28:])) + // name
			int(binary.LittleEndian.Uint16(raw[off+30:])) + // extra
			int(binary.LittleEndian.Uint16(raw[off+32:])) // comment
	}

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	require.Len(t, zr.File, len(lies))
	for i, l := range lies {
		require.Equal(t, l.declared, zr.File[i].UncompressedSize64, "the patched zip must declare the huge size")
	}
	return zr
}

func TestInspectRejectsDeclaredSizeAboveMaxInt64(t *testing.T) {
	_, err := Inspect(buildLyingZip64(t, lie{name: "big.bin", body: "x", declared: 1 << 63}), lim)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "expected a ValidationError")
	require.Contains(t, ve.Msg, "exceeds the per-file limit")
}

// The limits are operator configuration with no ceiling of their own, so an int64 sum of declared
// sizes can wrap: two entries at math.MaxInt64 would leave a naive running total at -2, under every
// later comparison. The accumulation subtracts from the remaining budget instead of adding.
func TestInspectRejectsTotalThatWouldOverflow(t *testing.T) {
	zr := buildLyingZip64(t,
		lie{name: "a.bin", body: "x", declared: math.MaxInt64},
		lie{name: "b.bin", body: "y", declared: math.MaxInt64})
	_, err := Inspect(zr, Limits{MaxFiles: 10, MaxFileBytes: math.MaxInt64, MaxTotalBytes: math.MaxInt64})
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "expected a ValidationError")
	require.Contains(t, ve.Msg, "uncompressed total exceeds the limit")
}

// The design doc pairs the honest Unix symlink with "the same entry with a forged FAT creator": the
// version-made-by field claims FAT, so Mode() reads the empty MS-DOS attribute byte instead of the
// Unix mode sitting in the high half of ExternalAttrs, and reports a regular file. Inspect therefore
// accepts it as one. That is harmless because nothing here extracts anything: the entry becomes an
// ordinary object whose bytes are the link target text, and serving it returns those bytes rather
// than following them. Pinned so the behaviour is a decision and not an accident.
func TestInspectAcceptsForgedFATSymlinkAsRegularFile(t *testing.T) {
	const target = "../../../etc/passwd"
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: "link", Method: zip.Deflate}
	h.SetMode(os.ModeSymlink | 0o777) // fills ExternalAttrs and names the Unix creator
	h.CreatorVersion = 0              // forge: creator FAT, so the Unix half is never consulted
	w, err := zw.CreateHeader(h)
	require.NoError(t, err)
	_, err = w.Write([]byte(target))
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	raw := buf.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	require.True(t, zr.File[0].Mode().IsRegular(), "the forged creator must make Mode() report a regular file")

	insp, err := Inspect(zr, lim)
	require.NoError(t, err, "a forged FAT symlink is indistinguishable from a regular file and is accepted as one")
	require.Equal(t, []string{"link"}, paths(insp))
	require.Equal(t, int64(len(target)), insp.Entries[0].DeclaredSize, "its bytes are the link target, stored as file content")
}

// A zip with a blob in front of it, as a self extracting archive has, still resolves to the same
// central directory, so the structural checks apply to it exactly as they do to a plain zip.
func TestInspectReadsZipWithPrependedBlob(t *testing.T) {
	raw := append(bytes.Repeat([]byte("MZ prefix, not a zip. "), 64), buildZipBytes(t, zfile{name: "a/../b.txt", body: "x"})...)
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	_, err = Inspect(zr, lim)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "expected a ValidationError")
	require.Contains(t, ve.Msg, `"a/../b.txt": .. segments are not allowed`)
}

func TestKeys(t *testing.T) {
	require.Equal(t, "sites/S/D/index.html", ObjectKey("S", "D", "index.html"))
	require.Equal(t, "sites/S/D/_dropshelf/manifest.json", ManifestKey("S", "D"))
	require.Equal(t, "sites/S/", SitePrefix("S"))
	require.Equal(t, "sites/S/D/", DeployPrefix("S", "D"))
}

// zipWriterInto is the plain archive builder the service tests use, with none of the header
// tampering buildZipBytes needs.
func zipWriterInto(buf *bytes.Buffer) *zip.Writer { return zip.NewWriter(buf) }

// --- central directory pre-check -------------------------------------------------------------

// eocdOffset finds the end of central directory record in an archive with no trailing comment.
func eocdOffset(t *testing.T, raw []byte) int {
	t.Helper()
	off := len(raw) - 22
	require.GreaterOrEqual(t, off, 0)
	require.Equal(t, uint32(0x06054b50), binary.LittleEndian.Uint32(raw[off:]), "no EOCD at the tail")
	return off
}

// setDeclaredCount rewrites the 16-bit entry counts in an archive's EOCD.
func setDeclaredCount(t *testing.T, raw []byte, n uint16) []byte {
	t.Helper()
	out := append([]byte(nil), raw...)
	off := eocdOffset(t, out)
	binary.LittleEndian.PutUint16(out[off+8:], n)
	binary.LittleEndian.PutUint16(out[off+10:], n)
	return out
}

// zip64Tail rewrites an archive's tail into the zip64 shape: the central directory is followed by a
// zip64 end of central directory record declaring records entries, then its locator, then an EOCD
// whose 16-bit count is the 0xFFFF escape.
func zip64Tail(t *testing.T, raw []byte, records uint64) []byte {
	t.Helper()
	off := eocdOffset(t, raw)
	dirSize := uint64(binary.LittleEndian.Uint32(raw[off+12:]))
	dirOffset := uint64(binary.LittleEndian.Uint32(raw[off+16:]))

	out := append([]byte(nil), raw[:off]...)
	z64 := make([]byte, 56)
	binary.LittleEndian.PutUint32(z64[0:], 0x06064b50)
	binary.LittleEndian.PutUint64(z64[4:], 44) // size of the record past this field
	binary.LittleEndian.PutUint16(z64[12:], 45)
	binary.LittleEndian.PutUint16(z64[14:], 45)
	binary.LittleEndian.PutUint64(z64[24:], records)
	binary.LittleEndian.PutUint64(z64[32:], records)
	binary.LittleEndian.PutUint64(z64[40:], dirSize)
	binary.LittleEndian.PutUint64(z64[48:], dirOffset)
	z64At := uint64(len(out))
	out = append(out, z64...)

	loc := make([]byte, 20)
	binary.LittleEndian.PutUint32(loc[0:], 0x07064b50)
	binary.LittleEndian.PutUint64(loc[8:], z64At)
	binary.LittleEndian.PutUint32(loc[16:], 1)
	out = append(out, loc...)

	eocd := make([]byte, 22)
	binary.LittleEndian.PutUint32(eocd[0:], 0x06054b50)
	binary.LittleEndian.PutUint16(eocd[8:], 0xffff)
	binary.LittleEndian.PutUint16(eocd[10:], 0xffff)
	binary.LittleEndian.PutUint32(eocd[12:], uint32(dirSize))
	binary.LittleEndian.PutUint32(eocd[16:], uint32(dirOffset))
	return append(out, eocd...)
}

func manyFiles(n int) []zfile {
	files := make([]zfile, n)
	for i := range files {
		files[i] = zfile{name: "f" + strconv.Itoa(i), body: "x"}
	}
	return files
}

// finderZip builds an archive shaped the way Finder's Compress writes one: a directory entry for
// every folder, a __MACOSX/ companion for every file, and the files themselves. It returns the bytes
// and the number of central directory records, which is what the pre-check counts. Only n of them
// are files, which is what Inspect counts.
func finderZip(t *testing.T, n int) ([]byte, int) {
	t.Helper()
	files := []zfile{{name: "site/"}, {name: "__MACOSX/"}, {name: "__MACOSX/site/"}}
	for i := 0; i < n; i++ {
		dir := "p" + strconv.Itoa(i)
		files = append(files,
			zfile{name: "site/" + dir + "/"},
			zfile{name: "site/" + dir + "/index.html", body: "<h1>"},
			zfile{name: "__MACOSX/site/" + dir + "/._index.html", body: "junk"})
	}
	return buildZipBytes(t, files...), len(files)
}

func checkBytes(raw []byte, maxFiles int) error {
	return checkDirectoryCount(bytes.NewReader(raw), int64(len(raw)), maxFiles)
}

// The ceiling is a multiple of the file limit, so the guard fires at the ceiling and nowhere before.
func TestCheckDirectoryCountAcceptsANormalArchive(t *testing.T) {
	raw := buildZipBytes(t, zfile{name: "index.html", body: "<h1>"}, zfile{name: "a/b.css", body: "x"})
	require.NoError(t, checkBytes(raw, lim.MaxFiles))

	budget := directoryRecordBudget(lim.MaxFiles)
	require.NoError(t, checkBytes(buildZipBytes(t, manyFiles(budget)...), lim.MaxFiles), "an archive at the ceiling passes")

	var ve *ValidationError
	require.ErrorAs(t, checkBytes(buildZipBytes(t, manyFiles(budget+1)...), lim.MaxFiles), &ve, "one record past it does not")
}

// A Finder-compressed site carries several records per file: a directory entry per folder and a
// __MACOSX/ companion per file, neither of which Inspect counts. Comparing records against MaxFiles
// would refuse such a site at roughly half the advertised limit, so the pre-check has headroom and
// the file limit stays Inspect's to enforce on the filtered set.
func TestCheckDirectoryCountLeavesFinderArchivesToInspect(t *testing.T) {
	budget := directoryRecordBudget(lim.MaxFiles)

	raw, records := finderZip(t, 90)
	require.Greater(t, records, lim.MaxFiles, "the shape is only interesting above the file limit")
	require.Less(t, records, budget, "and below the ceiling")
	require.NoError(t, checkBytes(raw, lim.MaxFiles), "a legitimate site of 90 files must not trip the allocation guard")

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	require.Len(t, zr.File, records)
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)
	require.Len(t, insp.Entries, 90, "Inspect judges the filtered files, not the records")

	// The same shape with more files than the limit is still refused, by Inspect and with its own
	// message: only the allocation guard moved.
	over, records := finderZip(t, lim.MaxFiles+20)
	require.Less(t, records, budget)
	require.NoError(t, checkBytes(over, lim.MaxFiles))
	zr, err = zip.NewReader(bytes.NewReader(over), int64(len(over)))
	require.NoError(t, err)
	_, err = Inspect(zr, lim)
	require.EqualError(t, err, "120 files exceeds the limit of 100")
}

// A body that is nothing but central directory records, with an EOCD declaring millions of them, is
// one request that makes zip.NewReader allocate a *zip.File per record. The count comes straight out
// of the EOCD, before the reader is ever handed the file.
func TestCheckDirectoryCountRejectsAHugeDeclaredCount(t *testing.T) {
	raw := setDeclaredCount(t, buildZipBytes(t, zfile{name: "a", body: "x"}), 60000)
	err := checkBytes(raw, lim.MaxFiles)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "expected a ValidationError so the API answers 422")
	require.Contains(t, ve.Msg, "declares 60000 records")
	require.Contains(t, ve.Msg, "ceiling of 400")
	// An operator reading the log can tell this from Inspect's "N files exceeds the limit of M".
	require.Contains(t, ve.Msg, "malformed rather than merely over the 100 file limit")
}

// The declared count is a claim like any other: Go's reader appends a record for every header it can
// parse and only compares the count modulo 65536 afterwards, so an archive declaring a handful of
// entries while carrying thousands still allocates for all of them. The directory is walked, not
// trusted, and the walk stops one record past the ceiling.
func TestCheckDirectoryCountRejectsAnUnderdeclaredDirectory(t *testing.T) {
	raw := setDeclaredCount(t, buildZipBytes(t, manyFiles(directoryRecordBudget(lim.MaxFiles)+50)...), 20)
	err := checkBytes(raw, lim.MaxFiles)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "expected a ValidationError so the API answers 422")
	require.Contains(t, ve.Msg, "more than 400 records")
	require.Contains(t, ve.Msg, "malformed rather than merely over the 100 file limit")
}

// A self extracting archive's directory sits at an offset the EOCD does not name, so the walk starts
// from the directory's real position as well as the declared one.
func TestCheckDirectoryCountWalksAPrependedArchive(t *testing.T) {
	prefix := bytes.Repeat([]byte("MZ prefix, not a zip. "), 64)
	ok := append(append([]byte(nil), prefix...), buildZipBytes(t, zfile{name: "a", body: "x"})...)
	require.NoError(t, checkBytes(ok, lim.MaxFiles))

	stuffed := setDeclaredCount(t, buildZipBytes(t, manyFiles(directoryRecordBudget(lim.MaxFiles)+50)...), 20)
	big := append(append([]byte(nil), prefix...), stuffed...)
	err := checkBytes(big, lim.MaxFiles)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "expected a ValidationError so the API answers 422")
	require.Contains(t, ve.Msg, "more than 400 records")
}

func TestCheckDirectoryCountFollowsTheZip64Locator(t *testing.T) {
	base := buildZipBytes(t, zfile{name: "index.html", body: "<h1>"}, zfile{name: "a/b.css", body: "x"})

	legit := zip64Tail(t, base, 2)
	zr, err := zip.NewReader(bytes.NewReader(legit), int64(len(legit)))
	require.NoError(t, err, "the rewritten tail must still be a readable zip64 archive")
	require.Len(t, zr.File, 2)
	require.NoError(t, checkBytes(legit, lim.MaxFiles))

	huge := zip64Tail(t, base, 5_000_000)
	err = checkBytes(huge, lim.MaxFiles)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "expected a ValidationError so the API answers 422")
	require.Contains(t, ve.Msg, "5000000")
}

// Nothing here validates: an archive the pre-check cannot read is left for zip.NewReader to reject.
func TestCheckDirectoryCountIgnoresWhatItCannotRead(t *testing.T) {
	require.NoError(t, checkBytes([]byte("not a zip at all"), lim.MaxFiles))
	require.NoError(t, checkBytes(nil, lim.MaxFiles))
}
