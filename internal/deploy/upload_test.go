package deploy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
)

func newUploader(t *testing.T) (*Uploader, blob.Store) {
	b, err := fs.New(t.TempDir())
	require.NoError(t, err)
	return &Uploader{Blob: b, Concurrency: 4, SpoolDir: t.TempDir()}, b
}

func TestUploadWritesObjectsAndManifest(t *testing.T) {
	u, b := newUploader(t)
	zr := buildZip(t, zfile{name: "site/index.html", body: "<h1>hi</h1>"}, zfile{name: "site/fonts/a.woff2", body: "wOF2"}, zfile{name: "site/data.bin", body: "\x00\x01\x02"})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)

	m, err := u.Upload(context.Background(), mustTree(t, zr), insp, "S1", "D1", lim)
	require.NoError(t, err)
	require.Equal(t, 1, m.Version)
	require.Equal(t, "D1", m.DeployID)
	require.Equal(t, 3, m.FileCount)
	require.Equal(t, int64(11+4+3), m.TotalBytes)
	require.Empty(t, m.Warnings)

	idx := m.Files["index.html"]
	sum := sha256.Sum256([]byte("<h1>hi</h1>"))
	require.Equal(t, hex.EncodeToString(sum[:]), idx.SHA256)
	require.Equal(t, "text/html; charset=utf-8", idx.ContentType)
	require.Equal(t, "font/woff2", m.Files["fonts/a.woff2"].ContentType)
	require.Equal(t, "application/octet-stream", m.Files["data.bin"].ContentType)

	o, err := b.Get(context.Background(), ObjectKey("S1", "D1", "index.html"), blob.GetOptions{})
	require.NoError(t, err)
	body, _ := io.ReadAll(o.Body)
	require.Equal(t, "<h1>hi</h1>", string(body))
	require.Equal(t, "text/html; charset=utf-8", o.ContentType)

	mo, err := b.Get(context.Background(), ManifestKey("S1", "D1"), blob.GetOptions{})
	require.NoError(t, err)
	var stored Manifest
	require.NoError(t, json.NewDecoder(mo.Body).Decode(&stored))
	require.Equal(t, m.Files, stored.Files)
}

func TestUploadWarnsWithoutIndex(t *testing.T) {
	u, _ := newUploader(t)
	zr := buildZip(t, zfile{name: "about.html", body: "x"})
	insp, _ := Inspect(zr, lim)
	m, err := u.Upload(context.Background(), mustTree(t, zr), insp, "S", "D", lim)
	require.NoError(t, err)
	require.Equal(t, []string{"No index.html at the site root"}, m.Warnings)
}

func TestInflateRejectsOverrun(t *testing.T) {
	var dst bytes.Buffer
	_, _, _, err := inflate(strings.NewReader("0123456789"), 5, 100, &dst)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve)
	require.Contains(t, ve.Msg, "declared")

	dst.Reset()
	_, _, _, err = inflate(strings.NewReader("0123456789"), 10, 8, &dst)
	require.ErrorAs(t, err, &ve)
	require.Contains(t, ve.Msg, "per-file")

	dst.Reset()
	n, sum, sniff, err := inflate(strings.NewReader("hello"), 5, 8, &dst)
	require.NoError(t, err)
	require.Equal(t, int64(5), n)
	require.Equal(t, "hello", dst.String())
	require.Equal(t, "hello", string(sniff))
	h := sha256.Sum256([]byte("hello"))
	require.Equal(t, hex.EncodeToString(h[:]), sum)
}

// A stream that stops short of its declared size is a mismatch in the other direction. The manifest
// records a size, so accepting a short entry would publish a file the uploader never sent.
func TestInflateRejectsShortStream(t *testing.T) {
	var dst bytes.Buffer
	_, _, _, err := inflate(strings.NewReader("abc"), 10, 100, &dst)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve)
	require.Contains(t, ve.Msg, "shorter than its declared size")
}

// The sniff window is capped, so a large entry is never held whole in memory to classify it.
func TestInflateSniffStopsAt512Bytes(t *testing.T) {
	body := strings.Repeat("a", 4096)
	var dst bytes.Buffer
	n, _, sniff, err := inflate(strings.NewReader(body), int64(len(body)), 1<<20, &dst)
	require.NoError(t, err)
	require.Equal(t, int64(len(body)), n)
	require.Len(t, sniff, 512)
}

// Every real deploy has files larger than the sniff window, so the whole path has to survive one:
// the hash covers all the bytes, the object holds all the bytes, and the type still comes from the
// extension rather than from the truncated sniff.
func TestUploadHandlesFilesLargerThanTheSniffWindow(t *testing.T) {
	u, b := newUploader(t)
	body := strings.Repeat("<p>x</p>", 5000) // 40000 bytes, well past both 512 and io.Copy's buffer
	zr := buildZip(t, zfile{name: "index.html", body: body})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)

	m, err := u.Upload(context.Background(), mustTree(t, zr), insp, "S", "D", lim)
	require.NoError(t, err)
	sum := sha256.Sum256([]byte(body))
	require.Equal(t, hex.EncodeToString(sum[:]), m.Files["index.html"].SHA256)
	require.Equal(t, int64(len(body)), m.Files["index.html"].Size)
	require.Equal(t, "text/html; charset=utf-8", m.Files["index.html"].ContentType)

	o, err := b.Get(context.Background(), ObjectKey("S", "D", "index.html"), blob.GetOptions{})
	require.NoError(t, err)
	stored, err := io.ReadAll(o.Body)
	require.NoError(t, err)
	require.Equal(t, body, string(stored))
}

func TestContentTypeFor(t *testing.T) {
	require.Equal(t, "text/html; charset=utf-8", ContentTypeFor("a/b.html", nil))
	require.Equal(t, "text/javascript; charset=utf-8", ContentTypeFor("x.mjs", nil))
	require.Equal(t, "application/manifest+json", ContentTypeFor("site.webmanifest", nil))
	require.Equal(t, "application/json", ContentTypeFor("app.js.map", nil))
	require.Equal(t, "video/webm", ContentTypeFor("clip.webm", nil))
	require.Equal(t, "text/markdown; charset=utf-8", ContentTypeFor("README.md", nil))
	require.Equal(t, "text/html; charset=utf-8", ContentTypeFor("mystery", []byte("<!doctype html><html>")))
	require.Equal(t, "application/octet-stream", ContentTypeFor("mystery", []byte{0, 1, 2, 3}))
}

func TestDeleteDeployObjects(t *testing.T) {
	u, b := newUploader(t)
	zr := buildZip(t, zfile{name: "index.html", body: "x"}, zfile{name: "a.txt", body: "y"})
	insp, _ := Inspect(zr, lim)
	_, err := u.Upload(context.Background(), mustTree(t, zr), insp, "S", "D", lim)
	require.NoError(t, err)
	require.NoError(t, DeleteDeployObjects(context.Background(), b, "S", "D"))
	var n int
	require.NoError(t, b.List(context.Background(), DeployPrefix("S", "D"), func(blob.Info) error { n++; return nil }))
	require.Equal(t, 0, n, "files and manifest are gone")
}

func TestDeleteDropObjectsRemovesEveryDeploy(t *testing.T) {
	u, b := newUploader(t)
	for _, id := range []string{"D1", "D2"} {
		zr := buildZip(t, zfile{name: "index.html", body: "x"})
		insp, _ := Inspect(zr, lim)
		_, err := u.Upload(context.Background(), mustTree(t, zr), insp, "S", id, lim)
		require.NoError(t, err)
	}
	require.NoError(t, DeleteDropObjects(context.Background(), b, "S"))
	var n int
	require.NoError(t, b.List(context.Background(), DropPrefix("S"), func(blob.Info) error { n++; return nil }))
	require.Equal(t, 0, n)
}

// buildShrunkZip writes a real archive and then patches one entry's central directory uncompressed
// size down, so its bytes on the wire expand past what the directory claims. That is the shape of a
// zip bomb: Inspect can only read the claim, and the inflater is what meets the truth.
func buildShrunkZip(t *testing.T, shrink map[int]uint32, files ...zfile) *zip.Reader {
	t.Helper()
	raw := buildZipBytes(t, files...)
	// The end of central directory record is the last 22 bytes when there is no archive comment and
	// holds the directory's offset. Offset 24 inside a central directory header is the 32 bit
	// uncompressed size, and headers are variable length, so each one's name, extra and comment
	// lengths locate the next.
	eocd := len(raw) - 22
	require.Equal(t, []byte("PK\x05\x06"), raw[eocd:eocd+4])
	off := int(binary.LittleEndian.Uint32(raw[eocd+16:]))
	for i := range files {
		require.Equal(t, []byte("PK\x01\x02"), raw[off:off+4])
		if size, ok := shrink[i]; ok {
			binary.LittleEndian.PutUint32(raw[off+24:], size)
		}
		off += 46 + int(binary.LittleEndian.Uint16(raw[off+28:])) + // name
			int(binary.LittleEndian.Uint16(raw[off+30:])) + // extra
			int(binary.LittleEndian.Uint16(raw[off+32:])) // comment
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	for i, size := range shrink {
		require.Equal(t, uint64(size), zr.File[i].UncompressedSize64, "the patched entry must declare the small size")
	}
	return zr
}

// The declared size is a claim, not a fact. An entry whose stream keeps going past it fails the
// deploy, the failure names the entry, and no manifest is written for a deploy that never completed.
// The entries that already succeeded are left behind for Task 18 to clean up.
func TestUploadRejectsEntryLongerThanItsDeclaredSize(t *testing.T) {
	u, b := newUploader(t)
	u.Concurrency = 1 // so the sound entry is certain to have been uploaded before the bomb fails
	zr := buildShrunkZip(t, map[int]uint32{1: 8},
		zfile{name: "index.html", body: "ok"},
		zfile{name: "bomb.bin", body: strings.Repeat("A", 4096)})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err, "the central directory alone looks harmless")
	require.Equal(t, int64(8), insp.Entries[1].DeclaredSize)

	// archive/zip's own checksumReader refuses to hand out a byte past UncompressedSize64 and returns
	// ErrFormat, so on this path that error arrives before inflate's counter can call the overrun. The
	// counter still matters: it is what holds if that behaviour ever changes, and it is what bounds a
	// Store entry, whose reader is not length checked the same way. Either way the archive is the
	// client's, so the deploy fails with a 422 whose message names the entry.
	_, err = u.Upload(context.Background(), mustTree(t, zr), insp, "S", "D", lim)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "a bad archive is the uploader's fault, not the server's")
	require.Contains(t, err.Error(), "bomb.bin", "the failure must name the entry")

	_, err = b.Head(context.Background(), ManifestKey("S", "D"))
	require.ErrorIs(t, err, blob.ErrNotFound, "a manifest only ever describes a complete deploy")
	_, err = b.Head(context.Background(), ObjectKey("S", "D", "bomb.bin"))
	require.ErrorIs(t, err, blob.ErrNotFound, "an entry that failed to inflate is never uploaded")

	info, err := b.Head(context.Background(), ObjectKey("S", "D", "index.html"))
	require.NoError(t, err, "the entries uploaded before the failure stay behind for the caller to clean up")
	require.Equal(t, int64(2), info.Size)
}

// A cancelled context stops the upload rather than inflating every entry to completion. The
// filesystem driver's Put ignores ctx, so the check has to be the uploader's own.
func TestUploadHonoursContextCancellation(t *testing.T) {
	u, _ := newUploader(t)
	zr := buildZip(t, zfile{name: "index.html", body: "x"}, zfile{name: "a.txt", body: "y"})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = u.Upload(ctx, mustTree(t, zr), insp, "S", "D", lim)
	require.Error(t, err)
	require.True(t, errors.Is(err, context.Canceled), "got %v", err)
}

// QuotaBytes is the running total's bound for one upload, the owner's remaining storage quota at
// admission. The service never hands it a budget smaller than the declared total, and inflate stops
// every entry at its declared size, so through the service it cannot fire; this drives it directly,
// with a budget under the declared total, so the belt is known to hold on its own. The message is
// the quota's rather than the instance's limit, and no manifest is written.
func TestUploadStopsAtTheQuotaBudget(t *testing.T) {
	u, b := newUploader(t)
	u.Concurrency = 1
	zr := buildZip(t, zfile{name: "index.html", body: strings.Repeat("a", 60)}, zfile{name: "b.html", body: strings.Repeat("b", 60)})
	insp, err := Inspect(zr, lim)
	require.NoError(t, err)
	require.Equal(t, int64(120), insp.TotalDeclared)

	limits := lim
	limits.QuotaBytes = 100
	_, err = u.Upload(context.Background(), mustTree(t, zr), insp, "S", "D", limits)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve)
	require.Equal(t, "uncompressed total exceeded your storage quota with 100 bytes left during upload", ve.Msg)
	_, err = b.Head(context.Background(), ManifestKey("S", "D"))
	require.ErrorIs(t, err, blob.ErrNotFound, "a manifest only ever describes a complete deploy")

	// Zero is no bound, and a budget the total fits in is no bound either.
	for _, budget := range []int64{0, 120} {
		limits.QuotaBytes = budget
		m, err := u.Upload(context.Background(), mustTree(t, zr), insp, "S", "D", limits)
		require.NoError(t, err)
		require.Equal(t, int64(120), m.TotalBytes)
	}
}
