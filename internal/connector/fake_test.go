package connector

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
)

// fakeDriver is the runtime tests' driver: each Open makes a fakeSource, and run decides what a
// query answers.
type fakeDriver struct {
	mu     sync.Mutex
	opened []*fakeSource
	run    func(ctx context.Context, q Prepared, args []any, w RowWriter) error
	runs   atomic.Int64
	// closeGate, when set, makes Close wait for it, as pgxpool.Close waits for its connections.
	closeGate chan struct{}
}

func (d *fakeDriver) Name() string                         { return "fake" }
func (d *fakeDriver) Kind() string                         { return "sql" }
func (d *fakeDriver) Bind() BindStyle                      { return BindNumbered }
func (d *fakeDriver) ValidateConfig(json.RawMessage) error { return nil }
func (d *fakeDriver) ValidateSecret([]byte) error          { return nil }
func (d *fakeDriver) DeniedFunctions() []DenyRule          { return nil }
func (d *fakeDriver) DeniedRelations() []DenyRule          { return nil }
func (d *fakeDriver) Open(_ context.Context, _ json.RawMessage, secret []byte, _ OpenOptions) (Source, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := &fakeSource{d: d, secret: string(secret)}
	d.opened = append(d.opened, s)
	return s, nil
}

func (d *fakeDriver) openCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.opened)
}

type fakeSource struct {
	d      *fakeDriver
	secret string
	closed atomic.Bool
}

func (s *fakeSource) Ping(context.Context) error { return nil }
func (s *fakeSource) Catalog(context.Context) (Catalog, error) {
	return Catalog{Relations: []CatalogRelation{{Relation: Relation{Schema: "s", Name: "t"}}}}, nil
}
func (s *fakeSource) Check(context.Context, Prepared) (Relations, error)   { return nil, nil }
func (s *fakeSource) Describe(context.Context, Prepared) ([]Column, error) { return nil, nil }
func (s *fakeSource) Run(ctx context.Context, q Prepared, args []any, _ Limits, _ RunInfo, w RowWriter) error {
	s.d.runs.Add(1)
	s.d.mu.Lock()
	run := s.d.run
	s.d.mu.Unlock()
	if run != nil {
		return run(ctx, q, args, w)
	}
	if err := w.Columns([]Column{{Name: "n", Type: TypeInt}}); err != nil {
		return err
	}
	return w.Row([]any{int64(1)})
}
func (s *fakeSource) Close() error {
	s.d.mu.Lock()
	gate := s.d.closeGate
	s.d.mu.Unlock()
	if gate != nil {
		<-gate
	}
	s.closed.Store(true)
	return nil
}
