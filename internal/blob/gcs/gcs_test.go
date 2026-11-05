package gcs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"github.com/googleapis/gax-go/v2"
	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/googleapi"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/blobtest"
)

// emulator answers the test endpoint and bucket, skipping the test when none is configured, the way
// the S3 suite skips without MinIO. The bucket is created on the emulator if it is not there yet.
func emulator(t *testing.T) (endpoint, bucket string) {
	t.Helper()
	endpoint = os.Getenv("DROPSHELF_TEST_GCS_ENDPOINT")
	if endpoint == "" {
		t.Skip("DROPSHELF_TEST_GCS_ENDPOINT is not set")
	}
	bucket = os.Getenv("DROPSHELF_TEST_GCS_BUCKET")
	require.NotEmpty(t, bucket, "DROPSHELF_TEST_GCS_BUCKET is required with the endpoint")
	ctx := context.Background()
	c, err := newClient(ctx, endpoint)
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	if err := c.Bucket(bucket).Create(ctx, "dropshelf-test", nil); err != nil {
		var ge *googleapi.Error
		require.True(t, errors.As(err, &ge) && ge.Code == http.StatusConflict, "creating the test bucket: %v", err)
	}
	return endpoint, bucket
}

// open returns a store rooted at a fresh prefix inside the test bucket, so subtests never see each
// other's keys, and empties that prefix afterwards.
func open(t *testing.T) *Store {
	endpoint, bucket := emulator(t)
	ctx := context.Background()
	s, err := New(ctx, Config{Bucket: bucket, Endpoint: endpoint, Prefix: "test-" + strings.ToLower(ulid.Make().String())})
	require.NoError(t, err)
	t.Cleanup(func() {
		var keys []string
		_ = s.List(ctx, "", func(i blob.Info) error { keys = append(keys, i.Key); return nil })
		_ = s.Delete(ctx, keys)
		_ = s.Close()
	})
	return s
}

func TestConformance(t *testing.T) {
	blobtest.Run(t, func(t *testing.T) blob.Store { return open(t) })
}

// TestRangePastTheEnd: a range wholly past the end is an error, not an empty success, and not a
// missing object.
func TestRangePastTheEnd(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	require.NoError(t, s.Put(ctx, "short", strings.NewReader("abc"), 3, blob.PutOptions{ContentType: "text/plain"}))
	_, err := s.Get(ctx, "short", blob.GetOptions{Range: &blob.ByteRange{Start: 10, End: 12}})
	require.Error(t, err)
	require.NotErrorIs(t, err, blob.ErrNotFound, "the object exists")
}

// TestPrefixIsInvisible: slashes around the configured prefix change nothing, and listings hand keys
// back without it.
func TestPrefixIsInvisible(t *testing.T) {
	endpoint, bucket := emulator(t)
	ctx := context.Background()
	p := "pfx-" + strings.ToLower(ulid.Make().String())
	slashed, err := New(ctx, Config{Bucket: bucket, Endpoint: endpoint, Prefix: "/" + p + "/"})
	require.NoError(t, err)
	plain, err := New(ctx, Config{Bucket: bucket, Endpoint: endpoint, Prefix: p})
	require.NoError(t, err)
	require.NoError(t, slashed.Put(ctx, "a/b.txt", strings.NewReader("x"), 1, blob.PutOptions{}))
	var keys []string
	require.NoError(t, plain.List(ctx, "", func(i blob.Info) error { keys = append(keys, i.Key); return nil }))
	require.Equal(t, []string{"a/b.txt"}, keys, "the same objects, listed without the prefix")
	require.NoError(t, plain.Delete(ctx, keys))
}

// TestHealthOnAMissingBucket: readiness fails for a bucket that is not there, while an empty one
// passes (blobtest's Health case).
func TestHealthOnAMissingBucket(t *testing.T) {
	endpoint, _ := emulator(t)
	s, err := New(context.Background(), Config{Bucket: "no-such-bucket-" + strings.ToLower(ulid.Make().String()), Endpoint: endpoint})
	require.NoError(t, err)
	require.Error(t, s.Health(context.Background()))
}

// TestChunkSize: the writer's buffer is sized to the object, in 256 KiB steps, at most 2 MiB: four
// concurrent deploys of sixteen writers each are 64 buffers, which must fit well inside a 512 MiB pod.
func TestChunkSize(t *testing.T) {
	for _, tc := range []struct {
		size int64
		want int
	}{
		{0, 256 << 10}, {1, 256 << 10}, {256 << 10, 256 << 10}, {256<<10 + 1, 512 << 10},
		{1 << 20, 1 << 20}, {2 << 20, 2 << 20}, {5 << 20, 2 << 20}, {100 << 20, 2 << 20},
	} {
		require.Equal(t, tc.want, chunkSize(tc.size), "size %d", tc.size)
	}
}

func TestNewNeedsABucket(t *testing.T) {
	_, err := New(context.Background(), Config{Endpoint: "http://127.0.0.1:1"})
	require.ErrorContains(t, err, "bucket is required")
}

// TestATransientFailureIsRetried: an overwrite and a delete are idempotent here, so a 503 from GCS is
// retried rather than failing a deploy or a purge. The client's default retries nothing without a
// precondition. A fake JSON API answers the first delete with 503 and the second with 204.
func TestATransientFailureIsRetried(t *testing.T) {
	var deletes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/storage/v1/b/bkt/o/") {
			if deletes.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	s, err := newStore(context.Background(), Config{Bucket: "bkt", Endpoint: srv.URL}, fastBackoff)
	require.NoError(t, err)
	require.NoError(t, s.Delete(context.Background(), []string{"k"}), "the 503 is retried")
	require.Equal(t, int32(2), deletes.Load())
}

// TestAShortBodyIsNotCommitted: a reader that delivers fewer bytes than the declared size is an
// error, and nothing is left under the key, as S3 refuses the same through Content-Length.
func TestAShortBodyIsNotCommitted(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	require.Error(t, s.Put(ctx, "short-body", strings.NewReader("ab"), 10, blob.PutOptions{ContentType: "text/plain"}))
	_, err := s.Head(ctx, "short-body")
	require.ErrorIs(t, err, blob.ErrNotFound)
	require.Error(t, s.Put(ctx, "long-body", strings.NewReader("abcdef"), 3, blob.PutOptions{ContentType: "text/plain"}), "more than declared is an error too")
	_, err = s.Head(ctx, "long-body")
	require.ErrorIs(t, err, blob.ErrNotFound)
}

// TestAnUnknownSizeIsRefused: the interface's size is the exact length, as S3 requires; -1 is not a
// way to say "unknown" to any driver.
func TestAnUnknownSizeIsRefused(t *testing.T) {
	s := open(t)
	require.Error(t, s.Put(context.Background(), "no-size", strings.NewReader("abc"), -1, blob.PutOptions{}))
}

// TestRetriesGiveUp: a GCS outage fails an operation after a bounded number of attempts rather than
// retrying until the context ends, so a reaper pass moves on to its next step.
func TestRetriesGiveUp(t *testing.T) {
	var deletes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deletes.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	s, err := newStore(context.Background(), Config{Bucket: "bkt", Endpoint: srv.URL}, fastBackoff)
	require.NoError(t, err)
	require.Error(t, s.Delete(context.Background(), []string{"k"}))
	require.Equal(t, int32(maxAttempts), deletes.Load())
}

// fastBackoff keeps the retry tests to milliseconds; production keeps the client's own backoff.
var fastBackoff = storage.WithBackoff(gax.Backoff{Initial: time.Millisecond, Max: 2 * time.Millisecond})
