package bus_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/bus"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/postgres"
)

type quiet struct{}

func (quiet) Subscribers(int)   {}
func (quiet) Event(string)      {}
func (quiet) ReplayBytes(int64) {}
func (quiet) Eviction()         {}
func (quiet) Overflow()         {}
func (quiet) ListenerUp(bool)   {}
func (quiet) Reconnect()        {}
func (quiet) Lag(time.Duration) {}

// The listener's position at its connect is only a position if every seq at or below it has
// finished: a tab handed it as ready and listing afterwards must find every write of its drop up to
// it. So a write that drew its seq before the connect and has not committed holds the connect back
// until it does.
func TestTheListenerConnectsOnlyOnceEveryWriteInFlightHasFinished(t *testing.T) {
	db := lifecycletest.Postgres(t).(*postgres.DB)
	ctx := context.Background()
	now := time.Now().UTC()
	require.NoError(t, db.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", CreatedAt: now, LastLoginAt: now}))
	require.NoError(t, db.Drops().Create(ctx, &store.Drop{Type: store.TypeSite, ID: "S", Slug: "lunch", OwnerID: "U", CreatedAt: now, UpdatedAt: now}))

	// A write in flight, as the store makes one: the drop's usage row locked, its seq drawn.
	tx, err := db.DB().BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `INSERT INTO db_usage (drop_id) VALUES ('S') ON CONFLICT (drop_id) DO NOTHING`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `SELECT docs FROM db_usage WHERE drop_id = 'S' FOR UPDATE`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `SELECT nextval('docs_events_seq')`)
	require.NoError(t, err)

	b := bus.New(bus.Config{MaxSubscribersPerDrop: 5, MaxSubscribersPerMember: 5, MaxSubscribers: 5, SubscriberQueue: 16, ReplayBufferBytes: 1 << 20, IdleEviction: time.Minute},
		db.URL(), db.NotifyChannel(), func(context.Context, string, string, string) (*store.Doc, error) { return nil, nil },
		quiet{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { _ = b.Run(runCtx); close(done) }()
	defer func() { cancel(); <-done }()

	short, stop := context.WithTimeout(ctx, 500*time.Millisecond)
	defer stop()
	require.ErrorIs(t, b.WaitConnected(short), context.DeadlineExceeded, "the connect waits for the write in flight")
	require.NoError(t, tx.Commit())
	long, stop2 := context.WithTimeout(ctx, 10*time.Second)
	defer stop2()
	require.NoError(t, b.WaitConnected(long), "and connects once it has committed")
}
