package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/diskcache"
)

// partialCacheReader models the legal n > 0 plus error result that a real disk failure can return.
// Real truncated files cover an EOF on the next read in handler_test.go, but cannot force this case.
type partialCacheReader struct {
	*strings.Reader
	closed bool
}

func (r *partialCacheReader) Read(p []byte) (int, error) {
	if len(p) > 2 {
		p = p[:2]
	}
	n, _ := r.Reader.Read(p)
	return n, fmt.Errorf("%w: read: local I/O failure", diskcache.ErrCache)
}

func (r *partialCacheReader) Close() error { r.closed = true; return nil }

type rangeRecordingBlob struct {
	blob.Store
	starts []int64
}

func (b *rangeRecordingBlob) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	if opts.Range != nil {
		b.starts = append(b.starts, opts.Range.Start)
	}
	return b.Store.Get(ctx, key, opts)
}

func readerBucket(t *testing.T) *rangeRecordingBlob {
	t.Helper()
	s, err := fs.New(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, s.Put(context.Background(), "object", strings.NewReader("0123456789"), 10, blob.PutOptions{}))
	return &rangeRecordingBlob{Store: s}
}

func TestCachedReaderPartialErrorResumesAfterReturnedBytes(t *testing.T) {
	b := readerBucket(t)
	local := &partialCacheReader{Reader: strings.NewReader("0123456789")}
	r := &cachedReader{local: local, source: blob.NewRangeReader(context.Background(), b, "object", 10), size: 10}
	defer r.Close()
	off, err := r.Seek(2, io.SeekStart)
	require.NoError(t, err)
	require.Equal(t, int64(2), off)
	body, err := io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, "23456789", string(body), "the two local bytes must appear exactly once")
	require.True(t, local.closed)
	require.Equal(t, []int64{4}, b.starts, "the bucket resumes after both local bytes")
	// Later relative and end-relative seeks use the logical offset after source reads.
	off, err = r.Seek(-3, io.SeekCurrent)
	require.NoError(t, err)
	require.Equal(t, int64(7), off)
	body, err = io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, "789", string(body))
	off, err = r.Seek(-2, io.SeekEnd)
	require.NoError(t, err)
	require.Equal(t, int64(8), off)
	body, err = io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, "89", string(body))
	require.Equal(t, []int64{4, 7, 8}, b.starts)
}

func TestCachedReaderSeekFailureRecoversBeforeHeaders(t *testing.T) {
	b := readerBucket(t)
	var reported []error
	c, err := diskcache.New(t.TempDir(), 10, diskcache.OnError(func(op string, err error) {
		require.Equal(t, "open", op)
		reported = append(reported, err)
	}))
	require.NoError(t, err)
	local, _, err := c.Open(context.Background(), "object", 10, "", func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("0123456789")), nil
	})
	require.NoError(t, err)
	require.NoError(t, local.Close())
	r := &cachedReader{local: local, source: blob.NewRangeReader(context.Background(), b, "object", 10), size: 10}
	defer r.Close()
	rr := httptest.NewRecorder()
	rr.Header().Set("Content-Type", "text/plain")
	http.ServeContent(rr, httptest.NewRequest("GET", "/", nil), "", time.Time{}, r)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "0123456789", rr.Body.String())
	require.Equal(t, "10", rr.Header().Get("Content-Length"))
	require.Len(t, reported, 1)
	require.Contains(t, reported[0].Error(), "seek")
	require.ErrorIs(t, reported[0], diskcache.ErrCache)
	require.Equal(t, []int64{0}, b.starts)
}

type sourceReadFailure struct{ err error }

func (r sourceReadFailure) Read([]byte) (int, error) { return 0, r.err }

type failingRangeBlob struct {
	blob.Store
	err  error
	body bool
}

func (b failingRangeBlob) Get(context.Context, string, blob.GetOptions) (*blob.Object, error) {
	if b.body {
		return &blob.Object{Body: io.NopCloser(sourceReadFailure{b.err})}, nil
	}
	return nil, b.err
}

func TestCachedReaderSourceFailureKeepsItsIdentityAfterSwitch(t *testing.T) {
	for _, bodyFailure := range []bool{false, true} {
		t.Run(fmt.Sprint(bodyFailure), func(t *testing.T) {
			boom := errors.New("source disconnected")
			b := failingRangeBlob{err: boom, body: bodyFailure}
			local := &partialCacheReader{Reader: strings.NewReader("0123456789")}
			r := &cachedReader{local: local, source: blob.NewRangeReader(context.Background(), b, "object", 10), size: 10}
			defer r.Close()
			body, err := io.ReadAll(r)
			require.Equal(t, "01", string(body))
			require.Same(t, boom, err)
			require.NotErrorIs(t, err, diskcache.ErrCache)
			require.True(t, local.closed)
		})
	}
}
