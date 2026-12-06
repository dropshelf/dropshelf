package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// eventServer answers every request with an event stream that script writes. script gets a send
// function that writes one event and flushes it, and returns when the stream should end.
func eventServer(t *testing.T, script func(r *http.Request, send func(id, event, data string))) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		script(r, func(id, event, data string) {
			if id != "" {
				_, _ = fmt.Fprintf(w, "id: %s\n", id)
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
			w.(http.Flusher).Flush()
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func oneStream(t *testing.T, srv *httptest.Server) (*streamer, *stream) {
	t.Helper()
	s := newStreamer(newClient(srv.URL), []SeedData{{Slug: "load-data-0", Collection: "items"}})
	return s, s.add(0, SeedMember{ID: "m", Visitor: "sealed"})
}

func holdInBackground(t *testing.T, s *streamer, st *stream) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.hold(ctx, st) }()
	t.Cleanup(func() { cancel(); <-done })
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	require.Eventually(t, cond, 5*time.Second, 5*time.Millisecond, what)
}

func TestRefusedStreamIsCounted(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	s, st := oneStream(t, srv)

	// A browser's EventSource gives up on an answer that is not 200, so hold returns by itself.
	s.hold(context.Background(), st)

	rep := s.report()
	require.Equal(t, 1, rep.Streams)
	require.Equal(t, 1, rep.Refused)
	require.Zero(t, rep.Opened)
	require.Zero(t, rep.DelayMS.Count, "a refused stream measures nothing")
	require.EqualValues(t, 1, calls.Load(), "a refused stream is not asked for again")
}

func TestDelayIsMeasured(t *testing.T) {
	asked := make(chan [3]string, 1)
	proceed := make(chan struct{})
	srv := eventServer(t, func(r *http.Request, send func(id, event, data string)) {
		asked <- [3]string{r.Host, r.Header.Get("Cookie"), r.URL.Path}
		send("7", "ready", "{}")
		<-proceed
		send("8", "change", `{"id":"d1","rev":8,"loadDoc":true}`)
		<-r.Context().Done()
	})
	s, st := oneStream(t, srv)
	holdInBackground(t, s, st)
	eventually(t, "the stream is ready", func() bool { return s.ready(st) })
	n := s.sent(0)
	time.Sleep(50 * time.Millisecond)
	s.acknowledged(n, 8)
	close(proceed)
	eventually(t, "the change arrives", func() bool { return s.report().Events == 1 })

	rep := s.report()
	require.Equal(t, 1, rep.Opened)
	require.Equal(t, 1, rep.DelayMS.Count)
	require.GreaterOrEqual(t, rep.DelayMS.Max, 50.0)
	require.Less(t, rep.DelayMS.Max, 5000.0)
	require.Equal(t, rep.DelayMS.Max, rep.DelayMS.P50, "one sample is every percentile")
	got := <-asked
	require.True(t, strings.HasPrefix(got[0], "load-data-0."), "the stream is asked of the drop's own name, got %q", got[0])
	require.Equal(t, "dropshelf_visitor=sealed", got[1])
	require.Equal(t, "/_dropshelf/db/items/_events", got[2])
}

func TestChangeFromSomeoneElseIsAnEventWithoutADelay(t *testing.T) {
	srv := eventServer(t, func(r *http.Request, send func(id, event, data string)) {
		send("1", "ready", "{}")
		send("2", "change", `{"id":"d1","title":"written by k6"}`)
		send("3", "delete", `{"id":"d1"}`)
		send("", "heartbeat", "{}")
		<-r.Context().Done()
	})
	s, st := oneStream(t, srv)
	holdInBackground(t, s, st)
	eventually(t, "both events arrive", func() bool { return s.report().Events == 2 })
	require.Zero(t, s.report().DelayMS.Count)
	require.Zero(t, s.waiting(), "a change to a document this run does not edit is not kept to be matched later")
}

// The server sends a document as it is when the event is handled, not as the edit left it, so a
// late event for one edit carries the body of a later one. An edit is known by its event's id,
// which is the revision the edit's own answer named.
func TestEditIsKnownByItsEventNotItsBody(t *testing.T) {
	proceed := make(chan struct{})
	srv := eventServer(t, func(r *http.Request, send func(id, event, data string)) {
		send("99", "ready", "{}")
		<-proceed
		send("100", "change", `{"id":"d1","rev":101,"loadDoc":true,"loadWrite":1}`)
		send("101", "change", `{"id":"d1","rev":101,"loadDoc":true,"loadWrite":1}`)
		<-r.Context().Done()
	})
	s, st := oneStream(t, srv)
	holdInBackground(t, s, st)
	eventually(t, "the stream is ready", func() bool { return s.ready(st) })
	s.acknowledged(s.sent(0), 100)
	s.acknowledged(s.sent(0), 101)
	require.Equal(t, 2, s.report().Lost)
	close(proceed)
	eventually(t, "both events arrive", func() bool { return s.report().Events == 2 })

	rep := s.report()
	require.Equal(t, 2, rep.DelayMS.Count, "one delay for each edit")
	require.Zero(t, rep.Lost, "neither edit is lost: each arrived under its own id")
}

// The event can reach a stream before the edit's own answer reaches the writer. It is kept until
// the answer names its revision, and the delay is to the moment it arrived.
func TestEventBeforeItsAcknowledgement(t *testing.T) {
	proceed := make(chan struct{})
	srv := eventServer(t, func(r *http.Request, send func(id, event, data string)) {
		send("99", "ready", "{}")
		<-proceed
		send("100", "change", `{"id":"d1","rev":100,"loadDoc":true}`)
		<-r.Context().Done()
	})
	s, st := oneStream(t, srv)
	holdInBackground(t, s, st)
	eventually(t, "the stream is ready", func() bool { return s.ready(st) })
	sentAt := time.Now()
	n := s.sent(0)
	close(proceed)
	eventually(t, "the change arrives", func() bool { return s.report().Events == 1 })
	arrivedWithin := float64(time.Since(sentAt).Microseconds()) / 1000
	require.Zero(t, s.report().DelayMS.Count, "no edit has claimed revision 100 yet")
	require.Equal(t, 1, s.waiting())

	time.Sleep(60 * time.Millisecond)
	s.acknowledged(n, 100)
	rep := s.report()
	require.Equal(t, 1, rep.DelayMS.Count)
	require.LessOrEqual(t, rep.DelayMS.Max, arrivedWithin, "the delay ends when the event arrived, not when the answer did")
	require.Zero(t, rep.Lost)
	require.Zero(t, s.waiting())
}

// A replayed event, after a reconnect, is the same delivery and is measured once.
func TestReplayedEventIsMeasuredOnce(t *testing.T) {
	proceed := make(chan struct{})
	srv := eventServer(t, func(r *http.Request, send func(id, event, data string)) {
		send("99", "ready", "{}")
		<-proceed
		send("100", "change", `{"id":"d1","loadDoc":true}`)
		send("100", "change", `{"id":"d1","loadDoc":true}`)
		<-r.Context().Done()
	})
	s, st := oneStream(t, srv)
	holdInBackground(t, s, st)
	eventually(t, "the stream is ready", func() bool { return s.ready(st) })
	s.acknowledged(s.sent(0), 100)
	close(proceed)
	eventually(t, "both copies arrive", func() bool { return s.report().Events == 2 })
	require.Equal(t, 1, s.report().DelayMS.Count)
}

func TestUndeliveredWriteIsLost(t *testing.T) {
	srv := eventServer(t, func(r *http.Request, send func(id, event, data string)) {
		send("1", "ready", "{}")
		<-r.Context().Done()
	})
	s, st := oneStream(t, srv)
	holdInBackground(t, s, st)
	eventually(t, "the stream is ready", func() bool { return s.ready(st) })

	s.sent(0)
	require.Zero(t, s.report().Lost, "a write the server did not accept is owed to no one")
	s.acknowledged(s.sent(0), 5)
	require.Equal(t, 1, s.report().Lost)
	require.Equal(t, 1, s.missing())
}

func TestResetIsCounted(t *testing.T) {
	proceed := make(chan struct{})
	srv := eventServer(t, func(r *http.Request, send func(id, event, data string)) {
		send("1", "ready", "{}")
		<-proceed
		send("", "reset", "{}")
		<-r.Context().Done()
	})
	s, st := oneStream(t, srv)
	holdInBackground(t, s, st)
	eventually(t, "the stream is ready", func() bool { return s.ready(st) })
	s.acknowledged(s.sent(0), 5)
	require.Equal(t, 1, s.report().Lost, "before the reset the write is owed to the stream")

	close(proceed)
	eventually(t, "the reset arrives", func() bool { return s.report().Resets == 1 })
	// A reset tells the page to read the collection again, which is how it gets the write.
	require.Zero(t, s.report().Lost)
}

func TestEndedStreamReconnectsFromTheLastEvent(t *testing.T) {
	var mu sync.Mutex
	var lastIDs []string
	seen := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), lastIDs...) }
	srv := eventServer(t, func(r *http.Request, send func(id, event, data string)) {
		mu.Lock()
		lastIDs = append(lastIDs, r.Header.Get("Last-Event-ID"))
		first := len(lastIDs) == 1
		mu.Unlock()
		if first {
			send("41", "ready", "{}")
			return // the server closes the stream
		}
		send("41", "ready", "{}")
		<-r.Context().Done()
	})
	s, st := oneStream(t, srv)
	s.reconnectWait = time.Millisecond
	holdInBackground(t, s, st)
	eventually(t, "the stream is opened again", func() bool { return s.report().Reconnects == 1 && s.ready(st) })
	eventually(t, "the second request is in", func() bool { return len(seen()) == 2 })
	require.Equal(t, []string{"", "41"}, seen())
	require.Equal(t, 1, s.report().Opened, "one stream, however often it reconnects")
}

func TestQuantiles(t *testing.T) {
	require.Equal(t, Quantiles{}, quantiles(nil))
	var ms []float64
	for i := 100; i >= 1; i-- {
		ms = append(ms, float64(i))
	}
	require.Equal(t, Quantiles{Count: 100, P50: 50, P95: 95, P99: 99, Max: 100}, quantiles(ms))
}
