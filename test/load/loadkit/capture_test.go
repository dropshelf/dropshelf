package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const scrapeBody = `# HELP go_goroutines Number of goroutines that currently exist.
# TYPE go_goroutines gauge
go_goroutines 42
go_memstats_heap_inuse_bytes 3.1e+07
go_sql_in_use_connections{db_name="dropshelf"} 7
go_sql_in_use_connections{db_name="other"} 99
go_sql_max_open_connections{db_name="dropshelf"} 16
go_sql_open_connections{db_name="dropshelf"} 9
go_sql_wait_count_total{db_name="dropshelf"} 12
go_sql_max_idle_closed_total{db_name="dropshelf"} 21
dropshelf_platform_event_lag_seconds_bucket{le="0.005"} 3
dropshelf_platform_event_lag_seconds_sum 1.5
dropshelf_platform_event_lag_seconds_count 60
go_sql_wait_duration_seconds_total{db_name="dropshelf"} 0.75
process_cpu_seconds_total 12.5
process_resident_memory_bytes 2.5e+08
dropshelf_platform_subscribers 2000
dropshelf_build_info{commit="abc1234",version="v0.9.0"} 1
dropshelf_http_request_duration_seconds_count{host_class="drop",route="GET /_dropshelf/db/{collection}"} 5
dropshelf_platform_db_refusals_total{status="429"} 3
dropshelf_platform_db_refusals_total{status="507"} 4
`

func TestParseMetricMissing(t *testing.T) {
	_, err := parseMetric("", "go_goroutines", nil)
	require.ErrorIs(t, err, errNoSeries, "an empty body is a scrape that told us nothing")

	_, err = parseMetric(scrapeBody, "go_threads", nil)
	require.ErrorIs(t, err, errNoSeries)
	require.ErrorContains(t, err, "go_threads")

	_, err = parseMetric(scrapeBody, "go_goroutine", nil)
	require.ErrorIs(t, err, errNoSeries, "a name that is the start of another is not that metric")

	_, err = parseMetric(scrapeBody, "go_sql_in_use_connections", map[string]string{"db_name": "missing"})
	require.ErrorIs(t, err, errNoSeries, "a label that matches no series is missing too")
}

func TestParseMetricLabels(t *testing.T) {
	v, err := parseMetric(scrapeBody, "go_sql_in_use_connections", map[string]string{"db_name": "dropshelf"})
	require.NoError(t, err)
	require.Equal(t, 7.0, v)

	v, err = parseMetric(scrapeBody, "go_goroutines", nil)
	require.NoError(t, err)
	require.Equal(t, 42.0, v)

	v, err = parseMetric(scrapeBody, "process_resident_memory_bytes", nil)
	require.NoError(t, err)
	require.Equal(t, 2.5e8, v)

	// A label value may hold braces and commas: the route label does.
	v, err = parseMetric(scrapeBody, "dropshelf_http_request_duration_seconds_count", map[string]string{"host_class": "drop"})
	require.NoError(t, err)
	require.Equal(t, 5.0, v)

	// With fewer labels than the series carry, every series that matches is added up.
	v, err = parseMetric(scrapeBody, "dropshelf_platform_db_refusals_total", nil)
	require.NoError(t, err)
	require.Equal(t, 7.0, v)
}

func TestMetricLabel(t *testing.T) {
	v, err := metricLabel(scrapeBody, "dropshelf_build_info", "commit")
	require.NoError(t, err)
	require.Equal(t, "abc1234", v)
	_, err = metricLabel(scrapeBody, "dropshelf_build_info", "branch")
	require.ErrorIs(t, err, errNoSeries)
}

func TestReadSample(t *testing.T) {
	s, err := readSample(scrapeBody, 4)
	require.NoError(t, err)
	require.Equal(t, sample{
		T: 4, CPUSeconds: 12.5, ResidentBytes: 2.5e8, HeapInUseBytes: 3.1e7, Goroutines: 42,
		PoolInUse: 7, PoolOpen: 9, PoolWaitCount: 12, PoolWaitSeconds: 0.75, PoolIdleClosed: 21, Streams: 2000, EventLagSeconds: 1.5, EventLagCount: 60,
		Refused429: 3, Refused507: 4,
	}, s)
	require.Len(t, s.row(), len(sampleHeader))

	// A counter with labels has no series until it first counts: no refusal yet is zero, not an error.
	quiet := strings.ReplaceAll(scrapeBody, "dropshelf_platform_db_refusals_total", "dropshelf_other_total")
	s, err = readSample(quiet, 6)
	require.NoError(t, err)
	require.Zero(t, s.Refused429+s.Refused507)

	// A metric the server always reports is another matter: without it the row would be a lie.
	_, err = readSample(strings.ReplaceAll(scrapeBody, "go_sql_wait_count_total", "go_sql_waits"), 8)
	require.ErrorIs(t, err, errNoSeries)
	require.ErrorContains(t, err, "go_sql_wait_count_total")
}

func TestSampleRowRoundTrip(t *testing.T) {
	in, err := readSample(scrapeBody, 4)
	require.NoError(t, err)
	out, err := sampleFromRow(sampleHeader, in.row())
	require.NoError(t, err)
	require.Equal(t, in, out)
}

func TestScrapeFailsLoudly(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	url := down.URL
	down.Close()
	_, err := scrape(context.Background(), http.DefaultClient, url+"/metrics")
	require.Error(t, err, "a listener that is not there")

	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	t.Cleanup(refusing.Close)
	_, err = scrape(context.Background(), http.DefaultClient, refusing.URL+"/metrics")
	require.ErrorContains(t, err, "500")

	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(empty.Close)
	body, err := scrape(context.Background(), http.DefaultClient, empty.URL+"/metrics")
	require.NoError(t, err)
	_, err = readSample(body, 0)
	require.ErrorIs(t, err, errNoSeries, "an empty answer gives no sample")
}

// A server at its limit answers a scrape late, and the counters it sends are as of the answer. A
// sample stamped when it was asked for would put that CPU time into too short an interval.
func TestSampleIsStampedWhenTheAnswerArrives(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		_, _ = w.Write([]byte(scrapeBody))
	}))
	t.Cleanup(slow.Close)
	started := time.Now()
	s, err := takeSample(context.Background(), http.DefaultClient, slow.URL+"/metrics", started, time.Second)
	require.NoError(t, err)
	require.GreaterOrEqual(t, s.T, 0.12)
	require.Equal(t, 42.0, s.Goroutines)

	_, err = takeSample(context.Background(), http.DefaultClient, slow.URL+"/metrics", started, 20*time.Millisecond)
	require.Error(t, err, "an answer that does not come in time is a missed sample")
}

func TestCaptureRefusesForeignDatabase(t *testing.T) {
	err := runCapture([]string{"-db", "postgres://dropshelf:dropshelf@127.0.0.1:5432/dropshelf", "-out", t.TempDir()})
	require.ErrorContains(t, err, "15432", "capture resets the statement statistics, so it is held to the load stack too")
}
