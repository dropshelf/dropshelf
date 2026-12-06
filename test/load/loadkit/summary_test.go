package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
	}
	return dir
}

const fixtureMetrics = `t_seconds,cpu_seconds,resident_bytes,heap_inuse_bytes,goroutines,pool_in_use,pool_open,pool_wait_count,pool_wait_seconds,pool_idle_closed,streams,event_lag_seconds,event_lag_count,refused_429,refused_507
0,10,100000000,30000000,50,2,4,5,0.5,100,0,2,100,0,0
2,10.2,150000000,40000000,2100,16,16,25,1.5,110,2000,2.5,150,0,0
4,12.1,262144000,90000000,2150,12,16,45,4.75,118,2000,3,200,1,3
6,14.3,200000000,60000000,2120,3,16,45,4.75,122,1990,4,250,1,3
8,15.9,200000000,60000000,2120,3,16,45,4.75,125,1990,5,300,1,3
10,17.8,200000000,60000000,2120,3,16,45,4.75,128,1990,6,400,1,3
12,19.7,200000000,60000000,2120,3,16,45,4.75,130,1990,8,500,1,3
`

const fixtureWaits = `t_seconds,state,wait_event_type,wait_event,count
0,idle,Client,ClientRead,4
2,active,Lock,tuple,3
2,idle in transaction,Client,ClientRead,9
2,active,,,2
4,active,Lock,tuple,5
4,idle in transaction,Client,ClientRead,7
`

const fixtureStatements = `{"seconds": 6, "commits": 1200, "rollbacks": 6, "deadlocks": 0, "statements": [
 {"query": "SELECT used_docs FROM db_usage WHERE drop_id = $1 FOR UPDATE", "calls": 900, "total_ms": 5400.5, "mean_ms": 6.0, "rows": 900},
 {"query": "SELECT 1 FROM drop_grants WHERE drop_id = $1 AND kind = $2", "calls": 30000, "total_ms": 3000, "mean_ms": 0.1, "rows": 30000}
]}`

const fixtureRun = `{"run": "20261206-221500", "started": "2026-12-06T22:15:00+01:00", "seconds": 6, "version": "v0.9.0", "commit": "abc1234",
 "pg_delay_ms": 1, "pool_max": 16, "samples": 4, "missed": 1, "errors": ["cpu profile: timed out"]}`

const fixtureK6 = `{"scale": 4, "minutes": 5,
 "personas": [{"name": "data_user", "rate": 40, "requests": ["data list", "data create"]}, {"name": "agent", "rate": 20, "requests": ["agent me"]}],
 "metrics": {
  "checks": {"values": {"rate": 0.9954, "passes": 9954, "fails": 46}},
  "http_reqs": {"values": {"count": 12000, "rate": 40}},
  "dropped_iterations": {"values": {"count": 17}},
  "iteration_duration{scenario:data_user}": {"values": {"count": 3000, "med": 31.5, "p(95)": 80.26, "p(99)": 120, "max": 400}},
  "iteration_duration{scenario:agent}": {"values": {"count": 1500, "med": 50, "p(95)": 70, "p(99)": 90, "max": 100}},
  "dropped_iterations{scenario:data_user}": {"values": {"count": 17}},
  "dropped_iterations{scenario:agent}": {"values": {"count": 0}},
  "http_req_duration{name:data list}": {"values": {"count": 3000, "med": 3.25, "p(95)": 15, "p(99)": 18, "max": 25}},
  "http_req_duration{name:data create}": {"values": {"count": 1500, "med": 22, "p(95)": 41, "p(99)": 43.5, "max": 50}},
  "http_req_duration{name:agent me}": {"values": {"count": 1500, "med": 12.5, "p(95)": 29, "p(99)": 31, "max": 35}}
 }}`

const fixtureStreams = `{"streams": 2000, "opened": 1990, "refused": 10, "failed": 0, "reconnects": 2, "resets": 1, "events": 250000,
 "writes": 600, "write_errors": 4, "lost": 3, "drain_seconds": 4.5, "delay_ms": {"count": 240000, "p50": 24.5, "p95": 30, "p99": 61.26, "max": 900}}`

func TestSummaryFromFixture(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"metrics.csv": fixtureMetrics, "waits.csv": fixtureWaits, "statements.json": fixtureStatements,
		"run.json": fixtureRun, "k6.json": fixtureK6, "streams.json": fixtureStreams,
	})
	require.NoError(t, runSummary([]string{"-dir", dir}))
	b, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	require.NoError(t, err)
	md := string(b)

	// The header: which run, of which build, at what size.
	require.Contains(t, md, "# Data-path load run 20261206-221500")
	require.Contains(t, md, "v0.9.0 (abc1234)")
	require.Contains(t, md, "scale 4")
	require.Contains(t, md, "1 ms added to each database round trip")

	// The busiest ten seconds are from 2 s to 12 s: 9.5 s of CPU. One interval of two seconds is too
	// short to trust, 2.2 s of CPU in the one from 4 s here, because a late answer shifts CPU time
	// between neighbours. The average is the whole run: 9.7 s in 12 s.
	require.Contains(t, md, "| CPU, busiest 10 s | 95% of one core |")
	require.Contains(t, md, "| CPU, whole run | 81% of one core |")
	require.NotContains(t, md, "110%")
	// The server's own measure of how long a change waited before it was handled: 6 s over 400 events.
	require.Contains(t, md, "| Change events, mean wait in the server | 15.0 ms |")
	require.Contains(t, md, "| Memory, peak | 250 MB resident, 86 MB heap in use |")
	require.Contains(t, md, "| Goroutines, peak | 2150 |")
	require.Contains(t, md, "| Database pool, peak in use | 16 of 16 |")
	// Pool waits are counters: the run's share is the last sample less the first.
	require.Contains(t, md, "| Database pool, waits | 40 waits, 4.25 s waited in all |")
	// Connections the pool closed because it may keep only so many idle: each is opened again later.
	require.Contains(t, md, "| Database pool, idle connections closed | 30, each opened again when next needed |")
	require.Contains(t, md, "| Change streams, peak | 2000 |")
	require.Contains(t, md, "| Writes refused | 1 by the write limit (429), 3 by a full drop (507) |")

	// Requests, a persona at a time, in the order the script lists them.
	require.Contains(t, md, "| data_user | 40 | 3000 | 17 | 31.5 | 80.3 | 120.0 | 400.0 |")
	require.Contains(t, md, "| data create | 1500 | 22.0 | 41.0 | 43.5 | 50.0 |")
	require.Contains(t, md, "99.54% of checks passed (46 failed)")
	require.Less(t, indexOf(t, md, "| data list |"), indexOf(t, md, "| agent me |"))

	// Streams.
	require.Contains(t, md, "1990 of 2000 opened, 10 refused")
	require.Contains(t, md, "| Delay, 99th percentile | 61.3 ms |")
	require.Contains(t, md, "3 lost")
	require.Contains(t, md, "The client stopped waiting for them 4.5 s after the last edit.")

	// Postgres: the first statement by time, and where the sessions waited.
	require.Contains(t, md, "200 commits a second")
	require.Contains(t, md, "| 1 | 5400.5 | 900 | 6.00 | `SELECT used_docs FROM db_usage WHERE drop_id = $1 FOR UPDATE` |")
	require.Contains(t, md, "| active | Lock | tuple | 2 | 8 | 5 |")
	require.Contains(t, md, "| idle in transaction | Client | ClientRead | 2 | 16 | 9 |")
	require.Less(t, indexOf(t, md, "| idle in transaction |"), indexOf(t, md, "| active | Lock |"), "the wait seen most comes first")

	// What went wrong while recording is on the page, not only in a terminal that has scrolled away.
	require.Contains(t, md, "1 of 5 samples missed")
	require.Contains(t, md, "cpu profile: timed out")
}

func indexOf(t *testing.T, s, sub string) int {
	t.Helper()
	i := len(s)
	for j := 0; j+len(sub) <= len(s); j++ {
		if s[j:j+len(sub)] == sub {
			i = j
			break
		}
	}
	require.Less(t, i, len(s), "%q is not in the summary", sub)
	return i
}

func TestSummaryNeedsTheServerSamples(t *testing.T) {
	dir := writeFixture(t, map[string]string{"k6.json": fixtureK6})
	err := runSummary([]string{"-dir", dir})
	require.ErrorContains(t, err, "metrics.csv")
	require.NoFileExists(t, filepath.Join(dir, "summary.md"), "no summary is better than one with the server missing")

	dir = writeFixture(t, map[string]string{"metrics.csv": "t_seconds,cpu_seconds\n", "run.json": fixtureRun})
	require.ErrorContains(t, runSummary([]string{"-dir", dir}), "no samples")

	dir = writeFixture(t, map[string]string{"metrics.csv": "t_seconds,cpu_seconds\n0,1\n", "run.json": fixtureRun})
	require.ErrorContains(t, runSummary([]string{"-dir", dir}), "no resident_bytes column", "a file from another version says what it lacks")
}

func TestBusiestWindowOfAShortRunIsTheRun(t *testing.T) {
	short := `t_seconds,cpu_seconds,resident_bytes,heap_inuse_bytes,goroutines,pool_in_use,pool_open,pool_wait_count,pool_wait_seconds,pool_idle_closed,streams,event_lag_seconds,event_lag_count,refused_429,refused_507
0,10,1,1,1,1,1,0,0,0,0,0,0,0,0
2,11,1,1,1,1,1,0,0,0,0,0,0,0,0
4,13,1,1,1,1,1,0,0,0,0,0,0,0,0
`
	dir := writeFixture(t, map[string]string{"metrics.csv": short})
	require.NoError(t, runSummary([]string{"-dir", dir}))
	b, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	require.NoError(t, err)
	require.Contains(t, string(b), "| CPU, busiest 4 s | 75% of one core |")
	require.Contains(t, string(b), "| Change events, mean wait in the server | none handled |")
}

// A run where next to nothing worked measured a broken setup, cookies that have expired or a
// port nothing listens on, and must not pass for a slow server.
func TestSummaryFailsARunWhereNothingWorked(t *testing.T) {
	broken := strings.Replace(fixtureK6, `"rate": 0.9954, "passes": 9954, "fails": 46`, `"rate": 0.31, "passes": 3100, "fails": 6900`, 1)
	dir := writeFixture(t, map[string]string{"metrics.csv": fixtureMetrics, "run.json": fixtureRun, "k6.json": broken, "streams.json": fixtureStreams})
	err := runSummary([]string{"-dir", dir})
	require.ErrorContains(t, err, "31% of requests got the status they should")
	require.FileExists(t, filepath.Join(dir, "summary.md"), "the page is still written, to be read for the reason")

	noStreams := strings.Replace(fixtureStreams, `"opened": 1990, "refused": 10, "failed": 0`, `"opened": 0, "refused": 0, "failed": 2000`, 1)
	dir = writeFixture(t, map[string]string{"metrics.csv": fixtureMetrics, "run.json": fixtureRun, "k6.json": fixtureK6, "streams.json": noStreams})
	require.ErrorContains(t, runSummary([]string{"-dir", dir}), "no change stream opened")

	// With nothing lost, the wait is how far behind the streams were.
	caughtUp := strings.Replace(fixtureStreams, `"lost": 3`, `"lost": 0`, 1)
	dir = writeFixture(t, map[string]string{"metrics.csv": fixtureMetrics, "streams.json": caughtUp})
	require.NoError(t, runSummary([]string{"-dir", dir}))
	b, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	require.NoError(t, err)
	require.Contains(t, string(b), "The last edit had reached every stream 4.5 s after it was sent")

	// Under 99% but most of it worked: a server past its limit, which is what the run is for.
	strained := strings.Replace(fixtureK6, `"rate": 0.9954`, `"rate": 0.8`, 1)
	dir = writeFixture(t, map[string]string{"metrics.csv": fixtureMetrics, "run.json": fixtureRun, "k6.json": strained, "streams.json": fixtureStreams})
	require.NoError(t, runSummary([]string{"-dir", dir}))
}

func TestSummarySaysWhatWasNotRecorded(t *testing.T) {
	dir := writeFixture(t, map[string]string{"metrics.csv": fixtureMetrics, "run.json": fixtureRun})
	require.NoError(t, runSummary([]string{"-dir", dir}))
	b, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	require.NoError(t, err)
	md := string(b)
	require.Contains(t, md, "No k6.json in this folder")
	require.Contains(t, md, "No streams.json in this folder")
	require.Contains(t, md, "No statements.json in this folder")
}
