package deploy

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

// From the second branch review of drop-cli.

// midway is a send's body during which time passes: hook runs at the first read.
type midway struct {
	r    io.Reader
	hook func()
}

func (m *midway) Read(p []byte) (int, error) {
	if m.hook != nil {
		m.hook()
		m.hook = nil
	}
	return m.r.Read(p)
}

// A send has a whole PlanTTL from when it starts, not only from when it ends: one slow send that
// begins with little of the plan's life left is not closed by the reaper while its bytes arrive.
func TestASendHasAWholePlanLifeFromItsStart(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "longsend", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"a.bin": byHash("a")})
	at := e.now.Add(PlanTTL - 4*time.Minute) // four minutes left when the send starts
	e.svc.Now = func() time.Time { return at }
	body := &midway{r: strings.NewReader("a"), hook: func() {
		at = at.Add(6 * time.Minute) // a slow uplink
		plans, err := e.st.Deploys().ClaimExpiredPlans(ctx, at, at.Add(time.Minute), 10)
		require.NoError(t, err)
		for i := range plans {
			require.NoError(t, ClosePlan(ctx, e.st, &plans[i], true, "The plan expired before it was committed.", at))
		}
	}}
	require.NoError(t, e.svc.Receive(ctx, e.user, res.Deploy.ID, "a.bin", body, 1))
	d := e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)
}

// copyCounter is an object store that counts the copies in flight at once, holding each until
// want are in flight or a moment has passed, so the most it saw is the most the caller allowed.
type copyCounter struct {
	blob.Store
	mu        sync.Mutex
	in, most  int
	want      int
	reachedCh chan struct{}
}

func (c *copyCounter) Copy(ctx context.Context, from, to string, o blob.PutOptions) error {
	c.mu.Lock()
	c.in++
	if c.in > c.most {
		c.most = c.in
	}
	if c.in == c.want {
		close(c.reachedCh)
	}
	c.mu.Unlock()
	select {
	case <-c.reachedCh:
	case <-time.After(300 * time.Millisecond):
	}
	c.mu.Lock()
	c.in--
	c.mu.Unlock()
	return c.Store.Copy(ctx, from, to, o)
}

// A commit copies the files it keeps as the uploader puts files, as many at once and counted in the
// object store's metrics: a large drop's commit is no slower than its upload, and a bucket that
// refuses copies shows in blob_op_errors_total.
func TestACommitCopiesAtTheUploadersConcurrencyAndIsMetered(t *testing.T) {
	e := newEnv(t, 4)
	var files []zfile
	for i := range 20 {
		files = append(files, zfile{name: fmt.Sprintf("f%02d.txt", i), body: fmt.Sprintf("file %d", i)})
	}
	drop, v1 := e.liveDrop(t, "manycopies", files...)
	reg := prometheus.NewRegistry()
	e.svc.Uploader.Concurrency, e.svc.Uploader.Metrics = 8, obs.NewMetrics(reg)
	counter := &copyCounter{Store: e.svc.Blob, want: 8, reachedCh: make(chan struct{})}
	e.svc.Blob = counter

	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"new.txt": byHash("n")})
	e.send(t, res, "new.txt", "n")
	d := e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)
	require.Equal(t, 8, counter.most, "copies run as many at once as the uploader's puts")
	require.Equal(t, 20.0, blobOps(t, reg, "copy"), "every copy is counted")
}

// blobOps is dropshelf_blob_ops_total for one op.
func blobOps(t *testing.T, reg *prometheus.Registry, op string) float64 {
	t.Helper()
	families, err := reg.Gather()
	require.NoError(t, err)
	for _, f := range families {
		if f.GetName() != "dropshelf_blob_ops_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "op" && l.GetValue() == op {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}
