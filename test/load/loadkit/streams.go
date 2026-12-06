package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dropshelf/dropshelf/internal/auth"
)

// loadkit streams holds change streams open on the data drops, as the pages of a live tracker do,
// and edits documents at a steady rate while it does, timing each edit from the moment it is sent
// to the moment each stream receives its event. k6 cannot do this: it has no way to hold a
// response open and read events from it.
//
// An edit is matched to its event by the event's id, which is the revision the edit's own answer
// names. The event's body cannot be used: the server sends the document as it is when the event
// is handled, so a late event for one edit carries what a later edit wrote.
//
// A stream behaves like a browser's EventSource. An answer that is not 200 ends it for good, which
// is what the stream limit's 503 does to a page. A stream the server closes is opened again from
// the last event it saw. A reset tells the page to read the collection again.

// StreamReport is streams.json.
type StreamReport struct {
	Streams     int `json:"streams"`      // streams asked for
	Opened      int `json:"opened"`       // streams the server accepted at least once
	Refused     int `json:"refused"`      // streams answered 503, the stream limit
	Failed      int `json:"failed"`       // requests that got no answer, or one that was neither 200 nor 503
	Reconnects  int `json:"reconnects"`   // times a stream that ended was opened again
	Resets      int `json:"resets"`       // reset events received
	Events      int `json:"events"`       // change and delete events received, from any writer
	Writes      int `json:"writes"`       // edits this run sent
	WriteErrors int `json:"write_errors"` // edits the server did not accept
	// Lost counts accepted edits a connected stream was owed and had not received when the client
	// stopped waiting, which it does once every one has arrived or drainLimit after the last edit.
	Lost int `json:"lost"`
	// DrainSeconds is how long after the last edit the client waited for the streams to catch up.
	DrainSeconds float64   `json:"drain_seconds"`
	DelayMS      Quantiles `json:"delay_ms"` // from an edit being sent to a stream receiving it
}

// Quantiles summarises a set of samples by nearest rank.
type Quantiles struct {
	Count int     `json:"count"`
	P50   float64 `json:"p50"`
	P95   float64 `json:"p95"`
	P99   float64 `json:"p99"`
	Max   float64 `json:"max"`
}

func quantiles(samples []float64) Quantiles {
	if len(samples) == 0 {
		return Quantiles{}
	}
	sorted := append([]float64(nil), samples...)
	sort.Float64s(sorted)
	rank := func(p float64) float64 {
		return sorted[max(int(math.Ceil(p*float64(len(sorted))))-1, 0)]
	}
	return Quantiles{Count: len(sorted), P50: rank(0.50), P95: rank(0.95), P99: rank(0.99), Max: sorted[len(sorted)-1]}
}

// stream is one page's change stream. Its fields belong to the streamer's lock.
type stream struct {
	drop   int // index into the streamer's drops
	member SeedMember

	opened    bool
	connected bool
	lastID    string
	// validFrom is when the stream last started from a clean state: its first ready, or a reset.
	// It is owed every edit accepted after that, and none before.
	validFrom time.Time
	got       []uint64 // the edits it has received, a bit for each edit's number
	gotSince  int      // how many of them were sent at or after validFrom
}

func (st *stream) has(n int) bool { return n/64 < len(st.got) && st.got[n/64]&(1<<(n%64)) != 0 }

func (st *stream) mark(n int) {
	for n/64 >= len(st.got) {
		st.got = append(st.got, 0)
	}
	st.got[n/64] |= 1 << (n % 64)
}

// edit is one write this run sent, numbered in the order sent.
type edit struct {
	drop     int
	at       time.Time
	accepted bool
}

// arrival is an event that reached a stream before the edit behind it was acknowledged.
type arrival struct {
	st *stream
	at time.Time
}

type streamer struct {
	c             *client
	drops         []SeedData
	reconnectWait time.Duration

	mu      sync.Mutex
	rep     StreamReport
	delays  []float64 // milliseconds
	edits   []edit
	streams []*stream
	byRev   map[int64]int       // an accepted edit's revision, which is its event's id, to its number
	early   map[int64][]arrival // events for this run's documents whose edit is not acknowledged yet
}

func newStreamer(c *client, drops []SeedData) *streamer {
	return &streamer{c: c, drops: drops, reconnectWait: time.Second, byRev: map[int64]int{}, early: map[int64][]arrival{}}
}

func (s *streamer) add(drop int, member SeedMember) *stream {
	st := &stream{drop: drop, member: member}
	s.mu.Lock()
	s.streams = append(s.streams, st)
	s.mu.Unlock()
	return st
}

func (s *streamer) ready(st *stream) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return st.connected && !st.validFrom.IsZero()
}

// sent records an edit that is about to go to a drop and returns its number.
func (s *streamer) sent(drop int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edits = append(s.edits, edit{drop: drop, at: time.Now()})
	s.rep.Writes++
	return len(s.edits) - 1
}

// acknowledged records that the server accepted edit n as revision rev, and settles the events
// with that id that arrived first.
func (s *streamer) acknowledged(n int, rev int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edits[n].accepted = true
	s.byRev[rev] = n
	for _, a := range s.early[rev] {
		s.arrived(a.st, n, a.at)
	}
	delete(s.early, rev)
}

// arrived records one stream receiving one edit's event. The lock is held.
func (s *streamer) arrived(st *stream, n int, at time.Time) {
	if st.has(n) {
		return // a replay after a reconnect: the same delivery
	}
	st.mark(n)
	if !st.validFrom.IsZero() && !s.edits[n].at.Before(st.validFrom) {
		st.gotSince++
	}
	s.delays = append(s.delays, float64(at.Sub(s.edits[n].at).Microseconds())/1000)
}

// waiting is how many event ids are held for an edit that has not been acknowledged.
func (s *streamer) waiting() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.early)
}

// missing counts the deliveries still owed: for every connected stream, the accepted edits to its
// drop sent since it last started clean, less the ones it has received.
func (s *streamer) missing() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.missingLocked()
}

func (s *streamer) missingLocked() int {
	// The accepted edits to each drop, by the time they were sent, which is the order they are in.
	accepted := make([][]time.Time, len(s.drops))
	for _, e := range s.edits {
		if e.accepted {
			accepted[e.drop] = append(accepted[e.drop], e.at)
		}
	}
	n := 0
	for _, st := range s.streams {
		if !st.connected || st.validFrom.IsZero() {
			continue
		}
		sent := accepted[st.drop]
		before := sort.Search(len(sent), func(i int) bool { return !sent[i].Before(st.validFrom) })
		n += len(sent) - before - st.gotSince
	}
	return n
}

func (s *streamer) refusedEdit() {
	s.mu.Lock()
	s.rep.WriteErrors++
	s.mu.Unlock()
}

// report is the run so far. Lost is counted against the streams connected at this moment, so it
// is read before the streams are closed, and after the last edit has had time to arrive.
func (s *streamer) report() StreamReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	rep := s.rep
	rep.Streams = len(s.streams)
	rep.Lost = s.missingLocked()
	rep.DelayMS = quantiles(s.delays)
	return rep
}

// hold keeps one stream open until ctx ends or the server refuses it.
func (s *streamer) hold(ctx context.Context, st *stream) {
	for again := false; ctx.Err() == nil; again = true {
		if again {
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.reconnectWait):
			}
			s.mu.Lock()
			s.rep.Reconnects++
			s.mu.Unlock()
		}
		if !s.attach(ctx, st) {
			return
		}
	}
}

// attach opens the stream once and reads it until it ends. It reports whether to open it again.
func (s *streamer) attach(ctx context.Context, st *stream) bool {
	d := s.drops[st.drop]
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.c.base+"/_dropshelf/db/"+d.Collection+"/_events", nil)
	if err != nil {
		return false
	}
	req.Host = s.c.dropHost(d.Slug)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cookie", visitorCookie+"="+st.member.Visitor)
	s.mu.Lock()
	lastID := st.lastID
	s.mu.Unlock()
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	res, err := s.c.http.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			s.mu.Lock()
			s.rep.Failed++
			s.mu.Unlock()
		}
		return true
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		s.mu.Lock()
		if res.StatusCode == http.StatusServiceUnavailable {
			s.rep.Refused++
		} else {
			s.rep.Failed++
		}
		s.mu.Unlock()
		return false
	}
	s.mu.Lock()
	if !st.opened {
		st.opened = true
		s.rep.Opened++
	}
	st.connected = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		st.connected = false
		s.mu.Unlock()
	}()
	_ = readEvents(res.Body, func(id, event string, data []byte) { s.received(st, id, event, data) })
	return true
}

func (s *streamer) received(st *stream, id, event string, data []byte) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if id != "" {
		st.lastID = id
	}
	switch event {
	case "ready":
		if st.validFrom.IsZero() {
			st.validFrom = now
		}
	case "reset":
		s.rep.Resets++
		st.validFrom, st.gotSince = now, 0
	case "delete":
		s.rep.Events++
	case "change":
		s.rep.Events++
		rev, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return
		}
		if n, ok := s.byRev[rev]; ok {
			s.arrived(st, n, now)
			return
		}
		// Not an edit this run knows yet. If the document is one the run edits, the edit's answer
		// is still on its way to the writer: keep the arrival for it. Anyone else's change is an
		// event and nothing more.
		var doc struct {
			Ours bool `json:"loadDoc"`
		}
		if json.Unmarshal(data, &doc) == nil && doc.Ours {
			s.early[rev] = append(s.early[rev], arrival{st: st, at: now})
		}
	}
}

// readEvents reads a text/event-stream body and calls fn for each event until the body ends.
func readEvents(r io.Reader, fn func(id, event string, data []byte)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var id, event string
	var data []byte
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			if event != "" || len(data) > 0 {
				fn(id, event, data)
			}
			id, event, data = "", "", nil
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "id":
			id = value
		case "event":
			event = value
		case "data":
			data = append(data, value...)
		}
	}
	return sc.Err()
}

// visitorCookie is the cookie a drop's own name reads, on a stack served over plain HTTP.
var visitorCookie = auth.CookieName(auth.CookieVisitor, false)

// ownDoc is a document the run edits. Only its creator may change it, so each keeps its member.
type ownDoc struct {
	drop   int
	member SeedMember
	id     string
}

// prepare creates the documents the run will edit: a few in each drop, each by its own member, so
// that no one member's write limit carries the run and the drops do not grow with every run.
func (s *streamer) prepare(ctx context.Context, members []SeedMember, perDrop int) ([]ownDoc, error) {
	var docs []ownDoc
	for d, drop := range s.drops {
		for i := 0; i < perDrop; i++ {
			m := members[(d*perDrop+i)%len(members)]
			body, err := s.c.want(ctx, http.StatusCreated, http.MethodPost, s.c.dropHost(drop.Slug),
				"/_dropshelf/db/"+drop.Collection, m.Token, "application/json", []byte(`{"title":"Stream run","loadDoc":true}`))
			if err != nil {
				return docs, err
			}
			var made struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(body, &made); err != nil || made.ID == "" {
				return docs, fmt.Errorf("create in %s: no id in %.200s", drop.Slug, body)
			}
			docs = append(docs, ownDoc{drop: d, member: m, id: made.ID})
		}
	}
	return docs, nil
}

// write edits one document and records whether the server took it.
func (s *streamer) write(ctx context.Context, doc ownDoc) {
	drop := s.drops[doc.drop]
	n := s.sent(doc.drop)
	status, answer, err := s.c.do(ctx, http.MethodPatch, s.c.dropHost(drop.Slug),
		"/_dropshelf/db/"+drop.Collection+"/"+doc.id, doc.member.Token, "application/json", fmt.Appendf(nil, `{"edit":%d}`, n))
	var edited struct {
		Rev int64 `json:"rev"`
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(answer, &edited) != nil || edited.Rev == 0 {
		s.refusedEdit()
		return
	}
	s.acknowledged(n, edited.Rev)
}

func (s *streamer) remove(ctx context.Context, docs []ownDoc) {
	for _, doc := range docs {
		drop := s.drops[doc.drop]
		_, _, _ = s.c.do(ctx, http.MethodDelete, s.c.dropHost(drop.Slug),
			"/_dropshelf/db/"+drop.Collection+"/"+doc.id, doc.member.Token, "", nil)
	}
}

const (
	streamRamp  = 10 * time.Second // the time the streams take to open, so they do not arrive as one burst
	drainLimit  = 30 * time.Second // the longest the client waits, after the last edit, for the streams to catch up
	docsPerDrop = 20
)

func runStreams(args []string) error {
	fs := flag.NewFlagSet("streams", flag.ContinueOnError)
	seedPath := fs.String("seed", "test/load/seed.json", "the seed file loadkit seed wrote")
	count := fs.Int("streams", 2000, "change streams to hold open, spread across the data drops")
	rate := fs.Float64("writes", 20, "document edits a second, across the data drops")
	minutes := fs.Float64("minutes", 5, "how long the run lasts; the client then waits, up to 30 s, for the streams to catch up")
	out := fs.String("out", "", "where to write streams.json (default: standard output only)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	total := time.Duration(*minutes * float64(time.Minute))
	if *count < 1 || *rate <= 0 || total < 10*time.Second {
		return errors.New("streams: -streams and -writes must be positive, and -minutes at least 0.17")
	}
	seed, err := readSeedFile(*seedPath)
	if err != nil {
		return err
	}
	if len(seed.Data) == 0 || len(seed.Members) == 0 {
		return errors.New("streams: the seed file names no data drops or no members")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	s := newStreamer(newClient(seed.Base), seed.Data)
	docs, err := s.prepare(ctx, seed.Members, docsPerDrop)
	// The documents are removed however the run ends, on a context an interrupt has not cancelled.
	defer func() {
		tidy, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		s.remove(tidy, docs)
	}()
	if err != nil {
		return err
	}

	ramp := min(streamRamp, total/4)
	end := time.Now().Add(total)
	streamCtx, closeStreams := context.WithCancel(ctx)
	defer closeStreams()
	var held sync.WaitGroup
	for i := 0; i < *count && ctx.Err() == nil; i++ {
		st := s.add(i%len(seed.Data), seed.Members[i%len(seed.Members)])
		held.Add(1)
		go func() { defer held.Done(); s.hold(streamCtx, st) }()
		time.Sleep(ramp / time.Duration(*count))
	}

	var writing sync.WaitGroup
	tick := time.NewTicker(time.Duration(float64(time.Second) / *rate))
	for n := 0; time.Now().Before(end) && ctx.Err() == nil; n++ {
		select {
		case <-ctx.Done():
		case <-tick.C:
			writing.Add(1)
			go func() { defer writing.Done(); s.write(ctx, docs[n%len(docs)]) }()
		}
	}
	tick.Stop()
	writing.Wait()
	// The edits have stopped. A server that is behind is still sending their events, so the client
	// waits for the streams to catch up before it counts what never came.
	lastEdit := time.Now()
	for s.missing() > 0 && time.Since(lastEdit) < drainLimit && ctx.Err() == nil {
		time.Sleep(200 * time.Millisecond)
	}
	rep := s.report()
	rep.DrainSeconds = time.Since(lastEdit).Seconds()
	closeStreams()
	held.Wait()

	body, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if *out != "" {
		if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(*out, append(body, '\n'), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("streams: %d of %d opened, %d refused, %d resets, %d events, %d edits (%d not accepted), %d lost, delay p50 %.1f ms p99 %.1f ms\n",
		rep.Opened, rep.Streams, rep.Refused, rep.Resets, rep.Events, rep.Writes, rep.WriteErrors, rep.Lost, rep.DelayMS.P50, rep.DelayMS.P99)
	if rep.Opened == 0 {
		return errors.New("streams: no change stream opened: the run measured nothing")
	}
	return nil
}
