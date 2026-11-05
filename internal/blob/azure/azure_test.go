package azure

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/bloberror"
	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/blobtest"
)

// emulator answers the test connection string and container, skipping without one the way the S3
// suite skips without MinIO, and creates the container on Azurite if it is not there yet.
func emulator(t *testing.T) (conn, container string) {
	t.Helper()
	conn = os.Getenv("DROPSHELF_TEST_AZURE_CONNECTION_STRING")
	if conn == "" {
		t.Skip("DROPSHELF_TEST_AZURE_CONNECTION_STRING is not set")
	}
	container = os.Getenv("DROPSHELF_TEST_AZURE_CONTAINER")
	require.NotEmpty(t, container, "DROPSHELF_TEST_AZURE_CONTAINER is required with the connection string")
	c, err := azblob.NewClientFromConnectionString(conn, nil)
	require.NoError(t, err)
	if _, err := c.CreateContainer(context.Background(), container, nil); err != nil && !bloberror.HasCode(err, bloberror.ContainerAlreadyExists) {
		require.NoError(t, err)
	}
	return conn, container
}

func open(t *testing.T) *Store {
	conn, container := emulator(t)
	ctx := context.Background()
	s, err := New(ctx, Config{Container: container, ConnectionString: conn, Prefix: "test-" + strings.ToLower(ulid.Make().String())})
	require.NoError(t, err)
	t.Cleanup(func() {
		var keys []string
		_ = s.List(ctx, "", func(i blob.Info) error { keys = append(keys, i.Key); return nil })
		_ = s.Delete(ctx, keys)
	})
	return s
}

func TestConformance(t *testing.T) {
	blobtest.Run(t, func(t *testing.T) blob.Store { return open(t) })
}

func TestRangePastTheEnd(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	require.NoError(t, s.Put(ctx, "short", strings.NewReader("abc"), 3, blob.PutOptions{ContentType: "text/plain"}))
	_, err := s.Get(ctx, "short", blob.GetOptions{Range: &blob.ByteRange{Start: 10, End: 12}})
	require.Error(t, err)
	require.NotErrorIs(t, err, blob.ErrNotFound, "the object exists")
}

func TestPrefixIsInvisible(t *testing.T) {
	conn, container := emulator(t)
	ctx := context.Background()
	p := "pfx-" + strings.ToLower(ulid.Make().String())
	slashed, err := New(ctx, Config{Container: container, ConnectionString: conn, Prefix: "/" + p + "/"})
	require.NoError(t, err)
	plain, err := New(ctx, Config{Container: container, ConnectionString: conn, Prefix: p})
	require.NoError(t, err)
	require.NoError(t, slashed.Put(ctx, "a/b.txt", strings.NewReader("x"), 1, blob.PutOptions{}))
	var keys []string
	require.NoError(t, plain.List(ctx, "", func(i blob.Info) error { keys = append(keys, i.Key); return nil }))
	require.Equal(t, []string{"a/b.txt"}, keys, "the same objects, listed without the prefix")
	require.NoError(t, plain.Delete(ctx, keys))
}

func TestHealthOnAMissingContainer(t *testing.T) {
	conn, _ := emulator(t)
	s, err := New(context.Background(), Config{Container: "missing-" + strings.ToLower(ulid.Make().String())[:20], ConnectionString: conn})
	require.NoError(t, err)
	require.Error(t, s.Health(context.Background()))
}

// TestLargeObjectGoesThroughBlocks: an object over the single-request size is staged in blocks and
// arrives whole, with its type.
func TestLargeObjectGoesThroughBlocks(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	data := strings.Repeat("0123456789abcdef", (9<<20)/16) // 9 MiB, five blocks
	require.NoError(t, s.Put(ctx, "big", strings.NewReader(data), int64(len(data)), blob.PutOptions{ContentType: "application/octet-stream"}))
	h, err := s.Head(ctx, "big")
	require.NoError(t, err)
	require.Equal(t, int64(len(data)), h.Size)
	require.Equal(t, "application/octet-stream", h.ContentType)
	o, err := s.Get(ctx, "big", blob.GetOptions{Range: &blob.ByteRange{Start: 9<<20 - 4, End: -1}})
	require.NoError(t, err)
	defer func() { _ = o.Body.Close() }()
	require.Equal(t, int64(len(data)), o.Size, "Info.Size is the whole object on a ranged read")
}

func TestServiceURL(t *testing.T) {
	require.Equal(t, "https://acct.blob.core.windows.net/", serviceURL(Config{Account: "acct"}))
	require.Equal(t, "http://127.0.0.1:10000/devstoreaccount1/", serviceURL(Config{Account: "x", Endpoint: "http://127.0.0.1:10000/devstoreaccount1"}))
}

func TestNewNeedsAContainerAndACredentialSource(t *testing.T) {
	_, err := New(context.Background(), Config{Account: "a"})
	require.ErrorContains(t, err, "container is required")
	_, err = New(context.Background(), Config{Container: "c"})
	require.ErrorContains(t, err, "account is required")
}

// TestAMismatchedBodyIsNotCommitted: a reader that delivers fewer or more bytes than declared is an
// error and leaves nothing under the key, on the single-request path and the streamed one, as S3
// refuses the same through Content-Length.
func TestAMismatchedBodyIsNotCommitted(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	big := strings.Repeat("x", 3<<20) // over the 2 MiB single-request size, so streamed
	for _, tc := range []struct {
		name string
		body string
		size int64
	}{
		{"short-small", "ab", 10},
		{"long-small", "abcdef", 3},
		{"short-streamed", big, 4 << 20},
		{"long-streamed", big + "y", 3 << 20},
	} {
		require.Error(t, s.Put(ctx, tc.name, strings.NewReader(tc.body), tc.size, blob.PutOptions{ContentType: "text/plain"}), tc.name)
		_, err := s.Head(ctx, tc.name)
		require.ErrorIs(t, err, blob.ErrNotFound, "%s left an object behind", tc.name)
	}
}

// TestAnUnknownSizeIsRefused: the interface's size is the exact length, as S3 requires; -1 is not a
// way to say "unknown" to any driver.
func TestAnUnknownSizeIsRefused(t *testing.T) {
	s := open(t)
	require.Error(t, s.Put(context.Background(), "no-size", strings.NewReader("abc"), -1, blob.PutOptions{}))
}
