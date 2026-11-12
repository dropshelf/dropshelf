// Package blobtest is the driver-agnostic conformance suite for blob.Store.
package blobtest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
)

// Opener returns an empty store. The suite calls it once per subtest.
type Opener func(t *testing.T) blob.Store

func put(t *testing.T, s blob.Store, key, body, ct string) {
	t.Helper()
	require.NoError(t, s.Put(context.Background(), key, strings.NewReader(body), int64(len(body)), blob.PutOptions{ContentType: ct}))
}

func readAll(t *testing.T, o *blob.Object) string {
	t.Helper()
	// The body is closed even when the read below fails, and Close is asserted: this suite is the
	// contract both drivers are held to, and a Close that reports a failure is a driver failing it.
	// t.Errorf rather than require.NoError because this runs while a failed read is unwinding.
	defer func() {
		if err := o.Body.Close(); err != nil {
			t.Errorf("closing the object body: %v", err)
		}
	}()
	b, err := io.ReadAll(o.Body)
	require.NoError(t, err)
	return string(b)
}

// Run executes the suite.
func Run(t *testing.T, open Opener) {
	ctx := context.Background()

	t.Run("PutGetHead", func(t *testing.T) {
		s := open(t)
		put(t, s, "drops/a/b/index.html", "<h1>hi</h1>", "text/html; charset=utf-8")
		o, err := s.Get(ctx, "drops/a/b/index.html", blob.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, "<h1>hi</h1>", readAll(t, o))
		require.Equal(t, int64(11), o.Size)
		require.Equal(t, "text/html; charset=utf-8", o.ContentType)
		h, err := s.Head(ctx, "drops/a/b/index.html")
		require.NoError(t, err)
		require.Equal(t, int64(11), h.Size)
		require.Equal(t, "text/html; charset=utf-8", h.ContentType)
		require.False(t, h.ModTime.IsZero())
	})

	t.Run("Copy", func(t *testing.T) {
		s := open(t)
		put(t, s, "drops/a/1/page", "<p>one</p>", "text/plain")
		require.NoError(t, s.Copy(ctx, "drops/a/1/page", "drops/a/2/page.html", blob.PutOptions{ContentType: "text/html; charset=utf-8"}))
		o, err := s.Get(ctx, "drops/a/2/page.html", blob.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, "<p>one</p>", readAll(t, o))
		h, err := s.Head(ctx, "drops/a/2/page.html")
		require.NoError(t, err)
		require.Equal(t, int64(10), h.Size)
		require.Equal(t, "text/html; charset=utf-8", h.ContentType, "the copy takes the content type it is given")
		src, err := s.Head(ctx, "drops/a/1/page")
		require.NoError(t, err)
		require.Equal(t, "text/plain", src.ContentType, "the source is left as it was")
	})

	t.Run("CopyMissing", func(t *testing.T) {
		s := open(t)
		err := s.Copy(ctx, "missing/key", "drops/x/y", blob.PutOptions{ContentType: "text/plain"})
		require.ErrorIs(t, err, blob.ErrNotFound)
		_, err = s.Head(ctx, "drops/x/y")
		require.ErrorIs(t, err, blob.ErrNotFound, "a failed copy leaves no destination")
	})

	t.Run("CopyOverwrites", func(t *testing.T) {
		s := open(t)
		put(t, s, "src", "new", "text/plain")
		put(t, s, "dst", "old and longer", "text/css")
		require.NoError(t, s.Copy(ctx, "src", "dst", blob.PutOptions{ContentType: "text/plain"}))
		o, err := s.Get(ctx, "dst", blob.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, "new", readAll(t, o))
		require.Equal(t, "text/plain", o.ContentType)
	})

	t.Run("Overwrite", func(t *testing.T) {
		s := open(t)
		put(t, s, "k", "one", "text/plain")
		put(t, s, "k", "twotwo", "text/plain")
		o, err := s.Get(ctx, "k", blob.GetOptions{})
		require.NoError(t, err)
		require.Equal(t, "twotwo", readAll(t, o))
	})

	t.Run("NotFound", func(t *testing.T) {
		s := open(t)
		_, err := s.Get(ctx, "missing/key", blob.GetOptions{})
		require.ErrorIs(t, err, blob.ErrNotFound)
		_, err = s.Head(ctx, "missing/key")
		require.ErrorIs(t, err, blob.ErrNotFound)
		require.NoError(t, s.Delete(ctx, []string{"missing/key"}), "deleting a missing key is not an error")
		// A store that is there and holds nothing is a healthy store. The two statements above are
		// exactly what readiness used to be built on, and neither of them says this.
		require.NoError(t, s.Health(ctx), "an empty store is still a reachable one")
	})

	t.Run("Health", func(t *testing.T) {
		s := open(t)
		require.NoError(t, s.Health(ctx))
		put(t, s, "index.html", "<h1>hi</h1>", "text/html")
		require.NoError(t, s.Health(ctx), "and a store with an object in it")
		// Cheap enough to run at the kubelet's interval on every replica, which is what it is for.
		for i := 0; i < 20; i++ {
			require.NoError(t, s.Health(ctx))
		}
	})

	t.Run("Range", func(t *testing.T) {
		s := open(t)
		put(t, s, "r", "0123456789", "application/octet-stream")
		o, err := s.Get(ctx, "r", blob.GetOptions{Range: &blob.ByteRange{Start: 2, End: 4}})
		require.NoError(t, err)
		require.Equal(t, "234", readAll(t, o))
		require.Equal(t, int64(10), o.Size, "Info.Size is the whole object")
		o, err = s.Get(ctx, "r", blob.GetOptions{Range: &blob.ByteRange{Start: 7, End: -1}})
		require.NoError(t, err)
		require.Equal(t, "789", readAll(t, o))
	})

	t.Run("LargeBinary", func(t *testing.T) {
		s := open(t)
		data := bytes.Repeat([]byte{0, 1, 2, 3, 255}, 1<<18) // 1.25 MiB
		require.NoError(t, s.Put(ctx, "big", bytes.NewReader(data), int64(len(data)), blob.PutOptions{ContentType: "application/octet-stream"}))
		o, err := s.Get(ctx, "big", blob.GetOptions{})
		require.NoError(t, err)
		got, err := io.ReadAll(o.Body)
		require.NoError(t, err)
		require.NoError(t, o.Body.Close())
		require.True(t, bytes.Equal(data, got))
	})

	t.Run("ListAndBatchDelete", func(t *testing.T) {
		s := open(t)
		var keys []string
		for i := 0; i < 1200; i++ {
			k := fmt.Sprintf("drops/s1/d1/f%04d.txt", i)
			keys = append(keys, k)
			put(t, s, k, "x", "text/plain")
		}
		put(t, s, "drops/s1/d2/other.txt", "y", "text/plain")
		put(t, s, "drops/s2/d1/f.txt", "z", "text/plain")

		var listed []string
		require.NoError(t, s.List(ctx, "drops/s1/d1/", func(i blob.Info) error {
			listed = append(listed, i.Key)
			return nil
		}))
		require.Len(t, listed, 1200)
		require.Contains(t, listed, "drops/s1/d1/f0000.txt")

		under := 0
		require.NoError(t, s.List(ctx, "drops/s1/", func(blob.Info) error { under++; return nil }))
		require.Equal(t, 1201, under)

		stop := errors.New("stop")
		require.ErrorIs(t, s.List(ctx, "drops/", func(blob.Info) error { return stop }), stop, "callback errors propagate")

		require.NoError(t, s.Delete(ctx, keys), "1200 keys in one call, drivers batch internally")
		var left int
		require.NoError(t, s.List(ctx, "drops/s1/d1/", func(blob.Info) error { left++; return nil }))
		require.Equal(t, 0, left)
		_, err := s.Head(ctx, "drops/s1/d2/other.txt")
		require.NoError(t, err, "sibling prefix untouched")
	})

	t.Run("RejectsBadKeys", func(t *testing.T) {
		s := open(t)
		for _, bad := range []string{"", "/abs", "a//b", "a/../b", "./a"} {
			require.Error(t, s.Put(ctx, bad, strings.NewReader("x"), 1, blob.PutOptions{}), bad)
		}
	})
}
