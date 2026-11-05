package fs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/blobtest"
)

func TestConformance(t *testing.T) {
	blobtest.Run(t, func(t *testing.T) blob.Store {
		s, err := New(t.TempDir())
		require.NoError(t, err)
		return s
	})
}

func newStore(t *testing.T) (*FS, string) {
	t.Helper()
	root := t.TempDir()
	s, err := New(root)
	require.NoError(t, err)
	return s, root
}

// Key validation is the only thing between a hostile key and the rest of the filesystem, so every
// operation must refuse a key that could name a file outside the root, and leave nothing behind.
func TestHostileKeysCannotEscapeTheRoot(t *testing.T) {
	base := t.TempDir()
	sentinel := filepath.Join(base, "outside.txt")
	require.NoError(t, os.WriteFile(sentinel, []byte("original"), 0o600))
	s, err := New(filepath.Join(base, "store"))
	require.NoError(t, err)

	ctx := context.Background()
	for _, tc := range []struct{ name, key string }{
		{"empty", ""},
		{"dotdot", ".."},
		{"absolute", "/outside.txt"},
		{"absolute nested", "/etc/passwd"},
		{"climb", "../outside.txt"},
		{"climb twice", "../../outside.txt"},
		{"climb from a segment", "drops/../../outside.txt"},
		{"dot segment", "./outside.txt"},
		{"dot segment nested", "drops/./a"},
		{"empty segment", "drops//a"},
		{"trailing slash", "drops/a/"},
		{"too long", strings.Repeat("x", blob.MaxKeyBytes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := tc.key
			require.Error(t, s.Put(ctx, key, strings.NewReader("pwned"), 5, blob.PutOptions{}))
			_, err := s.Get(ctx, key, blob.GetOptions{})
			require.Error(t, err)
			_, err = s.Head(ctx, key)
			require.Error(t, err)
			require.Error(t, s.Delete(ctx, []string{key}), "an invalid key is an error even though a missing one is not")
		})
	}

	got, err := os.ReadFile(sentinel)
	require.NoError(t, err)
	require.Equal(t, "original", string(got))
	entries, err := os.ReadDir(base)
	require.NoError(t, err)
	require.Len(t, entries, 2, "only the sentinel and the store root, nothing was created outside")
}

// List takes a prefix, not a key, so it validates the part of the prefix it turns into a directory.
func TestListPrefixCannotEscapeTheRoot(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(base, "outside.txt"), []byte("secret"), 0o600))
	s, err := New(filepath.Join(base, "store"))
	require.NoError(t, err)
	require.NoError(t, s.Put(context.Background(), "drops/s1/a.txt", strings.NewReader("x"), 1, blob.PutOptions{}))

	for _, tc := range []struct {
		prefix  string
		wantErr bool
	}{
		{"../", true},
		{"../../", true},
		{"drops/../../", true},
		{"..", false},          // no directory part, so it walks the root and matches nothing
		{"/", false},           // likewise, no key starts with /
		{"drops/nope/", false}, // a prefix whose directory does not exist is empty, not an error
	} {
		t.Run(fmt.Sprintf("%q", tc.prefix), func(t *testing.T) {
			err := s.List(context.Background(), tc.prefix, func(i blob.Info) error {
				return fmt.Errorf("listed %q", i.Key)
			})
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// Anything that is not an object at that exact key is ErrNotFound, so callers can map one error to
// a 404: a key naming a directory, and a key naming something below an object.
func TestOnlyObjectsAreFound(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	require.NoError(t, s.Put(ctx, "drops/s1/d1/index.html", strings.NewReader("hi"), 2, blob.PutOptions{ContentType: "text/html"}))

	for _, key := range []string{"drops/s1/d1", "drops/s1/d1/index.html/nested"} {
		t.Run(key, func(t *testing.T) {
			_, err := s.Head(ctx, key)
			require.ErrorIs(t, err, blob.ErrNotFound)
			_, err = s.Get(ctx, key, blob.GetOptions{})
			require.ErrorIs(t, err, blob.ErrNotFound)
		})
	}
}

func TestOnDiskLayout(t *testing.T) {
	s, root := newStore(t)
	ctx := context.Background()
	require.NoError(t, s.Put(ctx, "drops/s1/d1/a.txt", strings.NewReader("body"), 4, blob.PutOptions{ContentType: "text/plain"}))

	bytesPath := filepath.Join(root, "objects", "drops", "s1", "d1", "a.txt")
	metaPath := filepath.Join(root, "meta", "drops", "s1", "d1", "a.txt")
	b, err := os.ReadFile(bytesPath)
	require.NoError(t, err)
	require.Equal(t, "body", string(b))
	m, err := os.ReadFile(metaPath)
	require.NoError(t, err)
	require.Equal(t, "text/plain", string(m))

	require.NoError(t, s.Delete(ctx, []string{"drops/s1/d1/a.txt"}))
	require.NoFileExists(t, bytesPath)
	require.NoFileExists(t, metaPath, "deleting an object deletes its metadata too")
	requireNoTempFiles(t, root)
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// A Put that fails part way must not publish a partial object, must not disturb the object that was
// already there, and must not leave its scratch file behind.
func TestFailedPutIsInvisible(t *testing.T) {
	s, root := newStore(t)
	ctx := context.Background()
	require.NoError(t, s.Put(ctx, "k", strings.NewReader("old"), 3, blob.PutOptions{ContentType: "text/plain"}))

	boom := errors.New("boom")
	body := io.MultiReader(strings.NewReader("new"), errReader{boom})
	require.ErrorIs(t, s.Put(ctx, "k", body, 6, blob.PutOptions{ContentType: "text/html"}), boom)

	require.Error(t, s.Put(ctx, "short", strings.NewReader("abc"), 99, blob.PutOptions{ContentType: "text/plain"}),
		"a body shorter than the declared size is an error")

	o, err := s.Get(ctx, "k", blob.GetOptions{})
	require.NoError(t, err)
	defer o.Body.Close()
	got, err := io.ReadAll(o.Body)
	require.NoError(t, err)
	require.Equal(t, "old", string(got))
	require.Equal(t, "text/plain", o.ContentType)

	_, err = s.Head(ctx, "short")
	require.ErrorIs(t, err, blob.ErrNotFound)

	var listed []string
	require.NoError(t, s.List(ctx, "", func(i blob.Info) error {
		listed = append(listed, i.Key)
		return nil
	}))
	require.Equal(t, []string{"k"}, listed, "an empty prefix lists every object and only real objects")
	requireNoTempFiles(t, root)
}

func requireNoTempFiles(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, tmpDir))
	require.NoError(t, err)
	require.Empty(t, entries, "no scratch files left behind")
}

// Health is the readiness probe's, and what it has to catch is the root going away underneath a
// running process: a mount that vanished, or a path replaced by a file. Head cannot, because it
// answers ErrNotFound for both of those and for an ordinary missing object alike, which is the same
// hole the s3 driver had.
func TestHealthRequiresTheDirectoriesToBeThere(t *testing.T) {
	s, root := newStore(t)
	ctx := context.Background()
	require.NoError(t, s.Health(ctx), "a store New has just created is healthy")

	// A missing object is still a missing object and says nothing about the store.
	_, err := s.Head(ctx, "index.html")
	require.ErrorIs(t, err, blob.ErrNotFound)
	require.NoError(t, s.Health(ctx))

	require.NoError(t, os.RemoveAll(filepath.Join(root, objectsDir)))
	require.Error(t, s.Health(ctx), "the objects directory is gone")
	// And the same absence through Head, which is the answer that cannot be told apart from a
	// missing key and is why this operation exists.
	_, err = s.Head(ctx, "index.html")
	require.ErrorIs(t, err, blob.ErrNotFound)
}

func TestHealthRefusesAFileWhereADirectoryBelongs(t *testing.T) {
	s, root := newStore(t)
	meta := filepath.Join(root, metaDir)
	require.NoError(t, os.RemoveAll(meta))
	require.NoError(t, os.WriteFile(meta, []byte("not a directory"), 0o600))
	require.ErrorContains(t, s.Health(context.Background()), "not a directory")
}
