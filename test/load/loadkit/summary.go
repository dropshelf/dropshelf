package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// loadkit summary puts a run on one page: summary.md, written from the files the other tools left
// in the run's folder. It judges nothing. It is the page to read first, and to set beside another
// run's.

// k6Report is k6.json, which test/load/data.js writes.
type k6Report struct {
	Scale    float64 `json:"scale"`
	Minutes  float64 `json:"minutes"`
	Personas []struct {
		Name     string   `json:"name"`
		Rate     float64  `json:"rate"` // arrivals a second
		Requests []string `json:"requests"`
	} `json:"personas"`
	Metrics map[string]struct {
		Values map[string]float64 `json:"values"`
	} `json:"metrics"`
}

func (k *k6Report) value(metric, stat string) float64 { return k.Metrics[metric].Values[stat] }

// readJSON reads one of the run's files. A file that is not there is reported as absent and is not
// an error: a run may have been made with one of the tools alone.
func readJSON(dir, name string, into any) (bool, error) {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, into); err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return true, nil
}

func readSamples(dir string) ([]sample, error) {
	f, err := os.Open(filepath.Join(dir, "metrics.csv"))
	if err != nil {
		return nil, fmt.Errorf("summary: %w: a run without the server's samples has no summary", err)
	}
	defer func() { _ = f.Close() }()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("metrics.csv: %w", err)
	}
	if len(rows) < 2 {
		return nil, errors.New("summary: metrics.csv holds no samples")
	}
	out := make([]sample, 0, len(rows)-1)
	for _, row := range rows[1:] {
		s, err := sampleFromRow(rows[0], row)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// wait is one kind of session state in waits.csv, added up over the run.
type wait struct {
	state, kind, event string
	samples, total     int
	peak               int
}

func readWaits(dir string) ([]wait, bool, error) {
	f, err := os.Open(filepath.Join(dir, "waits.csv"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, false, fmt.Errorf("waits.csv: %w", err)
	}
	by := map[[3]string]*wait{}
	for i, row := range rows {
		if i == 0 || len(row) < 5 {
			continue
		}
		var n int
		if _, err := fmt.Sscan(row[4], &n); err != nil {
			return nil, false, fmt.Errorf("waits.csv, row %d: %w", i+1, err)
		}
		key := [3]string{row[1], row[2], row[3]}
		w := by[key]
		if w == nil {
			w = &wait{state: row[1], kind: row[2], event: row[3]}
			by[key] = w
		}
		w.samples++
		w.total += n
		w.peak = max(w.peak, n)
	}
	out := make([]wait, 0, len(by))
	for _, w := range by {
		out = append(out, *w)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].total != out[j].total {
			return out[i].total > out[j].total
		}
		return out[i].state+out[i].kind+out[i].event < out[j].state+out[j].kind+out[j].event
	})
	return out, true, nil
}

const mb = 1 << 20

func runSummary(args []string) error {
	flags := flag.NewFlagSet("summary", flag.ContinueOnError)
	dir := flags.String("dir", "", "the run's folder")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("summary: -dir is required")
	}
	samples, err := readSamples(*dir)
	if err != nil {
		return err
	}
	info := RunInfo{Run: filepath.Base(filepath.Clean(*dir))}
	if _, err := readJSON(*dir, "run.json", &info); err != nil {
		return err
	}
	var k6 k6Report
	hasK6, err := readJSON(*dir, "k6.json", &k6)
	if err != nil {
		return err
	}
	var streams StreamReport
	hasStreams, err := readJSON(*dir, "streams.json", &streams)
	if err != nil {
		return err
	}
	var db DBReport
	hasDB, err := readJSON(*dir, "statements.json", &db)
	if err != nil {
		return err
	}
	waits, hasWaits, err := readWaits(*dir)
	if err != nil {
		return err
	}

	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }

	line("# Data-path load run %s", info.Run)
	line("")
	build := "an unknown build"
	if info.Version != "" {
		build = fmt.Sprintf("%s (%s)", info.Version, info.Commit)
	}
	size := ""
	if hasK6 {
		size = fmt.Sprintf(", scale %g for %g min", k6.Scale, k6.Minutes)
	}
	line("Server %s%s, %g ms added to each database round trip. Recorded for %.0f s%s.",
		build, size, info.PGDelayMS, info.Seconds, startedAt(info))
	line("")

	serverSection(line, samples, info)
	line("## Requests")
	line("")
	if hasK6 {
		requestsSection(line, &k6)
	} else {
		line("No k6.json in this folder: the request traffic was not run, or did not finish.")
		line("")
	}
	line("## Change streams")
	line("")
	if hasStreams {
		streamsSection(line, streams)
	} else {
		line("No streams.json in this folder: the stream client was not run, or did not finish.")
		line("")
	}
	line("## Postgres")
	line("")
	if hasDB {
		statementsSection(line, db)
	} else {
		line("No statements.json in this folder: the capture did not finish.")
		line("")
	}
	if hasWaits {
		waitsSection(line, waits)
	}
	recordingSection(line, info)

	if err := os.WriteFile(filepath.Join(*dir, "summary.md"), []byte(b.String()), 0o644); err != nil {
		return err
	}
	return brokenRun(hasK6, &k6, hasStreams, streams)
}

func startedAt(info RunInfo) string {
	if info.Started.IsZero() {
		return ""
	}
	return ", from " + info.Started.Format("2006-01-02 15:04")
}

func serverSection(line func(string, ...any), samples []sample, info RunInfo) {
	first, last := samples[0], samples[len(samples)-1]
	var peak sample
	for _, s := range samples {
		peak.ResidentBytes = max(peak.ResidentBytes, s.ResidentBytes)
		peak.HeapInUseBytes = max(peak.HeapInUseBytes, s.HeapInUseBytes)
		peak.Goroutines = max(peak.Goroutines, s.Goroutines)
		peak.PoolInUse = max(peak.PoolInUse, s.PoolInUse)
		peak.Streams = max(peak.Streams, s.Streams)
	}
	busiest, busiestOver := busiestWindow(samples)
	line("## Server")
	line("")
	line("| | |")
	line("| --- | --- |")
	if last.T > first.T {
		line("| CPU, busiest %.0f s | %.0f%% of one core |", busiestOver, busiest*100)
		line("| CPU, whole run | %.0f%% of one core |", (last.CPUSeconds-first.CPUSeconds)/(last.T-first.T)*100)
	}
	line("| Memory, peak | %.0f MB resident, %.0f MB heap in use |", peak.ResidentBytes/mb, peak.HeapInUseBytes/mb)
	line("| Goroutines, peak | %.0f |", peak.Goroutines)
	if info.PoolMax > 0 {
		line("| Database pool, peak in use | %.0f of %d |", peak.PoolInUse, info.PoolMax)
	} else {
		line("| Database pool, peak in use | %.0f |", peak.PoolInUse)
	}
	line("| Database pool, waits | %.0f waits, %.2f s waited in all |", last.PoolWaitCount-first.PoolWaitCount, last.PoolWaitSeconds-first.PoolWaitSeconds)
	line("| Database pool, idle connections closed | %.0f, each opened again when next needed |", last.PoolIdleClosed-first.PoolIdleClosed)
	line("| Change streams, peak | %.0f |", peak.Streams)
	if handled := last.EventLagCount - first.EventLagCount; handled > 0 {
		line("| Change events, mean wait in the server | %.1f ms |", (last.EventLagSeconds-first.EventLagSeconds)/handled*1000)
	} else {
		line("| Change events, mean wait in the server | none handled |")
	}
	line("| Writes refused | %.0f by the write limit (429), %.0f by a full drop (507) |", last.Refused429-first.Refused429, last.Refused507-first.Refused507)
	line("")
	line("The server's samples are in `metrics.csv`, one row every two seconds. `cpu.pprof` is 30 s from the middle of the run and `heap.pprof` is its end: `go tool pprof -top cpu.pprof`.")
	line("")
}

// busyWindow is the span the busiest CPU figure is taken over. One interval between two samples is
// too short: an answer that comes a little late moves CPU time from one interval to the next.
const busyWindow = 10.0

// busiestWindow finds the span of about busyWindow seconds with the most CPU time, as a share of
// one core, and how long that span was. A run shorter than the window is one span.
func busiestWindow(samples []sample) (share, over float64) {
	first, last := samples[0], samples[len(samples)-1]
	if last.T-first.T <= busyWindow {
		if last.T <= first.T {
			return 0, 0
		}
		return (last.CPUSeconds - first.CPUSeconds) / (last.T - first.T), last.T - first.T
	}
	for i, from := range samples {
		for _, to := range samples[i+1:] {
			if to.T-from.T < busyWindow {
				continue
			}
			if got := (to.CPUSeconds - from.CPUSeconds) / (to.T - from.T); got > share {
				share, over = got, to.T-from.T
			}
			break
		}
	}
	return share, over
}

// brokenRun says when a run measured a broken setup and not a server: cookies that have run out,
// a port nothing answers on. Short of that, failed requests are what a server past its limit
// produces, and the summary reports them without judging.
func brokenRun(hasK6 bool, k6 *k6Report, hasStreams bool, streams StreamReport) error {
	if hasK6 {
		if rate := k6.value("checks", "rate"); rate < workingFloor {
			return fmt.Errorf("summary: only %.0f%% of requests got the status they should: this run measured a broken setup, read summary.md for which requests", rate*100)
		}
	}
	if hasStreams && streams.Streams > 0 && streams.Opened == 0 {
		return errors.New("summary: no change stream opened: this run measured a broken setup")
	}
	return nil
}

// workingFloor is the share of requests that must get the status they should for a run to count.
const workingFloor = 0.5

func requestsSection(line func(string, ...any), k6 *k6Report) {
	checks := k6.Metrics["checks"].Values
	line("%.2f%% of checks passed (%.0f failed), %.0f requests in all, %.0f a second. A check is a request that got the status it should.",
		checks["rate"]*100, checks["fails"], k6.value("http_reqs", "count"), k6.value("http_reqs", "rate"))
	line("")
	line("A visit is one arrival of one persona: a few requests, in the order a browser or an agent makes them. An arrival is dropped when the visits before it have not finished and no virtual user is free, which is the server falling behind.")
	line("")
	line("| Persona | Arrivals a second | Visits | Dropped | Visit median ms | p95 | p99 | max |")
	line("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
	for _, p := range k6.Personas {
		v := k6.Metrics["iteration_duration{scenario:"+p.Name+"}"].Values
		line("| %s | %g | %.0f | %.0f | %.1f | %.1f | %.1f | %.1f |", p.Name, p.Rate, v["count"],
			k6.value("dropped_iterations{scenario:"+p.Name+"}", "count"), v["med"], v["p(95)"], v["p(99)"], v["max"])
	}
	line("")
	line("| Request | Count | Median ms | p95 | p99 | max |")
	line("| --- | ---: | ---: | ---: | ---: | ---: |")
	for _, p := range k6.Personas {
		for _, name := range p.Requests {
			v := k6.Metrics["http_req_duration{name:"+name+"}"].Values
			line("| %s | %.0f | %.1f | %.1f | %.1f | %.1f |", name, v["count"], v["med"], v["p(95)"], v["p(99)"], v["max"])
		}
	}
	line("")
}

func streamsSection(line func(string, ...any), s StreamReport) {
	line("%d of %d opened, %d refused by the stream limit, %d failed, %d reconnects, %d resets.", s.Opened, s.Streams, s.Refused, s.Failed, s.Reconnects, s.Resets)
	line("%d edits were sent and %d of them not accepted. %d events arrived, and %d lost: an accepted edit that a connected stream was owed and never received.", s.Writes, s.WriteErrors, s.Events, s.Lost)
	if s.Lost > 0 {
		line("The client stopped waiting for them %.1f s after the last edit.", s.DrainSeconds)
	} else {
		line("The last edit had reached every stream %.1f s after it was sent, which is how far behind the streams were when the edits stopped.", s.DrainSeconds)
	}
	line("")
	line("| From an edit being sent to a stream receiving it | |")
	line("| --- | ---: |")
	line("| Delay, median | %.1f ms |", s.DelayMS.P50)
	line("| Delay, 95th percentile | %.1f ms |", s.DelayMS.P95)
	line("| Delay, 99th percentile | %.1f ms |", s.DelayMS.P99)
	line("| Delay, longest | %.1f ms |", s.DelayMS.Max)
	line("")
}

func statementsSection(line func(string, ...any), db DBReport) {
	if db.Seconds > 0 {
		line("%.0f commits a second, %d rollbacks and %d deadlocks in the run.", float64(db.Commits)/db.Seconds, db.Rollbacks, db.Deadlocks)
		line("")
	}
	line("The statements Postgres spent the most time on, from `pg_stat_statements`. The time is Postgres's own and leaves out the round trip.")
	line("")
	line("| | Total ms | Calls | Mean ms | Statement |")
	line("| ---: | ---: | ---: | ---: | --- |")
	for i, s := range db.Statements {
		line("| %d | %.1f | %d | %.2f | `%s` |", i+1, s.TotalMS, s.Calls, s.MeanMS, oneLine(s.Query, 160))
	}
	line("")
}

func waitsSection(line func(string, ...any), waits []wait) {
	line("What the server's database sessions were doing each time they were looked at, every two seconds. `Lock` is one session waiting for a row another holds. `idle in transaction` with `ClientRead` is a transaction waiting for the server's next statement, which is the round trip.")
	line("")
	line("| State | Wait type | Wait event | Samples seen in | Sessions in all | Most at once |")
	line("| --- | --- | --- | ---: | ---: | ---: |")
	for i, w := range waits {
		if i == 12 {
			break
		}
		line("| %s | %s | %s | %d | %d | %d |", w.state, w.kind, w.event, w.samples, w.total, w.peak)
	}
	line("")
}

func recordingSection(line func(string, ...any), info RunInfo) {
	if info.Missed == 0 && len(info.Errors) == 0 {
		return
	}
	line("## What the recording missed")
	line("")
	if info.Missed > 0 {
		line("%d of %d samples missed: the metrics listener did not answer in time. The first said: %s", info.Missed, info.Samples+info.Missed, info.MissedBecause)
		line("")
	}
	for _, e := range info.Errors {
		line("- %s", e)
	}
	if len(info.Errors) > 0 {
		line("")
	}
}

// oneLine fits a statement into a table cell.
func oneLine(q string, limit int) string {
	q = strings.Join(strings.Fields(q), " ")
	q = strings.NewReplacer("|", "\\|", "`", "'").Replace(q)
	if len(q) > limit {
		q = q[:limit] + "..."
	}
	return q
}
