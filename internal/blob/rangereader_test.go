package blob_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
)

type counting struct {
	blob.Store
	gets atomic.Int32
}

// oneByteBody is the object body with an io.Reader that hands back a single byte per Read, keeping
// the ReadCloser's Close. A real S3 body dribbles out in whatever chunks the network delivers, and
// a 1000-byte body that ServeContent drains in one 32 KiB Read would hide a reader that opened a
// fresh Get per Read.
type oneByteBody struct {
	io.Reader
	io.Closer
}

func (c *counting) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	c.gets.Add(1)
	obj, err := c.Store.Get(ctx, key, opts)
	if err != nil {
		return nil, err
	}
	obj.Body = oneByteBody{Reader: iotest.OneByteReader(obj.Body), Closer: obj.Body}
	return obj, nil
}

func newStore(t *testing.T) *counting {
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	body := strings.Repeat("abcdefghij", 100) // 1000 bytes
	require.NoError(t, inner.Put(context.Background(), "k", strings.NewReader(body), 1000, blob.PutOptions{ContentType: "text/plain"}))
	return &counting{Store: inner}
}

func serve(t *testing.T, s *counting, req *http.Request) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	rd := blob.NewRangeReader(req.Context(), s, "k", 1000)
	defer rd.Close()
	rr.Header().Set("ETag", `"etag1"`)
	rr.Header().Set("Content-Type", "text/plain") // a missing Content-Type makes ServeContent sniff, which costs a Get
	http.ServeContent(rr, req, "k", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), rd)
	return rr
}

func TestFullBodyUsesOneGet(t *testing.T) {
	s := newStore(t)
	rr := serve(t, s, httptest.NewRequest("GET", "/k", nil))
	require.Equal(t, 200, rr.Code)
	require.Len(t, rr.Body.String(), 1000)
	require.Equal(t, int32(1), s.gets.Load())
}

// The property that matters is one Get per body, not one Get per Read: the store hands back a
// one-byte-at-a-time body, so reading the whole object takes a thousand Reads and still one Get.
func TestManyReadsShareOneGet(t *testing.T) {
	s := newStore(t)
	rd := blob.NewRangeReader(context.Background(), s, "k", 1000)
	defer rd.Close()
	buf, err := io.ReadAll(rd)
	require.NoError(t, err)
	require.Len(t, buf, 1000)
	require.Equal(t, int32(1), s.gets.Load())
}

func TestRangeUsesOneGet(t *testing.T) {
	s := newStore(t)
	req := httptest.NewRequest("GET", "/k", nil)
	req.Header.Set("Range", "bytes=10-19")
	rr := serve(t, s, req)
	require.Equal(t, 206, rr.Code)
	require.Equal(t, "abcdefghij", rr.Body.String())
	require.Equal(t, "bytes 10-19/1000", rr.Header().Get("Content-Range"))
	require.Equal(t, int32(1), s.gets.Load())
}

func TestUnsatisfiableRange(t *testing.T) {
	s := newStore(t)
	req := httptest.NewRequest("GET", "/k", nil)
	req.Header.Set("Range", "bytes=5000-6000")
	rr := serve(t, s, req)
	require.Equal(t, 416, rr.Code)
	require.Equal(t, "bytes */1000", rr.Header().Get("Content-Range"))
	require.Equal(t, int32(0), s.gets.Load(), "no fetch needed to reject")
}

func TestNotModifiedNeedsNoGet(t *testing.T) {
	s := newStore(t)
	req := httptest.NewRequest("GET", "/k", nil)
	req.Header.Set("If-None-Match", `"etag1"`)
	rr := serve(t, s, req)
	require.Equal(t, 304, rr.Code)
	require.Equal(t, int32(0), s.gets.Load())
}

func TestSeekSemantics(t *testing.T) {
	s := newStore(t)
	rd := blob.NewRangeReader(context.Background(), s, "k", 1000)
	defer rd.Close()
	n, err := rd.Seek(0, io.SeekEnd)
	require.NoError(t, err)
	require.Equal(t, int64(1000), n)
	_, err = rd.Seek(-1, io.SeekStart)
	require.Error(t, err)
	_, err = rd.Seek(990, io.SeekStart)
	require.NoError(t, err)
	buf, err := io.ReadAll(rd)
	require.NoError(t, err)
	require.Equal(t, "abcdefghij", string(buf))
}
