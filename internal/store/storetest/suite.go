// Package storetest is the driver-agnostic conformance suite for store.Store.
package storetest

import (
	"context"
	"encoding/base64"
	"errors"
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

// openStore opens the driver for one test and closes it when that test ends. Close is asserted
// rather than discarded: this suite is the contract both drivers are held to, and a Close that
// reports a failure is a driver failing it. t.Errorf rather than require.NoError because a cleanup
// that calls FailNow would abandon the cleanups queued behind it.
func openStore(t *testing.T, open Opener) store.Store {
	t.Helper()
	s := open(t)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("closing the store: %v", err)
		}
	})
	return s
}

func user(email string) *store.User {
	return &store.User{ID: newID(), Email: email, Name: "N", CreatedAt: T, LastLoginAt: T}
}

// Run executes the whole suite against the driver.
func Run(t *testing.T, open Opener) {
	t.Run("Ping", func(t *testing.T) {
		s := openStore(t, open)
		require.NoError(t, s.Ping(context.Background()))
	})
	t.Run("Users", func(t *testing.T) { testUsers(t, open) })
	t.Run("UserEmailCanonical", func(t *testing.T) { testUserEmailCanonical(t, open) })
	t.Run("UserFieldWrites", func(t *testing.T) { testUserFieldWrites(t, open) })
	t.Run("Identities", func(t *testing.T) { testIdentities(t, open) })
	t.Run("Sites", func(t *testing.T) { testSites(t, open) })
	t.Run("SiteFieldWrites", func(t *testing.T) { testSiteFieldWrites(t, open) })
	t.Run("SiteVisibilityAndRename", func(t *testing.T) { testSiteVisibilityAndRename(t, open) })
	t.Run("SitePublishAndUnpublishedDelete", func(t *testing.T) { testSitePublishAndUnpublishedDelete(t, open) })
	t.Run("SiteOwnerLock", func(t *testing.T) { testSiteOwnerLock(t, open) })
	t.Run("SiteSlugIncludingDeleted", func(t *testing.T) { testSiteSlugIncludingDeleted(t, open) })
	t.Run("SiteListing", func(t *testing.T) { testSiteListing(t, open) })
	t.Run("SiteVisibleTo", func(t *testing.T) { testSiteVisibleTo(t, open) })
	t.Run("SiteClaims", func(t *testing.T) { testSiteClaims(t, open) })
	t.Run("Deploys", func(t *testing.T) { testDeploys(t, open) })
	t.Run("DeployVersions", func(t *testing.T) { testDeployVersions(t, open) })
	t.Run("DeployTransition", func(t *testing.T) { testDeployTransition(t, open) })
	t.Run("DeployTransitionUnleased", func(t *testing.T) { testDeployTransitionUnleased(t, open) })
	t.Run("DeployClaims", func(t *testing.T) { testDeployClaims(t, open) })
	t.Run("KeptVersions", func(t *testing.T) { testKeptVersions(t, open) })
	t.Run("Tx", func(t *testing.T) { testTx(t, open) })
	t.Run("Savepoint", func(t *testing.T) { testSavepoint(t, open) })
	t.Run("Tokens", func(t *testing.T) { testTokens(t, open) })
	t.Run("Grants", func(t *testing.T) { testGrants(t, open) })
	t.Run("Social", func(t *testing.T) { testSocial(t, open) })
}

func testUsers(t *testing.T, open Opener) {
	s := openStore(t, open)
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

	// Case-insensitive uniqueness is the store's own contract rather than the caller's discipline.
	// The auth layer canonicalises every address it looks up or stores, so it is correct today, but a
	// byte-exact column would let any future non-auth writer put one address in the table twice, and
	// then a new subject presenting A@example.com could open an enabled account beside a disabled
	// a@example.com. The store is where that has to be closed; testUserEmailCanonical below covers the
	// addresses the SQL index alone could not.
	variant := user("A@Example.com")
	require.ErrorIs(t, s.Users().Create(ctx, variant), store.ErrConflict, "a case variant is the same address")
	_, err = s.Users().Get(ctx, variant.ID)
	require.ErrorIs(t, err, store.ErrNotFound, "and the refused row was not written")

	// GetByEmail matches case-insensitively, so a caller that did not canonicalise still finds the
	// one row rather than being told the address is free.
	byVariant, err := s.Users().GetByEmail(ctx, "A@EXAMPLE.COM")
	require.NoError(t, err)
	require.Equal(t, u.ID, byVariant.ID)
	require.Equal(t, "a@example.com", byVariant.Email, "the row holds the canonical address")
	_, err = s.Users().GetByEmail(ctx, "a@example.co")
	require.ErrorIs(t, err, store.ErrNotFound, "and it is still an exact match apart from case")

	_, err = s.Users().Get(ctx, "missing")
	require.ErrorIs(t, err, store.ErrNotFound)

	dis := T.Add(time.Hour)
	got.IsAdmin = true
	got.Name = "Renamed"
	require.NoError(t, s.Users().UpdateProfile(ctx, got))
	require.NoError(t, s.Users().SetDisabled(ctx, u.ID, &dis))
	again, err := s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.True(t, again.IsAdmin)
	require.Equal(t, "Renamed", again.Name)
	require.NotNil(t, again.DisabledAt)
	require.True(t, again.DisabledAt.Equal(dis))
}

// testUserEmailCanonical pins case-insensitive email uniqueness for an address a unique index on
// lower(email) cannot carry on its own. SQLite's lower() folds ASCII only and Postgres's follows the
// cluster's locale, so an index-only guarantee holds for a@ and A@ and quietly lapses for ä@ and Ä@:
// both could exist, and a lookup for either would miss the other. That is exactly the future-writer
// gap the index was added to close, so the store folds in Go instead, through
// store.CanonicalEmail, on every write and on every lookup argument. The assertions below are
// therefore identical for both drivers, and none of them depends on which SQL lower() is underneath.
func testUserEmailCanonical(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()

	// Creation stores the canonical address rather than the form the caller passed, which is what
	// makes every later comparison a comparison of canonical forms.
	u := user("Ä@Example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	got, err := s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, "ä@example.com", got.Email, "the row holds the canonical address, not the caller's form")

	// Creation refuses every variant of it. Surrounding space is not a new address either.
	for _, variant := range []string{"ä@example.com", "Ä@EXAMPLE.COM", "ä@Example.com", "  ä@example.com  "} {
		dup := user(variant)
		require.ErrorIs(t, s.Users().Create(ctx, dup), store.ErrConflict, "%q is the same address", variant)
		_, err := s.Users().Get(ctx, dup.ID)
		require.ErrorIs(t, err, store.ErrNotFound, "and the refused row was not written")
	}

	// Lookup finds the one row through every variant, so a caller that did not canonicalise is told
	// the address is taken rather than free.
	for _, variant := range []string{"Ä@Example.com", "ä@example.com", "Ä@EXAMPLE.COM", "  ä@EXAMPLE.com  "} {
		found, err := s.Users().GetByEmail(ctx, variant)
		require.NoError(t, err, "%q must find the row that holds the address", variant)
		require.Equal(t, u.ID, found.ID)
	}
	_, err = s.Users().GetByEmail(ctx, "a@example.com")
	require.ErrorIs(t, err, store.ErrNotFound, "folding case is not folding the letter itself")

	// A profile update goes through the same fold: a move onto a variant of a taken address is a
	// conflict, and the refused write leaves the row alone.
	other := user("ö@example.com")
	require.NoError(t, s.Users().Create(ctx, other))
	other.Email = "Ä@Example.com"
	require.ErrorIs(t, s.Users().UpdateProfile(ctx, other), store.ErrConflict, "a non-ASCII case variant is taken here too")
	unmoved, err := s.Users().Get(ctx, other.ID)
	require.NoError(t, err)
	require.Equal(t, "ö@example.com", unmoved.Email, "and the refused write left the row alone")

	// A move onto a free address canonicalises as a create does, so the moved row is still findable
	// through any variant rather than only through the bytes the caller happened to write.
	other.Email = "Ü@Example.COM"
	require.NoError(t, s.Users().UpdateProfile(ctx, other))
	moved, err := s.Users().Get(ctx, other.ID)
	require.NoError(t, err)
	require.Equal(t, "ü@example.com", moved.Email, "the move stored the canonical address")
	byVariant, err := s.Users().GetByEmail(ctx, "ü@EXAMPLE.com")
	require.NoError(t, err)
	require.Equal(t, other.ID, byVariant.ID)
	_, err = s.Users().GetByEmail(ctx, "ö@example.com")
	require.ErrorIs(t, err, store.ErrNotFound, "and the address it moved off is free again")

	// U+0130 (İ) pins the same rule for a character outside the Latin-1 range the cases above use.
	// Go's simple case mapping folds it to a bare "i", which is also what Postgres's lower() gives
	// under a UTF-8 locale and is not what SQLite's gives, since SQLite leaves it untouched. Folding
	// in Go is what makes both drivers store and find the same string for it, so an address a
	// provider spelled this way lands on one account rather than two.
	dotted := user("İ@example.com")
	require.NoError(t, s.Users().Create(ctx, dotted))
	stored, err := s.Users().Get(ctx, dotted.ID)
	require.NoError(t, err)
	require.Equal(t, "i@example.com", stored.Email)
	for _, variant := range []string{"İ@example.com", "i@example.com", "İ@EXAMPLE.COM", "I@example.com"} {
		found, err := s.Users().GetByEmail(ctx, variant)
		require.NoError(t, err, "%q must find the row that holds the address", variant)
		require.Equal(t, dotted.ID, found.ID)
	}
	require.ErrorIs(t, s.Users().Create(ctx, user("İ@Example.com")), store.ErrConflict, "and it is one address, not two")
}

// testUserFieldWrites pins the split between the two writers on a user row. A login owns the profile
// columns and an admin owns disabled_at, and each one reads the row before it writes, so a whole-row
// write from either would carry the other's stale value back to the database. The invariants below are
// what makes the interleaving harmless, so they are asserted here rather than in one caller's package:
// under Postgres READ COMMITTED neither read takes a row lock, and SQLite only escapes the same race
// because BEGIN IMMEDIATE serialises its writers.
func testUserFieldWrites(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()

	// UpdateProfile writes the profile columns and leaves disabled_at alone, even when the user value
	// it is handed says the account is enabled. This is the login write arriving after a disable.
	u := user("login@example.com")
	u.Picture = "https://example.com/a.png"
	require.NoError(t, s.Users().Create(ctx, u))
	dis := T.Add(time.Hour)
	require.NoError(t, s.Users().SetDisabled(ctx, u.ID, &dis))

	stale, err := s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	stale.DisabledAt = nil // the value a login read before the disable committed
	stale.Email, stale.Name, stale.Picture = "moved@example.com", "New Name", "https://example.com/b.png"
	stale.IsAdmin = true
	stale.LastLoginAt = T.Add(2 * time.Hour)
	require.NoError(t, s.Users().UpdateProfile(ctx, stale))

	got, err := s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.NotNil(t, got.DisabledAt, "UpdateProfile must not re-enable a disabled account")
	require.True(t, got.DisabledAt.Equal(dis))
	require.Equal(t, "moved@example.com", got.Email)
	require.Equal(t, "New Name", got.Name)
	require.Equal(t, "https://example.com/b.png", got.Picture)
	require.True(t, got.IsAdmin)
	require.True(t, got.LastLoginAt.Equal(T.Add(2*time.Hour)))
	require.True(t, got.CreatedAt.Equal(T))

	// SetDisabled writes disabled_at and leaves the profile columns as the login left them. This is
	// the admin write arriving after a login has already recomputed is_admin and the email.
	require.NoError(t, s.Users().SetDisabled(ctx, u.ID, nil))
	got, err = s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Nil(t, got.DisabledAt, "a nil at must re-enable")
	require.Equal(t, "moved@example.com", got.Email)
	require.True(t, got.IsAdmin)
	require.True(t, got.LastLoginAt.Equal(T.Add(2*time.Hour)))

	again := T.Add(3 * time.Hour)
	require.NoError(t, s.Users().SetDisabled(ctx, u.ID, &again))
	got, err = s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.NotNil(t, got.DisabledAt)
	require.True(t, got.DisabledAt.Equal(again))
	require.Equal(t, "moved@example.com", got.Email)
	require.Equal(t, "New Name", got.Name)
	require.Equal(t, "https://example.com/b.png", got.Picture)
	require.True(t, got.IsAdmin, "SetDisabled must not overwrite a recomputed admin flag")
	require.True(t, got.LastLoginAt.Equal(T.Add(2*time.Hour)), "SetDisabled must not overwrite last_login_at")
	require.True(t, got.CreatedAt.Equal(T))

	// A missing row is ErrNotFound from either method, and a taken email is still a conflict.
	require.ErrorIs(t, s.Users().SetDisabled(ctx, "missing", &again), store.ErrNotFound)
	require.ErrorIs(t, s.Users().SetDisabled(ctx, "missing", nil), store.ErrNotFound)
	ghost := user("ghost@example.com")
	require.ErrorIs(t, s.Users().UpdateProfile(ctx, ghost), store.ErrNotFound)
	other := user("other@example.com")
	require.NoError(t, s.Users().Create(ctx, other))
	other.Email = "moved@example.com"
	require.ErrorIs(t, s.Users().UpdateProfile(ctx, other), store.ErrConflict)
	other.Email = "MOVED@Example.com"
	require.ErrorIs(t, s.Users().UpdateProfile(ctx, other), store.ErrConflict, "a case variant is the same address here too")
	unmoved, err := s.Users().Get(ctx, other.ID)
	require.NoError(t, err)
	require.Equal(t, "other@example.com", unmoved.Email, "and the refused write left the row alone")

	// The member's own columns. Nothing above has written them, so they start empty, which is what
	// makes the clear further down distinguishable from never having had an avatar at all.
	before, err := s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, "", before.Bio)
	require.Nil(t, before.AvatarHash)
	require.Equal(t, "", before.AvatarType)

	// SetProfile owns bio. Every other column on the row, the two avatar ones included, is as the
	// login and the admin left it.
	require.NoError(t, s.Users().SetProfile(ctx, u.ID, "I make dashboards."))
	got, err = s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, "I make dashboards.", got.Bio)
	require.Nil(t, got.AvatarHash, "SetProfile must not touch the avatar")
	require.Equal(t, "", got.AvatarType)
	require.Equal(t, "moved@example.com", got.Email)
	require.Equal(t, "New Name", got.Name)
	require.Equal(t, "https://example.com/b.png", got.Picture)
	require.True(t, got.IsAdmin, "SetProfile must not overwrite a recomputed admin flag")
	require.NotNil(t, got.DisabledAt, "SetProfile must not re-enable a disabled account")
	require.True(t, got.DisabledAt.Equal(again))
	require.True(t, got.LastLoginAt.Equal(T.Add(2*time.Hour)))

	// SetAvatar owns avatar_hash and avatar_type, and only those two.
	hash := "abc123"
	require.NoError(t, s.Users().SetAvatar(ctx, u.ID, &hash, "image/png"))
	got, err = s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.NotNil(t, got.AvatarHash)
	require.Equal(t, "abc123", *got.AvatarHash)
	require.Equal(t, "image/png", got.AvatarType)
	require.Equal(t, "I make dashboards.", got.Bio, "SetAvatar must not touch the bio")
	require.Equal(t, "moved@example.com", got.Email)
	require.Equal(t, "New Name", got.Name)
	require.Equal(t, "https://example.com/b.png", got.Picture, "the provider's picture is not the avatar's to overwrite")
	require.True(t, got.IsAdmin)
	require.NotNil(t, got.DisabledAt, "SetAvatar must not re-enable a disabled account")
	require.True(t, got.DisabledAt.Equal(again))
	require.True(t, got.LastLoginAt.Equal(T.Add(2*time.Hour)))

	// A second bio edit, this time with an avatar in place. Without it SetProfile would only ever be
	// asserted against empty avatar columns, and a SET list that also blanked them would pass.
	require.NoError(t, s.Users().SetProfile(ctx, u.ID, "I make dashboards and maps."))
	got, err = s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, "I make dashboards and maps.", got.Bio)
	require.NotNil(t, got.AvatarHash, "SetProfile must not clear an avatar that is there")
	require.Equal(t, "abc123", *got.AvatarHash)
	require.Equal(t, "image/png", got.AvatarType, "nor the type that goes with it")
	require.NotNil(t, got.DisabledAt, "SetProfile must not re-enable a disabled account")
	require.True(t, got.DisabledAt.Equal(again))

	// A sign-in in between leaves both alone. The value the login hands over is a user it built from
	// the identity provider, which knows nothing of these three columns, so they are zero on it: a
	// whole-row write would erase a person's bio and avatar on every sign in, and this is what says
	// UpdateProfile does not list them.
	fromLogin, err := s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	fromLogin.Name = "Renamed by login"
	fromLogin.Bio, fromLogin.AvatarHash, fromLogin.AvatarType = "", nil, ""
	require.NoError(t, s.Users().UpdateProfile(ctx, fromLogin))
	got, err = s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, "Renamed by login", got.Name)
	require.Equal(t, "I make dashboards and maps.", got.Bio, "a sign in must not erase the bio")
	require.NotNil(t, got.AvatarHash, "a sign in must not erase the avatar")
	require.Equal(t, "abc123", *got.AvatarHash)
	require.Equal(t, "image/png", got.AvatarType)

	// A nil hash clears both avatar columns. The type goes with the hash, because a type left behind
	// would describe an object that is no longer there.
	require.NoError(t, s.Users().SetAvatar(ctx, u.ID, nil, ""))
	got, err = s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Nil(t, got.AvatarHash, "cleared")
	require.Equal(t, "", got.AvatarType, "and the type is cleared with it")
	require.Equal(t, "I make dashboards and maps.", got.Bio, "the bio is not the avatar's to clear")
	require.Equal(t, "Renamed by login", got.Name)
	require.Equal(t, "https://example.com/b.png", got.Picture)
	require.True(t, got.IsAdmin)
	require.NotNil(t, got.DisabledAt, "clearing an avatar must not re-enable a disabled account")
	require.True(t, got.DisabledAt.Equal(again))

	// The store keeps the promise its interface makes rather than trusting the caller to: a content
	// type handed over with a nil hash is ignored, so a careless caller cannot leave a type behind
	// describing an object that was just removed.
	require.NoError(t, s.Users().SetAvatar(ctx, u.ID, &hash, "image/png"))
	require.NoError(t, s.Users().SetAvatar(ctx, u.ID, nil, "image/png"))
	got, err = s.Users().Get(ctx, u.ID)
	require.NoError(t, err)
	require.Nil(t, got.AvatarHash)
	require.Equal(t, "", got.AvatarType, "a type passed with a nil hash is not stored")

	// Create carries all three, so a row seeded with a profile on it reads back whole. Without this
	// the insert could drop them and every assertion above would still pass on the default.
	seeded := user("seeded@example.com")
	seededHash := "def456"
	seeded.Bio, seeded.AvatarHash, seeded.AvatarType = "Seeded.", &seededHash, "image/webp"
	require.NoError(t, s.Users().Create(ctx, seeded))
	got, err = s.Users().Get(ctx, seeded.ID)
	require.NoError(t, err)
	require.Equal(t, "Seeded.", got.Bio)
	require.NotNil(t, got.AvatarHash)
	require.Equal(t, "def456", *got.AvatarHash)
	require.Equal(t, "image/webp", got.AvatarType)

	// A missing row is ErrNotFound from either writer rather than a silent no-op, clearing included.
	require.ErrorIs(t, s.Users().SetProfile(ctx, newID(), "x"), store.ErrNotFound)
	require.ErrorIs(t, s.Users().SetAvatar(ctx, newID(), &hash, "image/png"), store.ErrNotFound)
	require.ErrorIs(t, s.Users().SetAvatar(ctx, newID(), nil, ""), store.ErrNotFound)
}

func testIdentities(t *testing.T, open Opener) {
	s := openStore(t, open)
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
	got, err = s.Identities().Get(ctx, id.Subject)
	require.NoError(t, err)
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

// updateInTx is how this suite makes a whole-row site write, because a transaction is where
// SiteRepo.Update requires one to be: outside one it is refused, and testSiteFieldWrites asserts
// that. The re-read the contract also asks for is the caller's own to do; each case here passes the
// row it means to test, stale copies included.
func updateInTx(ctx context.Context, s store.Store, site *store.Site) error {
	return s.Tx(ctx, func(tx store.Store) error { return tx.Sites().Update(ctx, site) })
}

func testSites(t *testing.T, open Opener) {
	s := openStore(t, open)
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
	require.NoError(t, updateInTx(ctx, s, got))
	got, err = s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "01DEPLOY", *got.CurrentDeployID)
	require.Nil(t, got.RetentionDays, "pinned")
	require.Nil(t, got.ExpiresAt)

	n, err := s.Sites().CountLiveByOwner(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	total, err := s.Sites().CountLive(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, total)

	require.NoError(t, s.Sites().SoftDelete(ctx, a.ID, store.ReasonDeleted, T.Add(time.Hour)))
	require.ErrorIs(t, s.Sites().SoftDelete(ctx, a.ID, store.ReasonDeleted, T.Add(time.Hour)), store.ErrNotFound, "second delete")
	_, err = s.Sites().GetBySlug(ctx, "alpha")
	require.ErrorIs(t, err, store.ErrNotFound, "deleted rows are invisible by slug")
	byID, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err, "but still readable by id")
	require.Equal(t, store.ReasonDeleted, byID.DeletedReason)
	require.NotNil(t, byID.DeletedAt)

	// A caller holding a Site loaded before a concurrent delete must not be able to write it back to life.
	stale := *byID
	stale.Slug = "resurrected"
	stale.DeletedAt = nil
	stale.DeletedReason = ""
	stale.UpdatedAt = T.Add(2 * time.Hour)
	require.ErrorIs(t, updateInTx(ctx, s, &stale), store.ErrNotFound, "Update does not resurrect a soft-deleted site")
	byID, err = s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, byID.DeletedAt, "the row is still deleted")
	require.Equal(t, store.ReasonDeleted, byID.DeletedReason)
	require.Equal(t, "alpha", byID.Slug, "and nothing else was written")

	n, err = s.Sites().CountLiveByOwner(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 0, n)
	require.NoError(t, s.Sites().Create(ctx, site(u.ID, "alpha")), "slug reusable after soft delete")

	require.NoError(t, s.Sites().HardDelete(ctx, a.ID))
	_, err = s.Sites().Get(ctx, a.ID)
	require.ErrorIs(t, err, store.ErrNotFound)
}

// testSiteFieldWrites pins the column ownership store.SiteRepo describes, on both drivers, because
// it is what the site host's answers rest on: current_deploy_id is the flip's alone, and a retention
// change cannot carry it.
//
// The case it exists for is a real one. The retention change read a site row, decoded a request body
// off the network, and wrote the row back whole, so a deploy that flipped in that window was
// reverted: a first deploy going live had its pointer written back to null, which left a published
// site saying nothing was published on every replica, and a redeploy going live put the site back on
// the deploy it had just superseded, whose objects the reaper purges once its grace elapses. So
// SetRetention writes two columns and updated_at by id and carries nothing else, and the whole-row
// Update is refused outside a transaction rather than trusted to be called carefully.
func testSiteFieldWrites(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("fields@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	a := site(u.ID, "fields")
	require.NoError(t, s.Sites().Create(ctx, a))
	d := deploy(a.ID, u.ID)
	d.Status, d.LeaseUntil = store.DeployLive, nil
	require.NoError(t, s.Deploys().Create(ctx, d))

	// The flip: a row re-read inside the transaction that writes it, which is Update's only use.
	flipped, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	flipped.CurrentDeployID = &d.ID
	flipped.UpdatedAt = T.Add(time.Minute)
	require.NoError(t, updateInTx(ctx, s, flipped))

	// The retention change, made from a copy of the row read before that flip. The copy says nothing
	// is serving and carries the old retention; neither can reach the row, because the write names
	// its own columns rather than taking the copy.
	stale := *a
	require.Nil(t, stale.CurrentDeployID, "the copy the retention change would have written back")
	pinnedAt := T.Add(2 * time.Hour)
	require.NoError(t, s.Sites().SetRetention(ctx, stale.ID, nil, nil, pinnedAt))

	got, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, got.CurrentDeployID, "a retention change must not write the deploy pointer back to null")
	require.Equal(t, d.ID, *got.CurrentDeployID)
	require.Nil(t, got.RetentionDays, "pinned")
	require.Nil(t, got.ExpiresAt)
	require.True(t, got.UpdatedAt.Equal(pinnedAt))
	require.Equal(t, "fields", got.Slug, "and nothing else moved")
	require.Equal(t, u.ID, got.OwnerID)
	require.True(t, got.CreatedAt.Equal(T))

	// And back to a window, the other direction a client can ask for.
	days := 30
	exp := T.Add(30 * 24 * time.Hour)
	require.NoError(t, s.Sites().SetRetention(ctx, a.ID, &days, &exp, T.Add(3*time.Hour)))
	got, err = s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, 30, *got.RetentionDays)
	require.True(t, got.ExpiresAt.Equal(exp))
	require.Equal(t, d.ID, *got.CurrentDeployID, "still serving what it was serving")

	// Update outside a transaction is refused, and it writes nothing on the way out. This is the call
	// the retention change used to make, with the columns it used to carry.
	loose := *got
	loose.CurrentDeployID = nil
	loose.RetentionDays, loose.ExpiresAt = nil, nil
	loose.UpdatedAt = T.Add(4 * time.Hour)
	require.ErrorIs(t, s.Sites().Update(ctx, &loose), store.ErrWholeRowOutsideTx,
		"a whole-row site write outside a transaction is the lost update, not a call to be made carefully")
	unchanged, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, d.ID, *unchanged.CurrentDeployID, "the refused call left the row alone")
	require.Equal(t, 30, *unchanged.RetentionDays)
	require.True(t, unchanged.UpdatedAt.Equal(T.Add(3*time.Hour)))

	// SetRetention holds the same line SoftDelete's own contract does: a soft-deleted row is not
	// visible to it, so a retention change cannot keep alive a site the reaper is about to purge.
	require.NoError(t, s.Sites().SoftDelete(ctx, a.ID, store.ReasonDeleted, T.Add(5*time.Hour)))
	require.ErrorIs(t, s.Sites().SetRetention(ctx, a.ID, &days, &exp, T.Add(6*time.Hour)), store.ErrNotFound,
		"SetRetention does not write a soft-deleted row")
	deleted, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, deleted.DeletedAt)
	require.True(t, deleted.UpdatedAt.Equal(T.Add(5*time.Hour)), "and did not touch updated_at either")

	require.ErrorIs(t, s.Sites().SetRetention(ctx, newID(), &days, &exp, T), store.ErrNotFound, "nor a row that never existed")
}

func testSiteVisibilityAndRename(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("vis@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	a := site(u.ID, "vis-a")
	require.NoError(t, s.Sites().Create(ctx, a))

	// A row created without a visibility is public: that is the column default and what every v0
	// site was.
	got, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, store.VisibilityPublic, got.Visibility)

	b := site(u.ID, "vis-b")
	b.Visibility = store.VisibilityPrivate
	require.NoError(t, s.Sites().Create(ctx, b))
	got, err = s.Sites().Get(ctx, b.ID)
	require.NoError(t, err)
	require.Equal(t, store.VisibilityPrivate, got.Visibility, "a visibility given at creation is stored")

	at := T.Add(time.Hour)
	require.NoError(t, s.Sites().SetVisibility(ctx, a.ID, store.VisibilityRestricted, at))
	got, err = s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, store.VisibilityRestricted, got.Visibility)
	require.True(t, got.UpdatedAt.Equal(at))
	require.Equal(t, "vis-a", got.Slug, "and nothing else moved")
	require.ErrorIs(t, s.Sites().SetVisibility(ctx, newID(), store.VisibilityPublic, at), store.ErrNotFound)

	// Rename: the new name is free, so it lands; the old name is free at once.
	require.NoError(t, s.Sites().SetSlug(ctx, a.ID, "vis-renamed", at.Add(time.Minute)))
	got, err = s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "vis-renamed", got.Slug)
	require.True(t, got.UpdatedAt.Equal(at.Add(time.Minute)), "and updated_at moved with the name")
	require.Equal(t, store.VisibilityRestricted, got.Visibility, "a rename carries no other column")
	_, err = s.Sites().GetBySlug(ctx, "vis-a")
	require.ErrorIs(t, err, store.ErrNotFound, "the old name is free")
	// Taken by a live row: refused, and the row is unchanged.
	require.ErrorIs(t, s.Sites().SetSlug(ctx, a.ID, "vis-b", at), store.ErrConflict)
	got, err = s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "vis-renamed", got.Slug)
	// A deleted row's name is free for a rename, as it is for a create.
	gone := site(u.ID, "vis-gone")
	require.NoError(t, s.Sites().Create(ctx, gone))
	require.NoError(t, s.Sites().SoftDelete(ctx, gone.ID, store.ReasonDeleted, at))
	require.NoError(t, s.Sites().SetSlug(ctx, a.ID, "vis-gone", at))
	require.ErrorIs(t, s.Sites().SetSlug(ctx, gone.ID, "whatever", at), store.ErrNotFound, "a deleted row cannot be renamed")
	require.ErrorIs(t, s.Sites().SetVisibility(ctx, gone.ID, store.VisibilityPrivate, at), store.ErrNotFound,
		"nor can a deleted row's visibility be changed")

	// vis-buried is held by a soft-deleted row and by nothing else, which is what makes the call
	// below a test of the live-rows-only half of the contract: vis-gone cannot be, because the rename
	// above gave that name to a live row as well, so it would answer true either way.
	buried := site(u.ID, "vis-buried")
	require.NoError(t, s.Sites().Create(ctx, buried))
	require.NoError(t, s.Sites().SoftDelete(ctx, buried.ID, store.ReasonDeleted, at))

	// ExistingSlugs answers for live rows only, in one call.
	taken, err := s.Sites().ExistingSlugs(ctx, []string{"vis-gone", "vis-b", "vis-a", "vis-buried", "never"})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"vis-gone": true, "vis-b": true}, taken,
		"vis-buried is absent: a name only a deleted row holds is free")
	empty, err := s.Sites().ExistingSlugs(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, empty)
}

// testSitePublishAndUnpublishedDelete pins the two field-scoped writes the lifecycle publishes and
// gives up with, and the reason both exist rather than being decisions a caller makes from a row it
// read. On Postgres a re-read inside a transaction takes no row lock and the failure path's read is
// outside a transaction altogether, so a caller that reads, decides and then writes is deciding
// from a copy. Here the condition is in the statement that writes.
func testSitePublishAndUnpublishedDelete(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("publish@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	a := site(u.ID, "publish")
	require.NoError(t, s.Sites().Create(ctx, a))
	d := deploy(a.ID, u.ID)
	require.NoError(t, s.Deploys().Create(ctx, d))

	// A site with nothing serving is what a failed first deploy frees, and the condition is met.
	unpublished := site(u.ID, "unpublished")
	require.NoError(t, s.Sites().Create(ctx, unpublished))
	freed, err := s.Sites().SoftDeleteUnpublished(ctx, unpublished.ID, store.ReasonFailedFirstDeploy, T.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, freed, "a site that never published is a site a failed first deploy frees")
	gone, err := s.Sites().Get(ctx, unpublished.ID)
	require.NoError(t, err)
	require.NotNil(t, gone.DeletedAt)
	require.Equal(t, store.ReasonFailedFirstDeploy, gone.DeletedReason)
	// And a second call finds nothing left to free rather than rewriting the timestamp.
	again, err := s.Sites().SoftDeleteUnpublished(ctx, unpublished.ID, store.ReasonFailedFirstDeploy, T.Add(2*time.Minute))
	require.NoError(t, err)
	require.False(t, again, "a row that is already deleted has nothing left to free")

	// A site with a draft is not one a failure path may free: the draft is somebody's work.
	drafted := site(u.ID, "drafted")
	require.NoError(t, s.Sites().Create(ctx, drafted))
	draft := deploy(drafted.ID, u.ID)
	draft.Status, draft.LeaseUntil = store.DeployReady, nil
	fin := T.Add(time.Minute)
	draft.FinishedAt = &fin
	require.NoError(t, s.Deploys().Create(ctx, draft))
	freed, err = s.Sites().SoftDeleteUnpublished(ctx, drafted.ID, store.ReasonFailedFirstDeploy, T.Add(2*time.Minute))
	require.NoError(t, err)
	require.False(t, freed, "a site holding a ready deploy is not freed")
	kept, err := s.Sites().Get(ctx, drafted.ID)
	require.NoError(t, err)
	require.Nil(t, kept.DeletedAt)
	// The draft that protects a site is that site's own: another site with nothing of its own is
	// still freed while this one stands, which is what the correlation in the condition buys.
	bare := site(u.ID, "bare")
	require.NoError(t, s.Sites().Create(ctx, bare))
	freed, err = s.Sites().SoftDeleteUnpublished(ctx, bare.ID, store.ReasonFailedFirstDeploy, T.Add(3*time.Minute))
	require.NoError(t, err)
	require.True(t, freed, "another site's draft does not hold this one open")

	// Publication moves the pointer and updated_at, and carries no other column: the retention this
	// row holds was written after the copy above was read, and it survives.
	pinnedAt := T.Add(30 * time.Minute)
	require.NoError(t, s.Sites().SetRetention(ctx, a.ID, nil, nil, pinnedAt))
	publishedAt := T.Add(time.Hour)
	fired, err := s.Sites().SetCurrentDeploy(ctx, a.ID, d.ID, nil, publishedAt)
	require.NoError(t, err)
	require.True(t, fired, "a site that points nowhere yet is published by expecting no previous pointer")
	got, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, got.CurrentDeployID)
	require.Equal(t, d.ID, *got.CurrentDeployID)
	require.True(t, got.UpdatedAt.Equal(publishedAt))
	require.Nil(t, got.RetentionDays, "publication carries no retention of its own")
	require.Nil(t, got.ExpiresAt)
	require.Equal(t, "publish", got.Slug, "and nothing else moved")
	require.Equal(t, u.ID, got.OwnerID)

	// The site has published now, so the failure path's delete refuses it. This is the interleaving
	// that made the condition a statement: a flip commits, and the first deploy's cleanup then asks
	// to free the slug of a site somebody is serving.
	freed, err = s.Sites().SoftDeleteUnpublished(ctx, a.ID, store.ReasonFailedFirstDeploy, T.Add(2*time.Hour))
	require.NoError(t, err)
	require.False(t, freed, "a site that has published is not a site a failed first deploy may delete")
	served, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Nil(t, served.DeletedAt, "and the row is untouched")
	require.True(t, served.UpdatedAt.Equal(publishedAt))

	// An outright delete still goes through SoftDelete, which is the user's own act and does not ask
	// whether anything is serving. From then on publication cannot resurrect the row.
	// The pointer condition, which is what makes two publications on one site exclusive. It is
	// null-safe in both directions: a nil expects a row that points nowhere and matches nothing once
	// the row points somewhere, and an expectation of the wrong id matches nothing either. Neither is
	// an error, because a pointer that moved is a fact the caller answers rather than a fault.
	second := &store.Deploy{ID: newID(), SiteID: a.ID, Status: store.DeployReady, Source: "api", CreatedBy: u.ID, CreatedAt: T}
	require.NoError(t, s.Deploys().Create(ctx, second))
	fired, err = s.Sites().SetCurrentDeploy(ctx, a.ID, second.ID, nil, T.Add(90*time.Minute))
	require.NoError(t, err)
	require.False(t, fired, "a row that already points somewhere is not one a first publication may take")
	wrong := newID()
	fired, err = s.Sites().SetCurrentDeploy(ctx, a.ID, second.ID, &wrong, T.Add(91*time.Minute))
	require.NoError(t, err)
	require.False(t, fired, "nor one whose pointer is not what the caller read")
	still, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, d.ID, *still.CurrentDeployID, "and a write that did not fire wrote nothing")
	require.True(t, still.UpdatedAt.Equal(publishedAt))
	fired, err = s.Sites().SetCurrentDeploy(ctx, a.ID, second.ID, &d.ID, T.Add(92*time.Minute))
	require.NoError(t, err)
	require.True(t, fired, "and the pointer the row actually holds moves it")
	moved, err := s.Sites().Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, second.ID, *moved.CurrentDeployID)
	require.NoError(t, s.Sites().SetRetention(ctx, a.ID, nil, nil, pinnedAt), "and carried no retention with it")

	// An outright delete still goes through SoftDelete, which is the user's own act and does not ask
	// whether anything is serving. From then on publication cannot resurrect the row, and a row that
	// is gone is told apart from a pointer that moved: ErrNotFound rather than false.
	require.NoError(t, s.Sites().SoftDelete(ctx, a.ID, store.ReasonDeleted, T.Add(3*time.Hour)))
	_, err = s.Sites().SetCurrentDeploy(ctx, a.ID, d.ID, &second.ID, T.Add(4*time.Hour))
	require.ErrorIs(t, err, store.ErrNotFound,
		"a flip whose site was deleted while its deploy ran fails rather than bringing the site back")
	_, err = s.Sites().SetCurrentDeploy(ctx, newID(), d.ID, nil, T)
	require.ErrorIs(t, err, store.ErrNotFound, "nor a row that never existed")
}

// testSiteOwnerLock pins LockOwner's contract, which is the half a single-process test can pin: it
// is refused outside a transaction, and inside one it does not fail. The exclusion itself is a
// property of two concurrent transactions, so it is demonstrated where two of them can be driven,
// in internal/deploy's interleaving tests against a live Postgres.
func testSiteOwnerLock(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("lock@example.com")
	require.NoError(t, s.Users().Create(ctx, u))

	require.ErrorIs(t, s.Sites().LockOwner(ctx, u.ID), store.ErrOutsideTx,
		"a lock released before the insert it is meant to cover is not a lock, so asking for one outside a transaction is refused")
	require.NoError(t, s.Tx(ctx, func(tx store.Store) error {
		if err := tx.Sites().LockOwner(ctx, u.ID); err != nil {
			return err
		}
		// Twice in one transaction is what a retry looks like, and it must not deadlock against
		// itself: an advisory lock is re-entrant for the transaction holding it.
		if err := tx.Sites().LockOwner(ctx, u.ID); err != nil {
			return err
		}
		n, err := tx.Sites().CountLiveByOwner(ctx, u.ID)
		if err != nil {
			return err
		}
		require.Zero(t, n)
		return tx.Sites().Create(ctx, site(u.ID, "locked"))
	}))
	n, err := s.Sites().CountLiveByOwner(ctx, u.ID)
	require.NoError(t, err)
	require.Equal(t, 1, n, "the lock is released with the transaction and the insert it covered stands")
}

// testSiteSlugIncludingDeleted pins the lookup the site host resolves a slug with. It is the one
// lookup that sees deleted rows, and every rule about which row it picks is here: the live row wins,
// the newest deletion wins among the rest, and a purged name is unknown again.
func testSiteSlugIncludingDeleted(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("del@example.com")
	require.NoError(t, s.Users().Create(ctx, u))

	_, err := s.Sites().GetBySlugIncludingDeleted(ctx, "never-existed")
	require.ErrorIs(t, err, store.ErrNotFound, "a name no row holds is not found")

	first := site(u.ID, "reused")
	require.NoError(t, s.Sites().Create(ctx, first))
	got, err := s.Sites().GetBySlugIncludingDeleted(ctx, "reused")
	require.NoError(t, err)
	require.Equal(t, first.ID, got.ID, "a live row is what a live slug resolves to")
	require.Nil(t, got.DeletedAt)

	// Deleted, and now the difference from GetBySlug: the site host has to be able to say the site
	// was deleted, and when, rather than that the name was never used.
	deletedFirst := T.Add(time.Hour)
	require.NoError(t, s.Sites().SoftDelete(ctx, first.ID, store.ReasonDeleted, deletedFirst))
	_, err = s.Sites().GetBySlug(ctx, "reused")
	require.ErrorIs(t, err, store.ErrNotFound, "GetBySlug still sees live rows only")
	got, err = s.Sites().GetBySlugIncludingDeleted(ctx, "reused")
	require.NoError(t, err)
	require.Equal(t, first.ID, got.ID, "and the deleted row is what this lookup answers with")
	require.NotNil(t, got.DeletedAt)
	require.True(t, got.DeletedAt.Equal(deletedFirst))
	require.Equal(t, store.ReasonDeleted, got.DeletedReason)

	// A second life for the same name, deleted later. Two deleted rows now hold the slug, and the
	// newest deletion is the one a visitor following a link just lost.
	second := site(u.ID, "reused")
	require.NoError(t, s.Sites().Create(ctx, second))
	deletedSecond := T.Add(2 * time.Hour)
	require.NoError(t, s.Sites().SoftDelete(ctx, second.ID, store.ReasonExpired, deletedSecond))
	got, err = s.Sites().GetBySlugIncludingDeleted(ctx, "reused")
	require.NoError(t, err)
	require.Equal(t, second.ID, got.ID, "the most recently deleted row wins")
	require.True(t, got.DeletedAt.Equal(deletedSecond))
	require.Equal(t, store.ReasonExpired, got.DeletedReason, "with its own reason, not the older row's")

	// The reuse case: a live row for a slug that has been deleted twice. The live row wins outright,
	// so a site host shows the new site rather than a page about somebody else's deletion.
	third := site(u.ID, "reused")
	require.NoError(t, s.Sites().Create(ctx, third))
	got, err = s.Sites().GetBySlugIncludingDeleted(ctx, "reused")
	require.NoError(t, err)
	require.Equal(t, third.ID, got.ID, "the live row wins over every deleted one")
	require.Nil(t, got.DeletedAt)

	// And what the reaper leaves behind. With every row purged the name is unknown again, which is
	// the generic page returning rather than a defect.
	require.NoError(t, s.Sites().SoftDelete(ctx, third.ID, store.ReasonDeleted, T.Add(3*time.Hour)))
	for _, id := range []string{first.ID, second.ID, third.ID} {
		require.NoError(t, s.Sites().HardDelete(ctx, id))
	}
	_, err = s.Sites().GetBySlugIncludingDeleted(ctx, "reused")
	require.ErrorIs(t, err, store.ErrNotFound, "a purged name is not found again")
}

func testSiteListing(t *testing.T, open Opener) {
	s := openStore(t, open)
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
	require.NoError(t, s.Sites().Create(ctx, site(u2.ID, "snake_case")))
	require.NoError(t, s.Sites().Create(ctx, site(u2.ID, "plain")))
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
	require.Len(t, all.Items, 8, "deleted sites are excluded")

	q, err := s.Sites().ListAll(ctx, store.ListOptions{Limit: 100, Query: "THEIR"})
	require.NoError(t, err)
	require.Len(t, q.Items, 1)
	require.Equal(t, "theirs", q.Items[0].Slug)

	// The query is a literal substring, never a pattern: LIKE metacharacters match themselves.
	under, err := s.Sites().ListAll(ctx, store.ListOptions{Limit: 100, Query: "_"})
	require.NoError(t, err)
	require.Len(t, under.Items, 1, "_ is a literal underscore, not any single character")
	require.Equal(t, "snake_case", under.Items[0].Slug)

	pct, err := s.Sites().ListAll(ctx, store.ListOptions{Limit: 100, Query: "%"})
	require.NoError(t, err)
	require.Empty(t, pct.Items, "%% is a literal percent sign, not a wildcard")

	backslash, err := s.Sites().ListAll(ctx, store.ListOptions{Limit: 100, Query: `\`})
	require.NoError(t, err)
	require.Empty(t, backslash.Items, "an escape character in the query is itself escaped")

	// A cursor the store never issued is caller error, mapped to 400 by the API, not a 500. The
	// cursor is opaque, so the suite only feeds it values no encoding could have produced.
	for _, bad := range []string{
		"not-base64!!",
		base64.RawURLEncoding.EncodeToString([]byte("garbage")),
		base64.RawURLEncoding.EncodeToString([]byte(T.Format(time.RFC3339Nano))), // a lone timestamp, no id
		p1.NextCursor + "!",
	} {
		_, err = s.Sites().ListAll(ctx, store.ListOptions{Cursor: bad})
		require.ErrorIs(t, err, store.ErrInvalidCursor, bad)
	}
}

// testSiteVisibleTo holds the visibility filter to the three things it admits and to nothing else.
// The fixture is built so that every assertion rests on one branch of the clause: priv and restr are
// rows that only the filter excludes, so a dropped clause cannot be masked by the owner condition;
// priv is private and owned, so the owned branch is the only thing that can return it; unlinked is
// restricted and carries a grant that no login has resolved, so it is what a query matching any
// grant row, rather than one resolved to this user, would wrongly return.
func testSiteVisibleTo(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, viewer, stranger := user("vo@example.com"), user("vv@example.com"), user("vs@example.com")
	for _, u := range []*store.User{owner, viewer, stranger} {
		require.NoError(t, s.Users().Create(ctx, u))
	}
	// Each row gets its own updated_at, so the list order is fixed and the keyset cursor below walks
	// a known sequence rather than whatever order the ids happened to fall in.
	mk := func(slug, vis string, minute int) *store.Site {
		st := site(owner.ID, slug)
		st.Visibility = vis
		st.UpdatedAt = T.Add(time.Duration(minute) * time.Minute)
		require.NoError(t, s.Sites().Create(ctx, st))
		return st
	}
	mk("pub", store.VisibilityPublic, 0)
	priv := mk("priv", store.VisibilityPrivate, 1)
	restr := mk("restr", store.VisibilityRestricted, 2)
	unlinked := mk("unlinked", store.VisibilityRestricted, 3)
	require.NoError(t, s.Grants().Add(ctx, &store.Grant{SiteID: restr.ID, Email: viewer.Email, AddedBy: owner.ID, AddedAt: T}))
	// A grant on a private site grants nothing: private is the owner and admins alone.
	require.NoError(t, s.Grants().Add(ctx, &store.Grant{SiteID: priv.ID, Email: viewer.Email, AddedBy: owner.ID, AddedAt: T}))
	// A grant for an address no one has logged in with is unresolved, and an unresolved grant opens
	// nothing for anybody.
	require.NoError(t, s.Grants().Add(ctx, &store.Grant{SiteID: unlinked.ID, Email: "nobody@example.com", AddedBy: owner.ID, AddedAt: T}))

	slugs := func(p store.Page[store.Site]) []string {
		out := []string{}
		for _, it := range p.Items {
			out = append(out, it.Slug)
		}
		return out
	}
	all, err := s.Sites().ListByOwner(ctx, owner.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"pub", "priv", "restr", "unlinked"}, slugs(all), "no filter, every row")

	own, err := s.Sites().ListByOwner(ctx, owner.ID, store.ListOptions{Limit: 10, VisibleTo: owner.ID})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"pub", "priv", "restr", "unlinked"}, slugs(own), "the owner sees everything")

	granted, err := s.Sites().ListByOwner(ctx, owner.ID, store.ListOptions{Limit: 10, VisibleTo: viewer.ID})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"pub", "restr"}, slugs(granted), "a grantee sees public and the restricted site shared with them")

	other, err := s.Sites().ListByOwner(ctx, owner.ID, store.ListOptions{Limit: 10, VisibleTo: stranger.ID})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"pub"}, slugs(other), "a stranger sees public alone")

	// The filter belongs to the query, not to the page: a page is a page of visible rows, and the
	// cursor walks the visible ones alone.
	first, err := s.Sites().ListByOwner(ctx, owner.ID, store.ListOptions{Limit: 1, VisibleTo: viewer.ID})
	require.NoError(t, err)
	require.Equal(t, []string{"restr"}, slugs(first), "newest visible first, the invisible newer rows skipped")
	require.NotEmpty(t, first.NextCursor)
	second, err := s.Sites().ListByOwner(ctx, owner.ID, store.ListOptions{Limit: 1, VisibleTo: viewer.ID, Cursor: first.NextCursor})
	require.NoError(t, err)
	require.Equal(t, []string{"pub"}, slugs(second), "the next page is the next visible row")
	require.Empty(t, second.NextCursor, "last page")

	// The filter composes with the query and the cursor like any other condition.
	q, err := s.Sites().ListByOwner(ctx, owner.ID, store.ListOptions{Limit: 1, VisibleTo: viewer.ID, Query: "r"})
	require.NoError(t, err)
	require.Len(t, q.Items, 1)
	require.Equal(t, "restr", q.Items[0].Slug)
	require.Empty(t, q.NextCursor)
}

func testSiteClaims(t *testing.T, open Opener) {
	s := openStore(t, open)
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
	require.True(t, claimed[0].DeletedAt.Equal(now), "deleted_at is the claim instant, not the expiry")
	require.Nil(t, claimed[0].LeaseUntil, "expiry does not lease, the purge claim does")

	again, err := s.Sites().ClaimExpired(ctx, now, 10)
	require.NoError(t, err)
	require.Empty(t, again, "already claimed")

	lease := now.Add(5 * time.Minute)
	// The cutoff is the grace period between expiry and purge. The row was deleted at now, so a cutoff
	// one second earlier leaves it alone and a cutoff of now takes it.
	early, err := s.Sites().ClaimForPurge(ctx, now.Add(-time.Second), now, lease, 10)
	require.NoError(t, err)
	require.Empty(t, early, "deleted after the cutoff, not yet purgeable")
	purge, err := s.Sites().ClaimForPurge(ctx, now, now, lease, 10)
	require.NoError(t, err)
	require.Len(t, purge, 1)
	require.Equal(t, expired.ID, purge[0].ID)
	// The returned row carries the new lease, not now: a driver that swapped the two arguments
	// would write a lease already in the past and every worker would claim the same row.
	require.NotNil(t, purge[0].LeaseUntil)
	require.True(t, purge[0].LeaseUntil.Equal(lease), "returned lease is leaseUntil, got %s", purge[0].LeaseUntil)
	stored, err := s.Sites().Get(ctx, expired.ID)
	require.NoError(t, err)
	require.True(t, stored.LeaseUntil.Equal(lease), "and it is what was written")

	blocked, err := s.Sites().ClaimForPurge(ctx, now.Add(time.Minute), now.Add(time.Minute), now.Add(6*time.Minute), 10)
	require.NoError(t, err)
	require.Empty(t, blocked, "lease held by another worker")

	// Nor may an Update clear the lease the purge worker is holding.
	leased := purge[0]
	leased.LeaseUntil = nil
	leased.UpdatedAt = now.Add(time.Minute)
	require.ErrorIs(t, updateInTx(ctx, s, &leased), store.ErrNotFound, "Update cannot touch a claimed site")
	held, err := s.Sites().Get(ctx, expired.ID)
	require.NoError(t, err)
	require.NotNil(t, held.LeaseUntil)
	require.True(t, held.LeaseUntil.Equal(lease), "the lease survives")

	retaken, err := s.Sites().ClaimForPurge(ctx, lease.Add(time.Second), lease.Add(time.Second), lease.Add(6*time.Minute), 10)
	require.NoError(t, err)
	require.Len(t, retaken, 1, "lapsed lease is retaken")
	require.True(t, retaken[0].LeaseUntil.Equal(lease.Add(6*time.Minute)), "with the new lease")
}

func deploy(site, by string) *store.Deploy {
	lease := T.Add(2 * time.Minute)
	return &store.Deploy{ID: newID(), SiteID: site, Status: store.DeployPending, Source: "api", CreatedBy: by, CreatedAt: T, LeaseUntil: &lease}
}

func testDeploys(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("d@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	st := site(u.ID, "dep")
	require.NoError(t, s.Sites().Create(ctx, st))

	d1 := deploy(st.ID, u.ID)
	require.NoError(t, s.Deploys().Create(ctx, d1))
	require.ErrorIs(t, s.Deploys().Create(ctx, deploy(st.ID, u.ID)), store.ErrConflict, "one pending per site")

	got, err := s.Deploys().Get(ctx, d1.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployPending, got.Status)
	require.True(t, got.LeaseUntil.Equal(*d1.LeaseUntil))

	newLease := T.Add(10 * time.Minute)
	require.NoError(t, s.Deploys().RenewLease(ctx, d1.ID, newLease))
	got, err = s.Deploys().Get(ctx, d1.ID)
	require.NoError(t, err)
	require.True(t, got.LeaseUntil.Equal(newLease))
	require.ErrorIs(t, s.Deploys().RenewLease(ctx, "missing", newLease), store.ErrNotFound)

	// RenewLeaseHeld is the conditional half, and it is what a pass working through a batch of
	// claimed rows renews with: a pass that has outrun its own claim must not be able to take the
	// row back. The comparison is the exact complement of the claims', so a lease is held through its
	// own instant and lapsed strictly after it.
	longer := newLease.Add(time.Minute)
	held, err := s.Deploys().RenewLeaseHeld(ctx, d1.ID, newLease, longer)
	require.NoError(t, err)
	require.True(t, held, "a lease is still held at exactly lease_until")
	got, err = s.Deploys().Get(ctx, d1.ID)
	require.NoError(t, err)
	require.True(t, got.LeaseUntil.Equal(longer), "and the renewal moved it")

	held, err = s.Deploys().RenewLeaseHeld(ctx, d1.ID, longer.Add(time.Millisecond), T.Add(time.Hour))
	require.NoError(t, err)
	require.False(t, held, "a lapsed lease is not one this caller may extend")
	held, err = s.Deploys().RenewLeaseHeld(ctx, "missing", newLease, longer)
	require.NoError(t, err)
	require.False(t, held, "and a row nobody can find is a refusal rather than an error, as every condition here is")
	got, err = s.Deploys().Get(ctx, d1.ID)
	require.NoError(t, err)
	require.True(t, got.LeaseUntil.Equal(longer), "a refused renewal writes nothing")

	fin := T.Add(time.Minute)
	got.Status = store.DeployLive
	got.FileCount = 3
	got.TotalBytes = 1234
	got.FinishedAt = &fin
	got.LeaseUntil = nil
	require.NoError(t, s.Deploys().Update(ctx, got))

	// A pending deploy without a lease could never be reclaimed: ClaimLapsedPending works through
	// the lease, so the row would hold the site's one pending slot forever. The store rejects it.
	noLease := deploy(st.ID, u.ID)
	noLease.LeaseUntil = nil
	require.Error(t, s.Deploys().Create(ctx, noLease), "a pending deploy must carry a lease")
	_, err = s.Deploys().Get(ctx, noLease.ID)
	require.ErrorIs(t, err, store.ErrNotFound, "and no row is left behind")

	d2 := deploy(st.ID, u.ID)
	require.NoError(t, s.Deploys().Create(ctx, d2), "a new pending deploy is allowed once the first is live")

	list, err := s.Deploys().ListBySite(ctx, st.ID)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, d2.ID, list[0].ID, "newest first")
	require.Equal(t, 3, list[1].FileCount)

	require.NoError(t, s.Deploys().DeleteBySite(ctx, st.ID))
	list, err = s.Deploys().ListBySite(ctx, st.ID)
	require.NoError(t, err)
	require.Empty(t, list)
}

// testDeployVersions is the numbering contract: every deploy has a number within its site, counting
// from 1, assigned by the driver and never reused. It is what a preview address names, so a repeat
// or a silent zero is two versions at one address.
func testDeployVersions(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("dv@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	st := site(u.ID, "dver")
	require.NoError(t, s.Sites().Create(ctx, st))
	other := site(u.ID, "dver-other")
	require.NoError(t, s.Sites().Create(ctx, other))

	// settle moves a pending deploy to a terminal status so the site's one pending slot is free.
	settle := func(d *store.Deploy, status store.DeployStatus) {
		t.Helper()
		fin := T.Add(time.Minute)
		d.Status, d.FinishedAt, d.LeaseUntil = status, &fin, nil
		require.NoError(t, s.Deploys().Update(ctx, d))
	}

	first := deploy(st.ID, u.ID)
	require.NoError(t, s.Deploys().Create(ctx, first))
	require.Equal(t, 1, first.Version, "Create writes the assigned number back into the struct")
	settle(first, store.DeployFailed)

	second := deploy(st.ID, u.ID)
	require.NoError(t, s.Deploys().Create(ctx, second))
	require.Equal(t, 2, second.Version, "a failed deploy still consumed its number")
	settle(second, store.DeployLive)

	o := deploy(other.ID, u.ID)
	require.NoError(t, s.Deploys().Create(ctx, o))
	require.Equal(t, 1, o.Version, "versions are scoped to the site, so a second site starts again at 1")

	got, err := s.Deploys().DeployByVersion(ctx, st.ID, 2)
	require.NoError(t, err)
	require.Equal(t, second.ID, got.ID)

	// The property that replaces "another site's deploy is refused". A version number is only
	// meaningful within its site, so both sites have a version 1, and the lookup being scoped is
	// what keeps them apart: there is no cross-site read to refuse.
	mine, err := s.Deploys().DeployByVersion(ctx, st.ID, 1)
	require.NoError(t, err)
	require.Equal(t, first.ID, mine.ID)
	theirs, err := s.Deploys().DeployByVersion(ctx, other.ID, 1)
	require.NoError(t, err)
	require.Equal(t, o.ID, theirs.ID)
	require.NotEqual(t, mine.ID, theirs.ID, "one number, two sites, two deploys")

	_, err = s.Deploys().DeployByVersion(ctx, st.ID, 99)
	require.ErrorIs(t, err, store.ErrNotFound)

	// ListBySite orders by version now, newest first. The two deploys above share the fixed clock T
	// and carry ascending ULIDs, so "created_at DESC, id DESC" returns [2, 1] as well and this
	// assertion would pass whether or not the ordering was ever changed. Backdating the second one
	// separates the two orders: by time it is oldest, by version it is newest.
	back := deploy(st.ID, u.ID)
	back.CreatedAt = T.Add(-time.Hour)
	require.NoError(t, s.Deploys().Create(ctx, back))
	require.Equal(t, 3, back.Version, "the number follows insertion, not the timestamp")
	settle(back, store.DeployLive)

	list, err := s.Deploys().ListBySite(ctx, st.ID)
	require.NoError(t, err)
	require.Len(t, list, 3)
	require.Equal(t, []int{3, 2, 1}, []int{list[0].Version, list[1].Version, list[2].Version},
		"ordered by version; the old created_at ordering would put the backdated row last")
}

// testDeployTransition pins the conditional write every status change goes through, and it is the
// contract two Criticals turned on: the janitor writing failed over a deploy that had gone live, and
// a flip writing live over a deploy the janitor had failed and purged. store.DeployRepo has both.
// What the store owes each caller is that the status it read is checked by the statement that
// writes, and that a write which did not fire says so instead of looking like success.
func testDeployTransition(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("trans@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	st := site(u.ID, "trans")
	require.NoError(t, s.Sites().Create(ctx, st))
	d := deploy(st.ID, u.ID)
	require.NoError(t, s.Deploys().Create(ctx, d))

	// The flip: pending to live, from the status its own read returned.
	fin := T.Add(time.Minute)
	live := *d
	live.Status, live.FileCount, live.TotalBytes, live.FinishedAt, live.LeaseUntil = store.DeployLive, 3, 1234, &fin, nil
	fired, err := s.Deploys().Transition(ctx, &live, store.DeployPending)
	require.NoError(t, err)
	require.True(t, fired, "the row was pending, which is what this caller read")
	got, err := s.Deploys().Get(ctx, d.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, got.Status)
	require.Equal(t, 3, got.FileCount)
	require.Nil(t, got.LeaseUntil)

	// The janitor, arriving with a copy read before that flip. This is the write that turned a
	// published site into a purged one, and it does not fire.
	stale := *d
	require.Equal(t, store.DeployPending, stale.Status, "the copy the janitor claimed")
	stale.Status, stale.Error, stale.FinishedAt, stale.LeaseUntil = store.DeployFailed, "abandoned", &fin, nil
	fired, err = s.Deploys().Transition(ctx, &stale, store.DeployPending)
	require.NoError(t, err)
	require.False(t, fired, "the row is no longer pending, so a write from that copy is refused")
	unchanged, err := s.Deploys().Get(ctx, d.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, unchanged.Status, "and it wrote nothing at all")
	require.Empty(t, unchanged.Error)
	require.Equal(t, 3, unchanged.FileCount)

	// The other direction, which is the same defect mirrored: a flip whose re-read saw pending
	// writing live over a deploy the janitor failed and purged in between.
	failed := *d
	failed.Status, failed.Error, failed.PurgedAt = store.DeployFailed, "abandoned", &fin
	fired, err = s.Deploys().Transition(ctx, &failed, store.DeployLive)
	require.NoError(t, err)
	require.True(t, fired)
	revived := *d
	revived.Status = store.DeployLive
	fired, err = s.Deploys().Transition(ctx, &revived, store.DeployPending)
	require.NoError(t, err)
	require.False(t, fired, "a failed and purged deploy cannot be written live from a stale pending read")
	still, err := s.Deploys().Get(ctx, d.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, still.Status)
	require.NotNil(t, still.PurgedAt, "and its purge stamp stands")

	// A write that carries no status change passes the status it read, and gets the same guarantee.
	purge := *still
	purged := T.Add(2 * time.Minute)
	purge.PurgedAt, purge.LeaseUntil = &purged, nil
	fired, err = s.Deploys().Transition(ctx, &purge, store.DeployFailed)
	require.NoError(t, err)
	require.True(t, fired)

	// A row that is gone is reported the same way a row that moved is: false, and no error. A caller
	// that may not act on a deploy it can no longer find has one answer for both.
	missing := *d
	missing.ID = newID()
	fired, err = s.Deploys().Transition(ctx, &missing, store.DeployPending)
	require.NoError(t, err)
	require.False(t, fired, "a deploy nobody can find is not one this caller may act on either")
}

// testDeployTransitionUnleased pins the lease half of the same contract, which publishing a kept
// version needs and a flip must not have. The reaper's claim leases a finished row and leaves its
// status alone, so the status condition alone would let a publish write live over a version whose
// objects that pass is already deleting; store.DeployRepo says the rest.
func testDeployTransitionUnleased(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("unleased@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	st := site(u.ID, "unleased")
	require.NoError(t, s.Sites().Create(ctx, st))
	d := deploy(st.ID, u.ID)
	fin := T.Add(time.Minute)
	d.Status, d.FinishedAt, d.LeaseUntil = store.DeploySuperseded, &fin, nil
	require.NoError(t, s.Deploys().Create(ctx, d))

	// Unleased, so it behaves exactly as Transition does.
	now := T.Add(time.Hour)
	back := *d
	back.Status, back.SupersededAt = store.DeployLive, nil
	fired, err := s.Deploys().TransitionUnleased(ctx, &back, store.DeploySuperseded, now)
	require.NoError(t, err)
	require.True(t, fired, "a version nothing holds is one a publish may take")
	got, err := s.Deploys().Get(ctx, d.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, got.Status)

	// Put it back and let the reaper claim it: a lease that has not lapsed refuses the write, and
	// the refusal is a fact rather than an error, like every other condition here.
	superseded := *got
	superseded.Status, superseded.SupersededAt = store.DeploySuperseded, &fin
	fired, err = s.Deploys().Transition(ctx, &superseded, store.DeployLive)
	require.NoError(t, err)
	require.True(t, fired)
	claimed, err := s.Deploys().ClaimUnpurged(ctx, []store.DeployStatus{store.DeploySuperseded},
		now, now, now.Add(5*time.Minute), 0, 10)
	require.NoError(t, err)
	require.Len(t, claimed, 1, "the reaper has to have claimed it for this to be about anything")

	again := *d
	again.Status, again.SupersededAt, again.LeaseUntil = store.DeployLive, nil, nil
	fired, err = s.Deploys().TransitionUnleased(ctx, &again, store.DeploySuperseded, now)
	require.NoError(t, err)
	require.False(t, fired, "a version the reaper holds is not one a publish may take")
	held, err := s.Deploys().Get(ctx, d.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeploySuperseded, held.Status, "and the write left the row alone")
	require.NotNil(t, held.LeaseUntil, "the claim's lease included")

	// The plain Transition has no such condition, which is what a flip depends on: a pending deploy
	// holds the lease that says its upload is still its replica's.
	fired, err = s.Deploys().Transition(ctx, &again, store.DeploySuperseded)
	require.NoError(t, err)
	require.True(t, fired, "the unconditional-on-lease write is still there for the flip")

	// And a lease that has lapsed is no lease: the claim it came from is one nobody renewed.
	lapsed := *held
	lapsed.Status, lapsed.LeaseUntil = store.DeploySuperseded, nil
	fired, err = s.Deploys().Transition(ctx, &lapsed, store.DeployLive)
	require.NoError(t, err)
	require.True(t, fired)
	stillLeased := *held
	stillLeased.Status = store.DeploySuperseded
	fired, err = s.Deploys().Transition(ctx, &stillLeased, store.DeploySuperseded)
	require.NoError(t, err)
	require.True(t, fired, "the lease is put back so that only time is what differs")
	// The boundary, which is where the two lease predicates in this package have to agree: a lease is
	// held through its own instant and lapses strictly after it, which is the comparison both claims
	// make when they decide a lease is free to take. At exactly lease_until nothing may claim the row
	// and nothing may write through it either.
	at := *held.LeaseUntil
	boundary := *d
	boundary.Status, boundary.SupersededAt, boundary.LeaseUntil = store.DeployLive, nil, nil
	fired, err = s.Deploys().TransitionUnleased(ctx, &boundary, store.DeploySuperseded, at)
	require.NoError(t, err)
	require.False(t, fired, "at exactly lease_until the lease is still held")
	stillClaimable, err := s.Deploys().ClaimUnpurged(ctx, []store.DeployStatus{store.DeploySuperseded},
		at, at, at.Add(time.Minute), 0, 10)
	require.NoError(t, err)
	require.Empty(t, stillClaimable, "and the claim reads the same instant the same way")

	after := *d
	after.Status, after.SupersededAt, after.LeaseUntil = store.DeployLive, nil, nil
	fired, err = s.Deploys().TransitionUnleased(ctx, &after, store.DeploySuperseded, at.Add(time.Millisecond))
	require.NoError(t, err)
	require.True(t, fired, "and one millisecond later it holds nothing")
}

func testDeployClaims(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("dc@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	stA, stB, stC := site(u.ID, "a"), site(u.ID, "b"), site(u.ID, "c")
	for _, st := range []*store.Site{stA, stB, stC} {
		require.NoError(t, s.Sites().Create(ctx, st))
	}
	now := T.Add(time.Hour)

	lapsed := deploy(stA.ID, u.ID) // lease at T+2m, now is T+1h
	require.NoError(t, s.Deploys().Create(ctx, lapsed))
	fresh := deploy(stB.ID, u.ID)
	freshLease := now.Add(time.Minute)
	fresh.LeaseUntil = &freshLease
	require.NoError(t, s.Deploys().Create(ctx, fresh))

	pendingLease := now.Add(5 * time.Minute)
	claimed, err := s.Deploys().ClaimLapsedPending(ctx, now, pendingLease, 10)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, lapsed.ID, claimed[0].ID)
	// The claim's whole point is the new lease, so the returned row must carry it and not now:
	// a driver that swapped the two arguments would hand out a lease that has already lapsed.
	require.NotNil(t, claimed[0].LeaseUntil)
	require.True(t, claimed[0].LeaseUntil.Equal(pendingLease), "returned lease is leaseUntil, got %s", claimed[0].LeaseUntil)
	stored, err := s.Deploys().Get(ctx, lapsed.ID)
	require.NoError(t, err)
	require.True(t, stored.LeaseUntil.Equal(pendingLease), "and it is what was written")
	again, err := s.Deploys().ClaimLapsedPending(ctx, now, pendingLease, 10)
	require.NoError(t, err)
	require.Empty(t, again, "lease now held")

	old := deploy(stC.ID, u.ID)
	oldAt := now.Add(-10 * time.Minute)
	old.Status = store.DeploySuperseded
	old.SupersededAt = &oldAt
	old.LeaseUntil = nil
	require.NoError(t, s.Deploys().Create(ctx, old))
	recent := deploy(stC.ID, u.ID)
	recentAt := now.Add(-10 * time.Second)
	recent.Status = store.DeploySuperseded
	recent.SupersededAt = &recentAt
	recent.LeaseUntil = nil
	require.NoError(t, s.Deploys().Create(ctx, recent))

	cutoff := now.Add(-time.Minute)
	supLease := now.Add(5 * time.Minute)
	sup, err := s.Deploys().ClaimUnpurged(ctx, []store.DeployStatus{store.DeploySuperseded}, cutoff, now, supLease, 0, 10)
	require.NoError(t, err)
	require.Len(t, sup, 1, "only the one older than the grace period")
	require.Equal(t, old.ID, sup[0].ID)
	// ClaimUnpurged takes cutoff, now and leaseUntil positionally: the returned lease pins which
	// one is written, so swapping now and leaseUntil cannot pass unnoticed.
	require.NotNil(t, sup[0].LeaseUntil)
	require.True(t, sup[0].LeaseUntil.Equal(supLease), "returned lease is leaseUntil, got %s", sup[0].LeaseUntil)
	held, err := s.Deploys().Get(ctx, old.ID)
	require.NoError(t, err)
	require.True(t, held.LeaseUntil.Equal(supLease), "and it is what was written")

	purged := now
	sup[0].PurgedAt = &purged
	sup[0].LeaseUntil = nil
	require.NoError(t, s.Deploys().Update(ctx, &sup[0]))
	noneLease := now.Add(2 * time.Hour)
	none, err := s.Deploys().ClaimUnpurged(ctx, []store.DeployStatus{store.DeploySuperseded}, now.Add(time.Hour), now.Add(time.Hour), noneLease, 0, 10)
	require.NoError(t, err)
	require.Len(t, none, 1, "recent one is claimable once past the cutoff; purged one never again")
	require.Equal(t, recent.ID, none[0].ID)
	require.True(t, none[0].LeaseUntil.Equal(noneLease))

	failed := deploy(stA.ID, u.ID)
	failed.ID = newID()
	failed.Status = store.DeployFailed
	failedAt := now.Add(-time.Minute)
	failed.FinishedAt = &failedAt
	failed.LeaseUntil = nil
	require.NoError(t, s.Deploys().Create(ctx, failed))
	failedLease := now.Add(7 * time.Minute)
	f, err := s.Deploys().ClaimUnpurged(ctx, []store.DeployStatus{store.DeployFailed}, now, now, failedLease, 0, 10)
	require.NoError(t, err)
	require.Len(t, f, 1)
	require.Equal(t, failed.ID, f[0].ID)
	require.NotNil(t, f[0].LeaseUntil)
	require.True(t, f[0].LeaseUntil.Equal(failedLease), "returned lease is leaseUntil, got %s", f[0].LeaseUntil)
}

// testKeptVersions pins the ranking rule of design 2026-09-14 section 6.5: per site, the newest keep
// candidates by created_at are never claimable, whatever their status among ready and superseded,
// and a draft newer than the live deploy is therefore safe.
//
// Every clause of the statement is held up by a row only that clause excludes: the live deploy and
// the failed one for the status filter, a purged row for purged_at, one site beside another for the
// partition, and a superseded deploy inside the grace period for the cutoff. A tie in created_at is
// broken by id descending, so the newer-looking id is the one kept, and that is asserted too because
// the kept count depends on the order the tie is resolved in.
func testKeptVersions(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("kv@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	st := site(u.ID, "kv")
	require.NoError(t, s.Sites().Create(ctx, st))
	other := site(u.ID, "kv-other")
	require.NoError(t, s.Sites().Create(ctx, other))
	now := T.Add(24 * time.Hour)
	ended := now.Add(-time.Hour) // every candidate is past any cutoff used below

	// mk creates a deploy that ended an hour ago, holds no lease, and was created when it says.
	mk := func(siteID string, status store.DeployStatus, createdAt time.Time) *store.Deploy {
		d := deploy(siteID, u.ID)
		d.Status, d.LeaseUntil, d.CreatedAt = status, nil, createdAt
		d.FinishedAt = &ended
		if status == store.DeploySuperseded {
			d.SupersededAt = &ended
		}
		require.NoError(t, s.Deploys().Create(ctx, d))
		return d
	}
	v1 := mk(st.ID, store.DeploySuperseded, T)
	v2 := mk(st.ID, store.DeploySuperseded, T.Add(time.Minute))
	live := mk(st.ID, store.DeployLive, T.Add(2*time.Minute))
	draft := mk(st.ID, store.DeployReady, T.Add(3*time.Minute)) // newer than the live one
	pointed, err := s.Sites().SetCurrentDeploy(ctx, st.ID, live.ID, nil, now)
	require.NoError(t, err)
	require.True(t, pointed)
	o1 := mk(other.ID, store.DeploySuperseded, T)
	failed := mk(st.ID, store.DeployFailed, T.Add(4*time.Minute))
	// The oldest candidate of all, and the one the purged_at filter alone keeps out: it is past every
	// cutoff, beyond every kept count used here, and unleased.
	gone := mk(st.ID, store.DeploySuperseded, T.Add(-time.Minute))
	gone.PurgedAt = &ended
	require.NoError(t, s.Deploys().Update(ctx, gone))

	versions := []store.DeployStatus{store.DeployReady, store.DeploySuperseded}
	lease := now.Add(5 * time.Minute)
	// keep 2: of kv's three candidates (draft, v2, v1 by creation, newest first) only v1 is beyond
	// the kept two. kv-other has one candidate and keeps it.
	got, err := s.Deploys().ClaimUnpurged(ctx, versions, now, now, lease, 2, 10)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, v1.ID, got[0].ID)
	require.True(t, got[0].LeaseUntil.Equal(lease))
	// The boundary named by identity rather than by a count: the second newest is the last one kept,
	// so it was not touched, and the site next door did not spend kv's budget.
	secondNewest, err := s.Deploys().Get(ctx, v2.ID)
	require.NoError(t, err)
	require.Nil(t, secondNewest.LeaseUntil, "the keep-th newest is never claimable")
	untouched, err := s.Deploys().Get(ctx, o1.ID)
	require.NoError(t, err)
	require.Nil(t, untouched.LeaseUntil, "another site's versions do not consume this site's kept count")

	// The lease holds: the same call at the same instant finds nothing, because the row it would
	// claim is already claimed.
	held, err := s.Deploys().ClaimUnpurged(ctx, versions, now, now, lease.Add(time.Hour), 2, 10)
	require.NoError(t, err)
	require.Empty(t, held, "a leased row is not claimable again while the lease stands")
	// And it lapses: past the lease the same row is claimable, with the new lease written.
	after := lease.Add(time.Second)
	relet := after.Add(10 * time.Minute)
	again, err := s.Deploys().ClaimUnpurged(ctx, versions, after, after, relet, 2, 10)
	require.NoError(t, err)
	require.Len(t, again, 1)
	require.Equal(t, v1.ID, again[0].ID)
	require.True(t, again[0].LeaseUntil.Equal(relet))

	// keep 0 keeps nothing: every candidate past the cutoff, the draft included, minus the one
	// whose lease still stands. The live deploy is never a candidate, nor is the failed one under
	// these statuses, nor the purged one under any.
	got, err = s.Deploys().ClaimUnpurged(ctx, versions, now, now, lease.Add(time.Minute), 0, 10)
	require.NoError(t, err)
	ids := []string{}
	for _, d := range got {
		ids = append(ids, d.ID)
	}
	require.ElementsMatch(t, []string{v2.ID, draft.ID, o1.ID}, ids)

	// The failed step is unchanged in meaning: its own status, keep zero.
	f, err := s.Deploys().ClaimUnpurged(ctx, []store.DeployStatus{store.DeployFailed}, now, now, lease, 0, 10)
	require.NoError(t, err)
	require.Len(t, f, 1)
	require.Equal(t, failed.ID, f[0].ID)

	// The cutoff still applies to what rank lets through, and it is the cutoff doing the work: both
	// of this site's candidates are beyond a kept count of zero and neither is leased, so the only
	// thing separating them is where their end falls.
	cut := site(u.ID, "kv-cut")
	require.NoError(t, s.Sites().Create(ctx, cut))
	cutOld := mk(cut.ID, store.DeploySuperseded, T.Add(10*time.Minute))
	cutFresh := mk(cut.ID, store.DeploySuperseded, T.Add(11*time.Minute))
	recent := now.Add(-time.Second)
	cutFresh.SupersededAt = &recent
	require.NoError(t, s.Deploys().Update(ctx, cutFresh))
	got, err = s.Deploys().ClaimUnpurged(ctx, versions, now.Add(-time.Minute), now, lease.Add(2*time.Minute), 0, 10)
	require.NoError(t, err)
	require.Len(t, got, 1, "the one past the grace period, and only it")
	require.Equal(t, cutOld.ID, got[0].ID, "inside the grace period, not claimable")

	// A tie in created_at is resolved by id descending, so of two deploys made in the same instant
	// the larger id ranks first and a kept count of one keeps it. Nothing else in this suite can tell
	// the two apart, and a rank that fell back on the storage order would differ between the drivers.
	tie := site(u.ID, "kv-tie")
	require.NoError(t, s.Sites().Create(ctx, tie))
	tieAt := T.Add(20 * time.Minute)
	a := mk(tie.ID, store.DeploySuperseded, tieAt)
	b := mk(tie.ID, store.DeploySuperseded, tieAt)
	older, newer := a, b
	if a.ID > b.ID {
		older, newer = b, a
	}
	got, err = s.Deploys().ClaimUnpurged(ctx, versions, now, now, lease.Add(3*time.Minute), 1, 10)
	require.NoError(t, err)
	require.Len(t, got, 1, "every other candidate is leased, purged, kept or inside its grace")
	require.Equal(t, older.ID, got[0].ID, "of two deploys created in the same instant the larger id is kept")
	stillThere, err := s.Deploys().Get(ctx, newer.ID)
	require.NoError(t, err)
	require.Nil(t, stillThere.LeaseUntil)
}

func testTx(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("tx@example.com")
	require.NoError(t, s.Users().Create(ctx, u))

	err := s.Tx(ctx, func(tx store.Store) error {
		if err := tx.Sites().Create(ctx, site(u.ID, "rolled")); err != nil {
			return err
		}
		return errors.New("boom")
	})
	require.ErrorContains(t, err, "boom")
	_, err = s.Sites().GetBySlug(ctx, "rolled")
	require.ErrorIs(t, err, store.ErrNotFound, "rolled back")

	require.NoError(t, s.Tx(ctx, func(tx store.Store) error {
		if err := tx.Sites().Create(ctx, site(u.ID, "kept")); err != nil {
			return err
		}
		return tx.Tx(ctx, func(inner store.Store) error { // nested reuses the transaction
			_, err := inner.Sites().GetBySlug(ctx, "kept")
			return err
		})
	}))
	_, err = s.Sites().GetBySlug(ctx, "kept")
	require.NoError(t, err)
}

// testSavepoint pins the shape the deploy service's generated-slug retry needs: an insert that
// fails on a unique constraint, and then another insert in the same transaction that succeeds. On
// Postgres the first failure aborts the transaction, so without a savepoint every attempt after it
// fails with "current transaction is aborted" and the retry can never find the free name it
// generated. That was a plain functional bug and not a race, which is why it belongs in this suite
// rather than in an interleaving test.
func testSavepoint(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u := user("sp@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	taken := site(u.ID, "taken")
	require.NoError(t, s.Sites().Create(ctx, taken))

	require.ErrorIs(t, s.Savepoint(ctx, func(store.Store) error { return nil }), store.ErrOutsideTx,
		"a rollback boundary outside a transaction is not a boundary")

	require.NoError(t, s.Tx(ctx, func(tx store.Store) error {
		collided := site(u.ID, "taken")
		err := tx.Savepoint(ctx, func(sp store.Store) error { return sp.Sites().Create(ctx, collided) })
		require.ErrorIs(t, err, store.ErrConflict, "the collision reaches the caller unwrapped, which is what it retries on")

		// The transaction is still usable, which is the whole point: a second attempt takes a free
		// name and commits with the rest of the work.
		free := site(u.ID, "free")
		if err := tx.Savepoint(ctx, func(sp store.Store) error { return sp.Sites().Create(ctx, free) }); err != nil {
			return err
		}
		d := deploy(free.ID, u.ID)
		return tx.Deploys().Create(ctx, d)
	}))

	got, err := s.Sites().GetBySlug(ctx, "free")
	require.NoError(t, err)
	require.Equal(t, u.ID, got.OwnerID, "the attempt that succeeded is committed")
	list, err := s.Deploys().ListBySite(ctx, got.ID)
	require.NoError(t, err)
	require.Len(t, list, 1, "and so is the work that followed it in the same transaction")

	// The rolled-back attempt left nothing, and the row it collided with is untouched.
	page, err := s.Sites().ListByOwner(ctx, u.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Len(t, page.Items, 2, "only the two rows that were meant to exist")

	// An error the boundary rolls back does not end the transaction either, so a caller can decide
	// to give up on its own terms rather than being given a transaction it cannot use.
	require.NoError(t, s.Tx(ctx, func(tx store.Store) error {
		err := tx.Savepoint(ctx, func(store.Store) error { return errors.New("gave up") })
		require.ErrorContains(t, err, "gave up")
		_, err = tx.Sites().GetBySlug(ctx, "free")
		return err
	}))
}

func token(user, name, hash string) *store.Token {
	return &store.Token{ID: newID(), UserID: user, Name: name, TokenHash: hash, Prefix: hash[:8], ExpiresAt: T.Add(90 * 24 * time.Hour), CreatedAt: T}
}

func testTokens(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	u, other := user("t@example.com"), user("o@example.com")
	require.NoError(t, s.Users().Create(ctx, u))
	require.NoError(t, s.Users().Create(ctx, other))

	first := token(u.ID, "ci", "aaaaaaaa1111")
	first.CreatedAt = T.Add(-time.Hour)
	require.NoError(t, s.Tokens().Create(ctx, first))
	second := token(u.ID, "laptop", "bbbbbbbb2222")
	require.NoError(t, s.Tokens().Create(ctx, second))
	require.ErrorIs(t, s.Tokens().Create(ctx, token(other.ID, "dup", "aaaaaaaa1111")), store.ErrConflict, "hash is unique across users")
	// A duplicate id is the other half of Create's ErrConflict, and a separate contract: the hash
	// below is one nothing holds, so only the id can refuse this row.
	sameID := token(other.ID, "same id", "cccccccc3333")
	sameID.ID = first.ID
	require.ErrorIs(t, s.Tokens().Create(ctx, sameID), store.ErrConflict, "the id is unique too")
	_, err := s.Tokens().GetByHash(ctx, "cccccccc3333")
	require.ErrorIs(t, err, store.ErrNotFound, "and the refused row was not written under its own hash")

	got, err := s.Tokens().GetByHash(ctx, "aaaaaaaa1111")
	require.NoError(t, err)
	require.Equal(t, first.ID, got.ID)
	require.Equal(t, u.ID, got.UserID, "and the refused row did not overwrite the one holding the id")
	require.Equal(t, "aaaaaaaa", got.Prefix)
	require.True(t, got.ExpiresAt.Equal(first.ExpiresAt))
	require.Nil(t, got.LastUsedAt)
	_, err = s.Tokens().GetByHash(ctx, "nope")
	require.ErrorIs(t, err, store.ErrNotFound)

	list, err := s.Tokens().ListByUser(ctx, u.ID)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, second.ID, list[0].ID, "newest first")
	none, err := s.Tokens().ListByUser(ctx, other.ID)
	require.NoError(t, err)
	require.Empty(t, none)

	used := T.Add(time.Minute)
	require.NoError(t, s.Tokens().TouchUsed(ctx, first.ID, used))
	got, err = s.Tokens().GetByHash(ctx, "aaaaaaaa1111")
	require.NoError(t, err)
	require.NotNil(t, got.LastUsedAt)
	require.True(t, got.LastUsedAt.Equal(used))
	require.ErrorIs(t, s.Tokens().TouchUsed(ctx, "missing", used), store.ErrNotFound)

	require.ErrorIs(t, s.Tokens().Delete(ctx, first.ID, other.ID), store.ErrNotFound, "another user's token is invisible")
	require.NoError(t, s.Tokens().Delete(ctx, first.ID, u.ID))
	require.ErrorIs(t, s.Tokens().Delete(ctx, first.ID, u.ID), store.ErrNotFound, "second delete")
	_, err = s.Tokens().GetByHash(ctx, "aaaaaaaa1111")
	require.ErrorIs(t, err, store.ErrNotFound)
}

func testGrants(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, known := user("gowner@example.com"), user("known@example.com")
	require.NoError(t, s.Users().Create(ctx, owner))
	require.NoError(t, s.Users().Create(ctx, known))
	st := site(owner.ID, "granted")
	st.Visibility = store.VisibilityRestricted
	require.NoError(t, s.Sites().Create(ctx, st))
	// A second restricted site, holding grants for the same addresses. Every assertion below that
	// names one site has these rows as the thing only its site_id clause excludes, so a query that
	// lost that clause fails here rather than passing against a store holding a single site.
	other := site(owner.ID, "granted-too")
	other.Visibility = store.VisibilityRestricted
	require.NoError(t, s.Sites().Create(ctx, other))

	// The fixture is arranged so that no natural order of the rows is the order ListBySite has to
	// return, which is what makes the ordering assertions rest on the ORDER BY. Each Add is made in
	// the reverse of that order, so insertion order disagrees; and absent@example.com, the newer of
	// this site's two grants, sorts before known@example.com, so an index walk of the primary key
	// disagrees too.
	//
	// An unknown address is stored unresolved.
	require.NoError(t, s.Grants().Add(ctx, &store.Grant{SiteID: st.ID, Email: "absent@example.com", AddedBy: owner.ID, AddedAt: T.Add(time.Minute)}))
	// A known address resolves at once, whatever case it arrives in.
	require.NoError(t, s.Grants().Add(ctx, &store.Grant{SiteID: st.ID, Email: "Known@Example.com", AddedBy: owner.ID, AddedAt: T}))
	require.ErrorIs(t, s.Grants().Add(ctx, &store.Grant{SiteID: st.ID, Email: "KNOWN@example.com", AddedBy: owner.ID, AddedAt: T}), store.ErrConflict,
		"the same address twice is one grant")
	// The same addresses on another site are other grants: a grant is per site, so the conflict above
	// is too. stranger is never invited anywhere else, which is what the resolve assertion needs.
	require.NoError(t, s.Grants().Add(ctx, &store.Grant{SiteID: other.ID, Email: "stranger@example.com", AddedBy: owner.ID, AddedAt: T}))
	require.NoError(t, s.Grants().Add(ctx, &store.Grant{SiteID: other.ID, Email: "known@example.com", AddedBy: owner.ID, AddedAt: T}))

	list, err := s.Grants().ListBySite(ctx, st.ID)
	require.NoError(t, err)
	require.Len(t, list, 2, "this site's grants, not the other site's")
	require.Equal(t, "known@example.com", list[0].Email, "stored canonical, oldest first")
	require.NotNil(t, list[0].UserID)
	require.Equal(t, known.ID, *list[0].UserID)
	require.Equal(t, store.RoleViewer, list[0].Role)
	require.Equal(t, owner.ID, list[0].AddedBy)
	require.True(t, list[0].AddedAt.Equal(T), "added_at round-trips, milliseconds included")
	require.Nil(t, list[1].UserID, "no user yet")

	has, err := s.Grants().Has(ctx, st.ID, known.ID)
	require.NoError(t, err)
	require.True(t, has)
	has, err = s.Grants().Has(ctx, st.ID, owner.ID)
	require.NoError(t, err)
	require.False(t, has, "the owner has no grant row; the owner's access is not a grant")

	// The invitee logs in: the row resolves and the grant opens.
	absent := user("absent@example.com")
	require.NoError(t, s.Users().Create(ctx, absent))
	require.NoError(t, s.Grants().ResolveForUser(ctx, absent.ID, "Absent@Example.com"))
	has, err = s.Grants().Has(ctx, st.ID, absent.ID)
	require.NoError(t, err)
	require.True(t, has)
	otherList, err := s.Grants().ListBySite(ctx, other.ID)
	require.NoError(t, err)
	require.Len(t, otherList, 2)
	require.Equal(t, "known@example.com", otherList[0].Email, "same instant, so the address breaks the tie")
	require.Equal(t, "stranger@example.com", otherList[1].Email)
	require.Nil(t, otherList[1].UserID, "one login resolves that person's address and no one else's")

	require.NoError(t, s.Grants().Remove(ctx, st.ID, "KNOWN@example.com"))
	left, err := s.Grants().ListBySite(ctx, st.ID)
	require.NoError(t, err)
	require.Len(t, left, 1, "removing one address is not removing the site's list")
	require.Equal(t, "absent@example.com", left[0].Email)
	require.ErrorIs(t, s.Grants().Remove(ctx, st.ID, "known@example.com"), store.ErrNotFound)
	has, err = s.Grants().Has(ctx, st.ID, known.ID)
	require.NoError(t, err)
	require.False(t, has, "removal is immediate")
	has, err = s.Grants().Has(ctx, other.ID, known.ID)
	require.NoError(t, err)
	require.True(t, has, "and it took this site's grant alone")

	require.NoError(t, s.Grants().DeleteBySite(ctx, st.ID))
	list, err = s.Grants().ListBySite(ctx, st.ID)
	require.NoError(t, err)
	require.Empty(t, list)
	otherList, err = s.Grants().ListBySite(ctx, other.ID)
	require.NoError(t, err)
	require.Len(t, otherList, 2, "and the other site keeps its own")
}

// slugsOf names a page of sites in the order it came back, so an ordering assertion reads as the
// list the caller would render rather than as a chain of index expressions.
func slugsOf(p store.Page[store.Site]) []string {
	out := make([]string, 0, len(p.Items))
	for _, s := range p.Items {
		out = append(out, s.Slug)
	}
	return out
}

// testSocial pins likes, bookmarks and comments, and it is arranged so that every clause in the
// three tables' queries has a row that only that clause excludes.
//
// Three sites and two members, because most of these statements filter on both a site and a user and
// a fixture with one of either proves nothing: a count that is right because there is only one site
// to attribute it to would be just as right with the site_id correlation deleted. So the two sites
// that carry rows carry different numbers of them, the two members react to different sites, and
// every deletion below is followed by an assertion that the rows it was not asked to take are
// still there.
func testSocial(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, a, b := user("so@example.com"), user("sa@example.com"), user("sb@example.com")
	for _, u := range []*store.User{owner, a, b} {
		require.NoError(t, s.Users().Create(ctx, u))
	}
	one, two, quiet := site(owner.ID, "one"), site(owner.ID, "two"), site(owner.ID, "quiet")
	for _, st := range []*store.Site{one, two, quiet} {
		require.NoError(t, s.Sites().Create(ctx, st))
	}

	// Likes. A second like is the same like, which the count has to say rather than the absence of an
	// error: a PUT that arrives twice is one reaction.
	require.NoError(t, s.Social().Like(ctx, one.ID, a.ID, T))
	sum, err := s.Social().Summaries(ctx, []string{one.ID}, a.ID)
	require.NoError(t, err)
	require.Equal(t, 1, sum[one.ID].Likes)
	require.NoError(t, s.Social().Like(ctx, one.ID, a.ID, T.Add(time.Minute)))
	sum, err = s.Social().Summaries(ctx, []string{one.ID}, a.ID)
	require.NoError(t, err)
	require.Equal(t, 1, sum[one.ID].Likes, "liking twice is one like")

	require.NoError(t, s.Social().Like(ctx, one.ID, b.ID, T))
	// b also likes another site, so Unlike below has a row that only its site_id clause spares and a
	// row that only its user_id clause spares.
	require.NoError(t, s.Social().Like(ctx, two.ID, b.ID, T))
	require.NoError(t, s.Social().Unlike(ctx, one.ID, b.ID))
	require.NoError(t, s.Social().Unlike(ctx, one.ID, b.ID), "unliking twice is not an error")
	require.NoError(t, s.Social().Unlike(ctx, quiet.ID, a.ID), "nor is unliking something never liked")
	sum, err = s.Social().Summaries(ctx, []string{one.ID, two.ID}, a.ID)
	require.NoError(t, err)
	require.Equal(t, 1, sum[one.ID].Likes, "the unlike took b's like on this site and left a's")
	require.Equal(t, 1, sum[two.ID].Likes, "and it left b's like on the other site alone")

	// Bookmarks, arranged the same way: each member has one the other does not, and b's bookmark on
	// site one is the row Unbookmark is asked for, with a's on the same site and b's on two others
	// as the rows it must not take.
	require.NoError(t, s.Social().Bookmark(ctx, one.ID, a.ID, T))
	require.NoError(t, s.Social().Bookmark(ctx, one.ID, a.ID, T.Add(time.Minute)))
	require.NoError(t, s.Social().Bookmark(ctx, two.ID, a.ID, T.Add(time.Hour)))
	require.NoError(t, s.Social().Bookmark(ctx, one.ID, b.ID, T.Add(30*time.Minute)))
	require.NoError(t, s.Social().Bookmark(ctx, two.ID, b.ID, T.Add(2*time.Hour)))
	require.NoError(t, s.Social().Bookmark(ctx, quiet.ID, b.ID, T.Add(3*time.Hour)))
	require.NoError(t, s.Social().Unbookmark(ctx, one.ID, b.ID))
	require.NoError(t, s.Social().Unbookmark(ctx, quiet.ID, a.ID), "removing a bookmark that was never made is not an error")

	// Comments. The other site's comment is older than every comment on this one, so a listing that
	// lost its site_id clause returns it first and fails the ordering assertion rather than depending
	// on which id sorts where.
	elsewhere := &store.Comment{ID: newID(), SiteID: two.ID, UserID: a.ID, Body: "elsewhere", CreatedAt: T.Add(-time.Hour)}
	require.NoError(t, s.Social().AddComment(ctx, elsewhere))
	require.ErrorIs(t, s.Social().AddComment(ctx, elsewhere), store.ErrConflict)
	var comments []*store.Comment
	for i := 0; i < 3; i++ {
		c := &store.Comment{ID: newID(), SiteID: one.ID, UserID: b.ID, Body: fmt.Sprintf("c%d", i), CreatedAt: T.Add(time.Duration(i) * time.Second)}
		require.NoError(t, s.Social().AddComment(ctx, c))
		comments = append(comments, c)
	}

	p1, err := s.Social().ListComments(ctx, one.ID, store.ListOptions{Limit: 2})
	require.NoError(t, err)
	require.Len(t, p1.Items, 2)
	require.Equal(t, "c0", p1.Items[0].Body, "oldest first, and this site's comments alone")
	require.Equal(t, "c1", p1.Items[1].Body)
	require.NotEmpty(t, p1.NextCursor)
	p2, err := s.Social().ListComments(ctx, one.ID, store.ListOptions{Limit: 2, Cursor: p1.NextCursor})
	require.NoError(t, err)
	require.Len(t, p2.Items, 1)
	require.Equal(t, "c2", p2.Items[0].Body)
	require.Empty(t, p2.NextCursor)
	_, err = s.Social().ListComments(ctx, one.ID, store.ListOptions{Cursor: "not-a-cursor!!"})
	require.ErrorIs(t, err, store.ErrInvalidCursor)
	otherComments, err := s.Social().ListComments(ctx, two.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Len(t, otherComments.Items, 1)
	require.Equal(t, "elsewhere", otherComments.Items[0].Body, "and the other site sees its own")

	last := comments[2]
	got, err := s.Social().GetComment(ctx, last.ID)
	require.NoError(t, err)
	require.Equal(t, last.ID, got.ID, "the comment asked for, not whichever row the table hands over first")
	require.Equal(t, one.ID, got.SiteID)
	require.Equal(t, b.ID, got.UserID)
	require.Equal(t, "c2", got.Body)
	require.True(t, got.CreatedAt.Equal(last.CreatedAt), "created_at round-trips, milliseconds included")
	_, err = s.Social().GetComment(ctx, newID())
	require.ErrorIs(t, err, store.ErrNotFound)

	require.NoError(t, s.Social().DeleteComment(ctx, last.ID))
	require.ErrorIs(t, s.Social().DeleteComment(ctx, last.ID), store.ErrNotFound)
	_, err = s.Social().GetComment(ctx, last.ID)
	require.ErrorIs(t, err, store.ErrNotFound)
	left, err := s.Social().ListComments(ctx, one.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Len(t, left.Items, 2, "deleting one comment is not deleting the site's thread")
	require.Equal(t, []string{"c0", "c1"}, []string{left.Items[0].Body, left.Items[1].Body})
	otherComments, err = s.Social().ListComments(ctx, two.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Len(t, otherComments.Items, 1, "and it left the other site's alone")

	// One query for a page: counts for everyone, two facts for the viewer, zeroes for a quiet site.
	// The two sites carrying rows carry different numbers of them, so a count that lost its site_id
	// correlation and answered with the table's total is wrong for both.
	sum, err = s.Social().Summaries(ctx, []string{one.ID, two.ID, quiet.ID}, a.ID)
	require.NoError(t, err)
	require.Len(t, sum, 3)
	require.Equal(t, store.SocialSummary{Likes: 1, Comments: 2, LikedByMe: true, BookmarkedByMe: true}, sum[one.ID])
	require.Equal(t, store.SocialSummary{Likes: 1, Comments: 1, LikedByMe: false, BookmarkedByMe: true}, sum[two.ID],
		"a bookmarked this one without liking it, so the two viewer facts cannot be one column read twice")
	require.Equal(t, store.SocialSummary{}, sum[quiet.ID], "present, with zeroes")

	// The same three sites through b's eyes. The counts are the same because they are everyone's, and
	// both viewer facts differ on every site, which is what says they are about the asking user.
	asB, err := s.Social().Summaries(ctx, []string{one.ID, two.ID, quiet.ID}, b.ID)
	require.NoError(t, err)
	require.Equal(t, store.SocialSummary{Likes: 1, Comments: 2}, asB[one.ID], "b unliked this and unbookmarked it")
	require.Equal(t, store.SocialSummary{Likes: 1, Comments: 1, LikedByMe: true, BookmarkedByMe: true}, asB[two.ID])
	require.Equal(t, store.SocialSummary{BookmarkedByMe: true}, asB[quiet.ID], "a site with no reactions can still be bookmarked")

	only, err := s.Social().Summaries(ctx, []string{two.ID}, a.ID)
	require.NoError(t, err)
	require.Len(t, only, 1, "the answer covers the ids asked for and no others")
	none, err := s.Social().Summaries(ctx, nil, a.ID)
	require.NoError(t, err)
	require.Empty(t, none)

	// Bookmarks are private: each member's list is their own, newest bookmark first.
	marks, err := s.Social().ListBookmarked(ctx, a.ID, store.ListOptions{Limit: 10, VisibleTo: a.ID})
	require.NoError(t, err)
	require.Equal(t, []string{"two", "one"}, slugsOf(marks))
	marksB, err := s.Social().ListBookmarked(ctx, b.ID, store.ListOptions{Limit: 10, VisibleTo: b.ID})
	require.NoError(t, err)
	require.Equal(t, []string{"quiet", "two"}, slugsOf(marksB), "b's own bookmarks, and not the one b removed")

	// Paging walks the same order across the boundary.
	first, err := s.Social().ListBookmarked(ctx, a.ID, store.ListOptions{Limit: 1, VisibleTo: a.ID})
	require.NoError(t, err)
	require.Equal(t, []string{"two"}, slugsOf(first))
	require.NotEmpty(t, first.NextCursor)
	second, err := s.Social().ListBookmarked(ctx, a.ID, store.ListOptions{Limit: 1, VisibleTo: a.ID, Cursor: first.NextCursor})
	require.NoError(t, err)
	require.Equal(t, []string{"one"}, slugsOf(second))
	require.Empty(t, second.NextCursor)
	_, err = s.Social().ListBookmarked(ctx, a.ID, store.ListOptions{Cursor: "not-a-cursor!!"})
	require.ErrorIs(t, err, store.ErrInvalidCursor)

	// A bookmark on a site the member may no longer see is not listed, and the row is the only one
	// visibility excludes: it is still live and still theirs.
	require.NoError(t, s.Sites().SetVisibility(ctx, two.ID, store.VisibilityPrivate, T))
	marks, err = s.Social().ListBookmarked(ctx, a.ID, store.ListOptions{Limit: 10, VisibleTo: a.ID})
	require.NoError(t, err)
	require.Equal(t, []string{"one"}, slugsOf(marks))
	marksB, err = s.Social().ListBookmarked(ctx, b.ID, store.ListOptions{Limit: 10, VisibleTo: b.ID})
	require.NoError(t, err)
	require.Equal(t, []string{"quiet"}, slugsOf(marksB))
	admin, err := s.Social().ListBookmarked(ctx, a.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, []string{"two", "one"}, slugsOf(admin), "an admin caller sets no VisibleTo and the clause is not applied")

	// Nor is one on a deleted site, to a member or to an admin.
	require.NoError(t, s.Sites().SoftDelete(ctx, one.ID, store.ReasonDeleted, T))
	marks, err = s.Social().ListBookmarked(ctx, a.ID, store.ListOptions{Limit: 10, VisibleTo: a.ID})
	require.NoError(t, err)
	require.Empty(t, marks.Items)
	admin, err = s.Social().ListBookmarked(ctx, a.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, []string{"two"}, slugsOf(admin), "the deleted row is gone from the admin list too, and only that one")

	// The purge takes all three kinds for the site it names, and nothing belonging to another.
	require.NoError(t, s.Social().DeleteBySite(ctx, one.ID))
	sum, err = s.Social().Summaries(ctx, []string{one.ID, two.ID}, a.ID)
	require.NoError(t, err)
	require.Equal(t, store.SocialSummary{}, sum[one.ID], "likes, comments and this viewer's bookmark, all gone")
	require.Equal(t, store.SocialSummary{Likes: 1, Comments: 1, LikedByMe: false, BookmarkedByMe: true}, sum[two.ID],
		"and the other site keeps its own")
	gone, err := s.Social().ListComments(ctx, one.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Empty(t, gone.Items)
	otherComments, err = s.Social().ListComments(ctx, two.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Len(t, otherComments.Items, 1)
	marksB, err = s.Social().ListBookmarked(ctx, b.ID, store.ListOptions{Limit: 10, VisibleTo: b.ID})
	require.NoError(t, err)
	require.Equal(t, []string{"quiet"}, slugsOf(marksB), "and another member's bookmarks elsewhere")
}
