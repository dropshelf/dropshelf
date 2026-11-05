package s3

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/blobtest"
)

// open returns a store rooted at a fresh prefix inside the test bucket, so subtests never see each
// other's keys. Credentials come from AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, the SDK's own
// variables, which MinIO honours.
func open(t *testing.T) blob.Store {
	endpoint := os.Getenv("DROPSHELF_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("DROPSHELF_TEST_S3_ENDPOINT is not set")
	}
	bucket := os.Getenv("DROPSHELF_TEST_S3_BUCKET")
	require.NotEmpty(t, bucket, "DROPSHELF_TEST_S3_BUCKET is required with the endpoint")
	region := os.Getenv("DROPSHELF_TEST_S3_REGION")
	if region == "" {
		region = "us-east-1"
	}
	prefix := "test-" + strings.ToLower(ulid.Make().String())
	s, err := New(context.Background(), Config{Bucket: bucket, Region: region, Endpoint: endpoint, Prefix: prefix, ForcePathStyle: true, Checksums: "auto"})
	require.NoError(t, err)
	t.Cleanup(func() {
		var keys []string
		listErr := s.List(context.Background(), "", func(i blob.Info) error { keys = append(keys, i.Key); return nil })
		// Delete whatever keys were collected even if the listing failed partway through, so a
		// partial listing does not also leave those objects behind.
		delErr := s.Delete(context.Background(), keys)
		if listErr != nil {
			t.Errorf("cleanup: list failed: %v", listErr)
		}
		if delErr != nil {
			t.Errorf("cleanup: delete failed: %v", delErr)
		}
	})
	return s
}

func TestConformance(t *testing.T) { blobtest.Run(t, open) }

// endpoint returns the test endpoint, or skips. Split out of open because the two cases below need a
// store pointed somewhere no bucket is, which open's cleanup could not list or empty.
func endpoint(t *testing.T) string {
	t.Helper()
	e := os.Getenv("DROPSHELF_TEST_S3_ENDPOINT")
	if e == "" {
		t.Skip("DROPSHELF_TEST_S3_ENDPOINT is not set")
	}
	return e
}

func region() string {
	if r := os.Getenv("DROPSHELF_TEST_S3_REGION"); r != "" {
		return r
	}
	return "us-east-1"
}

// The defect this pins is the one readiness had: a bucket that does not exist answers HeadObject
// with a bare 404, HEAD carries no body and so no error code, and isNotFound maps every 404 to
// blob.ErrNotFound. So the probe read "the key is not there", treated that as a reachable store and
// answered ready, while every upload would have failed.
//
// Both halves are asserted together, because the fix is only correct if it is only Health that
// changed: a missing object still has to be a missing object for ordinary lookups.
func TestHealthRefusesABucketThatDoesNotExist(t *testing.T) {
	e := endpoint(t)
	missing := "dropshelf-no-such-bucket-" + strings.ToLower(ulid.Make().String())
	s, err := New(context.Background(), Config{Bucket: missing, Region: region(), Endpoint: e, ForcePathStyle: true, Checksums: "auto"})
	require.NoError(t, err, "the constructor contacts no bucket, so a wrong name is not found here")
	ctx := context.Background()

	require.Error(t, s.Health(ctx), "no upload could work against this bucket, so it is not ready")
	require.ErrorContains(t, s.Health(ctx), missing, "and the reason names the bucket")

	// The answer readiness used to be built on, unchanged: this is what a missing bucket looks like
	// through a key, and it is why the probe had to move off Head.
	_, headErr := s.Head(ctx, "_dropshelf/readyz")
	require.ErrorIs(t, headErr, blob.ErrNotFound, "object-level HEAD cannot tell the two apart, which is the point")
}

// The other half of the same finding: an endpoint that is not an object store's at all. This one
// answers 404 for everything, which through Head is indistinguishable from a missing key.
func TestHealthRefusesAnEndpointThatIsNotTheBuckets(t *testing.T) {
	endpoint(t)
	// A server of our own, so this case does not depend on what else is listening on the machine.
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	s, err := New(context.Background(), Config{Bucket: "dropshelf-test", Region: region(), Endpoint: srv.URL, ForcePathStyle: true, Checksums: "auto"})
	require.NoError(t, err)
	ctx := context.Background()

	require.Error(t, s.Health(ctx), "a 404 to everything is not a bucket")
	_, headErr := s.Head(ctx, "_dropshelf/readyz")
	require.ErrorIs(t, headErr, blob.ErrNotFound, "which Head reports as a missing key, as it did before")
}

// The prefix is invisible to callers: a key goes in and comes out unchanged, and List never returns
// the prefix as part of a key.
func TestPrefixIsTransparent(t *testing.T) {
	s := open(t).(*Store)
	ctx := context.Background()
	require.NoError(t, s.Put(ctx, "drops/a/b/x.txt", strings.NewReader("hi"), 2, blob.PutOptions{ContentType: "text/plain"}))
	var keys []string
	require.NoError(t, s.List(ctx, "drops/a/", func(i blob.Info) error { keys = append(keys, i.Key); return nil }))
	require.Equal(t, []string{"drops/a/b/x.txt"}, keys)
	require.Equal(t, s.prefix+"drops/a/b/x.txt", s.full("drops/a/b/x.txt"))
}

// nonSeekable hides r's Seek method, if it has one, so Put takes its buffering path.
type nonSeekable struct{ io.Reader }

// A body that cannot seek is buffered, because the SDK rewinds the body to sign and to retry. The
// declared size is authoritative there: a body that does not supply exactly that many bytes is
// refused before anything reaches the bucket.
func TestNonSeekableBodyIsBuffered(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	require.NoError(t, s.Put(ctx, "buffered.txt", nonSeekable{strings.NewReader("hello")}, 5, blob.PutOptions{ContentType: "text/plain"}))
	o, err := s.Get(ctx, "buffered.txt", blob.GetOptions{})
	require.NoError(t, err)
	defer o.Body.Close()
	got, err := io.ReadAll(o.Body)
	require.NoError(t, err)
	require.Equal(t, "hello", string(got))
	require.Equal(t, "text/plain", o.ContentType)

	// The counts in the message are the driver's own: the store would eventually reject a mismatched
	// body too, but only after the SDK has retried the whole upload.
	err = s.Put(ctx, "short.txt", nonSeekable{strings.NewReader("abc")}, 99, blob.PutOptions{})
	require.ErrorContains(t, err, "read 3 bytes, expected 99", "a body shorter than the declared size")
	// Reading stops one byte past the declared size, so a longer body is caught there rather than
	// being buffered whole, which is why the count reported is 3 and not 6.
	err = s.Put(ctx, "long.txt", nonSeekable{strings.NewReader("abcdef")}, 2, blob.PutOptions{})
	require.ErrorContains(t, err, "read 3 bytes, expected 2", "a body longer than the declared size")
	for _, key := range []string{"short.txt", "long.txt"} {
		_, err := s.Head(ctx, key)
		require.ErrorIs(t, err, blob.ErrNotFound, key)
	}
}

// checksumMode is pure, so it is tested without a bucket.
func TestChecksumMode(t *testing.T) {
	require.Equal(t, "whenSupported", checksumMode(Config{Checksums: "auto"}), "AWS default when no endpoint is set")
	require.Equal(t, "whenRequired", checksumMode(Config{Checksums: "auto", Endpoint: "http://minio:9000"}), "compatible stores when an endpoint is set")
	require.Equal(t, "whenRequired", checksumMode(Config{Checksums: "whenRequired"}))
	require.Equal(t, "whenSupported", checksumMode(Config{Checksums: "whenSupported", Endpoint: "http://x"}), "explicit wins")
}
