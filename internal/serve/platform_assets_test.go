package serve

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/limits"
	"github.com/dropshelf/dropshelf/internal/store"
)

// withAssets turns file uploads on for a fixture that already has the platform, with small defaults a
// test can reach: 1000 bytes a file, 5000 a drop, ten file writes a minute.
func (f *fixture) withAssets() *fixture {
	f.t.Helper()
	f.plat.Cfg.AssetsEnabled = true
	f.plat.Cfg.Defaults = limits.Defaults{MaxAssetSize: 1000, MaxAssetBytes: 5000, MaxDocBytes: f.plat.Cfg.Limits.MaxBytesPerDrop}
	f.plat.Cfg.AssetWritesPerMinutePerMember = 10
	f.plat.resetAssetLimiter()
	return f
}

// setDropLimits registers, for the rest of the test, a drop resolver that gives the fixture's drop the
// limits l names and every other drop the instance's.
func (f *fixture) setDropLimits(t *testing.T, l store.DropLimits) {
	t.Helper()
	drop := f.drop.ID
	limits.RegisterDrop(func(_ context.Context, _ store.Store, dropID string, d limits.Defaults) (limits.Effective, error) {
		e := limits.Effective(d)
		if dropID != drop {
			return e, nil
		}
		if l.MaxAssetSize != nil {
			e.MaxAssetSize = *l.MaxAssetSize
		}
		if l.MaxAssetBytes != nil {
			e.MaxAssetBytes = *l.MaxAssetBytes
		}
		if l.MaxDocBytes != nil {
			e.MaxDocBytes = *l.MaxDocBytes
		}
		return e, nil
	})
	t.Cleanup(func() { limits.RegisterDrop(nil) })
}

func ptr64(n int64) *int64 { return &n }

func TestLimitsRouteAnswersTheDropsEffectiveLimits(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.setDropLimits(t, store.DropLimits{MaxAssetSize: ptr64(250)})

	rr := f.platform("GET", "lunch", "/_dropshelf/limits", "BOB", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var out struct {
		DB     struct{ MaxBytes, UsedBytes int64 }
		Assets struct{ MaxFileBytes, MaxBytes, UsedBytes int64 }
	}
	decodeJSON(t, rr.Body.Bytes(), &out)
	require.Equal(t, int64(250), out.Assets.MaxFileBytes, "the resolver's answer for this drop")
	require.Equal(t, int64(5000), out.Assets.MaxBytes, "the default where there is none")
	require.Zero(t, out.Assets.UsedBytes)
	require.Equal(t, int64(64<<20), out.DB.MaxBytes)

	f.plat.Cfg.AssetsEnabled = false
	rr = f.platform("GET", "lunch", "/_dropshelf/limits", "BOB", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	require.NotContains(t, rr.Body.String(), "assets", "a capability that is off is not described")
}

func TestDatabaseWritesHonourTheDropsDocOverride(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.platform("POST", "lunch", "/_dropshelf/db/votes", "BOB", `{"place":"a fairly long place name for the cap"}`, nil)
	require.Equal(t, http.StatusCreated, rr.Code, "room under the instance default")
	f.setDropLimits(t, store.DropLimits{MaxDocBytes: ptr64(60)})
	rr = f.platform("POST", "lunch", "/_dropshelf/db/votes", "BOB", `{"place":"a fairly long place name for the cap"}`, nil)
	require.Equal(t, http.StatusInsufficientStorage, rr.Code, "the drop's own byte cap decides")
	require.Contains(t, rr.Body.String(), "bytes")
}

func TestLoweringTheCapBelowUsage(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	require.NoError(t, f.st.Assets().Reserve(ctx, &store.Asset{DropID: f.drop.ID, ID: "01HZZZZZZZZZZZZZZZZZZZZZZZ", Name: "a", ContentType: "image/png",
		Size: 50, Status: store.AssetPending, CreatedBy: "BOB", CreatedAt: f.now}, 5000))
	require.NoError(t, f.st.Assets().MarkReady(ctx, f.drop.ID, "01HZZZZZZZZZZZZZZZZZZZZZZZ", "ab"))
	f.setDropLimits(t, store.DropLimits{MaxAssetBytes: ptr64(10)})
	rr := f.platform("GET", "lunch", "/_dropshelf/limits", "BOB", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	var out struct {
		Assets struct{ MaxBytes, UsedBytes int64 }
	}
	decodeJSON(t, rr.Body.Bytes(), &out)
	require.Equal(t, int64(10), out.Assets.MaxBytes)
	require.Equal(t, int64(50), out.Assets.UsedBytes, "usage over a lowered cap is reported as it is")
}

// uploadReq is a same-origin upload of body to the drop, as the client module sends it: the file as
// the body, its type, and its percent-encoded name in X-Dropshelf-Filename.
func (f *fixture) uploadReq(slug, user, name, contentType string, body io.Reader, length int64) *http.Request {
	r := f.platformRequest("POST", slug, "/_dropshelf/assets", user, "", nil)
	r.Body = io.NopCloser(body)
	r.ContentLength = length
	r.Header.Set("Content-Type", contentType)
	if name != "" {
		r.Header.Set("X-Dropshelf-Filename", url.PathEscape(name))
	}
	return r
}

func (f *fixture) uploadFile(t *testing.T, user, name, contentType string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	return f.serve(f.uploadReq("lunch", user, name, contentType, bytes.NewReader(body), int64(len(body))))
}

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 40)...)

func TestUploadStoresTheFileAndAnswersItsURL(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.uploadFile(t, "BOB", "shot.png", "image/png", pngBytes)
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	var out map[string]any
	decodeJSON(t, rr.Body.Bytes(), &out)
	id := out["id"].(string)
	require.Equal(t, "/_dropshelf/assets/"+id, out["url"])
	require.Equal(t, "shot.png", out["name"])
	require.Equal(t, "image/png", out["type"])
	require.Equal(t, json.Number(strconv.Itoa(len(pngBytes))), out["size"])
	require.Equal(t, "BOB", out["createdBy"])

	obj, err := f.blob.Get(ctx, deploy.AssetKey(f.drop.ID, id), blob.GetOptions{})
	require.NoError(t, err)
	got, err := io.ReadAll(obj.Body)
	require.NoError(t, err)
	require.NoError(t, obj.Body.Close())
	require.Equal(t, pngBytes, got)
	row, err := f.st.Assets().Get(ctx, f.drop.ID, id)
	require.NoError(t, err)
	require.Equal(t, store.AssetReady, row.Status)
	sum := sha256.Sum256(pngBytes)
	require.Equal(t, hex.EncodeToString(sum[:]), row.SHA256)
	used, err := f.st.Assets().Usage(ctx, f.drop.ID)
	require.NoError(t, err)
	require.Equal(t, int64(len(pngBytes)), used)
}

func TestUploadRefusals(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})

	r := f.uploadReq("lunch", "BOB", "x", "image/png", bytes.NewReader(pngBytes), -1)
	r.TransferEncoding = []string{"chunked"}
	require.Equal(t, http.StatusLengthRequired, f.serve(r).Code, "no Content-Length")

	r = f.uploadReq("lunch", "BOB", "x", "image/png", failingReader{t}, 1001)
	require.Equal(t, http.StatusRequestEntityTooLarge, f.serve(r).Code, "over the per-file cap, refused before the body is read")

	rr := f.uploadFile(t, "BOB", "x", "image/png", pngBytes)
	require.Equal(t, http.StatusCreated, rr.Code)
	f.setDropLimits(t, store.DropLimits{MaxAssetBytes: ptr64(int64(len(pngBytes)) + 10)})
	rr = f.uploadFile(t, "BOB", "x", "image/png", pngBytes)
	require.Equal(t, http.StatusInsufficientStorage, rr.Code, "the drop is full")
	require.Contains(t, rr.Body.String(), "This drop's assets use")
	require.Contains(t, rr.Body.String(), strconv.Itoa(len(pngBytes))+" of "+strconv.Itoa(len(pngBytes)+10)+" bytes", "the cap and the usage are named")
	f.setDropLimits(t, store.DropLimits{})

	r = f.uploadReq("lunch", "BOB", "x", "image/png", bytes.NewReader(pngBytes), int64(len(pngBytes)))
	r.Header.Set("Origin", "https://other.drop.example.com")
	require.Equal(t, http.StatusForbidden, f.serve(r).Code, "another drop's page")

	r = f.platformRequest("POST", "lunch", "/_dropshelf/db/votes", "BOB", "", nil)
	r.Body = io.NopCloser(strings.NewReader("x=1"))
	r.Header.Set("Content-Type", "text/plain")
	require.Equal(t, http.StatusUnsupportedMediaType, f.serve(r).Code, "the body exemption is for /_dropshelf/assets alone")

	f.plat.Cfg.AssetsEnabled = false
	rr = f.uploadFile(t, "BOB", "x", "image/png", pngBytes)
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Contains(t, rr.Body.String(), "this instance does not enable uploaded assets")
	f.plat.Cfg.AssetsEnabled = true

	f.plat.Cfg.AssetWritesPerMinutePerMember = 1
	f.plat.resetAssetLimiter()
	require.Equal(t, http.StatusCreated, f.uploadFile(t, "ADMIN", "x", "image/png", pngBytes).Code)
	rr = f.uploadFile(t, "ADMIN", "x", "image/png", pngBytes)
	require.Equal(t, http.StatusTooManyRequests, rr.Code)
	require.NotEmpty(t, rr.Header().Get("Retry-After"))
}

func TestTheSniffDemotesHTMLDeclaredAsAnImage(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.uploadFile(t, "BOB", "evil.png", "image/png", []byte("<!doctype html><script>alert(1)</script>"))
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	var out map[string]any
	decodeJSON(t, rr.Body.Bytes(), &out)
	require.Equal(t, "application/octet-stream", out["type"])
}

// TestAnAbandonedUploadReleasesItsReservation: a body that ends before its Content-Length leaves no
// row, no object and no reserved bytes, and the room is there for the next upload.
func TestAnAbandonedUploadReleasesItsReservation(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.setDropLimits(t, store.DropLimits{MaxAssetBytes: ptr64(1000)})
	r := f.uploadReq("lunch", "BOB", "half", "application/octet-stream", io.MultiReader(bytes.NewReader(make([]byte, 400)), errReader{io.ErrUnexpectedEOF}), 1000)
	rr := f.serve(r)
	require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	used, err := f.st.Assets().Usage(ctx, f.drop.ID)
	require.NoError(t, err)
	require.Zero(t, used)
	page, err := f.st.Assets().List(ctx, f.drop.ID, store.AssetQuery{Limit: 10})
	require.NoError(t, err)
	require.Empty(t, page.Items)
	var left []string
	require.NoError(t, f.blob.List(ctx, deploy.DropPrefix(f.drop.ID)+"_assets/", func(i blob.Info) error { left = append(left, i.Key); return nil }))
	require.Empty(t, left, "nothing written under the drop's files")
	require.Equal(t, http.StatusCreated, f.uploadFile(t, "BOB", "full", "application/octet-stream", make([]byte, 1000)).Code, "the room is there again")
}

func TestStoredType(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n0000000000000000")
	for _, tc := range []struct {
		declared string
		head     []byte
		want     string
	}{
		{"image/png", png, "image/png"},
		{"image/png", []byte("<html><body>x"), "application/octet-stream"},
		{"image/jpeg", png, "application/octet-stream"},
		{"image/avif", []byte("\x00\x00\x00\x1cftypavif"), "image/avif"},
		{"video/mp4", []byte("\x00\x00\x00\x18ftypmp42"), "video/mp4"},
		{"audio/ogg", []byte("OggS\x00"), "audio/ogg"},
		{"image/svg+xml", []byte("<svg"), "image/svg+xml"},
		{"application/pdf", []byte("%PDF-1.7"), "application/pdf"},
		{"", []byte("hello"), "application/octet-stream"},
		{"not a type", []byte("x"), "application/octet-stream"},
		{"IMAGE/PNG; charset=x", png, "image/png"},
		// Audio and video share their containers, and the sniffer names each by its video type.
		{"audio/webm;codecs=opus", []byte("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01"), "audio/webm"},
		{"audio/mp4", []byte("\x00\x00\x00\x18ftypmp42"), "audio/mp4"},
		// An image type the sniffer knows has to be what it says; only formats it does not know keep
		// their declaration on a sniff of unknown binary.
		{"image/png", []byte("\x00\x00<html><script>"), "application/octet-stream"},
		{"image/gif", []byte("\x00\x01\x02"), "application/octet-stream"},
	} {
		require.Equal(t, tc.want, storedType(tc.declared, tc.head), "%q", tc.declared)
	}
}

func TestSanitizeName(t *testing.T) {
	for in, want := range map[string]string{
		"shot.png":                       "shot.png",
		"../../evil.html":                "evil.html",
		`C:\Users\me\report.pdf`:         "report.pdf",
		".hidden":                        "hidden",
		"a\x00b\nc.txt":                  "abc.txt",
		"":                               "file",
		"...":                            "file",
		strings.Repeat("é", 200):         strings.Repeat("é", 127),
		"rapport%20final.pdf":            "rapport final.pdf",
		"evil\u202egpj.exe":              "evilgpj.exe",
		"a\u200bb\u2028c.txt":            "abc.txt",
		"\u2066x\u2069\u200ey\ufeff.txt": "xy.txt",
		// Joiners are spelling: Persian needs the ZWNJ, emoji sequences the ZWJ.
		"نامه\u200cها.pdf": "نامه\u200cها.pdf",
		"👩\u200d💻.png":     "👩\u200d💻.png",
		". .bashrc":        "bashrc",
	} {
		require.Equal(t, want, sanitizeName(in), "%q", in)
	}
}

type failingReader struct{ t *testing.T }

func (r failingReader) Read([]byte) (int, error) {
	r.t.Error("the body was read")
	return 0, io.EOF
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// uploaded uploads body and answers the new file's id.
func (f *fixture) uploaded(t *testing.T, user, name, contentType string, body []byte) string {
	t.Helper()
	rr := f.uploadFile(t, user, name, contentType, body)
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	var out map[string]any
	decodeJSON(t, rr.Body.Bytes(), &out)
	return out["id"].(string)
}

const fileCSPWant = "sandbox; default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'"

func TestServingHeaders(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	for _, tc := range []struct {
		declared string
		body     []byte
		inline   bool
	}{
		{"image/png", pngBytes, true},
		{"image/webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), true},
		{"audio/mpeg", []byte("ID3\x03\x00\x00\x00"), true},
		{"video/mp4", []byte("\x00\x00\x00\x18ftypmp42"), true},
		{"image/svg+xml", []byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>"), false},
		{"text/html", []byte("<h1>hi</h1>"), false},
		{"application/pdf", []byte("%PDF-1.7"), false},
		{"application/zip", []byte("PK\x03\x04"), false},
	} {
		id := f.uploaded(t, "BOB", "file name.bin", tc.declared, tc.body)
		rr := f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", nil)
		require.Equal(t, http.StatusOK, rr.Code, tc.declared)
		h := rr.Header()
		require.Equal(t, tc.declared, h.Get("Content-Type"), tc.declared)
		require.Equal(t, "nosniff", h.Get("X-Content-Type-Options"), tc.declared)
		require.Equal(t, fileCSPWant, h.Get("Content-Security-Policy"), tc.declared)
		require.Equal(t, "private, no-cache", h.Get("Cache-Control"), tc.declared)
		sum := sha256.Sum256(tc.body)
		require.Equal(t, `"`+hex.EncodeToString(sum[:])+`"`, h.Get("ETag"), tc.declared)
		if tc.inline {
			require.Equal(t, "inline", h.Get("Content-Disposition"), tc.declared)
		} else {
			require.Equal(t, `attachment; filename="file name.bin"; filename*=UTF-8''file%20name.bin`, h.Get("Content-Disposition"), tc.declared)
		}
		require.Equal(t, tc.body, rr.Body.Bytes(), tc.declared)

		rr = f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", map[string]string{"If-None-Match": h.Get("ETag")})
		require.Equal(t, http.StatusNotModified, rr.Code, tc.declared)
		require.Empty(t, rr.Body.Bytes())
	}
	id := f.uploaded(t, "BOB", "r.bin", "application/octet-stream", []byte("0123456789"))
	rr := f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", map[string]string{"Range": "bytes=2-4"})
	require.Equal(t, http.StatusPartialContent, rr.Code)
	require.Equal(t, "234", rr.Body.String())

	require.Equal(t, http.StatusNotFound, f.platform("GET", "lunch", "/_dropshelf/assets/01HZZZZZZZZZZZZZZZZZZZZZZZ", "ALICE", "", nil).Code)
	require.NoError(t, f.st.Assets().Reserve(context.Background(), &store.Asset{DropID: f.drop.ID, ID: "01HPENDINGPENDINGPENDINGPE", Name: "p", ContentType: "image/png",
		Size: 1, CreatedBy: "BOB", CreatedAt: f.now}, 1<<30))
	require.Equal(t, http.StatusNotFound, f.platform("GET", "lunch", "/_dropshelf/assets/01HPENDINGPENDINGPENDINGPE", "ALICE", "", nil).Code, "a pending file is not there yet")
}

func TestFilenamesAreHarmless(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	for name, want := range map[string]string{
		// A plain ASCII filename beside filename*, for clients that read only the first.
		"../../evil.html":       `attachment; filename="evil.html"; filename*=UTF-8''evil.html`,
		`"; filename=x.exe`:     `attachment; filename="_; filename=x.exe"; filename*=UTF-8''%22%3B%20filename%3Dx.exe`,
		"line\r\nSet-Cookie: x": `attachment; filename="lineSet-Cookie: x"; filename*=UTF-8''lineSet-Cookie%3A%20x`,
		"résumé.pdf":            `attachment; filename="r_sum_.pdf"; filename*=UTF-8''r%C3%A9sum%C3%A9.pdf`,
		`back\slash.txt`:        `attachment; filename="slash.txt"; filename*=UTF-8''slash.txt`,
	} {
		id := f.uploaded(t, "BOB", name, "application/pdf", []byte("%PDF-1.7"))
		rr := f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", nil)
		require.Equal(t, want, rr.Header().Get("Content-Disposition"), name)
	}
}

// TestRevokedAccessStopsFilesAtOnce: a revalidation is a request like any other, so a visitor who has
// lost sight of the drop gets a 404, not a 304, on their next load.
func TestRevokedAccessStopsFilesAtOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.setVisibility(t, "lunch", store.VisibilityRestricted)
	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "bob@example.com", AddedBy: "U", AddedAt: f.now}))
	id := f.uploaded(t, "BOB", "a.png", "image/png", pngBytes)
	rr := f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "BOB", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	etag := rr.Header().Get("ETag")
	require.NoError(t, f.st.Grants().Remove(ctx, f.drop.ID, "bob@example.com"))
	rr = f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "BOB", "", map[string]string{"If-None-Match": etag})
	require.Equal(t, http.StatusNotFound, rr.Code)
}

func TestListAndInfo(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	first := f.uploaded(t, "BOB", "1.png", "image/png", pngBytes)
	f.now = f.now.Add(time.Second)
	second := f.uploaded(t, "ALICE", "2.png", "image/png", pngBytes)
	f.now = f.now.Add(time.Second)
	third := f.uploaded(t, "BOB", "3.png", "image/png", pngBytes)
	require.NoError(t, f.st.Assets().Reserve(context.Background(), &store.Asset{DropID: f.drop.ID, ID: "01HPENDINGPENDINGPENDINGPE", Name: "p", ContentType: "image/png",
		Size: 1, CreatedBy: "BOB", CreatedAt: f.now.Add(time.Hour)}, 1<<30))

	type page struct {
		Items []map[string]any
		Next  *string
	}
	var p page
	rr := f.platform("GET", "lunch", "/_dropshelf/assets", "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	decodeJSON(t, rr.Body.Bytes(), &p)
	require.Len(t, p.Items, 3, "the pending one is not listed")
	require.Equal(t, []any{third, second, first}, []any{p.Items[0]["id"], p.Items[1]["id"], p.Items[2]["id"]}, "newest first")
	require.Nil(t, p.Next)

	rr = f.platform("GET", "lunch", "/_dropshelf/assets?createdBy=BOB&limit=1", "ALICE", "", nil)
	p = page{}
	decodeJSON(t, rr.Body.Bytes(), &p)
	require.Len(t, p.Items, 1)
	require.Equal(t, third, p.Items[0]["id"])
	require.NotNil(t, p.Next)
	rr = f.platform("GET", "lunch", "/_dropshelf/assets?createdBy=BOB&limit=1&after="+url.QueryEscape(*p.Next), "ALICE", "", nil)
	p = page{}
	decodeJSON(t, rr.Body.Bytes(), &p)
	require.Equal(t, first, p.Items[0]["id"])

	require.Equal(t, http.StatusBadRequest, f.platform("GET", "lunch", "/_dropshelf/assets?limit=101", "ALICE", "", nil).Code)
	require.Equal(t, http.StatusBadRequest, f.platform("GET", "lunch", "/_dropshelf/assets?after=nonsense", "ALICE", "", nil).Code)

	rr = f.platform("GET", "lunch", "/_dropshelf/assets/"+second+"/info", "BOB", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	var info map[string]any
	decodeJSON(t, rr.Body.Bytes(), &info)
	require.Equal(t, "2.png", info["name"])
	require.Equal(t, "ALICE", info["createdBy"])
	require.Equal(t, "/_dropshelf/assets/"+second, info["url"])
}

func TestDeletePermissions(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "ED", Email: "ed@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "ed@example.com", Role: store.RoleEditor, AddedBy: "U", AddedAt: f.now}))
	used := func() int64 {
		n, err := f.st.Assets().Usage(ctx, f.drop.ID)
		require.NoError(t, err)
		return n
	}

	mine := f.uploaded(t, "BOB", "m.png", "image/png", pngBytes)
	require.Equal(t, http.StatusForbidden, f.platform("DELETE", "lunch", "/_dropshelf/assets/"+mine, "ALICE", "", nil).Code, "another member")
	require.Equal(t, http.StatusNoContent, f.platform("DELETE", "lunch", "/_dropshelf/assets/"+mine, "BOB", "", nil).Code, "the uploader")
	require.Zero(t, used())
	_, err := f.blob.Head(ctx, deploy.AssetKey(f.drop.ID, mine))
	require.ErrorIs(t, err, blob.ErrNotFound, "the object is gone")

	for _, who := range []string{"ED", "U", "ADMIN"} {
		id := f.uploaded(t, "BOB", "x.png", "image/png", pngBytes)
		require.Equal(t, http.StatusNoContent, f.platform("DELETE", "lunch", "/_dropshelf/assets/"+id, who, "", nil).Code, who)
		require.Zero(t, used(), who)
	}
}

// staleGet answers every Get with the row as it was first read, as a delete racing another would.
type staleGet struct {
	store.Store
	row *store.Asset
}

func (s staleGet) Assets() store.AssetRepo { return staleAssets{s.Store.Assets(), s.row} }

type staleAssets struct {
	store.AssetRepo
	row *store.Asset
}

func (s staleAssets) Get(context.Context, string, string) (*store.Asset, error) {
	cp := *s.row
	return &cp, nil
}

// TestDeleteTwiceFreesOnce: the second of two racing deletes reads the row before the first released
// it, and still frees nothing and answers 404.
func TestDeleteTwiceFreesOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.uploaded(t, "BOB", "keep.png", "image/png", pngBytes)
	id := f.uploaded(t, "BOB", "x.png", "image/png", pngBytes)
	row, err := f.st.Assets().Get(ctx, f.drop.ID, id)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, f.platform("DELETE", "lunch", "/_dropshelf/assets/"+id, "BOB", "", nil).Code)
	f.plat.Store = staleGet{f.plat.Store, row}
	require.Equal(t, http.StatusNotFound, f.platform("DELETE", "lunch", "/_dropshelf/assets/"+id, "BOB", "", nil).Code)
	n, err := f.st.Assets().Usage(ctx, f.drop.ID)
	require.NoError(t, err)
	require.Equal(t, int64(len(pngBytes)), n, "freed once: what is left is the other file")
}

type deleteFails struct{ blob.Store }

func (deleteFails) Delete(context.Context, []string) error { return errors.New("bucket down") }

type releaseFails struct{ store.Store }

func (s releaseFails) Assets() store.AssetRepo { return releaseFailsFiles{s.Store.Assets()} }

type releaseFailsFiles struct{ store.AssetRepo }

func (releaseFailsFiles) Release(context.Context, string, string) error {
	return errors.New("database down")
}

// TestADeleteThatFailsHalfwayLeavesNoBrokenFile: the row and its bytes go first, then the object, as
// abandon and the reaper do. A failed release leaves the file whole; a failed object delete leaves
// only an object nothing points at, which the drop's purge removes.
func TestADeleteThatFailsHalfwayLeavesNoBrokenFile(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	id := f.uploaded(t, "BOB", "x.png", "image/png", pngBytes)

	realStore := f.plat.Store
	f.plat.Store = releaseFails{realStore}
	require.GreaterOrEqual(t, f.platform("DELETE", "lunch", "/_dropshelf/assets/"+id, "BOB", "", nil).Code, 500)
	f.plat.Store = realStore
	f.plat.OpenFile = nil // straight to the bucket, past any copy the disk cache holds
	rr := f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, pngBytes, rr.Body.Bytes(), "the file is whole")

	realBlob := f.plat.Blob
	f.plat.Blob = deleteFails{realBlob}
	require.Equal(t, http.StatusNoContent, f.platform("DELETE", "lunch", "/_dropshelf/assets/"+id, "BOB", "", nil).Code)
	f.plat.Blob = realBlob
	require.Equal(t, http.StatusNotFound, f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", nil).Code)
	n, err := f.st.Assets().Usage(ctx, f.drop.ID)
	require.NoError(t, err)
	require.Zero(t, n)
}

// TestAFileThatCannotBeReadIsNotSavedAsTheFile: the problem detail of a failed read goes out without
// the file's disposition, so a browser does not save it under the file's name.
func TestAFileThatCannotBeReadIsNotSavedAsTheFile(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	id := f.uploaded(t, "BOB", "b.pdf", "application/pdf", []byte("%PDF-1.7"))
	f.plat.OpenFile = func(context.Context, string, int64, string) (io.ReadSeekCloser, error) {
		return nil, errors.New("bucket down")
	}
	rr := f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", nil)
	require.Equal(t, http.StatusServiceUnavailable, rr.Code)
	require.Empty(t, rr.Header().Get("Content-Disposition"))
	require.Empty(t, rr.Header().Get("ETag"))
	require.Equal(t, fileCSPWant, rr.Header().Get("Content-Security-Policy"))
}

// TestFilesComeThroughTheDiskCache: a second load and a revalidation read nothing from the bucket.
func TestFilesComeThroughTheDiskCache(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	id := f.uploaded(t, "BOB", "a.png", "image/png", pngBytes)
	rr := f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	gets := f.blob.gets.Load()
	rr = f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", nil)
	require.Equal(t, pngBytes, rr.Body.Bytes())
	require.Equal(t, http.StatusNotModified, f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", map[string]string{"If-None-Match": rr.Header().Get("ETag")}).Code)
	require.Equal(t, gets, f.blob.gets.Load(), "served from the disk cache")
}

// TestAFileLinkOpensFromAnotherSite: a link to a file followed from a chat or an email is a top-level
// navigation, which the cross-site check lets through for the file's bytes alone.
func TestAFileLinkOpensFromAnotherSite(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	id := f.uploaded(t, "BOB", "a.png", "image/png", pngBytes)
	nav := map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}
	rr := f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", nav)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, fileCSPWant, rr.Header().Get("Content-Security-Policy"))
	require.Equal(t, http.StatusForbidden, f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "",
		map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors"}).Code, "a cross-site fetch")
	require.Equal(t, http.StatusForbidden, f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "",
		map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}).Code, "another drop framing the file")
	require.Equal(t, http.StatusForbidden, f.platform("GET", "lunch", "/_dropshelf/assets/"+id+"/info", "ALICE", "", nav).Code, "the info route")
	require.Equal(t, http.StatusForbidden, f.platform("GET", "lunch", "/_dropshelf/assets", "ALICE", "", nav).Code, "the listing")
	require.Equal(t, http.StatusForbidden, f.platform("DELETE", "lunch", "/_dropshelf/assets/"+id, "BOB", "", nav).Code, "a delete")
}

// gate is a body that blocks at its first read until opened, and says when that read began.
type gate struct {
	started chan struct{}
	open    chan struct{}
	r       io.Reader
	once    sync.Once
}

func newGate(body []byte) *gate {
	return &gate{started: make(chan struct{}), open: make(chan struct{}), r: bytes.NewReader(body)}
}

func (g *gate) Read(b []byte) (int, error) {
	g.once.Do(func() { close(g.started) })
	<-g.open
	return g.r.Read(b)
}

// TestUploadsInFlightAreBounded: a member holds at most two uploads open at once, so a slow body
// cannot hold the drop's whole reservation, and the replica holds at most its slots, so concurrent
// bodies cannot exhaust its memory or its spool.
func TestUploadsInFlightAreBounded(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	var gates []*gate
	codes := make(chan int, 5)
	hold := func(user string) {
		g := newGate(pngBytes)
		gates = append(gates, g)
		go func() { codes <- f.serve(f.uploadReq("lunch", user, "x", "image/png", g, int64(len(pngBytes)))).Code }()
		<-g.started
	}
	hold("BOB")
	hold("BOB")
	rr := f.uploadFile(t, "BOB", "x", "image/png", pngBytes)
	require.Equal(t, http.StatusTooManyRequests, rr.Code, "a third upload from the same member")
	require.NotEmpty(t, rr.Header().Get("Retry-After"))
	require.Equal(t, http.StatusCreated, f.uploadFile(t, "ALICE", "x", "image/png", pngBytes).Code, "another member is not held up")

	f.plat.uploadSlots = make(chan struct{}, 3)
	hold("ALICE")
	hold("ADMIN")
	hold("U")
	rr = f.uploadFile(t, "ALICE", "x", "image/png", pngBytes)
	require.Equal(t, http.StatusServiceUnavailable, rr.Code, "the replica's slots are taken")
	require.NotEmpty(t, rr.Header().Get("Retry-After"))

	for _, g := range gates {
		close(g.open)
	}
	for range 5 {
		require.Equal(t, http.StatusCreated, <-codes)
	}
	require.Equal(t, http.StatusCreated, f.uploadFile(t, "BOB", "x", "image/png", pngBytes).Code, "the slots are given back")
}

// seekCheck records whether every Put was handed a body that seeks, which the S3 driver needs to
// stream rather than read the whole body into memory.
type seekCheck struct {
	blob.Store
	mu       sync.Mutex
	unseeked int
}

func (s *seekCheck) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) error {
	if _, ok := r.(io.ReadSeeker); !ok {
		s.mu.Lock()
		s.unseeked++
		s.mu.Unlock()
	}
	return s.Store.Put(ctx, key, r, size, opts)
}

func TestUploadSpoolsTheBodyToDisk(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	spool := t.TempDir()
	f.plat.Cfg.SpoolDir = spool
	sc := &seekCheck{Store: f.plat.Blob}
	f.plat.Blob = sc
	id := f.uploaded(t, "BOB", "shot.png", "image/png", pngBytes)
	require.Zero(t, sc.unseeked, "the store was handed the spool file")
	left, err := os.ReadDir(spool)
	require.NoError(t, err)
	require.Empty(t, left, "the spool file is removed")
	rr := f.platform("GET", "lunch", "/_dropshelf/assets/"+id, "ALICE", "", nil)
	require.Equal(t, pngBytes, rr.Body.Bytes())

	r := f.uploadReq("lunch", "BOB", "half", "application/octet-stream", io.MultiReader(bytes.NewReader(make([]byte, 400)), errReader{io.ErrUnexpectedEOF}), 1000)
	require.Equal(t, http.StatusBadRequest, f.serve(r).Code)
	left, err = os.ReadDir(spool)
	require.NoError(t, err)
	require.Empty(t, left, "a failed body leaves no spool file")
}

// readyButLost commits MarkReady and then reports a failure, as a connection lost after the commit
// would.
type readyButLost struct {
	store.Store
}

func (s readyButLost) Assets() store.AssetRepo { return lostFiles{s.Store.Assets()} }

type lostFiles struct{ store.AssetRepo }

func (l lostFiles) MarkReady(ctx context.Context, dropID, id, sha string) error {
	if err := l.AssetRepo.MarkReady(ctx, dropID, id, sha); err != nil {
		return err
	}
	return errors.New("connection lost after commit")
}

// TestAFailedUploadNeverLeavesAReadyFileWithoutBytes: abandoning gives the reservation back first and
// deletes the object only when that worked, so a row that did become ready keeps its bytes.
func TestAFailedUploadNeverLeavesAReadyFileWithoutBytes(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.plat.Store = readyButLost{f.plat.Store}
	rr := f.uploadFile(t, "BOB", "x.png", "image/png", pngBytes)
	require.GreaterOrEqual(t, rr.Code, 500)
	page, err := f.st.Assets().List(ctx, f.drop.ID, store.AssetQuery{Limit: 10})
	require.NoError(t, err)
	require.Len(t, page.Items, 1, "the row became ready")
	_, err = f.blob.Head(ctx, deploy.AssetKey(f.drop.ID, page.Items[0].ID))
	require.NoError(t, err, "and its object is still there")
}

// TestOneAccountCannotTakeTheReplicasUploads: the member bound is per drop, so a second bound per
// account across drops keeps one visitor with many drops from holding every slot.
func TestOneAccountCannotTakeTheReplicasUploads(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	for _, slug := range []string{"one", "two", "three"} {
		f.publish(t, slug, map[string]string{"index.html": ""})
	}
	var gates []*gate
	codes := make(chan int, 4)
	for _, slug := range []string{"one", "one", "two", "two"} {
		g := newGate(pngBytes)
		gates = append(gates, g)
		go func() { codes <- f.serve(f.uploadReq(slug, "BOB", "x", "image/png", g, int64(len(pngBytes)))).Code }()
		<-g.started
	}
	rr := f.serve(f.uploadReq("three", "BOB", "x", "image/png", bytes.NewReader(pngBytes), int64(len(pngBytes))))
	require.Equal(t, http.StatusTooManyRequests, rr.Code, "a fifth upload from the same account, on another drop")
	require.Equal(t, http.StatusCreated, f.serve(f.uploadReq("three", "ALICE", "x", "image/png", bytes.NewReader(pngBytes), int64(len(pngBytes)))).Code)
	for _, g := range gates {
		close(g.open)
	}
	for range 4 {
		require.Equal(t, http.StatusCreated, <-codes)
	}
}

// TestAStalledBodyIsCutOffEarly: the upload timeout bounds the whole body, and a body that stops
// sending is cut off after the idle timeout, long before, with its reservation given back.
func TestAStalledBodyIsCutOffEarly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.plat.Cfg.UploadTimeout = time.Minute
	defer func(d time.Duration) { uploadIdleTimeout = d }(uploadIdleTimeout)
	uploadIdleTimeout = 300 * time.Millisecond
	// The host router sets the slug in front of the drop host; a real listener has none, so this does.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.h.ServeHTTP(w, r.WithContext(WithSlug(r.Context(), "lunch")))
	}))
	defer srv.Close()

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = io.WriteString(conn, "POST /_dropshelf/assets HTTP/1.1\r\nHost: lunch.drop.example.com\r\nX-Test-User: BOB\r\n"+
		"Content-Type: application/octet-stream\r\nContent-Length: 1000\r\n\r\n0123456789")
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
	start := time.Now()
	status, err := bufio.NewReader(conn).ReadString('\n')
	require.NoError(t, err)
	require.Contains(t, status, "400")
	require.Less(t, time.Since(start), 5*time.Second)
	require.Eventually(t, func() bool {
		n, err := f.st.Assets().Usage(ctx, f.drop.ID)
		return err == nil && n == 0
	}, 5*time.Second, 20*time.Millisecond, "the reservation is given back")
}

type cancelAfterRelease struct {
	store.Store
	cancel context.CancelFunc
}

func (s cancelAfterRelease) Assets() store.AssetRepo { return cancelFiles{s.Store.Assets(), s.cancel} }

type cancelFiles struct {
	store.AssetRepo
	cancel context.CancelFunc
}

func (c cancelFiles) Release(ctx context.Context, dropID, id string) error {
	err := c.AssetRepo.Release(ctx, dropID, id)
	c.cancel()
	return err
}

// ctxBlob refuses work on a context that has ended, as a cloud driver does.
type ctxBlob struct{ blob.Store }

func (b ctxBlob) Delete(ctx context.Context, keys []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.Store.Delete(ctx, keys)
}

// TestADeleteOutlivesItsClient: once the row is released the object goes even if the client hangs
// up, or its bytes would stay stored and uncounted.
func TestADeleteOutlivesItsClient(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	id := f.uploaded(t, "BOB", "x.png", "image/png", pngBytes)
	r := f.platformRequest("DELETE", "lunch", "/_dropshelf/assets/"+id, "BOB", "", nil)
	rctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	f.plat.Store = cancelAfterRelease{f.plat.Store, cancel}
	f.plat.Blob = ctxBlob{f.plat.Blob}
	require.Equal(t, http.StatusNoContent, f.serve(r.WithContext(rctx)).Code)
	_, err := f.blob.Head(ctx, deploy.AssetKey(f.drop.ID, id))
	require.ErrorIs(t, err, blob.ErrNotFound, "the object is gone")
}

type slowPut struct {
	blob.Store
	d time.Duration
}

func (s slowPut) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) error {
	time.Sleep(s.d)
	return s.Store.Put(ctx, key, r, size, opts)
}

// TestTheIdleTimeoutEndsWithTheBody: once the whole body is in, storing it may take longer than the
// idle timeout, for a body smaller than the sniff as for a larger one.
func TestTheIdleTimeoutEndsWithTheBody(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.plat.Cfg.UploadTimeout = time.Minute
	defer func(d time.Duration) { uploadIdleTimeout = d }(uploadIdleTimeout)
	uploadIdleTimeout = 200 * time.Millisecond
	f.plat.Blob = slowPut{f.plat.Blob, 800 * time.Millisecond}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.h.ServeHTTP(w, r.WithContext(WithSlug(r.Context(), "lunch")))
	}))
	defer srv.Close()
	for _, body := range []string{"hello", strings.Repeat("x", 900)} {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		require.NoError(t, err)
		_, err = io.WriteString(conn, "POST /_dropshelf/assets HTTP/1.1\r\nHost: lunch.drop.example.com\r\nX-Test-User: BOB\r\n"+
			"Content-Type: application/octet-stream\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
		require.NoError(t, err)
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
		status, err := bufio.NewReader(conn).ReadString('\n')
		require.NoError(t, err)
		require.Contains(t, status, "201", "%d bytes", len(body))
		_ = conn.Close()
	}
}

// sweptRow answers MarkReady as the reaper would leave it: the pending row is gone.
type sweptRow struct{ store.Store }

func (s sweptRow) Assets() store.AssetRepo { return sweptFiles{s.Store.Assets()} }

type sweptFiles struct{ store.AssetRepo }

func (sweptFiles) MarkReady(context.Context, string, string, string) error { return store.ErrNotFound }

// TestAnUploadSweptAsStaleSaysSo: a reservation the reaper released while its body was still
// arriving is a 409 that says why, not a store failure a client would retry.
func TestAnUploadSweptAsStaleSaysSo(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.plat.Store = sweptRow{f.plat.Store}
	rr := f.uploadFile(t, "BOB", "x.png", "image/png", pngBytes)
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "took longer than")
}

// TestARefusedUploadCostsNoQuery: the rate limit and the in-flight bounds are decided before the
// drop's limits are read, so a client hammering the route costs no database work.
func TestARefusedUploadCostsNoQuery(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true).withAssets()
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.plat.Cfg.AssetWritesPerMinutePerMember = 1
	f.plat.resetAssetLimiter()
	require.Equal(t, http.StatusCreated, f.uploadFile(t, "BOB", "x.png", "image/png", pngBytes).Code)
	n := 0
	limits.RegisterDrop(func(_ context.Context, _ store.Store, _ string, d limits.Defaults) (limits.Effective, error) {
		n++
		return limits.Effective(d), nil
	})
	t.Cleanup(func() { limits.RegisterDrop(nil) })
	require.Equal(t, http.StatusTooManyRequests, f.uploadFile(t, "BOB", "x.png", "image/png", pngBytes).Code)
	require.Zero(t, n, "the 429 asked for no limits")
}
