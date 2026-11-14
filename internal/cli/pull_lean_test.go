package cli

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// Pull and checkout stream the archive, choose it by bytes, and fetch single files in parallel
// (design 2026-11-14 section 6).

func TestUseArchiveChoosesByBytes(t *testing.T) {
	want := FileList{"big.bin": {Size: 1000}}
	var small []string
	for i := range 30 {
		p := fmt.Sprintf("s%d.txt", i)
		want[p] = FileRef{Size: 1}
		small = append(small, p)
	}
	require.False(t, useArchive(small, want), "30 small files beside a large one go one by one")
	three := FileList{"a": {Size: 40}, "b": {Size: 20}, "c": {Size: 20}, "d": {Size: 10}, "e": {Size: 10}}
	require.True(t, useArchive([]string{"a", "b", "c"}, three), "80% of the bytes take the archive")
	require.False(t, useArchive(nil, three))
}

// manyChanged is a drop with one large unchanged file and n small ones Bob changed since the folder's
// base, so a pull fetches the n small files one by one.
func manyChanged(t *testing.T, n int) (*clitest.Server, *tenv) {
	t.Helper()
	s := clitest.New(t)
	files := map[string]string{"big.bin": strings.Repeat("x", 100_000)}
	for i := range n {
		files[fmt.Sprintf("p%d.html", i)] = "old"
	}
	_, v1 := s.AddDrop("site", clitest.Alice, files)
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", files)
	next := map[string]string{"big.bin": files["big.bin"]}
	for i := range n {
		next[fmt.Sprintf("p%d.html", i)] = "new"
	}
	s.AddVersion("site", v1.ID, clitest.Bob, "New pages", next, true)
	return s, e
}

// fileWatch is a transport that sees each single-file download: it can hold requests until enough
// are in flight, and fail the nth.
type fileWatch struct {
	mu       sync.Mutex
	inFlight int
	most     int
	seen     int
	failAt   int
	gate     int
	opened   chan struct{}
}

func (w *fileWatch) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.Contains(r.URL.Path, "/files/") {
		return http.DefaultTransport.RoundTrip(r)
	}
	w.mu.Lock()
	w.seen++
	n := w.seen
	w.inFlight++
	w.most = max(w.most, w.inFlight)
	if w.gate > 0 && w.inFlight >= w.gate {
		close(w.opened)
		w.gate = 0
	}
	opened := w.opened
	w.mu.Unlock()
	defer func() { w.mu.Lock(); w.inFlight--; w.mu.Unlock() }()
	if opened != nil {
		select {
		case <-opened:
		case <-time.After(2 * time.Second):
		}
	}
	if n == w.failAt {
		return &http.Response{StatusCode: 500, Header: http.Header{"Content-Type": {"application/problem+json"}},
			Body: http.NoBody, Request: r}, nil
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestPullFetchesInParallel(t *testing.T) {
	_, e := manyChanged(t, 10)
	w := &fileWatch{gate: fetchWorkers, opened: make(chan struct{})}
	e.http = &http.Client{Transport: w}
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, fetchWorkers, w.most, "six files at a time, never more")
	require.Equal(t, "new", read(t, e.dir, "p9.html"))
}

func TestPullFailingMidwayLeavesNoTempAndNoPartialFile(t *testing.T) {
	_, e := manyChanged(t, 10)
	e.http = &http.Client{Transport: &fileWatch{failAt: 3}}
	require.NotEqual(t, ExitOK, e.run("pull"))
	for i := range 10 {
		require.Equal(t, "old", read(t, e.dir, fmt.Sprintf("p%d.html", i)), "nothing is written when a download fails")
	}
	entries, err := os.ReadDir(filepath.Join(e.dir, linkDir))
	require.NoError(t, err)
	for _, x := range entries {
		require.False(t, strings.HasPrefix(x.Name(), "pull-"), "no temp left: %s", x.Name())
	}
}

func TestPullStreamsTheArchive(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "big.bin": strings.Repeat("y", 50_000)})
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitOK, e.run("checkout", "-d", "site", "1"), e.err.String())
	require.Equal(t, "one", read(t, e.dir, "index.html"))
	entries, err := os.ReadDir(filepath.Join(e.dir, linkDir))
	require.NoError(t, err)
	for _, x := range entries {
		require.False(t, strings.HasPrefix(x.Name(), "pull-"), "no temp left: %s", x.Name())
	}
	archived := false
	for _, u := range s.URLs {
		archived = archived || strings.HasSuffix(u, "/archive")
	}
	require.True(t, archived, "a checkout of the whole version takes the archive")
}
