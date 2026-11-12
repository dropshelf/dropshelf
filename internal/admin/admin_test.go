package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/store"
)

var T = time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)

// storeDrivers is the one driver every test in this file runs on. It stays a table so a second
// driver, if there is ever one, is one more row rather than a rewrite of every test.
var storeDrivers = []struct {
	name string
	open func(*testing.T) store.Store
}{
	{"postgres", lifecycletest.Postgres},
}

func eachDriver(t *testing.T, fn func(t *testing.T, e *env)) {
	for _, drv := range storeDrivers {
		t.Run(drv.name, func(t *testing.T) { fn(t, newEnv(t, drv.open(t))) })
	}
}

// lockedBuffer is the log both services of the concurrent test write to.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type env struct {
	svc *Service
	db  store.Store
	log lockedBuffer
}

func newEnv(t *testing.T, db store.Store) *env {
	t.Helper()
	ctx := context.Background()
	for _, u := range []*store.User{
		{ID: "ADMIN", Email: "admin@example.com", IsAdmin: true, CreatedAt: T, LastLoginAt: T},
		{ID: "ADMIN2", Email: "admin2@example.com", IsAdmin: true, CreatedAt: T, LastLoginAt: T},
		{ID: "ALICE", Email: "alice@example.com", CreatedAt: T, LastLoginAt: T},
		{ID: "BOB", Email: "bob@example.com", CreatedAt: T, LastLoginAt: T},
	} {
		require.NoError(t, db.Users().Create(ctx, u))
	}
	objects, err := fs.New(t.TempDir())
	require.NoError(t, err)
	e := &env{db: db}
	dep := &deploy.Service{Store: db, Blob: objects, AllowPrivate: true, Now: func() time.Time { return T }, Log: slog.New(slog.NewTextHandler(&e.log, nil))}
	dep.Init()
	e.svc = &Service{Store: db, Deploys: dep, Log: slog.New(slog.NewJSONHandler(&e.log, nil)), Now: func() time.Time { return T }}
	return e
}

func (e *env) events(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(e.log.String(), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == "event" {
			out = append(out, rec)
		}
	}
	return out
}

func (e *env) names(t *testing.T) []string {
	t.Helper()
	names := []string{}
	for _, ev := range e.events(t) {
		name := ev["event"].(string)
		// A drop's events name the drop and carry its type (design 2026-10-02 section 4.8).
		if strings.HasPrefix(name, "drop.") {
			require.Equal(t, "drop", ev["target_kind"], name)
			details, _ := ev["details"].(map[string]any)
			require.Equal(t, store.TypeSite, details["type"], name)
		}
		names = append(names, name)
	}
	return names
}

func (e *env) drop(t *testing.T, owner, slug string) *store.Drop {
	t.Helper()
	s := &store.Drop{Type: store.TypeSite, ID: "S-" + slug, Slug: slug, OwnerID: owner, CreatedAt: T, UpdatedAt: T}
	require.NoError(t, e.db.Drops().Create(context.Background(), s))
	return s
}

var operator = Actor{Kind: obs.ActorOperator, Source: obs.SourceCLI, Host: "dropshelf-0"}
var adminWeb = Actor{Kind: obs.ActorUser, UserID: "ADMIN", Source: obs.SourceWeb, RequestID: "r1"}

func TestDisableAndEnableEmitAndInvalidate(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		var changed []string
		e.svc.OnUserChange = func(id string) { changed = append(changed, id) }
		u, err := e.svc.DisableUser(context.Background(), adminWeb, "BOB")
		require.NoError(t, err)
		require.NotNil(t, u.DisabledAt)
		require.Equal(t, []string{"BOB"}, changed)
		got, err := e.db.Users().Get(context.Background(), "BOB")
		require.NoError(t, err)
		require.NotNil(t, got.SessionsValidAfter, "a disable signs the member out of every session and drop")
		ev := e.events(t)
		require.Len(t, ev, 1)
		require.Equal(t, "user.disable", ev[0]["event"])
		require.Equal(t, "ADMIN", ev[0]["actor"])
		require.Equal(t, "r1", ev[0]["request_id"])

		e.svc.OnUserChange = nil // the toolbox
		u, err = e.svc.EnableUser(context.Background(), operator, "BOB")
		require.NoError(t, err)
		require.Nil(t, u.DisabledAt)
		ev = e.events(t)
		require.Equal(t, "user.enable", ev[1]["event"])
		require.Equal(t, "operator", ev[1]["actor_kind"])
		require.Equal(t, "cli", ev[1]["source"])
		require.Equal(t, map[string]any{"email": "bob@example.com", "host": "dropshelf-0"}, ev[1]["details"])
	})
}

// A request that asks for the state the user is already in still tells the session cache, as the API
// always has, but it changed nothing and so it is not an event.
func TestARepeatIsInvalidatedButIsNotAnEvent(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		var changed []string
		e.svc.OnUserChange = func(id string) { changed = append(changed, id) }
		_, err := e.svc.DisableUser(ctx, adminWeb, "BOB")
		require.NoError(t, err)
		u, err := e.svc.DisableUser(ctx, adminWeb, "BOB")
		require.NoError(t, err)
		require.NotNil(t, u.DisabledAt)
		u, err = e.svc.EnableUser(ctx, adminWeb, "ALICE")
		require.NoError(t, err)
		require.Nil(t, u.DisabledAt)
		require.Equal(t, []string{"BOB", "BOB", "ALICE"}, changed)
		require.Equal(t, []string{"user.disable"}, e.names(t))

		_, err = e.svc.DisableUser(ctx, adminWeb, "NOBODY")
		require.ErrorIs(t, err, store.ErrNotFound)
		_, err = e.svc.EnableUser(ctx, adminWeb, "NOBODY")
		require.ErrorIs(t, err, store.ErrNotFound)
		require.Len(t, changed, 3, "a user that does not exist is not invalidated")
	})
}

func TestTheLastEnabledAdminCannotBeDisabled(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		_, err := e.svc.DisableUser(ctx, operator, "ADMIN2")
		require.NoError(t, err, "there is another enabled admin")
		_, err = e.svc.DisableUser(ctx, operator, "ADMIN")
		require.ErrorIs(t, err, ErrLastAdmin)
		u, err := e.db.Users().Get(ctx, "ADMIN")
		require.NoError(t, err)
		require.Nil(t, u.DisabledAt, "a refusal writes nothing")
		require.Len(t, e.events(t), 1, "a refusal is not an event")
	})
}

// An admin disabling themselves is refused whether or not another admin is enabled, with an error of
// its own, because the API answers it with a message of its own.
func TestAnAdminCannotDisableThemselves(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		var changed []string
		e.svc.OnUserChange = func(id string) { changed = append(changed, id) }
		_, err := e.svc.DisableUser(ctx, adminWeb, "ADMIN")
		require.ErrorIs(t, err, ErrSelfDisable, "another admin is enabled, and it is still refused")
		_, err = e.svc.DisableUser(ctx, operator, "ADMIN2")
		require.NoError(t, err)
		_, err = e.svc.DisableUser(ctx, adminWeb, "ADMIN")
		require.ErrorIs(t, err, ErrSelfDisable)
		u, err := e.db.Users().Get(ctx, "ADMIN")
		require.NoError(t, err)
		require.Nil(t, u.DisabledAt)
		require.Equal(t, []string{"ADMIN2"}, changed, "a refusal is not invalidated")
		require.Equal(t, []string{"user.disable"}, e.names(t))

		// The rule is about the caller, so an admin disabling another admin is not caught by it.
		_, err = e.svc.EnableUser(ctx, operator, "ADMIN2")
		require.NoError(t, err)
		_, err = e.svc.DisableUser(ctx, adminWeb, "ADMIN2")
		require.NoError(t, err)
	})
}

// Two admins disabling each other at once must not both succeed. Each disable counts the other as
// still enabled unless the counts are serialised: the first one is held after its count inside its
// transaction while the second runs, and on a head without the lock the second commits inside that
// gap and both accounts end up disabled. With the lock the second waits, the first commits, and the
// second's count then sees nobody left.
func TestTwoAdminsDisablingEachOtherLeaveOneEnabled(t *testing.T) {
	db := lifecycletest.Postgres(t)
	e := newEnv(t, db)
	ctx := context.Background()
	other := &Service{Store: db, Deploys: e.svc.Deploys, Log: e.svc.Log, Now: e.svc.Now}

	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var orderErr, secondErr error
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		_, secondErr = other.DisableUser(ctx, operator, "ADMIN2")
	}()

	e.svc.Store = lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true, AfterUserList: lifecycletest.Once(func() { gap.Reach() })})
	_, firstErr := e.svc.DisableUser(ctx, operator, "ADMIN")
	<-secondDone

	require.True(t, gap.Reached(),
		"the first disable has to have counted the admins inside its transaction; if a fix replaced the count, move this hook to the call it makes instead")
	require.NoError(t, orderErr, "the second disable must not begin before the first has counted")
	succeeded := 0
	for _, err := range []error{firstErr, secondErr} {
		if err == nil {
			succeeded++
			continue
		}
		require.ErrorIs(t, err, ErrLastAdmin, "a disable that failed for any other reason says nothing about the rule")
	}
	users, err := db.Users().List(ctx)
	require.NoError(t, err)
	enabled := 0
	for _, u := range users {
		if u.IsAdmin && u.DisabledAt == nil {
			enabled++
		}
	}
	require.Equal(t, 1, succeeded, "exactly one of the two disables may succeed")
	require.Equal(t, 1, enabled, "and one admin is left enabled")
	require.Len(t, e.events(t), 1, "the refused disable is not an event")
}

func TestTransferAndForceDelete(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		var changed []string
		e.svc.Deploys.OnChange = func(slug string) { changed = append(changed, slug) }
		e.drop(t, "ALICE", "one")
		e.drop(t, "ALICE", "two")
		s, err := e.svc.TransferDrop(ctx, adminWeb, "one", "BOB")
		require.NoError(t, err)
		require.Equal(t, "BOB", s.OwnerID)
		_, err = e.svc.TransferDrop(ctx, adminWeb, "one", "NOBODY")
		require.ErrorIs(t, err, store.ErrNotFound, "the new owner must exist")

		moved, err := e.svc.TransferAll(ctx, operator, "ALICE", "BOB")
		require.NoError(t, err)
		require.Equal(t, []string{"two"}, moved)
		two, err := e.db.Drops().GetBySlug(ctx, "two")
		require.NoError(t, err)
		require.Equal(t, "BOB", two.OwnerID)

		require.NoError(t, e.svc.ForceDelete(ctx, operator, "two"))
		_, err = e.db.Drops().GetBySlug(ctx, "two")
		require.ErrorIs(t, err, store.ErrNotFound)
		require.ErrorIs(t, e.svc.ForceDelete(ctx, operator, "two"), store.ErrNotFound)
		require.Equal(t, []string{"one", "two", "two"}, changed, "the drop host is told after every transfer and the delete")

		require.Equal(t, []string{"drop.transfer", "drop.transfer", "admin.force_delete"}, e.names(t))
		ev := e.events(t)
		require.Equal(t, map[string]any{"type": "site", "from": "ALICE", "to": "BOB"}, ev[0]["details"])
		require.Equal(t, map[string]any{"type": "site", "owner": "BOB", "host": "dropshelf-0"}, ev[2]["details"])
	})
}

// TransferAll pages from the start after every page, because each transfer takes the drop out of the
// listing it came from. So it has to move more than one page, and a transfer to the owner it came
// from would never empty that listing: it is refused before anything moves.
func TestTransferAllMovesEveryPageAndRefusesItsOwnOwner(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		const n = transferPage + 3
		for i := range n {
			e.drop(t, "ALICE", "drop-"+string(rune('a'+i/26))+string(rune('a'+i%26)))
		}
		_, err := e.svc.TransferAll(ctx, operator, "ALICE", "ALICE")
		require.ErrorIs(t, err, ErrSameOwner)
		_, err = e.svc.TransferAll(ctx, operator, "ALICE", "NOBODY")
		require.ErrorIs(t, err, store.ErrNotFound)
		require.Empty(t, e.events(t), "a refusal moves nothing")

		moved, err := e.svc.TransferAll(ctx, operator, "ALICE", "BOB")
		require.NoError(t, err)
		require.Len(t, moved, n)
		left, err := e.db.Drops().CountLiveByOwner(ctx, "ALICE")
		require.NoError(t, err)
		require.Zero(t, left)
		require.Len(t, e.events(t), n, "one event per drop")
	})
}

func TestForceDeleteRefusesAPendingDeploy(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		s := e.drop(t, "ALICE", "busy")
		lease := T.Add(time.Minute)
		require.NoError(t, e.db.Deploys().Create(ctx, &store.Deploy{ID: "D-busy", DropID: s.ID, Status: store.DeployPending,
			Source: "api", CreatedBy: "ALICE", CreatedAt: T, LeaseUntil: &lease}))
		require.ErrorIs(t, e.svc.ForceDelete(ctx, adminWeb, "busy"), deploy.ErrPending)
		require.Empty(t, e.events(t))
	})
}

func TestPublishRetentionVisibilityAndRevoke(t *testing.T) {
	eachDriver(t, func(t *testing.T, e *env) {
		ctx := context.Background()
		var changed []string
		e.svc.Deploys.OnChange = func(slug string) { changed = append(changed, slug) }
		s := e.drop(t, "ALICE", "docs")
		draft := &store.Deploy{ID: "D-draft", DropID: s.ID, Status: store.DeployReady, Source: "api", CreatedBy: "ALICE", CreatedAt: T, TotalBytes: 10}
		require.NoError(t, e.db.Deploys().Create(ctx, draft))
		// A limit of one byte would refuse this publish for the owner; the service acts as an admin,
		// whose publishes are exempt as their uploads are.
		e.svc.Deploys.MaxLiveBytesPerUser = 1

		_, err := e.svc.Publish(ctx, operator, "docs", 99, false)
		require.ErrorIs(t, err, store.ErrNotFound)
		d, err := e.svc.Publish(ctx, operator, "docs", draft.Version, false)
		require.NoError(t, err)
		require.Equal(t, "D-draft", d.ID)
		live, err := e.db.Drops().GetBySlug(ctx, "docs")
		require.NoError(t, err)
		require.Equal(t, "D-draft", *live.CurrentDeployID)

		days := 30
		require.NoError(t, e.svc.SetRetention(ctx, operator, "docs", retention.Policy{Days: &days}))
		require.NoError(t, e.svc.SetRetention(ctx, adminWeb, "docs", retention.Policy{}))
		live, err = e.db.Drops().GetBySlug(ctx, "docs")
		require.NoError(t, err)
		require.Nil(t, live.RetentionDays, "forever")
		require.Nil(t, live.ExpiresAt)

		require.ErrorIs(t, e.svc.SetVisibility(ctx, operator, "docs", "secret"), deploy.ErrInvalidVisibility)
		require.NoError(t, e.svc.SetVisibility(ctx, operator, "docs", store.VisibilityRestricted))
		live, err = e.db.Drops().GetBySlug(ctx, "docs")
		require.NoError(t, err)
		require.Equal(t, store.VisibilityRestricted, live.Visibility)
		require.ErrorIs(t, e.svc.SetVisibility(ctx, operator, "gone", store.VisibilityPublic), store.ErrNotFound)

		require.NoError(t, e.db.Tokens().Create(ctx, &store.Token{ID: "TOK", UserID: "BOB", Name: "laptop", TokenHash: strings.Repeat("a", 64),
			Prefix: "aaaaaaaa", ExpiresAt: T.Add(time.Hour), CreatedAt: T}))
		require.NoError(t, e.svc.RevokeToken(ctx, operator, "TOK"))
		require.ErrorIs(t, e.svc.RevokeToken(ctx, operator, "TOK"), store.ErrNotFound)

		require.Equal(t, []string{"docs", "docs", "docs", "docs"}, changed)
		require.Equal(t, []string{"drop.publish", "drop.retention", "drop.retention", "drop.visibility", "token.revoke"}, e.names(t))
		ev := e.events(t)
		require.Equal(t, map[string]any{"type": "site", "deploy": "D-draft", "version": float64(draft.Version), "host": "dropshelf-0"}, ev[0]["details"])
		require.Equal(t, map[string]any{"type": "site", "from": "forever", "to": "30d", "host": "dropshelf-0"}, ev[1]["details"])
		require.Equal(t, map[string]any{"type": "site", "from": "30d", "to": "forever"}, ev[2]["details"])
		require.Equal(t, map[string]any{"type": "site", "from": "public", "to": "restricted", "host": "dropshelf-0"}, ev[3]["details"])
		require.Equal(t, "token", ev[4]["target_kind"])
		require.Equal(t, "TOK", ev[4]["target"])
	})
}

// A Service built without a logger still makes its write and still writes the event line, to the
// default logger, rather than panicking after the write has committed.
func TestAServiceWithoutALoggerDoesNotPanic(t *testing.T) {
	e := newEnv(t, lifecycletest.Postgres(t))
	ctx := context.Background()
	require.NoError(t, e.db.Tokens().Create(ctx, &store.Token{ID: "T1", UserID: "BOB", Name: "ci", TokenHash: "h", Prefix: "abcdefgh",
		ExpiresAt: T.Add(time.Hour), CreatedAt: T}))
	e.svc.Log = nil
	require.NotPanics(t, func() { require.NoError(t, e.svc.RevokeToken(ctx, operator, "T1")) })
	left, err := e.db.Tokens().ListAll(ctx)
	require.NoError(t, err)
	require.Empty(t, left)
}
