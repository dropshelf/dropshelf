package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Every write announces itself on the schema's own channel, on commit and never on rollback.
func TestDocWritesNotifyOnCommitOnTheSchemaChannel(t *testing.T) {
	db := newSchema(t)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	require.Regexp(t, `^dropshelf_docs_test_[0-9a-z]+$`, db.NotifyChannel())

	listener, err := pgx.Connect(ctx, db.url)
	require.NoError(t, err)
	defer listener.Close(ctx)
	_, err = listener.Exec(ctx, `LISTEN "`+db.NotifyChannel()+`"`)
	require.NoError(t, err)

	u, drop := seedUserAndDrop(t, db)
	by := store.Actor{UserID: u.ID}
	lim := store.DocLimits{MaxCollectionsPerDrop: 5, MaxDocsPerDrop: 5, MaxBytesPerDrop: 1 << 20, MaxDocBytes: 1 << 16}
	d, err := db.Docs().Create(ctx, &store.Doc{DropID: drop.ID, Collection: "c", ID: "d", Data: json.RawMessage(`{"a":1}`), CreatedBy: u.ID, UpdatedBy: u.ID, CreatedAt: T, UpdatedAt: T}, by, lim)
	require.NoError(t, err)
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	n, err := listener.WaitForNotification(wctx)
	require.NoError(t, err)
	var payload struct {
		Seq        int64  `json:"seq"`
		Drop       string `json:"drop"`
		Collection string `json:"collection"`
		ID         string `json:"id"`
		Op         string `json:"op"`
		T          int64  `json:"t"`
	}
	require.NoError(t, json.Unmarshal([]byte(n.Payload), &payload))
	require.Equal(t, d.Rev, payload.Seq)
	require.Equal(t, drop.ID, payload.Drop)
	require.Equal(t, "c", payload.Collection)
	require.Equal(t, "d", payload.ID)
	require.Equal(t, "create", payload.Op)
	require.Positive(t, payload.T)

	// A write inside a transaction that rolls back announces nothing.
	_ = db.Tx(ctx, func(tx store.Store) error {
		_, err := tx.Docs().Patch(ctx, drop.ID, "c", "d", json.RawMessage(`{"a":2}`), by, T, lim)
		require.NoError(t, err)
		return context.Canceled
	})
	short, cancel2 := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel2()
	_, err = listener.WaitForNotification(short)
	require.ErrorIs(t, err, context.DeadlineExceeded, "nothing for the rolled-back write")
}

// An export holds no connection while its callback runs. The callback is where the API writes a line
// to the client, so a held connection is one a slow download keeps from every other request. With a
// pool of one, a store call from inside the callback can only succeed if the export let go first.
func TestExportHoldsNoConnectionAcrossItsCallback(t *testing.T) {
	db := newSchema(t)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	u, drop := seedUserAndDrop(t, db)
	by := store.Actor{UserID: u.ID}
	lim := store.DocLimits{MaxCollectionsPerDrop: 5, MaxDocsPerDrop: 50, MaxBytesPerDrop: 1 << 20, MaxDocBytes: 1 << 16}
	const n = 7
	for i := 0; i < n; i++ {
		at := T.Add(time.Duration(i/2) * time.Second) // pairs share a created_at, and a page boundary splits one pair
		_, err := db.Docs().Create(ctx, &store.Doc{DropID: drop.ID, Collection: "c", ID: fmt.Sprintf("d%d", i), Data: json.RawMessage(`{"a":1}`),
			CreatedBy: u.ID, UpdatedBy: u.ID, CreatedAt: at, UpdatedAt: at}, by, lim)
		require.NoError(t, err)
	}
	defer func(page int) { exportPage = page }(exportPage)
	exportPage = 3 // several pages, and a last one that is short

	db.DB().SetMaxOpenConns(1)
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var got []string
	err := db.Docs().Export(wctx, drop.ID, "c", func(d *store.Doc) error {
		got = append(got, d.ID)
		_, err := db.Docs().Get(wctx, drop.ID, "c", d.ID)
		return err
	})
	require.NoError(t, err, "the callback's own store call found a connection")
	require.Equal(t, []string{"d0", "d1", "d2", "d3", "d4", "d5", "d6"}, got, "every document once, in created order")
}
