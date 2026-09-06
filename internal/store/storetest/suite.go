// Package storetest is the driver-agnostic conformance suite for store.Store.
package storetest

import (
	"context"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Opener returns a migrated, empty store. The suite closes it.
type Opener func(t *testing.T) store.Store

// T is a fixed instant with millisecond precision so it round-trips through every driver.
var T = time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)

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

func testSites(t *testing.T, open Opener)        { t.Skip("added in Task 10") }
func testSiteListing(t *testing.T, open Opener)  { t.Skip("added in Task 10") }
func testSiteClaims(t *testing.T, open Opener)   { t.Skip("added in Task 10") }
func testDeploys(t *testing.T, open Opener)      { t.Skip("added in Task 11") }
func testDeployClaims(t *testing.T, open Opener) { t.Skip("added in Task 11") }
func testTx(t *testing.T, open Opener)           { t.Skip("added in Task 11") }
