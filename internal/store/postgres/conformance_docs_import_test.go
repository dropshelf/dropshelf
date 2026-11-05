package postgres

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

var importLimits = store.DocLimits{MaxCollectionsPerDrop: 2, MaxDocsPerDrop: 5, MaxBytesPerDrop: 4096, MaxDocBytes: 512}

// importDrop is docDrop with two votes the member wrote, v1 and v2, as an export would have them.
func importDrop(t *testing.T, s store.Store) (owner, member *store.User, st *store.Drop, v1, v2 *store.Doc) {
	t.Helper()
	owner, member, st = docDrop(t, s)
	ctx := context.Background()
	mk := func(id, data string) *store.Doc {
		d, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "votes", ID: id, Data: raw(data), CreatedBy: member.ID, UpdatedBy: member.ID, CreatedAt: T, UpdatedAt: T},
			store.Actor{UserID: member.ID}, importLimits)
		require.NoError(t, err)
		return d
	}
	return owner, member, st, mk("v1", `{"place":"Taco Truck","score":1.0}`), mk("v2", `{"place":"Noodles"}`)
}

func testDocImport(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, member, st, v1, v2 := importDrop(t, s)
	ownerActor := store.Actor{UserID: owner.ID, Editor: true}
	now := T.Add(time.Hour)
	imp := func(docs []store.ImportDoc, opt store.ImportOptions) (store.ImportResult, error) {
		return s.Docs().Import(ctx, st.ID, "votes", docs, ownerActor, now, importLimits, opt)
	}

	// An export imported straight back: other key order, 1 for 1.0, and the rev it was read with.
	res, err := imp([]store.ImportDoc{
		{Line: 1, ID: "v1", Rev: v1.Rev, Data: raw(`{"score":1,"place":"Taco Truck"}`)},
		{Line: 2, ID: "v2", Rev: v2.Rev, Data: raw(`{"place":"Noodles"}`)},
	}, store.ImportOptions{})
	require.NoError(t, err)
	require.True(t, res.Applied)
	require.Equal(t, 2, res.Unchanged)
	got, err := s.Docs().Get(ctx, st.ID, "votes", "v1")
	require.NoError(t, err)
	require.Equal(t, v1.Rev, got.Rev, "unchanged keeps its rev")

	// A transform: one replaced, one new with no rev, one deleted since the read and recreated.
	require.NoError(t, s.Docs().Delete(ctx, st.ID, "votes", "v2", ownerActor))
	res, err = imp([]store.ImportDoc{
		{Line: 1, ID: "v1", Rev: v1.Rev, Data: raw(`{"place":"Taco Truck","score":2}`)},
		{Line: 2, ID: "v2", Rev: v2.Rev, Data: raw(`{"place":"Noodles"}`), CreatedBy: member.ID},
		{Line: 3, ID: "v3", Data: raw(`{"place":"Pizza"}`)},
	}, store.ImportOptions{KeepAuthors: true})
	require.NoError(t, err)
	require.True(t, res.Applied)
	require.Equal(t, 1, res.Replaced)
	require.Equal(t, 1, res.Recreated)
	require.Equal(t, 1, res.Created)
	require.Equal(t, 3, res.After.Docs)
	cur1, err := s.Docs().Get(ctx, st.ID, "votes", "v1")
	require.NoError(t, err)
	require.Greater(t, cur1.Rev, v1.Rev)
	require.Equal(t, member.ID, cur1.CreatedBy, "an existing document keeps its author")
	require.Equal(t, owner.ID, cur1.UpdatedBy)
	require.True(t, cur1.UpdatedAt.Equal(now))
	got, err = s.Docs().Get(ctx, st.ID, "votes", "v2")
	require.NoError(t, err)
	require.Equal(t, member.ID, got.CreatedBy, "an owner's import keeps the line's author")

	// A visitor's write between the read and the import is a conflict; force overwrites it.
	visited, err := s.Docs().Patch(ctx, st.ID, "votes", "v1", raw(`{"score":9}`), store.Actor{UserID: member.ID}, T, importLimits)
	require.NoError(t, err)
	stale := []store.ImportDoc{{Line: 1, ID: "v1", Rev: cur1.Rev, Data: raw(`{"place":"Taco Truck","score":3}`)}}
	res, err = imp(stale, store.ImportOptions{})
	require.NoError(t, err)
	require.False(t, res.Applied)
	require.Equal(t, []store.DocConflict{{ID: "v1", Read: cur1.Rev, Stored: visited.Rev}}, res.Conflicts)
	require.Equal(t, 3, res.After.Docs, "a refused import still reports the drop as it stands")
	still, err := s.Docs().Get(ctx, st.ID, "votes", "v1")
	require.NoError(t, err)
	require.Equal(t, visited.Rev, still.Rev, "a conflict writes nothing")
	res, err = imp(stale, store.ImportOptions{Force: true})
	require.NoError(t, err)
	require.True(t, res.Applied)
	require.Equal(t, 1, res.Replaced)

	// A visitor's write that left the data as the line has it is not a conflict.
	forced, err := s.Docs().Get(ctx, st.ID, "votes", "v1")
	require.NoError(t, err)
	res, err = imp([]store.ImportDoc{{Line: 1, ID: "v1", Rev: cur1.Rev, Data: forced.Data}}, store.ImportOptions{})
	require.NoError(t, err)
	require.True(t, res.Applied)
	require.Equal(t, 1, res.Unchanged)
	require.Empty(t, res.Conflicts)

	// A dry run reports and writes nothing.
	res, err = imp([]store.ImportDoc{{Line: 1, ID: "v9", Data: raw(`{"place":"Dry"}`)}}, store.ImportOptions{DryRun: true})
	require.NoError(t, err)
	require.False(t, res.Applied)
	require.Equal(t, 1, res.Created)
	_, err = s.Docs().Get(ctx, st.ID, "votes", "v9")
	require.ErrorIs(t, err, store.ErrNotFound)
}

// An editor imports as themselves, and never under a member's own id.
func testDocImportAuthorship(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, member, st, _, _ := importDrop(t, s)
	editor := store.Actor{UserID: member.ID, Editor: true}

	res, err := s.Docs().Import(ctx, st.ID, "votes", []store.ImportDoc{
		{Line: 1, ID: "n1", Data: raw(`{}`), CreatedBy: owner.ID, CreatedAt: T},
	}, editor, T.Add(time.Hour), importLimits, store.ImportOptions{})
	require.NoError(t, err)
	require.True(t, res.Applied)
	require.Equal(t, 1, res.AuthoredByYou)
	got, err := s.Docs().Get(ctx, st.ID, "votes", "n1")
	require.NoError(t, err)
	require.Equal(t, member.ID, got.CreatedBy, "an editor's new document is theirs")
	require.True(t, got.CreatedAt.Equal(T.Add(time.Hour)), "and created now")

	res, err = s.Docs().Import(ctx, st.ID, "votes", []store.ImportDoc{
		{Line: 4, ID: owner.ID, Data: raw(`{}`), CreatedBy: owner.ID},
	}, editor, T, importLimits, store.ImportOptions{})
	require.NoError(t, err)
	require.False(t, res.Applied)
	require.Equal(t, []store.LineError{{Line: 4, Reason: "the id is another member's user id"}}, res.Errors)
	require.Zero(t, res.AuthoredByYou, "a refused line is not counted")

	res, err = s.Docs().Import(ctx, st.ID, "votes", []store.ImportDoc{
		{Line: 2, ID: "n2", Data: raw(`{}`), CreatedBy: "NOBODY"},
	}, store.Actor{UserID: owner.ID, Editor: true}, T, importLimits, store.ImportOptions{KeepAuthors: true})
	require.NoError(t, err)
	require.Equal(t, []store.LineError{{Line: 2, Reason: "createdBy is not an existing user"}}, res.Errors)

	res, err = s.Docs().Import(ctx, st.ID, "votes", []store.ImportDoc{
		{Line: 3, ID: member.ID, Data: raw(`{}`), CreatedBy: member.ID},
	}, store.Actor{UserID: owner.ID, Editor: true}, T, importLimits, store.ImportOptions{KeepAuthors: true})
	require.NoError(t, err)
	require.True(t, res.Applied, "an owner restores a member's own document under the member's id")
}

// The drop's totals, checked once on the final state, and the collection cap on a new collection.
func testDocImportLimits(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, _, st, _, _ := importDrop(t, s)
	by := store.Actor{UserID: owner.ID, Editor: true}
	var qe *store.QuotaExceeded

	res, err := s.Docs().Import(ctx, st.ID, "votes", []store.ImportDoc{
		{Line: 1, ID: "big", Data: raw(`{"s":"` + strings.Repeat("x", 600) + `"}`)},
	}, by, T, importLimits, store.ImportOptions{})
	require.NoError(t, err)
	require.Equal(t, []store.LineError{{Line: 1, Reason: "the document is over maxDocBytes"}}, res.Errors)

	four := []store.ImportDoc{{Line: 1, ID: "a", Data: raw(`{}`)}, {Line: 2, ID: "b", Data: raw(`{}`)}, {Line: 3, ID: "c", Data: raw(`{}`)}, {Line: 4, ID: "d", Data: raw(`{}`)}}
	res, err = s.Docs().Import(ctx, st.ID, "votes", four, by, T, importLimits, store.ImportOptions{})
	require.ErrorAs(t, err, &qe, "two stored and four new is over five")
	require.Equal(t, "docs", qe.Quota)
	require.False(t, res.Applied)
	u, err := s.Docs().Usage(ctx, st.ID)
	require.NoError(t, err)
	require.Equal(t, 2, u.Docs, "nothing was written")

	_, err = s.Docs().Import(ctx, st.ID, "config", []store.ImportDoc{{Line: 1, ID: "c", Data: raw(`{}`)}}, by, T, importLimits, store.ImportOptions{})
	require.NoError(t, err, "a second collection fits a cap of two")
	_, err = s.Docs().Import(ctx, st.ID, "third", []store.ImportDoc{{Line: 1, ID: "c", Data: raw(`{}`)}}, by, T, importLimits, store.ImportOptions{})
	require.ErrorAs(t, err, &qe)
	require.Equal(t, "collections", qe.Quota)
	_, err = s.Docs().Import(ctx, st.ID, "votes", []store.ImportDoc{{Line: 1, ID: "e", Data: raw(`{"pad":"` + strings.Repeat("x", 100) + `"}`)}}, by, T, importLimits, store.ImportOptions{})
	require.NoError(t, err, "an existing collection still takes documents at the cap")

	// A drop an admin's lowered caps left over its limits can still be shrunk.
	tight := importLimits
	tight.MaxDocsPerDrop, tight.MaxBytesPerDrop = 1, 10
	res, err = s.Docs().Import(ctx, st.ID, "votes", []store.ImportDoc{{Line: 1, ID: "e", Data: raw(`{}`)}}, by, T, tight, store.ImportOptions{})
	require.NoError(t, err)
	require.True(t, res.Applied)
	stats, err := s.Docs().Collections(ctx, st.ID)
	require.NoError(t, err)
	var sum int64
	for _, c := range stats {
		sum += c.Bytes
	}
	require.Equal(t, sum, res.After.Bytes, "the usage row follows replaces and creates")

	// Growing bytes past the cap is refused, and the result still says where the drop stands.
	res, err = s.Docs().Import(ctx, st.ID, "votes", []store.ImportDoc{{Line: 1, ID: "e", Data: raw(`{"grow":1}`)}}, by, T, tight, store.ImportOptions{})
	require.ErrorAs(t, err, &qe)
	require.Equal(t, "bytes", qe.Quota)
	require.Equal(t, 4, res.After.Docs)
}

func testDocDeleteDocs(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	_, member, st, v1, v2 := importDrop(t, s)

	// A rev that moved is a conflict, and a conflict deletes nothing, the other target included.
	moved, err := s.Docs().Patch(ctx, st.ID, "votes", "v2", raw(`{"score":4}`), store.Actor{UserID: member.ID}, T, importLimits)
	require.NoError(t, err)
	res, err := s.Docs().DeleteDocs(ctx, st.ID, "votes", []store.DocTarget{{ID: "v1", Rev: v1.Rev}, {ID: "v2", Rev: v2.Rev}}, false)
	require.NoError(t, err)
	require.Zero(t, res.Deleted)
	require.Equal(t, []store.DocConflict{{ID: "v2", Read: v2.Rev, Stored: moved.Rev}}, res.Conflicts)
	_, err = s.Docs().Get(ctx, st.ID, "votes", "v1")
	require.NoError(t, err)

	// Forced, both go; a missing id is reported, not refused; the usage row follows.
	res, err = s.Docs().DeleteDocs(ctx, st.ID, "votes", []store.DocTarget{{ID: "v1", Rev: v1.Rev}, {ID: "v2", Rev: v2.Rev}, {ID: "gone"}}, true)
	require.NoError(t, err)
	require.Equal(t, 2, res.Deleted)
	require.Equal(t, []string{"gone"}, res.Missing)
	u, err := s.Docs().Usage(ctx, st.ID)
	require.NoError(t, err)
	require.Equal(t, 0, u.Docs)
	require.Zero(t, u.Bytes)

	// A rerun finds them all missing.
	res, err = s.Docs().DeleteDocs(ctx, st.ID, "votes", []store.DocTarget{{ID: "v1"}, {ID: "v2"}}, false)
	require.NoError(t, err)
	require.Zero(t, res.Deleted)
	require.Equal(t, []string{"v1", "v2"}, res.Missing)
}

// A target named twice deletes its document once and frees its bytes once; Rev 0 deletes whatever
// is stored; another collection's document of the same id is left alone; Missing is reported beside
// a conflict.
func testDocDeleteDocsEdges(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, member, st, v1, _ := importDrop(t, s)
	_, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "other", ID: "v1", Data: raw(`{}`), CreatedBy: owner.ID, UpdatedBy: owner.ID, CreatedAt: T, UpdatedAt: T},
		store.Actor{UserID: owner.ID, Editor: true}, importLimits)
	require.NoError(t, err)

	res, err := s.Docs().DeleteDocs(ctx, st.ID, "votes", []store.DocTarget{{ID: "v1", Rev: v1.Rev + 1000}, {ID: "nope"}}, false)
	require.NoError(t, err)
	require.Len(t, res.Conflicts, 1)
	require.Equal(t, []string{"nope"}, res.Missing, "missing is reported beside a conflict")

	_, err = s.Docs().Patch(ctx, st.ID, "votes", "v1", raw(`{"moved":true}`), store.Actor{UserID: member.ID}, T, importLimits)
	require.NoError(t, err)
	res, err = s.Docs().DeleteDocs(ctx, st.ID, "votes", []store.DocTarget{{ID: "v1"}, {ID: "v1"}}, false)
	require.NoError(t, err)
	require.Equal(t, 1, res.Deleted, "rev 0 deletes what is stored, and a repeated id counts once")
	u, err := s.Docs().Usage(ctx, st.ID)
	require.NoError(t, err)
	require.Equal(t, 2, u.Docs, "v2 and the other collection's v1 remain")
	stats, err := s.Docs().Collections(ctx, st.ID)
	require.NoError(t, err)
	var sum int64
	for _, c := range stats {
		sum += c.Bytes
	}
	require.Equal(t, sum, u.Bytes, "the usage row stays exact")
	_, err = s.Docs().Get(ctx, st.ID, "other", "v1")
	require.NoError(t, err, "another collection is left alone")
}

// An import over a limit still reports everything wrong with its lines, so the handler can say
// what is wrong before what is too big: a line refused after the crossing line, and a conflict
// beside a bytes quota.
func testDocImportReportsEverythingOverALimit(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, member, st, v1, _ := importDrop(t, s)
	by := store.Actor{UserID: owner.ID, Editor: true}
	_, err := s.Docs().Patch(ctx, st.ID, "votes", "v1", raw(`{"moved":true}`), store.Actor{UserID: member.ID}, T, importLimits)
	require.NoError(t, err)
	var qe *store.QuotaExceeded

	var many []store.ImportDoc
	for i := range 10 {
		many = append(many, store.ImportDoc{Line: i + 1, ID: fmt.Sprintf("m%d", i), Data: raw(`{}`)})
	}
	many = append(many, store.ImportDoc{Line: 11, ID: "late", Data: raw(`{}`), CreatedBy: "NOBODY"})
	res, err := s.Docs().Import(ctx, st.ID, "votes", many, by, T, importLimits, store.ImportOptions{KeepAuthors: true})
	require.ErrorAs(t, err, &qe)
	require.Equal(t, "docs", qe.Quota)
	require.Equal(t, []store.LineError{{Line: 11, Reason: "createdBy is not an existing user"}}, res.Errors, "the line past the crossing is checked")

	big := []store.ImportDoc{{Line: 1, ID: "v1", Rev: v1.Rev, Data: raw(`{"x":1}`)}, {Line: 2, ID: "pad", Data: raw(`{"s":"` + strings.Repeat("x", 400) + `"}`)}}
	tight := importLimits
	tight.MaxBytesPerDrop = 100
	res, err = s.Docs().Import(ctx, st.ID, "votes", big, by, T, tight, store.ImportOptions{})
	require.ErrorAs(t, err, &qe, "a conflict does not hide the bytes quota")
	require.Equal(t, "bytes", qe.Quota)
	require.Len(t, res.Conflicts, 1)
	u, err := s.Docs().Usage(ctx, st.ID)
	require.NoError(t, err)
	require.Equal(t, 2, u.Docs, "nothing was written")
}
