package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Open tabs re-list after an import, so the import ends with the notification a wipe sends, once
// for the whole import; a dry run sends nothing because its transaction rolls back.
func TestImportNotifiesOnceAsAWipe(t *testing.T) {
	db := newSchema(t)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	listener, err := pgx.Connect(ctx, db.url)
	require.NoError(t, err)
	defer listener.Close(ctx)
	_, err = listener.Exec(ctx, `LISTEN "`+db.NotifyChannel()+`"`)
	require.NoError(t, err)

	u, drop := seedUserAndDrop(t, db)
	by := store.Actor{UserID: u.ID, Editor: true}
	lim := store.DocLimits{MaxCollectionsPerDrop: 5, MaxDocsPerDrop: 5, MaxBytesPerDrop: 1 << 20, MaxDocBytes: 1 << 16}
	now := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	_, err = db.Docs().Import(ctx, drop.ID, "votes", []store.ImportDoc{{Line: 1, ID: "dry", Data: json.RawMessage(`{}`)}}, by, now, lim, store.ImportOptions{DryRun: true})
	require.NoError(t, err)
	_, err = db.Docs().Import(ctx, drop.ID, "votes", []store.ImportDoc{{Line: 1, ID: "a", Data: json.RawMessage(`{}`)}, {Line: 2, ID: "b", Data: json.RawMessage(`{}`)}},
		by, now, lim, store.ImportOptions{})
	require.NoError(t, err)

	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	n, err := listener.WaitForNotification(wctx)
	require.NoError(t, err)
	var payload struct {
		Seq        int64  `json:"seq"`
		Drop       string `json:"drop"`
		Collection string `json:"collection"`
		Op         string `json:"op"`
	}
	require.NoError(t, json.Unmarshal([]byte(n.Payload), &payload))
	require.Equal(t, "wipe", payload.Op)
	require.Equal(t, "votes", payload.Collection)
	require.Equal(t, drop.ID, payload.Drop)
	b, err := db.Docs().Get(ctx, drop.ID, "votes", "b")
	require.NoError(t, err)
	require.Greater(t, payload.Seq, b.Rev, "the reset comes after every imported rev")

	short, cancel2 := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel2()
	_, err = listener.WaitForNotification(short)
	require.ErrorIs(t, err, context.DeadlineExceeded, "one notification for the import, none for the dry run")
}

// A delete by ids notifies like an import: once, as a wipe, and only when it deleted something.
func TestDeleteDocsNotifiesOnceAsAWipe(t *testing.T) {
	db := newSchema(t)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	u, drop := seedUserAndDrop(t, db)
	by := store.Actor{UserID: u.ID, Editor: true}
	lim := store.DocLimits{MaxCollectionsPerDrop: 5, MaxDocsPerDrop: 5, MaxBytesPerDrop: 1 << 20, MaxDocBytes: 1 << 16}
	now := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	_, err := db.Docs().Import(ctx, drop.ID, "votes", []store.ImportDoc{{Line: 1, ID: "a", Data: json.RawMessage(`{}`)}}, by, now, lim, store.ImportOptions{})
	require.NoError(t, err)
	a, err := db.Docs().Get(ctx, drop.ID, "votes", "a")
	require.NoError(t, err)

	listener, err := pgx.Connect(ctx, db.url)
	require.NoError(t, err)
	defer listener.Close(ctx)
	_, err = listener.Exec(ctx, `LISTEN "`+db.NotifyChannel()+`"`)
	require.NoError(t, err)

	res, err := db.Docs().DeleteDocs(ctx, drop.ID, "votes", []store.DocTarget{{ID: "a", Rev: a.Rev + 1}}, false)
	require.NoError(t, err)
	require.Len(t, res.Conflicts, 1)
	_, err = db.Docs().DeleteDocs(ctx, drop.ID, "votes", []store.DocTarget{{ID: "gone"}}, false)
	require.NoError(t, err)
	_, err = db.Docs().DeleteDocs(ctx, drop.ID, "votes", []store.DocTarget{{ID: "a"}}, false)
	require.NoError(t, err)

	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	n, err := listener.WaitForNotification(wctx)
	require.NoError(t, err)
	var payload struct {
		Seq        int64  `json:"seq"`
		Collection string `json:"collection"`
		Op         string `json:"op"`
	}
	require.NoError(t, json.Unmarshal([]byte(n.Payload), &payload))
	require.Equal(t, "wipe", payload.Op)
	require.Equal(t, "votes", payload.Collection)
	require.Greater(t, payload.Seq, a.Rev)
	short, cancel2 := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel2()
	_, err = listener.WaitForNotification(short)
	require.ErrorIs(t, err, context.DeadlineExceeded, "nothing for the conflict or the all-missing delete")
}
