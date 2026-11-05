package api

import (
	"bytes"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// allocated is the bytes fn allocates, garbage included, which bounds what it can ever hold.
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A body of the smallest lines (4 MB, a quarter of the default cap, so the race-enabled suite stays
// quick; unbounded, it allocates over a gigabyte): the parser stops at the drop's document
// limit and keeps a hundred errors, so what it holds does not grow with the body. Lines that are
// all errors still cost a decode each, garbage the collector reclaims as it goes.
func TestParseImportIsBoundedByTheDropNotTheBody(t *testing.T) {
	n := 0
	newID := func() string { n++; return fmt.Sprintf("x%d", n) }
	for name, body := range map[string][]byte{
		"blank lines":   bytes.Repeat([]byte("\n"), 4<<20),
		"empty objects": bytes.Repeat([]byte("{}\n"), (4<<20)/3),
		"invalid lines": bytes.Repeat([]byte("[]\n"), (4<<20)/3),
	} {
		var p importParse
		got := allocated(func() { p = parseImport(body, newID, 20000) })
		require.Less(t, got, uint64(64<<20), "%s: %d MB allocated", name, got>>20)
		require.LessOrEqual(t, len(p.errs), reportCap, name)
		require.LessOrEqual(t, len(p.docs), 20001, name)
	}
}

func TestParseImportStopsPastTheLimitAndCountsEveryError(t *testing.T) {
	var sb strings.Builder
	for i := range 5 {
		fmt.Fprintf(&sb, "{\"id\":\"d%d\"}\n", i)
	}
	p := parseImport([]byte(sb.String()), nil, 3)
	require.True(t, p.over, "four distinct documents cannot fit three")
	require.Len(t, p.docs, 4)

	p = parseImport(bytes.Repeat([]byte("[]\n"), 300), nil, 10)
	require.False(t, p.over)
	require.Len(t, p.errs, reportCap)
	require.Equal(t, 300, p.errsTotal)
	require.Equal(t, 1, p.errs[0].Line)
}

// Through the route: the maximal body answers 507 at once, and a file with bad lines past the
// report's cap says how many there are.
func TestImportOfAMaximalBodyIsRefusedAtTheLimit(t *testing.T) {
	l := testDBLimits
	l.MaxImportBytes = 16 << 20
	f := newFixture(t).withDBLimits(l)
	f.deployDrop(t, "alice", "lunch")
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", strings.Repeat("{}\n", (16<<20)/3)))
	require.Equal(t, http.StatusInsufficientStorage, rr.Code, rr.Body.String()[:min(200, rr.Body.Len())])
	require.Equal(t, "docs", report["quota"])
	require.EqualValues(t, 0, report["after"].(map[string]any)["docs"], "nothing was written")

	rr, report = f.do(t, importCall("alice", "lunch", "votes", "", strings.Repeat("[]\n", 300)))
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code)
	require.Len(t, report["errors"], reportCap)
	require.EqualValues(t, 300, report["errorsTotal"])
}

// A file that is both wrong and too big says what is wrong first: fixing it comes before splitting
// it. The quota rides along in the report.
func TestInvalidLinesWinOverTheQuota(t *testing.T) {
	l := testDBLimits
	l.MaxDocsPerDrop = 2
	f := newFixture(t).withDBLimits(l)
	f.deployDrop(t, "alice", "lunch")
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", "{}\n[1]\n{}\n{}"))
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	require.Equal(t, "docs", report["quota"])
	require.Equal(t, float64(2), report["errors"].([]any)[0].(map[string]any)["line"])
}

// The precedence holds whichever layer finds the fault and whichever limit is crossed.
func TestStoreFaultsWinOverEveryQuota(t *testing.T) {
	l := testDBLimits
	l.MaxDocsPerDrop = 10
	f := newFixture(t).withDBLimits(l)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 8)
	var sb strings.Builder
	for i := range 5 {
		fmt.Fprintf(&sb, "{\"id\":\"n%d\"}\n", i)
	}
	sb.WriteString(`{"id":"bad","createdBy":"nobody-here"}`)
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", sb.String()))
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	require.Equal(t, "docs", report["quota"])

	l = testDBLimits
	l.MaxBytesPerDrop = 200
	f = newFixture(t).withDBLimits(l)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 1)
	body := `{"id":"votes-0","rev":999999,"n":5}` + "\n" + `{"id":"pad","s":"` + strings.Repeat("x", 400) + `"}`
	rr, report = f.do(t, importCall("alice", "lunch", "votes", "dryRun=true", body))
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	require.Equal(t, "bytes", report["quota"])
}
