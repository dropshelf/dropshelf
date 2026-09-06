// Package storetest is the driver-agnostic conformance suite for store.Store.
package storetest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Opener returns a migrated, empty store. The suite closes it.
type Opener func(t *testing.T) store.Store

// T is a fixed instant with a non-zero millisecond component, so every round-trip assertion
// pins the fraction and a driver that stored whole seconds would fail the suite.
var T = time.Date(2026, 9, 5, 10, 0, 0, 123_000_000, time.UTC)

func newID() string { return ulid.Make().String() }

func user(email string) *store.User {
	return &store.User{ID: newID(), Email: email, Name: "N", CreatedAt: T, LastLoginAt: T}
}

// Run executes the whole suite against the driver.
func Run(t *testing.T, open Opener) {
	t.Run("Ping", func(t *testing.T) {
		s := open(t)
		defer s.Close()
		require.NoError(t, s.Ping(context.Background()))
	})
	t.Run("Users", func(t *testing.T) { testUsers(t, open) })
	t.Run("Identities", func(t *testing.T) { testIdentities(t, open) })
	t.Run("Sites", func(t *testing.T) { testSites(t, open) })
	t.Run("SiteListing", func(t *testing.T) { testSiteListing(t, open) })
	t.Run("SiteClaims", func(t *testing.T) { testSiteClaims(t, open) })
	t.Run("Deploys", func(t *testing.T) { testDeploys(t, open) })
	t.Run("DeployClaims", func(t *testing.T) { testDeployClaims(t, open) })
	t.Run("Tx", func(t *testing.T) { testTx(t, open) })
}

func testUsers(t *testing.T, open Opener) {
	s := open(t)
	defer s.Close()
	ctx := context.Background()
	u := user("a@example.com")
	require.NoError(t, s.Users().Create(ctx, u))

	got, err := s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, u.Email, got.Email)
	require.True(t, got.CreatedAt.Equal(T))
	require.Nil(t, got.DisabledAt)

	byEmail, err := s.Users().GetByEmail(ctx, "a@example.com")
	require.NoError(t, err)
	require.Equal(t, u.ID, byEmail.ID)

	dup := user("a@example.com")
	require.ErrorIs(t, s.Users().Create(ctx, dup), store.ErrConflict)

	_, err = s.Users().Get(ctx, "missing")
	require.ErrorIs(t, err, store.ErrNotFound)

	dis := T.Add(time.Hour)
	got.IsAdmin = true
	got.DisabledAt = &dis
	got.Name = "Renamed"
	require.NoError(t, s.Users().Update(ctx, got))
	again, err := s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.True(t, again.IsAdmin)
	require.Equal(t, "Renamed", again.Name)
	require.NotNil(t, again.DisabledAt)
	require.True(t, again.DisabledAt.Equal(dis))
}

func testIdentities(t *testing.T, open Opener) {
	s := open(t)
	defer s.Close()
	ctx := context.Background()
	u := user("i@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	id := &store.Identity{Subject: "https://issuer|abc", UserID: u.ID, CreatedAt: T, LastLoginAt: T}
	require.NoError(t, s.Identities().Create(ctx, id))
	got, err := s.Identities().Get(ctx, id.Subject)
	require.NoError(t, err)
	require.Equal(t, u.ID, got.UserID)
	later := T.Add(2 * time.Hour)
	require.NoError(t, s.Identities().Touch(ctx, id.Subject, later))
	got, _ = s.Identities().Get(ctx, id.Subject)
	require.True(t, got.LastLoginAt.Equal(later))
	_, err = s.Identities().Get(ctx, "nope")
	require.ErrorIs(t, err, store.ErrNotFound)
	require.ErrorIs(t, s.Identities().Create(ctx, id), store.ErrConflict)
}

func site(owner, slug string) *store.Site {
	days := 7
	exp := T.Add(7 * 24 * time.Hour)
	return &store.Site{ID: newID(), Slug: slug, OwnerID: owner, RetentionDays: &days, ExpiresAt: &exp, CreatedAt: T, UpdatedAt: T}
}

func testSites(t *testing.T, open Opener) {
	s := open(t)
	defer s.Close()
	ctx := context.Background()
	u := user("s@example.com")
	require.NoError(t, s.Users().Create(ctx, u))

	a := site(u.ID, "alpha")
	require.NoError(t, s.Sites().Create(ctx, a))
	require.ErrorIs(t, s.Sites().Create(ctx, site(u.ID, "alpha")), store.ErrConflict, "live slug is unique")

	got, err := s.Sites().GetBySlug(ctx, "alpha")
	require.NoError(t, err)
	require.Equal(t, a.ID, got.ID)
	require.Equal(t, 7, *got.RetentionDays)
	require.True(t, got.ExpiresAt.Equal(*a.ExpiresAt))
	require.Nil(t, got.CurrentDeployID)

	dep := "01DEPLOY"
	got.CurrentDeployID = &dep
	got.RetentionDays = nil
	got.ExpiresAt = nil
	got.UpdatedAt = T.Add(time.Minute)
	require.NoError(t, s.Sites().Update(ctx, got))
	got, _ = s.Sites().Get(ctx, a.ID)
	require.Equal(t, "01DEPLOY", *got.CurrentDeployID)
	require.Nil(t, got.RetentionDays, "pinned")
	require.Nil(t, got.ExpiresAt)

	n, err := s.Sites().CountLiveByOwner(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	require.NoError(t, s.Sites().SoftDelete(ctx, a.ID, store.ReasonDeleted, T.Add(time.Hour)))
	require.ErrorIs(t, s.Sites().SoftDelete(ctx, a.ID, store.ReasonDeleted, T.Add(time.Hour)), store.ErrNotFound, "second delete")
	_, err = s.Sites().GetBySlug(ctx, "alpha")
	require.ErrorIs(t, err, store.ErrNotFound, "deleted rows are invisible by slug")
	byID, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err, "but still readable by id")
	require.Equal(t, store.ReasonDeleted, byID.DeletedReason)
	require.NotNil(t, byID.DeletedAt)

	n, _ = s.Sites().CountLiveByOwner(ctx, u.ID)
	require.Equal(t, 0, n)
	require.NoError(t, s.Sites().Create(ctx, site(u.ID, "alpha")), "slug reusable after soft delete")

	require.NoError(t, s.Sites().HardDelete(ctx, a.ID))
	_, err = s.Sites().Get(ctx, a.ID)
	require.ErrorIs(t, err, store.ErrNotFound)
}

func testSiteListing(t *testing.T, open Opener) {
	s := open(t)
	defer s.Close()
	ctx := context.Background()
	u1, u2 := user("l1@example.com"), user("l2@example.com")
	require.NoError(t, s.Users().Create(ctx, u1))
	require.NoError(t, s.Users().Create(ctx, u2))
	for i := 0; i < 5; i++ {
		st := site(u1.ID, fmt.Sprintf("mine-%d", i))
		st.UpdatedAt = T.Add(time.Duration(i) * time.Minute)
		require.NoError(t, s.Sites().Create(ctx, st))
	}
	require.NoError(t, s.Sites().Create(ctx, site(u2.ID, "theirs")))
	gone := site(u1.ID, "gone")
	require.NoError(t, s.Sites().Create(ctx, gone))
	require.NoError(t, s.Sites().SoftDelete(ctx, gone.ID, store.ReasonDeleted, T))

	p1, err := s.Sites().ListByOwner(ctx, u1.ID, store.ListOptions{Limit: 2})
	require.NoError(t, err)
	require.Len(t, p1.Items, 2)
	require.Equal(t, "mine-4", p1.Items[0].Slug, "newest updated first")
	require.Equal(t, "mine-3", p1.Items[1].Slug)
	require.NotEmpty(t, p1.NextCursor)

	p2, err := s.Sites().ListByOwner(ctx, u1.ID, store.ListOptions{Limit: 2, Cursor: p1.NextCursor})
	require.NoError(t, err)
	require.Equal(t, []string{"mine-2", "mine-1"}, []string{p2.Items[0].Slug, p2.Items[1].Slug})

	p3, err := s.Sites().ListByOwner(ctx, u1.ID, store.ListOptions{Limit: 2, Cursor: p2.NextCursor})
	require.NoError(t, err)
	require.Len(t, p3.Items, 1)
	require.Equal(t, "mine-0", p3.Items[0].Slug)
	require.Empty(t, p3.NextCursor, "last page")

	all, err := s.Sites().ListAll(ctx, store.ListOptions{Limit: 100})
	require.NoError(t, err)
	require.Len(t, all.Items, 6, "deleted sites are excluded")

	q, err := s.Sites().ListAll(ctx, store.ListOptions{Limit: 100, Query: "THEIR"})
	require.NoError(t, err)
	require.Len(t, q.Items, 1)
	require.Equal(t, "theirs", q.Items[0].Slug)

	_, err = s.Sites().ListAll(ctx, store.ListOptions{Cursor: "not-base64!!"})
	require.Error(t, err, "bad cursor is an error, not a silent restart")
}

func testSiteClaims(t *testing.T, open Opener) {
	s := open(t)
	defer s.Close()
	ctx := context.Background()
	u := user("c@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	now := T
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	expired := site(u.ID, "expired")
	expired.ExpiresAt = &past
	alive := site(u.ID, "alive")
	alive.ExpiresAt = &future
	pinned := site(u.ID, "pinned")
	pinned.ExpiresAt, pinned.RetentionDays = nil, nil
	for _, st := range []*store.Site{expired, alive, pinned} {
		require.NoError(t, s.Sites().Create(ctx, st))
	}

	claimed, err := s.Sites().ClaimExpired(ctx, now, 10)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, "expired", claimed[0].Slug)
	require.Equal(t, store.ReasonExpired, claimed[0].DeletedReason)
	require.NotNil(t, claimed[0].DeletedAt)

	again, err := s.Sites().ClaimExpired(ctx, now, 10)
	require.NoError(t, err)
	require.Empty(t, again, "already claimed")

	lease := now.Add(5 * time.Minute)
	purge, err := s.Sites().ClaimForPurge(ctx, now, lease, 10)
	require.NoError(t, err)
	require.Len(t, purge, 1)
	require.Equal(t, expired.ID, purge[0].ID)
	require.True(t, purge[0].LeaseUntil.Equal(lease))

	blocked, err := s.Sites().ClaimForPurge(ctx, now.Add(time.Minute), now.Add(6*time.Minute), 10)
	require.NoError(t, err)
	require.Empty(t, blocked, "lease held by another worker")

	retaken, err := s.Sites().ClaimForPurge(ctx, lease.Add(time.Second), lease.Add(6*time.Minute), 10)
	require.NoError(t, err)
	require.Len(t, retaken, 1, "lapsed lease is retaken")
}

func testDeploys(t *testing.T, open Opener)      { t.Skip("added in Task 11") }
func testDeployClaims(t *testing.T, open Opener) { t.Skip("added in Task 11") }
func testTx(t *testing.T, open Opener)           { t.Skip("added in Task 11") }
