package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// accessFixture is a drop owned by owner, and two other members who may ask for it.
type accessFixture struct {
	s           store.Store
	owner, kari *store.User
	ola         *store.User
	drop, other *store.Drop
}

func newAccessFixture(t *testing.T) *accessFixture {
	t.Helper()
	s := open(t)
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	f := &accessFixture{s: s, owner: user("ao@example.com"), kari: user("ak@example.com"), ola: user("ol@example.com")}
	for _, u := range []*store.User{f.owner, f.kari, f.ola} {
		require.NoError(t, s.Users().Create(ctx, u))
	}
	f.drop, f.other = newDrop(f.owner.ID, "a-restricted"), newDrop(f.owner.ID, "a-other")
	for _, d := range []*store.Drop{f.drop, f.other} {
		require.NoError(t, s.Drops().Create(ctx, d))
	}
	return f
}

// ask writes an access line to the owner from actor, at at, as the ask itself does: never grouped.
func (f *accessFixture) ask(t *testing.T, to, actor string, d *store.Drop, kind string, at time.Time) string {
	t.Helper()
	id := newID()
	require.NoError(t, f.s.Notifications().Notify(context.Background(), &store.Notification{ID: id, UserID: to, Kind: kind,
		DropID: d.ID, ActorID: actor, CreatedAt: at}, 0))
	return id
}

// An access line names a drop and a person and nothing else: no comment and no query. The other two
// families keep their rule, so a comment line without a comment is still refused.
func TestAnAccessLineCarriesNoComment(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	n := f.s.Notifications()

	f.ask(t, f.owner.ID, f.kari.ID, f.drop, store.NotifyAccessRequest, T)
	f.ask(t, f.kari.ID, f.owner.ID, f.drop, store.NotifyAccessAdded, T)

	sid := newID()
	require.NoError(t, f.s.Social().AddComment(ctx, &store.Comment{ID: sid, DropID: f.drop.ID, UserID: f.kari.ID, Body: "src", CreatedAt: T}))
	err := n.Notify(ctx, &store.Notification{ID: newID(), UserID: f.owner.ID, Kind: store.NotifyAccessAdded,
		DropID: f.drop.ID, SourceID: sid, ActorID: f.kari.ID, CreatedAt: T}, 0)
	requireCheckViolation(t, err, "an access line that names a source comment")

	cid := newID()
	require.NoError(t, f.s.Social().AddComment(ctx, &store.Comment{ID: cid, DropID: f.drop.ID, UserID: f.kari.ID, Body: "hi", CreatedAt: T}))
	err = n.Notify(ctx, &store.Notification{ID: newID(), UserID: f.owner.ID, Kind: store.NotifyAccessRequest,
		DropID: f.drop.ID, CommentID: cid, ActorID: f.kari.ID, CreatedAt: T}, 0)
	requireCheckViolation(t, err, "an access line that names a comment")

	err = n.Notify(ctx, &store.Notification{ID: newID(), UserID: f.owner.ID, Kind: store.NotifyAccessRequest,
		DropID: f.drop.ID, ActorID: f.kari.ID, QuerySourceID: "s", QueryHash: "h", QueryName: "q", CreatedAt: T}, 0)
	requireCheckViolation(t, err, "an access line that names a query")

	err = n.Notify(ctx, &store.Notification{ID: newID(), UserID: f.owner.ID, Kind: store.NotifyComment,
		DropID: f.drop.ID, ActorID: f.kari.ID, CreatedAt: T}, 0)
	requireCheckViolation(t, err, "a comment line without a comment")

	require.NoError(t, n.Notify(ctx, &store.Notification{ID: newID(), UserID: f.owner.ID, Kind: store.NotifyQueryBlocked,
		DropID: f.drop.ID, ActorID: f.kari.ID, QuerySourceID: "s", QueryHash: "h", QueryName: "q", CreatedAt: T}, 0))
}

func TestLatestFrom(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	n := f.s.Notifications()

	_, err := n.LatestFrom(ctx, f.owner.ID, store.NotifyAccessRequest, f.drop.ID, f.kari.ID)
	require.True(t, errors.Is(err, store.ErrNotFound), "no row yet: %v", err)

	older := f.ask(t, f.owner.ID, f.kari.ID, f.drop, store.NotifyAccessRequest, T)
	require.NoError(t, n.MarkRead(ctx, f.owner.ID, []string{older}, T.Add(time.Minute)))
	newer := f.ask(t, f.owner.ID, f.kari.ID, f.drop, store.NotifyAccessRequest, T.Add(time.Hour))
	// Rows that differ in one of the four keys, each newer still, are never the answer.
	f.ask(t, f.owner.ID, f.ola.ID, f.drop, store.NotifyAccessRequest, T.Add(2*time.Hour))
	f.ask(t, f.owner.ID, f.kari.ID, f.other, store.NotifyAccessRequest, T.Add(2*time.Hour))
	f.ask(t, f.owner.ID, f.kari.ID, f.drop, store.NotifyAccessAdded, T.Add(2*time.Hour))
	f.ask(t, f.ola.ID, f.kari.ID, f.drop, store.NotifyAccessRequest, T.Add(2*time.Hour))

	got, err := n.LatestFrom(ctx, f.owner.ID, store.NotifyAccessRequest, f.drop.ID, f.kari.ID)
	require.NoError(t, err)
	require.Equal(t, newer, got.ID)
	require.Nil(t, got.ReadAt)
	require.Equal(t, T.Add(time.Hour), got.CreatedAt)

	require.NoError(t, n.MarkRead(ctx, f.owner.ID, []string{newer}, T.Add(3*time.Hour)))
	got, err = n.LatestFrom(ctx, f.owner.ID, store.NotifyAccessRequest, f.drop.ID, f.kari.ID)
	require.NoError(t, err)
	require.Equal(t, newer, got.ID, "a read row is still the latest")
	require.NotNil(t, got.ReadAt)
}

func TestMarkReadFrom(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	n := f.s.Notifications()

	// An earlier ask the owner already read: it keeps its time.
	read := f.ask(t, f.owner.ID, f.kari.ID, f.drop, store.NotifyAccessRequest, T)
	require.NoError(t, n.MarkRead(ctx, f.owner.ID, []string{read}, T.Add(time.Minute)))
	toOwner := f.ask(t, f.owner.ID, f.kari.ID, f.drop, store.NotifyAccessRequest, T.Add(2*time.Minute))
	// The same ask written to someone else, as after a transfer: it is answered too.
	toOla := f.ask(t, f.ola.ID, f.kari.ID, f.drop, store.NotifyAccessRequest, T)
	otherActor := f.ask(t, f.owner.ID, f.ola.ID, f.drop, store.NotifyAccessRequest, T)

	require.NoError(t, n.MarkReadFrom(ctx, store.NotifyAccessRequest, f.drop.ID, f.kari.ID, T.Add(time.Hour)))

	readAt := func(user, id string) *time.Time {
		t.Helper()
		page, err := n.List(ctx, user, store.ListOptions{Limit: 50})
		require.NoError(t, err)
		for _, it := range page.Items {
			if it.ID == id {
				return it.ReadAt
			}
		}
		t.Fatalf("row %s not listed for %s", id, user)
		return nil
	}
	require.Equal(t, T.Add(time.Hour), *readAt(f.owner.ID, toOwner))
	require.Equal(t, T.Add(time.Hour), *readAt(f.ola.ID, toOla))
	require.Nil(t, readAt(f.owner.ID, otherActor))
	require.Equal(t, T.Add(time.Minute), *readAt(f.owner.ID, read), "an already read row keeps its time")
}

// requireCheckViolation is a refusal by the table's CHECK, SQLSTATE 23514, and not some other failure.
func requireCheckViolation(t *testing.T, err error, what string) {
	t.Helper()
	var pg *pgconn.PgError
	require.True(t, errors.As(err, &pg), "%s: want a CHECK violation, got %v", what, err)
	require.Equal(t, "23514", pg.Code, what)
}

// One person has at most one unread ask with an owner for a drop, so two asks that race each other
// cannot both land: the second is a conflict, which the ask reads as already asked.
func TestAnUnreadAskStandsOnce(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	n := f.s.Notifications()

	first := f.ask(t, f.owner.ID, f.kari.ID, f.drop, store.NotifyAccessRequest, T)
	err := n.Notify(ctx, &store.Notification{ID: newID(), UserID: f.owner.ID, Kind: store.NotifyAccessRequest,
		DropID: f.drop.ID, ActorID: f.kari.ID, CreatedAt: T.Add(time.Second)}, 0)
	require.ErrorIs(t, err, store.ErrConflict)

	// Other people, other drops and the added notice are not held by it.
	f.ask(t, f.owner.ID, f.ola.ID, f.drop, store.NotifyAccessRequest, T)
	f.ask(t, f.owner.ID, f.kari.ID, f.other, store.NotifyAccessRequest, T)
	f.ask(t, f.kari.ID, f.owner.ID, f.drop, store.NotifyAccessAdded, T)
	f.ask(t, f.kari.ID, f.owner.ID, f.drop, store.NotifyAccessAdded, T)

	// Once it is read, a new one may be written.
	require.NoError(t, n.MarkRead(ctx, f.owner.ID, []string{first}, T.Add(time.Minute)))
	f.ask(t, f.owner.ID, f.kari.ID, f.drop, store.NotifyAccessRequest, T.Add(25*time.Hour))
}
