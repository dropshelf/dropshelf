package diskcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// source is a fetch function that counts its calls and answers with a fixed body, or an error.
type source struct {
	body  string
	err   error
	calls atomic.Int32
}

func (s *source) fetch(context.Context) (io.ReadCloser, error) {
	s.calls.Add(1)
	if s.err != nil {
		return nil, s.err
	}
	return io.NopCloser(strings.NewReader(s.body)), nil
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func readAll(t *testing.T, r io.ReadSeekCloser) string {
	t.Helper()
	b, err := io.ReadAll(r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	return string(b)
}

func countFiles(t *testing.T, root string) int {
	t.Helper()
	n := 0
	require.NoError(t, filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			n++
		}
		return nil
	}))
	return n
}

func TestFillThenHit(t *testing.T) {
	c, err := New(t.TempDir(), 1<<20)
	require.NoError(t, err)
	src := &source{body: "hello, cache"}
	ctx := context.Background()

	r, hit, err := c.Open(ctx, "drops/S/D/index.html", int64(len(src.body)), digest(src.body), src.fetch)
	require.NoError(t, err)
	require.False(t, hit)
	require.Equal(t, src.body, readAll(t, r))

	r, hit, err = c.Open(ctx, "drops/S/D/index.html", int64(len(src.body)), digest(src.body), src.fetch)
	require.NoError(t, err)
	require.True(t, hit)
	require.Equal(t, src.body, readAll(t, r))
	require.Equal(t, int32(1), src.calls.Load(), "the second Open is answered from disk")

	bytes, objects := c.Stats()
	require.Equal(t, int64(len(src.body)), bytes)
	require.Equal(t, int64(1), objects)
}

func TestReaderSeeks(t *testing.T) {
	c, err := New(t.TempDir(), 1<<20)
	require.NoError(t, err)
	src := &source{body: "0123456789"}
	r, _, err := c.Open(context.Background(), "k", 10, "", src.fetch)
	require.NoError(t, err)
	defer r.Close()
	_, err = r.Seek(2, io.SeekStart)
	require.NoError(t, err)
	b := make([]byte, 3)
	_, err = io.ReadFull(r, b)
	require.NoError(t, err)
	require.Equal(t, "234", string(b), "a Range request on the handler side is a seek here")
}

func TestEvictionUnlinksInLeastRecentlyUsedOrder(t *testing.T) {
	dir := t.TempDir()
	c, err := New(dir, 10)
	require.NoError(t, err)
	ctx := context.Background()
	open := func(key, body string) {
		r, _, err := c.Open(ctx, key, int64(len(body)), "", (&source{body: body}).fetch)
		require.NoError(t, err)
		require.NoError(t, r.Close())
	}
	open("a", "1234")
	open("b", "5678")
	open("a", "1234") // touch a, so b is now the oldest
	open("c", "abc")  // 4+4+3 = 11 > 10: b goes
	_, err = os.Stat(c.path("b"))
	require.True(t, errors.Is(err, os.ErrNotExist), "the evicted entry's file is unlinked")
	_, err = os.Stat(c.path("a"))
	require.NoError(t, err)
	_, err = os.Stat(c.path("c"))
	require.NoError(t, err)
	bytes, objects := c.Stats()
	require.Equal(t, int64(7), bytes)
	require.Equal(t, int64(2), objects)
	require.Equal(t, 2, countFiles(t, filepath.Join(dir, "objects")), "the directory holds exactly what the index says")
}

func TestSizeMismatchRefusesTheFill(t *testing.T) {
	dir := t.TempDir()
	var reported []string
	c, err := New(dir, 1<<20, OnError(func(op string, _ error) { reported = append(reported, op) }))
	require.NoError(t, err)
	src := &source{body: "short"}
	_, _, err = c.Open(context.Background(), "k", 100, "", src.fetch)
	require.ErrorIs(t, err, ErrCache)
	require.ErrorIs(t, err, ErrMismatch)
	require.Equal(t, []string{"fill"}, reported)
	_, objects := c.Stats()
	require.Zero(t, objects)
	require.Zero(t, countFiles(t, filepath.Join(dir, "tmp")), "the temporary file is removed")
	require.Zero(t, countFiles(t, filepath.Join(dir, "objects")))
}

func TestDigestMismatchRefusesTheFill(t *testing.T) {
	dir := t.TempDir()
	c, err := New(dir, 1<<20)
	require.NoError(t, err)
	src := &source{body: "the real bytes"}
	_, _, err = c.Open(context.Background(), "k", int64(len(src.body)), digest("what the manifest said"), src.fetch)
	require.ErrorIs(t, err, ErrCache)
	require.ErrorIs(t, err, ErrMismatch)
	require.Contains(t, err.Error(), "digest")
	require.Zero(t, countFiles(t, filepath.Join(dir, "tmp")))
	require.Zero(t, countFiles(t, filepath.Join(dir, "objects")))
}

func TestFetchErrorIsReturnedAsItself(t *testing.T) {
	dir := t.TempDir()
	var reported []string
	c, err := New(dir, 1<<20, OnError(func(op string, _ error) { reported = append(reported, op) }))
	require.NoError(t, err)
	boom := errors.New("s3 down")
	_, _, err = c.Open(context.Background(), "k", 5, "", (&source{err: boom}).fetch)
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, ErrCache, "the source failed, not the cache")
	require.Empty(t, reported)
	require.Zero(t, countFiles(t, filepath.Join(dir, "objects")))
	require.Zero(t, countFiles(t, filepath.Join(dir, "tmp")), "the scratch file opened before the fetch is removed")
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

func TestBodyReadErrorIsTheSourcesNotTheCaches(t *testing.T) {
	c, err := New(t.TempDir(), 1<<20)
	require.NoError(t, err)
	boom := errors.New("connection reset")
	fetch := func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(io.MultiReader(strings.NewReader("abc"), errReader{boom})), nil
	}
	_, _, err = c.Open(context.Background(), "k", 6, "", fetch)
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, ErrCache)
}

func TestConcurrentOpensFetchOnce(t *testing.T) {
	c, err := New(t.TempDir(), 1<<20)
	require.NoError(t, err)
	src := &source{body: "shared"}
	const callers = 25
	var wg sync.WaitGroup
	release := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-release
			r, _, err := c.Open(context.Background(), "k", 6, digest("shared"), src.fetch)
			if err != nil {
				t.Error(err)
				return
			}
			b, err := io.ReadAll(r)
			_ = r.Close()
			if err != nil || string(b) != "shared" {
				t.Errorf("got %q, %v", b, err)
			}
		}()
	}
	close(release)
	wg.Wait()
	require.Equal(t, int32(1), src.calls.Load(), "one fetch for every caller of a cold key")
}

// TestLateArriversDoNotFetchAgain mirrors internal/serve's runFetchesOnceUnderConcurrency: many
// rounds of many callers released together on one cold key per round. It hunts the caller that misses
// the index, is descheduled, and reaches its flight after an earlier flight has filled the key, which
// singleflight alone does not collapse; the index read inside the flight is what stops it fetching
// again. Detection is probabilistic and needs more than one processor, see that runner's comment.
func TestLateArriversDoNotFetchAgain(t *testing.T) {
	c, err := New(t.TempDir(), 1<<20)
	require.NoError(t, err)
	const rounds, callers = 200, 24
	var fetches atomic.Int32
	for r := 0; r < rounds; r++ {
		key := "k-" + strconv.Itoa(r)
		fetch := func(context.Context) (io.ReadCloser, error) {
			fetches.Add(1)
			return io.NopCloser(strings.NewReader("x")), nil
		}
		release := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < callers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-release
				f, _, err := c.Open(context.Background(), key, 1, "", fetch)
				if err != nil {
					t.Errorf("round %d: %v", r, err)
					return
				}
				_ = f.Close()
			}()
		}
		close(release)
		wg.Wait()
	}
	require.Equal(t, int32(rounds), fetches.Load(), "one fetch per key, however the callers interleaved")
}

func TestUnwritableDirectoryFailsOpenWithoutAskingTheSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	dir := t.TempDir()
	var reported []string
	c, err := New(dir, 1<<20, OnError(func(op string, _ error) { reported = append(reported, op) }))
	require.NoError(t, err)
	for _, sub := range []string{"objects", "tmp"} {
		p := filepath.Join(dir, sub)
		require.NoError(t, os.Chmod(p, 0o500))
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	}
	src := &source{body: "x"}
	_, _, err = c.Open(context.Background(), "k", 1, "", src.fetch)
	require.ErrorIs(t, err, ErrCache)
	require.Zero(t, src.calls.Load(), "a cache that cannot take the bytes does not fetch them: the caller reads the source once, not twice")
	require.Equal(t, []string{"fill"}, reported)
}

func TestNewClearsLeftoversAndNothingElse(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "objects", "ab"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "objects", "ab", "stale"), []byte("old"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "tmp"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tmp", "put-half"), []byte("partial"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "unrelated"), []byte("keep"), 0o644))

	c, err := New(dir, 1<<20)
	require.NoError(t, err)
	require.Zero(t, countFiles(t, filepath.Join(dir, "objects")))
	require.Zero(t, countFiles(t, filepath.Join(dir, "tmp")))
	_, err = os.Stat(filepath.Join(dir, "unrelated"))
	require.NoError(t, err, "only the two subdirectories are cleared; dir itself may be a mount point")
	bytes, objects := c.Stats()
	require.Zero(t, bytes)
	require.Zero(t, objects)
}

func TestNewRefusesADirectoryItCannotWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	parent := t.TempDir()
	require.NoError(t, os.Chmod(parent, 0o500))
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
	_, err := New(filepath.Join(parent, "cache"), 1<<20)
	require.Error(t, err)
	require.Contains(t, err.Error(), filepath.Join(parent, "cache"), "the error names the directory an operator has to fix")
}

func TestNewRejectsBadArguments(t *testing.T) {
	_, err := New("", 1<<20)
	require.Error(t, err)
	_, err = New(t.TempDir(), 0)
	require.Error(t, err)
}

func TestFileRemovedBehindTheIndexIsRefilled(t *testing.T) {
	dir := t.TempDir()
	var reported []string
	c, err := New(dir, 1<<20, OnError(func(op string, _ error) { reported = append(reported, op) }))
	require.NoError(t, err)
	src := &source{body: "bytes"}
	ctx := context.Background()
	r, _, err := c.Open(ctx, "k", 5, "", src.fetch)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	require.NoError(t, os.Remove(c.path("k")), "the disk loses the file behind the index")

	r, hit, err := c.Open(ctx, "k", 5, "", src.fetch)
	require.NoError(t, err)
	require.False(t, hit, "the stale index entry is dropped and the key filled again")
	require.Equal(t, "bytes", readAll(t, r))
	require.Equal(t, int32(2), src.calls.Load())
	require.Equal(t, []string{"open"}, reported, "the vanished file is reported as an open failure")
	_, objects := c.Stats()
	require.Equal(t, int64(1), objects)
}

func TestNonMissingOpenFailureRetainsAccountingWithoutRefill(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	var reported []error
	c, err := New(t.TempDir(), 5, OnError(func(op string, err error) {
		require.Equal(t, "open", op)
		reported = append(reported, err)
	}))
	require.NoError(t, err)
	src := &source{body: "bytes"}
	r, _, err := c.Open(context.Background(), "k", 5, "", src.fetch)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	require.NoError(t, os.Chmod(c.path("k"), 0))
	t.Cleanup(func() { _ = os.Chmod(c.path("k"), 0o644) })
	src.err = errors.New("source unavailable too")
	r, hit, err := c.Open(context.Background(), "k", 5, "", src.fetch)
	if r != nil {
		_ = r.Close()
	}
	require.ErrorIs(t, err, ErrCache)
	require.ErrorIs(t, err, os.ErrPermission)
	require.False(t, hit)
	require.Equal(t, int32(1), src.calls.Load(), "a non-missing open failure must not try another fill")
	require.Equal(t, []error{err}, reported)
	bytes, objects := c.Stats()
	require.Equal(t, int64(5), bytes, "the inaccessible file still occupies disk")
	require.Equal(t, int64(1), objects)
	require.FileExists(t, c.path("k"))
	// Once access recovers the same file is a hit, and normal eviction can reclaim it.
	require.NoError(t, os.Chmod(c.path("k"), 0o644))
	r, hit, err = c.Open(context.Background(), "k", 5, "", src.fetch)
	require.NoError(t, err)
	require.True(t, hit)
	require.Equal(t, "bytes", readAll(t, r))
	r, _, err = c.Open(context.Background(), "other", 5, "", (&source{body: "other"}).fetch)
	require.NoError(t, err)
	require.Equal(t, "other", readAll(t, r))
	require.NoFileExists(t, c.path("k"))
}

func TestReaderFaultsAreReportedOnceWithoutRemovingAReplacement(t *testing.T) {
	for _, action := range []string{"read", "seek"} {
		t.Run(action, func(t *testing.T) {
			var reported []error
			c, err := New(t.TempDir(), 3, OnError(func(op string, err error) {
				require.Equal(t, "open", op)
				reported = append(reported, err)
			}))
			require.NoError(t, err)
			src := &source{body: "abc"}
			old, _, err := c.Open(context.Background(), "a", 3, "", src.fetch)
			require.NoError(t, err)
			require.NoError(t, old.Close()) // A closed descriptor deterministically fails both operations.
			for _, key := range []string{"b", "a"} {
				r, _, err := c.Open(context.Background(), key, 3, "", src.fetch)
				require.NoError(t, err)
				require.NoError(t, r.Close())
			}
			if action == "seek" {
				_, err = old.Seek(0, io.SeekStart)
			} else {
				_, err = old.Read(make([]byte, 3))
			}
			require.ErrorIs(t, err, ErrCache)
			require.ErrorIs(t, err, os.ErrClosed)
			require.Contains(t, err.Error(), action)
			require.Equal(t, []error{err}, reported)
			_, again := old.Read(make([]byte, 3))
			require.Same(t, err, again, "the failed reader is terminal and reports its fault once")
			r, hit, err := c.Open(context.Background(), "a", 3, "", src.fetch)
			require.NoError(t, err)
			require.True(t, hit, "an older reader cannot invalidate a replacement")
			require.Equal(t, "abc", readAll(t, r))
			bytes, objects := c.Stats()
			require.Equal(t, int64(3), bytes)
			require.Equal(t, int64(1), objects)
			require.Len(t, reported, 1)
		})
	}
}

func TestReaderEarlyEOFIsACacheFault(t *testing.T) {
	var reported []error
	c, err := New(t.TempDir(), 10, OnError(func(op string, err error) {
		require.Equal(t, "open", op)
		reported = append(reported, err)
	}))
	require.NoError(t, err)
	r, _, err := c.Open(context.Background(), "a", 10, "", (&source{body: "0123456789"}).fetch)
	require.NoError(t, err)
	defer r.Close()
	require.NoError(t, os.Truncate(c.path("a"), 4))
	b, err := io.ReadAll(r)
	require.Equal(t, "0123", string(b))
	require.ErrorIs(t, err, ErrCache)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Equal(t, []error{err}, reported)
}

func TestNewFailuresWrapAndReportCacheErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	for _, tc := range []struct {
		name string
		dir  string
		max  int64
	}{
		{"empty directory", "", 1},
		{"zero bound", t.TempDir(), 0},
		{"negative bound", t.TempDir(), -1},
		{"file as directory", file, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reported []error
			_, err := New(tc.dir, tc.max, OnError(func(op string, err error) {
				require.Equal(t, "fill", op)
				reported = append(reported, err)
			}))
			require.ErrorIs(t, err, ErrCache)
			require.Equal(t, []error{err}, reported)
		})
	}
}

func TestInvalidSizesDoNotFetchOrLeaveObjects(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int64
		max  int64
	}{
		{"negative", -1, 10},
		{"above bound", 11, 10},
		{"overflow", math.MaxInt64, math.MaxInt64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var reported []string
			c, err := New(dir, tc.max, OnError(func(op string, err error) {
				require.ErrorIs(t, err, ErrCache)
				reported = append(reported, op)
			}))
			require.NoError(t, err)
			src := &source{body: "12345678901"}
			r, hit, err := c.Open(context.Background(), "k", tc.size, "", src.fetch)
			if r != nil {
				_ = r.Close()
			}
			require.ErrorIs(t, err, ErrCache)
			require.False(t, hit)
			require.Zero(t, src.calls.Load())
			require.Equal(t, []string{"fill"}, reported)
			require.Zero(t, countFiles(t, dir))
			bytes, objects := c.Stats()
			require.Zero(t, bytes)
			require.Zero(t, objects)
		})
	}
}

func TestEmptyAndAtBoundObjectsAreCacheable(t *testing.T) {
	c, err := New(t.TempDir(), 3)
	require.NoError(t, err)
	for _, body := range []string{"", "abc"} {
		src := &source{body: body}
		for _, wantHit := range []bool{false, true} {
			r, hit, err := c.Open(context.Background(), body, int64(len(body)), digest(body), src.fetch)
			require.NoError(t, err)
			require.Equal(t, wantHit, hit)
			require.Equal(t, body, readAll(t, r))
		}
	}
	bytes, objects := c.Stats()
	require.Equal(t, int64(3), bytes)
	require.Equal(t, int64(2), objects)
}

func TestLongBodyIsRejectedAfterOneExtraByte(t *testing.T) {
	dir := t.TempDir()
	c, err := New(dir, 10)
	require.NoError(t, err)
	body := strings.NewReader("0123456789")
	_, _, err = c.Open(context.Background(), "k", 3, "", func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(body), nil
	})
	require.ErrorIs(t, err, ErrCache)
	require.ErrorIs(t, err, ErrMismatch)
	require.Equal(t, 6, body.Len(), "the copy is capped at size plus one")
	require.Zero(t, countFiles(t, dir))
}

func TestEvictionFailureRollsBackTheTriggeringFill(t *testing.T) {
	dir := t.TempDir()
	var reported []string
	c, err := New(dir, 1, OnError(func(op string, err error) {
		require.ErrorIs(t, err, ErrCache)
		reported = append(reported, op)
	}))
	require.NoError(t, err)
	ctx := context.Background()
	r, _, err := c.Open(ctx, "a", 1, "", (&source{body: "a"}).fetch)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	// A nonempty directory deterministically refuses Remove, including when tests run as root.
	require.NoError(t, os.Remove(c.path("a")))
	require.NoError(t, os.Mkdir(c.path("a"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(c.path("a"), "unremovable"), nil, 0o600))
	src := &source{body: "b"}
	r, hit, err := c.Open(ctx, "b", 1, "", src.fetch)
	if r != nil {
		_ = r.Close()
	}
	require.ErrorIs(t, err, ErrCache)
	require.False(t, hit)
	require.Equal(t, []string{"evict"}, reported, "the failing unlink is counted once")
	bytes, objects := c.Stats()
	require.Zero(t, bytes)
	require.Zero(t, objects)
	_, err = os.Stat(c.path("b"))
	require.ErrorIs(t, err, os.ErrNotExist, "the triggering fill leaves no published orphan")
	require.Zero(t, countFiles(t, filepath.Join(dir, "tmp")))
	r, hit, err = c.Open(ctx, "b", 1, "", src.fetch)
	require.NoError(t, err)
	require.False(t, hit)
	require.Equal(t, "b", readAll(t, r))
	require.Equal(t, int32(2), src.calls.Load())
}

func TestCleanupFailuresReportWithoutChangingSourceError(t *testing.T) {
	for _, atFetch := range []bool{true, false} {
		t.Run(strconv.FormatBool(atFetch), func(t *testing.T) {
			dir := t.TempDir()
			var reported []error
			c, err := New(dir, 10, OnError(func(op string, err error) {
				require.Equal(t, "fill", op)
				require.ErrorIs(t, err, ErrCache)
				reported = append(reported, err)
			}))
			require.NoError(t, err)
			boom := errors.New("source disconnected")
			_, _, err = c.Open(context.Background(), "k", 1, "", func(context.Context) (io.ReadCloser, error) {
				entries, err := os.ReadDir(filepath.Join(dir, "tmp"))
				require.NoError(t, err)
				require.Len(t, entries, 1)
				tmp := filepath.Join(dir, "tmp", entries[0].Name())
				require.NoError(t, os.Remove(tmp))
				require.NoError(t, os.Mkdir(tmp, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(tmp, "obstruction"), nil, 0o600))
				if atFetch {
					return nil, boom
				}
				return io.NopCloser(errReader{boom}), nil
			})
			require.Same(t, boom, err, "a cleanup error must not turn a source error into ErrCache")
			require.Len(t, reported, 1, "the failed scratch unlink must be visible")
			_, objects := c.Stats()
			require.Zero(t, objects)
		})
	}
}

func TestRenameFailureRemovesScratchAndReportsOnce(t *testing.T) {
	dir := t.TempDir()
	var reported []string
	c, err := New(dir, 10, OnError(func(op string, _ error) { reported = append(reported, op) }))
	require.NoError(t, err)
	_, _, err = c.Open(context.Background(), "k", 1, "", func(context.Context) (io.ReadCloser, error) {
		require.NoError(t, os.Mkdir(c.path("k"), 0o755))
		return io.NopCloser(strings.NewReader("x")), nil
	})
	require.ErrorIs(t, err, ErrCache)
	require.Equal(t, []string{"fill"}, reported, "closing an already closed scratch file is not a second failure")
	require.Zero(t, countFiles(t, filepath.Join(dir, "tmp")))
	_, objects := c.Stats()
	require.Zero(t, objects)
}

func TestReaderRemainsUsableAfterEviction(t *testing.T) {
	c, err := New(t.TempDir(), 3)
	require.NoError(t, err)
	r, _, err := c.Open(context.Background(), "a", 3, "", (&source{body: "abc"}).fetch)
	require.NoError(t, err)
	defer r.Close()
	other, _, err := c.Open(context.Background(), "b", 3, "", (&source{body: "xyz"}).fetch)
	require.NoError(t, err)
	require.NoError(t, other.Close())
	_, err = os.Stat(c.path("a"))
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Equal(t, "abc", readAll(t, r))
}

func TestUnrelatedFillsRunWhileOneFetchIsBlocked(t *testing.T) {
	c, err := New(t.TempDir(), 10)
	require.NoError(t, err)
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	first := make(chan error, 1)
	go func() {
		r, _, err := c.Open(context.Background(), "a", 1, "", func(context.Context) (io.ReadCloser, error) {
			close(started)
			<-release
			return io.NopCloser(strings.NewReader("a")), nil
		})
		if r != nil {
			_ = r.Close()
		}
		first <- err
	}()
	<-started
	second := make(chan error, 1)
	go func() {
		r, _, err := c.Open(context.Background(), "b", 1, "", (&source{body: "b"}).fetch)
		if r != nil {
			_ = r.Close()
		}
		second <- err
	}()
	select {
	case err := <-second:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("an unrelated fetch waited for the blocked source")
	}
	// Wait for the first goroutine before TempDir cleanup, after the deferred release.
	t.Cleanup(func() { require.NoError(t, <-first) })
}

func TestConcurrentEvictionsAndRefillsKeepDiskAndIndexCoherent(t *testing.T) {
	dir := t.TempDir()
	c, err := New(dir, 3)
	require.NoError(t, err)
	var wg sync.WaitGroup
	const workers, rounds = 8, 100
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := 0; round < rounds; round++ {
				key := strconv.Itoa((worker + round) % workers)
				r, _, err := c.Open(context.Background(), key, 1, "", (&source{body: key}).fetch)
				if errors.Is(err, ErrCache) {
					continue // Another fill can evict a key before its caller opens it.
				}
				if err != nil {
					t.Error(err)
					return
				}
				body, err := io.ReadAll(r)
				_ = r.Close()
				if err != nil || string(body) != key {
					t.Errorf("key %s: body %q, error %v", key, body, err)
				}
			}
		}()
	}
	wg.Wait()
	bytes, objects := c.Stats()
	require.LessOrEqual(t, bytes, int64(3))
	require.Equal(t, objects, bytes)
	require.Equal(t, int(objects), countFiles(t, filepath.Join(dir, "objects")))
	require.Zero(t, countFiles(t, filepath.Join(dir, "tmp")))
	for key := 0; key < workers; key++ {
		_, indexed := c.index.Get(strconv.Itoa(key))
		_, err := os.Stat(c.path(strconv.Itoa(key)))
		if indexed {
			require.NoError(t, err, "an indexed file must remain after all concurrent work finishes")
		} else {
			require.ErrorIs(t, err, os.ErrNotExist, "unindexed fills must not leave files behind")
		}
	}
}

func TestDelayedEvictionReportCannotUnlinkARefilledKey(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	c, err := New(t.TempDir(), 3, OnError(func(op string, _ error) {
		if op == "evict" {
			close(entered)
			<-release
		}
	}))
	require.NoError(t, err)
	ctx := context.Background()
	for _, key := range []string{"a", "b", "c"} {
		r, _, err := c.Open(ctx, key, 1, "", (&source{body: key}).fetch)
		require.NoError(t, err)
		require.NoError(t, r.Close())
	}
	require.NoError(t, os.Remove(c.path("a")))
	require.NoError(t, os.Mkdir(c.path("a"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(c.path("a"), "obstruction"), nil, 0o600))
	trigger := make(chan error, 1)
	go func() {
		r, _, err := c.Open(ctx, "d", 3, "", (&source{body: "ddd"}).fetch)
		if r != nil {
			_ = r.Close()
		}
		trigger <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the eviction failure was not reported")
	}
	refill := make(chan error, 1)
	go func() {
		// Stats and a separate key's fill must remain usable during an error hook.
		c.Stats()
		r, _, err := c.Open(ctx, "b", 1, "", (&source{body: "b"}).fetch)
		if r != nil {
			_ = r.Close()
		}
		refill <- err
	}()
	select {
	case err := <-refill:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the error hook held the cache lock")
	}
	unblock()
	require.ErrorIs(t, <-trigger, ErrCache)
	// Before publication and eviction were serialized, the blocked first callback let b be
	// refilled, then the second callback unlinked the replacement while leaving it indexed.
	body, err := os.ReadFile(c.path("b"))
	require.NoError(t, err, "the replacement survives all callbacks from the older insertion")
	require.Equal(t, "b", string(body))
	bytes, objects := c.Stats()
	require.Equal(t, int64(1), bytes)
	require.Equal(t, int64(1), objects)
}
