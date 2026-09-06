package deploy

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"os"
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

func TestInspectRejections(t *testing.T) {
	cases := map[string]struct {
		files []zfile
		lim   Limits
		want  string
	}{
		"traversal":            {[]zfile{{name: "a/../b.txt", body: "x"}}, lim, ".."},
		"dot segment":          {[]zfile{{name: "./a.txt", body: "x"}}, lim, "."},
		"leading slash":        {[]zfile{{name: "/etc/passwd", body: "x"}}, lim, "leading /"},
		"backslash":            {[]zfile{{name: "a\\b.txt", body: "x"}}, lim, "backslash"},
		"drive letter":         {[]zfile{{name: "C:/x.txt", body: "x"}}, lim, "drive"},
		"nul":                  {[]zfile{{name: "a\x00b", body: "x"}}, lim, "control"},
		"control char":         {[]zfile{{name: "a\x07b", body: "x"}}, lim, "control"},
		"invalid utf8":         {[]zfile{{name: "a\xffb", body: "x"}}, lim, "UTF-8"},
		"empty segment":        {[]zfile{{name: "a//b", body: "x"}}, lim, "empty"},
		"reserved":             {[]zfile{{name: "_dropshelf/x", body: "x"}}, lim, "_dropshelf/"},
		"reserved after strip": {[]zfile{{name: "root/_dropshelf/x", body: "x"}}, lim, "_dropshelf/"},
		"symlink":              {[]zfile{{name: "link", body: "target", mode: os.ModeSymlink | 0o777}}, lim, "symlink"},
		"encrypted":            {[]zfile{{name: "a", body: "x", flags: 0x1}}, lim, "encrypted"},
		"bad method":           {[]zfile{{name: "a", body: "x", method: 12}}, lim, "compression"},
		"too many files":       {[]zfile{{name: "a", body: "x"}, {name: "b", body: "x"}}, Limits{MaxFiles: 1, MaxFileBytes: 100, MaxTotalBytes: 100}, "2 files exceeds"},
		"file too big":         {[]zfile{{name: "a", body: strings.Repeat("x", 11)}}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 100}, "exceeds the per-file limit"},
		"total too big":        {[]zfile{{name: "a", body: "12345"}, {name: "b", body: "12345"}}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 8}, "total"},
		"duplicate":            {[]zfile{{name: "a", body: "x"}, {name: "a", body: "y"}}, lim, "twice"},
		"empty zip":            {nil, lim, "no files"},
		"only ignored":         {[]zfile{{name: ".DS_Store", body: "x"}}, lim, "no files"},
		"long path":            {[]zfile{{name: strings.Repeat("a", 965), body: "x"}}, lim, "long"},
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

// buildLyingZip64 writes a one entry zip whose central directory declares declared uncompressed
// bytes through a zip64 extra field while the entry really holds body. archive/zip's writer never
// emits that combination, so the 32 bit size field is patched afterwards to make the reader consult
// the extra field. A declared size above math.MaxInt64 is what makes a naive int64 conversion go
// negative and slip past the per-file limit.
func buildLyingZip64(t *testing.T, name, body string, declared uint64) *zip.Reader {
	t.Helper()
	var extra [12]byte
	binary.LittleEndian.PutUint16(extra[0:], 0x0001) // zip64 extended information field
	binary.LittleEndian.PutUint16(extra[2:], 8)      // one uint64 of payload: the uncompressed size
	binary.LittleEndian.PutUint64(extra[4:], declared)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Extra: extra[:]})
	require.NoError(t, err)
	_, err = w.Write([]byte(body))
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	raw := buf.Bytes()
	// The end of central directory record is the last 22 bytes when there is no archive comment, and
	// it holds the offset of the central directory. Offset 24 within a central directory header is
	// the 32 bit uncompressed size, which must be maxed out for the zip64 extra to be read.
	eocd := len(raw) - 22
	require.Equal(t, []byte("PK\x05\x06"), raw[eocd:eocd+4])
	cd := int(binary.LittleEndian.Uint32(raw[eocd+16:]))
	require.Equal(t, []byte("PK\x01\x02"), raw[cd:cd+4])
	binary.LittleEndian.PutUint32(raw[cd+24:], ^uint32(0))

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	require.Equal(t, declared, zr.File[0].UncompressedSize64, "the patched zip must declare the huge size")
	return zr
}

func TestInspectRejectsDeclaredSizeAboveMaxInt64(t *testing.T) {
	_, err := Inspect(buildLyingZip64(t, "big.bin", "x", 1<<63), lim)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "expected a ValidationError")
	require.Contains(t, ve.Msg, "exceeds the per-file limit")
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
	require.Contains(t, ve.Msg, "..")
}

func TestKeys(t *testing.T) {
	require.Equal(t, "sites/S/D/index.html", ObjectKey("S", "D", "index.html"))
	require.Equal(t, "sites/S/D/_dropshelf/manifest.json", ManifestKey("S", "D"))
	require.Equal(t, "sites/S/", SitePrefix("S"))
	require.Equal(t, "sites/S/D/", DeployPrefix("S", "D"))
}
