package connector

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Notify announces an invalidation to every replica, this one included. Inside a transaction it
// goes out on commit, so a replica never drops an answer for a change that rolled back.
func Notify(ctx context.Context, st store.Store, inv Invalidation) error {
	b, err := json.Marshal(inv)
	if err != nil {
		return err
	}
	return st.Connectors().NotifyInvalidation(ctx, string(b))
}

// Listen applies every replica's invalidations to this one until ctx ends. It reconnects with
// backoff, and after any gap drops every answer and catalog, since a notification may have been
// missed (design section 11.3).
func (rt *Runtime) Listen(ctx context.Context, dsn, channel string) error {
	wait := time.Second
	for {
		connected, err := rt.listenOnce(ctx, dsn, channel)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if connected {
			wait = time.Second
		} else {
			wait = min(2*wait, 30*time.Second)
		}
		rt.log.Warn("connector invalidation listener lost, reconnecting", "error", err, "in", wait)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (rt *Runtime) listenOnce(ctx context.Context, dsn, channel string) (bool, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(ctx, `LISTEN "`+channel+`"`); err != nil {
		return false, err
	}
	// Everything cached before LISTEN took effect may have missed a notification, the first time
	// as after a reconnect.
	rt.invalidateAll()
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return true, err
		}
		var inv Invalidation
		if json.Unmarshal([]byte(n.Payload), &inv) != nil || inv.SourceID == "" {
			rt.log.Warn("connector invalidation could not be read", "payload", n.Payload)
			continue
		}
		rt.Invalidate(inv)
	}
}
