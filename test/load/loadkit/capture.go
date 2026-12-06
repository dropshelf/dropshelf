package main

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// loadkit capture records what the server and its database did while a run was on: a row of the
// server's own metrics every two seconds, what each Postgres session was waiting for at the same
// moments, a CPU profile from the middle of the run, a heap profile from its end, and the
// statements Postgres spent its time on. The latencies k6 reports say that something was slow;
// these say what it was waiting for.

// errNoSeries is a scrape that does not hold the series asked for. It is an error and never a
// zero: a metric that was renamed must stop the capture, not draw a flat line.
var errNoSeries = errors.New("no such series")

// series is one line of the text exposition format.
type series struct {
	name   string
	labels map[string]string
	value  float64
}

func parseSeries(line string) (series, bool) {
	end := strings.IndexAny(line, "{ ")
	if end <= 0 {
		return series{}, false
	}
	s := series{name: line[:end], labels: map[string]string{}}
	rest := line[end:]
	if rest[0] == '{' {
		rest = rest[1:]
		for {
			rest = strings.TrimLeft(rest, ", ")
			if strings.HasPrefix(rest, "}") {
				rest = rest[1:]
				break
			}
			eq := strings.Index(rest, `="`)
			if eq < 0 {
				return series{}, false
			}
			key := rest[:eq]
			rest = rest[eq+2:]
			// A value ends at the first quote that no backslash escapes. It may hold braces and
			// commas, as a route label does.
			var value strings.Builder
			closed := false
			for i := 0; i < len(rest); i++ {
				if rest[i] == '\\' && i+1 < len(rest) {
					i++
					if rest[i] == 'n' {
						value.WriteByte('\n')
					} else {
						value.WriteByte(rest[i])
					}
					continue
				}
				if rest[i] == '"' {
					rest, closed = rest[i+1:], true
					break
				}
				value.WriteByte(rest[i])
			}
			if !closed {
				return series{}, false
			}
			s.labels[key] = value.String()
		}
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return series{}, false
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return series{}, false
	}
	s.value = v
	return s, true
}

func eachSeries(body, name string, fn func(series)) {
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, name) {
			continue
		}
		if s, ok := parseSeries(line); ok && s.name == name {
			fn(s)
		}
	}
}

// parseMetric reads one metric from a scrape. labels narrows it to the series that carry every one
// of them, and when several match they are added up. No match is errNoSeries.
func parseMetric(body, name string, labels map[string]string) (float64, error) {
	var sum float64
	found := false
	eachSeries(body, name, func(s series) {
		for k, v := range labels {
			if s.labels[k] != v {
				return
			}
		}
		sum += s.value
		found = true
	})
	if !found {
		return 0, fmt.Errorf("%w: %s %v", errNoSeries, name, labels)
	}
	return sum, nil
}

// metricLabel reads a label's value from the first series of a metric, which is how a build's
// version travels.
func metricLabel(body, name, label string) (string, error) {
	var value string
	found := false
	eachSeries(body, name, func(s series) {
		if v, ok := s.labels[label]; ok && !found {
			value, found = v, true
		}
	})
	if !found {
		return "", fmt.Errorf("%w: %s with a %s label", errNoSeries, name, label)
	}
	return value, nil
}

// sample is one row of metrics.csv: the server at one moment. The counters are the server's own
// running totals, so a run's share is the last row less the first.
type sample struct {
	T               float64 // seconds since the capture began
	CPUSeconds      float64
	ResidentBytes   float64
	HeapInUseBytes  float64
	Goroutines      float64
	PoolInUse       float64
	PoolOpen        float64
	PoolWaitCount   float64
	PoolWaitSeconds float64
	// PoolIdleClosed counts connections the pool closed because it may keep only so many idle. A
	// request that then finds none idle opens a new one, which is a handshake and several round trips.
	PoolIdleClosed float64
	Streams        float64
	// EventLagSeconds and EventLagCount are the server's own histogram of how long a change waited
	// between its commit and the server handling it: the sum and the number of changes.
	EventLagSeconds float64
	EventLagCount   float64
	Refused429      float64
	Refused507      float64
}

var sampleHeader = []string{
	"t_seconds", "cpu_seconds", "resident_bytes", "heap_inuse_bytes", "goroutines", "pool_in_use", "pool_open",
	"pool_wait_count", "pool_wait_seconds", "pool_idle_closed", "streams", "event_lag_seconds", "event_lag_count",
	"refused_429", "refused_507",
}

func (s *sample) fields() []*float64 {
	return []*float64{
		&s.T, &s.CPUSeconds, &s.ResidentBytes, &s.HeapInUseBytes, &s.Goroutines, &s.PoolInUse, &s.PoolOpen,
		&s.PoolWaitCount, &s.PoolWaitSeconds, &s.PoolIdleClosed, &s.Streams, &s.EventLagSeconds, &s.EventLagCount,
		&s.Refused429, &s.Refused507,
	}
}

func (s sample) row() []string {
	out := make([]string, 0, len(sampleHeader))
	for _, f := range s.fields() {
		out = append(out, strconv.FormatFloat(*f, 'f', -1, 64))
	}
	return out
}

// sampleFromRow reads a row back by its column names, so a file with columns added later still
// reads, and one that lacks a column is an error.
func sampleFromRow(header, row []string) (sample, error) {
	var s sample
	for i, f := range s.fields() {
		col := -1
		for j, h := range header {
			if h == sampleHeader[i] {
				col = j
			}
		}
		if col < 0 || col >= len(row) {
			return sample{}, fmt.Errorf("metrics.csv has no %s column", sampleHeader[i])
		}
		v, err := strconv.ParseFloat(row[col], 64)
		if err != nil {
			return sample{}, fmt.Errorf("metrics.csv, %s: %w", sampleHeader[i], err)
		}
		*f = v
	}
	return s, nil
}

var poolLabels = map[string]string{"db_name": "dropshelf"}

func readSample(body string, t float64) (sample, error) {
	s := sample{T: t}
	always := []struct {
		to     *float64
		name   string
		labels map[string]string
	}{
		{&s.CPUSeconds, "process_cpu_seconds_total", nil},
		{&s.ResidentBytes, "process_resident_memory_bytes", nil},
		{&s.HeapInUseBytes, "go_memstats_heap_inuse_bytes", nil},
		{&s.Goroutines, "go_goroutines", nil},
		{&s.PoolInUse, "go_sql_in_use_connections", poolLabels},
		{&s.PoolOpen, "go_sql_open_connections", poolLabels},
		{&s.PoolWaitCount, "go_sql_wait_count_total", poolLabels},
		{&s.PoolWaitSeconds, "go_sql_wait_duration_seconds_total", poolLabels},
		{&s.PoolIdleClosed, "go_sql_max_idle_closed_total", poolLabels},
		{&s.Streams, "dropshelf_platform_subscribers", nil},
		{&s.EventLagSeconds, "dropshelf_platform_event_lag_seconds_sum", nil},
		{&s.EventLagCount, "dropshelf_platform_event_lag_seconds_count", nil},
	}
	for _, m := range always {
		v, err := parseMetric(body, m.name, m.labels)
		if err != nil {
			return sample{}, err
		}
		*m.to = v
	}
	// A counter with labels has no series until it first counts, so these two may be absent.
	for status, to := range map[string]*float64{"429": &s.Refused429, "507": &s.Refused507} {
		v, err := parseMetric(body, "dropshelf_platform_db_refusals_total", map[string]string{"status": status})
		if err != nil && !errors.Is(err, errNoSeries) {
			return sample{}, err
		}
		*to = v
	}
	return s, nil
}

func scrape(ctx context.Context, c *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	res, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s answered %d", url, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	return string(b), err
}

// fetchTo saves a response body as a file: a profile.
func fetchTo(ctx context.Context, c *http.Client, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s answered %d: is server.pprof on?", url, res.StatusCode)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, res.Body); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// RunInfo is run.json: what was run, on which build, and what went wrong while recording it.
type RunInfo struct {
	Run       string    `json:"run"`
	Started   time.Time `json:"started"`
	Seconds   float64   `json:"seconds"`
	Version   string    `json:"version"`
	Commit    string    `json:"commit"`
	PGDelayMS float64   `json:"pg_delay_ms"`
	PoolMax   int       `json:"pool_max"`
	Samples   int       `json:"samples"`
	// Missed counts the samples the server did not answer in time, which a server at its limit
	// does not, and MissedBecause is what the first of them said.
	Missed        int      `json:"missed"`
	MissedBecause string   `json:"missed_because,omitempty"`
	Errors        []string `json:"errors"`
}

// DBReport is statements.json: the database's own account of the run.
type DBReport struct {
	Seconds    float64     `json:"seconds"`
	Commits    int64       `json:"commits"`
	Rollbacks  int64       `json:"rollbacks"`
	Deadlocks  int64       `json:"deadlocks"`
	Statements []Statement `json:"statements"`
}

// Statement is one row of pg_stat_statements, which groups statements that differ only in their
// values.
type Statement struct {
	Query   string  `json:"query"`
	Calls   int64   `json:"calls"`
	TotalMS float64 `json:"total_ms"`
	MeanMS  float64 `json:"mean_ms"`
	Rows    int64   `json:"rows"`
}

const (
	sampleEvery = 2 * time.Second
	profileFor  = 30 * time.Second
	// The sessions the server's pool holds. The capture's own session and Postgres's background
	// workers are left out.
	waitsQuery = `SELECT coalesce(state, ''), coalesce(wait_event_type, ''), coalesce(wait_event, ''), count(*)
FROM pg_stat_activity
WHERE datname = current_database() AND pid <> pg_backend_pid() AND backend_type = 'client backend'
GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`
	activityQuery = `SELECT xact_commit, xact_rollback, deadlocks FROM pg_stat_database WHERE datname = current_database()`
	// The capture's own questions are left out of the answer.
	statementsQuery = `SELECT s.query, s.calls, s.total_exec_time, s.mean_exec_time, s.rows
FROM pg_stat_statements s JOIN pg_database d ON d.oid = s.dbid
WHERE d.datname = current_database() AND s.query NOT ILIKE '%pg_stat_%'
ORDER BY s.total_exec_time DESC LIMIT 20`
)

func runCapture(args []string) error {
	fs := flag.NewFlagSet("capture", flag.ContinueOnError)
	seedPath := fs.String("seed", "test/load/seed.json", "the seed file loadkit seed wrote, for the metrics address")
	dbURL := fs.String("db", "postgres://dropshelf:dropshelf@127.0.0.1:"+loadPort+"/dropshelf?sslmode=disable", "the load stack's Postgres, reached directly and not through the proxy")
	minutes := fs.Float64("minutes", 5, "how long to record")
	out := fs.String("out", "", "the run's folder")
	delay := fs.Float64("pg-delay-ms", 0, "the delay the run adds to each database round trip, for the record")
	force := fs.Bool("force", false, "record a database that is not on the load stack's port")
	if err := fs.Parse(args); err != nil {
		return err
	}
	total := time.Duration(*minutes * float64(time.Minute))
	if *out == "" || total < 2*sampleEvery {
		return errors.New("capture: -out is required, and -minutes must cover at least two samples")
	}
	// The capture resets the statement statistics, so it is held to the load stack as the seeder is.
	if err := checkTarget(*dbURL, *force); err != nil {
		return err
	}
	seed, err := readSeedFile(*seedPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// Both sources are asked once before anything is recorded: a capture that can reach neither
	// the server nor the database has nothing to say, and says so now.
	hc := &http.Client{}
	metricsURL := strings.TrimRight(seed.Metrics, "/")
	first, err := scrapeWithin(ctx, hc, metricsURL+"/metrics", 5*time.Second)
	if err != nil {
		return fmt.Errorf("capture: the metrics listener: %w", err)
	}
	if _, err := readSample(first, 0); err != nil {
		return fmt.Errorf("capture: the metrics listener: %w", err)
	}
	db, err := sql.Open("pgx", *dbURL)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(2)
	var before DBReport
	if err := db.QueryRowContext(ctx, activityQuery).Scan(&before.Commits, &before.Rollbacks, &before.Deadlocks); err != nil {
		return fmt.Errorf("capture: Postgres: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS pg_stat_statements`); err != nil {
		return fmt.Errorf("capture: pg_stat_statements: %w", err)
	}
	if _, err := db.ExecContext(ctx, `SELECT pg_stat_statements_reset()`); err != nil {
		return fmt.Errorf("capture: pg_stat_statements: %w", err)
	}

	info := RunInfo{Run: filepath.Base(filepath.Clean(*out)), Started: time.Now(), PGDelayMS: *delay}
	info.Version, _ = metricLabel(first, "dropshelf_build_info", "version")
	info.Commit, _ = metricLabel(first, "dropshelf_build_info", "commit")
	if v, err := parseMetric(first, "go_sql_max_open_connections", poolLabels); err == nil {
		info.PoolMax = int(v)
	}
	var mu sync.Mutex
	note := func(what string, err error) {
		mu.Lock()
		info.Errors = append(info.Errors, what+": "+err.Error())
		mu.Unlock()
	}

	metricsFile, err := os.Create(filepath.Join(*out, "metrics.csv"))
	if err != nil {
		return err
	}
	defer func() { _ = metricsFile.Close() }()
	waitsFile, err := os.Create(filepath.Join(*out, "waits.csv"))
	if err != nil {
		return err
	}
	defer func() { _ = waitsFile.Close() }()
	metricsCSV, waitsCSV := csv.NewWriter(metricsFile), csv.NewWriter(waitsFile)
	_ = metricsCSV.Write(sampleHeader)
	_ = waitsCSV.Write([]string{"t_seconds", "state", "wait_event_type", "wait_event", "count"})

	// The CPU profile covers the middle of the run, when every persona is at its rate.
	var profiling sync.WaitGroup
	profiling.Add(1)
	go func() {
		defer profiling.Done()
		length := min(profileFor, total/2).Truncate(time.Second)
		select {
		case <-ctx.Done():
			return
		case <-time.After((total - length) / 2):
		}
		pctx, cancel := context.WithTimeout(ctx, length+30*time.Second)
		defer cancel()
		url := fmt.Sprintf("%s/debug/pprof/profile?seconds=%d", metricsURL, int(length.Seconds()))
		if err := fetchTo(pctx, hc, url, filepath.Join(*out, "cpu.pprof")); err != nil {
			note("cpu profile", err)
		}
	}()

	tick := time.NewTicker(sampleEvery)
	defer tick.Stop()
	end := info.Started.Add(total)
	record := func() {
		t := time.Since(info.Started).Seconds()
		s, err := takeSample(ctx, hc, metricsURL+"/metrics", info.Started, sampleEvery-200*time.Millisecond)
		if err != nil {
			info.Missed++
			if info.MissedBecause == "" {
				info.MissedBecause = err.Error()
			}
		} else {
			info.Samples++
			_ = metricsCSV.Write(s.row())
			metricsCSV.Flush()
		}
		wctx, cancel := context.WithTimeout(ctx, sampleEvery-200*time.Millisecond)
		defer cancel()
		rows, err := db.QueryContext(wctx, waitsQuery)
		if err != nil {
			return // the next sample asks again, and a missed one shows as a gap in waits.csv
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var state, kind, event string
			var n int
			if rows.Scan(&state, &kind, &event, &n) == nil {
				_ = waitsCSV.Write([]string{strconv.FormatFloat(t, 'f', 1, 64), state, kind, event, strconv.Itoa(n)})
			}
		}
		waitsCSV.Flush()
	}
	record()
	for time.Now().Before(end) && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-tick.C:
			record()
		}
	}
	info.Seconds = time.Since(info.Started).Seconds()

	// What is left is read on a context an interrupt has not cancelled: a run cut short still
	// keeps what it recorded.
	fin, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := fetchTo(fin, hc, metricsURL+"/debug/pprof/heap", filepath.Join(*out, "heap.pprof")); err != nil {
		note("heap profile", err)
	}
	profiling.Wait()
	report := DBReport{Seconds: info.Seconds, Statements: []Statement{}}
	if err := db.QueryRowContext(fin, activityQuery).Scan(&report.Commits, &report.Rollbacks, &report.Deadlocks); err != nil {
		note("database activity", err)
	}
	report.Commits -= before.Commits
	report.Rollbacks -= before.Rollbacks
	report.Deadlocks -= before.Deadlocks
	if err := readStatements(fin, db, &report); err != nil {
		note("statements", err)
	}
	if err := writeJSON(filepath.Join(*out, "statements.json"), report); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(*out, "run.json"), info); err != nil {
		return err
	}
	fmt.Printf("capture: %d samples (%d missed) in %s\n", info.Samples, info.Missed, *out)
	if len(info.Errors) > 0 {
		return fmt.Errorf("capture: recorded with errors: %s", strings.Join(info.Errors, "; "))
	}
	if info.Samples < 2 {
		return errors.New("capture: fewer than two samples were recorded")
	}
	return nil
}

// takeSample scrapes once and stamps the sample with the moment the answer arrived, which is the
// moment its counters are from. A server at its limit answers late, and a sample stamped when it
// was asked for would put the CPU time of a long interval into a short one.
func takeSample(ctx context.Context, c *http.Client, url string, started time.Time, within time.Duration) (sample, error) {
	body, err := scrapeWithin(ctx, c, url, within)
	if err != nil {
		return sample{}, err
	}
	return readSample(body, time.Since(started).Seconds())
}

func scrapeWithin(ctx context.Context, c *http.Client, url string, d time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return scrape(ctx, c, url)
}

func readStatements(ctx context.Context, db *sql.DB, report *DBReport) error {
	rows, err := db.QueryContext(ctx, statementsQuery)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s Statement
		if err := rows.Scan(&s.Query, &s.Calls, &s.TotalMS, &s.MeanMS, &s.Rows); err != nil {
			return err
		}
		report.Statements = append(report.Statements, s)
	}
	return rows.Err()
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
