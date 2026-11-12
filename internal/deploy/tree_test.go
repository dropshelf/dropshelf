package deploy

import (
	"archive/zip"
	"context"
	"io"
	"math"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestZipTreeMatchesInspect: a zip inspected through the tree interface gives the same files, the
// same totals and the same refusals as Inspect, which is the zip path's behaviour before the
// interface existed (design 2026-11-11 section 6.8).
func TestZipTreeMatchesInspect(t *testing.T) {
	inspect := func(t *testing.T, files []zfile, l Limits) (*Inspection, error) {
		t.Helper()
		tree, err := ZipTree(buildZip(t, files...), l)
		if err != nil {
			return nil, err
		}
		return InspectTree(tree, l)
	}

	insp, err := inspect(t, []zfile{{name: "dist/"}, {name: "dist/index.html", body: "a"}, {name: "dist/css/x.css", body: "bc"},
		{name: "__MACOSX/dist/._index.html", body: "junk"}, {name: "dist/.DS_Store", body: "junk"},
		{name: "dist/_dropshelf/queries.yaml", body: "queries: {}"}}, lim)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"index.html", "css/x.css"}, paths(insp))
	require.Equal(t, int64(3+len("queries: {}")), insp.TotalDeclared, "the queries file is stored, so it counts")
	require.Equal(t, "dist", insp.StrippedRoot)
	require.True(t, insp.HasQueries, "the queries file is found after the root is stripped")

	insp, err = inspect(t, []zfile{{name: "site/index.html", body: "a"}, {name: "site/c:/x.html", body: "b"}}, lim)
	require.NoError(t, err, "a name checked as it is in the zip is not checked again once its root is stripped")
	require.ElementsMatch(t, []string{"index.html", "c:/x.html"}, paths(insp))

	insp, err = inspect(t, []zfile{{name: "index.html", body: "1234567"}, {name: "_dropshelf/queries.yaml", body: "q"}}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 8})
	require.NoError(t, err)
	require.Equal(t, int64(8), insp.TotalDeclared, "the queries file is stored, so its bytes count")

	refusals := map[string]struct {
		files []zfile
		lim   Limits
		want  string
	}{
		"traversal":            {[]zfile{{name: "a/../b.txt", body: "x"}}, lim, `entry "a/../b.txt": .. segments are not allowed`},
		"reserved after strip": {[]zfile{{name: "root/_dropshelf/x", body: "x"}}, lim, `entry "root/_dropshelf/x": the _dropshelf/ prefix is reserved`},
		"file over directory":  {[]zfile{{name: "a", body: "x"}, {name: "a/b", body: "y"}}, lim, `path "a" is both a file and a directory holding "a/b"`},
		"symlink":              {[]zfile{{name: "link", body: "target", mode: 0o777 | 1<<27}}, lim, `entry "link" is a symlink; symlinks are not allowed`},
		"too many files":       {[]zfile{{name: "a", body: "x"}, {name: "b", body: "x"}}, Limits{MaxFiles: 1, MaxFileBytes: 100, MaxTotalBytes: 100}, "2 files exceeds the limit of 1"},
		"file too big":         {[]zfile{{name: "a", body: strings.Repeat("x", 11)}}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 100}, `entry "a" is 11 bytes, which exceeds the per-file limit of 10 bytes`},
		"total too big":        {[]zfile{{name: "a", body: "12345"}, {name: "b", body: "12345"}}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 8}, "uncompressed total exceeds the limit of 8 bytes"},
		"duplicate":            {[]zfile{{name: "a", body: "x"}, {name: "a", body: "y"}}, lim, `path "a" appears twice in the zip`},
		"empty zip":            {nil, lim, "zip contains no files"},
		"only queries":         {[]zfile{{name: "_dropshelf/queries.yaml", body: "queries: {}"}}, lim, "zip contains no files besides _dropshelf/queries.yaml"},
		"queries over total":   {[]zfile{{name: "index.html", body: "12345678"}, {name: "_dropshelf/queries.yaml", body: "q"}}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 8}, "uncompressed total exceeds the limit of 8 bytes"},
	}
	for name, c := range refusals {
		t.Run(name, func(t *testing.T) {
			_, err := inspect(t, c.files, c.lim)
			var ve *ValidationError
			require.ErrorAs(t, err, &ve)
			require.Equal(t, c.want, ve.Msg)
		})
	}
}

func TestZipTreeOpensAFileByItsStrippedPath(t *testing.T) {
	tree, err := ZipTree(buildZip(t, zfile{name: "site/index.html", body: "<h1>hi</h1>"}, zfile{name: "site/_dropshelf/queries.yaml", body: "q"}), lim)
	require.NoError(t, err)
	b := readTree(t, tree, "index.html")
	require.Equal(t, "<h1>hi</h1>", b)
	require.Equal(t, "q", readTree(t, tree, "_dropshelf/queries.yaml"))
	_, err = tree.Open(context.Background(), "site/index.html")
	require.Error(t, err, "the stripped root is not part of a path")
}

// mapTree is a tree whose files are given directly, the shape a version made from changed files has.
type mapTree map[string]string

func (m mapTree) Entries() []Entry {
	out := make([]Entry, 0, len(m))
	for p, b := range m {
		out = append(out, Entry{Path: p, DeclaredSize: int64(len(b))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func (m mapTree) Open(_ context.Context, p string) (io.ReadCloser, error) {
	b, ok := m[p]
	if !ok {
		return nil, errNoSuchPath(p)
	}
	return io.NopCloser(strings.NewReader(b)), nil
}

// TestInspectTreeAppliesThePathRulesToAnyTree: the rules that are about paths and sizes, not about
// the zip format, hold for a tree that never was a zip.
func TestInspectTreeAppliesThePathRulesToAnyTree(t *testing.T) {
	insp, err := InspectTree(mapTree{"index.html": "a", "_dropshelf/queries.yaml": "q"}, lim)
	require.NoError(t, err)
	require.Equal(t, []string{"index.html"}, paths(insp))
	require.True(t, insp.HasQueries)

	cases := map[string]struct {
		tree mapTree
		lim  Limits
		want string
	}{
		"reserved":            {mapTree{"_dropshelf/x": "x"}, lim, "the _dropshelf/ prefix is reserved"},
		"file over directory": {mapTree{"a": "x", "a/b": "y"}, lim, `path "a" is both a file and a directory holding "a/b"`},
		"too many files":      {mapTree{"a": "x", "b": "x"}, Limits{MaxFiles: 1, MaxFileBytes: 100, MaxTotalBytes: 100}, "2 files exceeds the limit of 1"},
		"file too big":        {mapTree{"a": strings.Repeat("x", 11)}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 100}, "exceeds the per-file limit of 10 bytes"},
		"total too big":       {mapTree{"a": "12345", "b": "12345"}, Limits{MaxFiles: 10, MaxFileBytes: 10, MaxTotalBytes: 8}, "uncompressed total exceeds the limit of 8 bytes"},
		"empty":               {mapTree{}, lim, "contains no files"},
		"traversal":           {mapTree{"a/../b": "x"}, lim, ".. segments are not allowed"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := InspectTree(c.tree, c.lim)
			var ve *ValidationError
			require.ErrorAs(t, err, &ve)
			require.Contains(t, ve.Msg, c.want)
		})
	}
}

func readTree(t *testing.T, tree Tree, p string) string {
	t.Helper()
	rc, err := tree.Open(context.Background(), p)
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	require.NoError(t, err)
	return string(b)
}

// mustTree is a zip's tree under limits wide enough never to refuse, for tests that inspect
// separately.
func mustTree(t *testing.T, zr *zip.Reader) Tree {
	t.Helper()
	tree, err := ZipTree(zr, Limits{MaxFiles: math.MaxInt, MaxFileBytes: math.MaxInt64, MaxTotalBytes: math.MaxInt64})
	require.NoError(t, err)
	return tree
}

// sliceTree is a tree that may list one path twice, which a map cannot.
type sliceTree []Entry

func (s sliceTree) Entries() []Entry { return s }
func (s sliceTree) Open(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}

func TestInspectTreeRefusesAPathTwiceAndTheQueriesFileTwice(t *testing.T) {
	_, err := InspectTree(sliceTree{{Path: "index.html", DeclaredSize: 1}, {Path: "index.html", DeclaredSize: 1}}, lim)
	require.EqualError(t, err, `path "index.html" appears twice in the version`)
	_, err = InspectTree(sliceTree{{Path: "index.html", DeclaredSize: 1}, {Path: "_dropshelf/queries.yaml", DeclaredSize: 1}, {Path: "_dropshelf/queries.yaml", DeclaredSize: 1}}, lim)
	require.EqualError(t, err, `path "_dropshelf/queries.yaml" appears twice in the version`)
}
