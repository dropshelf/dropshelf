package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

var docLimits = store.DocLimits{MaxCollectionsPerDrop: 3, MaxDocsPerDrop: 4, MaxDocsPerMember: 3, MaxBytesPerDrop: 4096, MaxDocBytes: 512}

func docDrop(t *testing.T, s store.Store) (*store.User, *store.User, *store.Drop) {
	t.Helper()
	ctx := context.Background()
	owner, member := user("owner@example.com"), user("member@example.com")
	require.NoError(t, s.Users().Create(ctx, owner))
	require.NoError(t, s.Users().Create(ctx, member))
	st := newDrop(owner.ID, "lunch")
	require.NoError(t, s.Drops().Create(ctx, st))
	return owner, member, st
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func testDocs(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, member, st := docDrop(t, s)
	by := store.Actor{UserID: member.ID}

	d, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "votes", ID: "v1", Data: raw(`{"place":"Taco Truck","score":3}`), CreatedBy: member.ID, UpdatedBy: member.ID, CreatedAt: T, UpdatedAt: T}, by, docLimits)
	require.NoError(t, err)
	require.Positive(t, d.Rev)
	require.JSONEq(t, `{"place":"Taco Truck","score":3}`, string(d.Data))
	got, err := s.Docs().Get(ctx, st.ID, "votes", "v1")
	require.NoError(t, err)
	require.Equal(t, d.Rev, got.Rev)
	require.True(t, got.CreatedAt.Equal(T))

	_, err = s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "votes", ID: "v1", Data: raw(`{}`), CreatedBy: member.ID, UpdatedBy: member.ID, CreatedAt: T, UpdatedAt: T}, by, docLimits)
	require.ErrorIs(t, err, store.ErrConflict, "the id exists")
	_, err = s.Docs().Get(ctx, st.ID, "votes", "nope")
	require.ErrorIs(t, err, store.ErrNotFound)

	// Patch: a shallow merge; null removes the key it names and leaves a stored null and a nested
	// null alone. The revision grows.
	seeded, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "votes", ID: "v2", Data: raw(`{"a":1,"b":null,"c":{"d":null},"gone":true}`), CreatedBy: member.ID, UpdatedBy: member.ID, CreatedAt: T, UpdatedAt: T}, by, docLimits)
	require.NoError(t, err)
	p, err := s.Docs().Patch(ctx, st.ID, "votes", "v2", raw(`{"gone":null,"e":5}`), by, T.Add(time.Second), docLimits)
	require.NoError(t, err)
	require.JSONEq(t, `{"a":1,"b":null,"c":{"d":null},"e":5}`, string(p.Data))
	require.Greater(t, p.Rev, seeded.Rev)
	require.True(t, p.UpdatedAt.Equal(T.Add(time.Second)))
	require.Equal(t, member.ID, p.UpdatedBy)

	// Put replaces whole, creates when absent, and says which it did.
	put, created, err := s.Docs().Put(ctx, st.ID, "votes", "v2", raw(`{"only":"this"}`), by, T.Add(2*time.Second), docLimits)
	require.NoError(t, err)
	require.False(t, created)
	require.JSONEq(t, `{"only":"this"}`, string(put.Data))
	require.Greater(t, put.Rev, p.Rev)
	_, created, err = s.Docs().Put(ctx, st.ID, "votes", "v3", raw(`{"new":true}`), by, T, docLimits)
	require.NoError(t, err)
	require.True(t, created)

	require.NoError(t, s.Docs().Delete(ctx, st.ID, "votes", "v3", by))
	require.ErrorIs(t, s.Docs().Delete(ctx, st.ID, "votes", "v3", by), store.ErrNotFound)
	_ = owner
}

func testDocOwnership(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, member, st := docDrop(t, s)
	mine := store.Actor{UserID: member.ID}
	other := store.Actor{UserID: owner.ID}
	manager := store.Actor{UserID: owner.ID, Editor: true}
	_, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "c", ID: "d", Data: raw(`{"x":1}`), CreatedBy: member.ID, UpdatedBy: member.ID, CreatedAt: T, UpdatedAt: T}, mine, docLimits)
	require.NoError(t, err)
	_, err = s.Docs().Patch(ctx, st.ID, "c", "d", raw(`{"x":2}`), other, T, docLimits)
	require.ErrorIs(t, err, store.ErrForbidden, "another member may not update it")
	_, _, err = s.Docs().Put(ctx, st.ID, "c", "d", raw(`{"x":2}`), other, T, docLimits)
	require.ErrorIs(t, err, store.ErrForbidden)
	require.ErrorIs(t, s.Docs().Delete(ctx, st.ID, "c", "d", other), store.ErrForbidden)
	_, err = s.Docs().Patch(ctx, st.ID, "c", "d", raw(`{"x":3}`), manager, T, docLimits)
	require.NoError(t, err, "the owner or an admin may")
	require.NoError(t, s.Docs().Delete(ctx, st.ID, "c", "d", manager))

	// A stale update after a manager's delete and another member's recreate of the same id meets
	// the new row's created_by and is refused, never applied.
	_, err = s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "c", ID: "d", Data: raw(`{"theirs":true}`), CreatedBy: owner.ID, UpdatedBy: owner.ID, CreatedAt: T, UpdatedAt: T}, other, docLimits)
	require.NoError(t, err)
	_, err = s.Docs().Patch(ctx, st.ID, "c", "d", raw(`{"mine":true}`), mine, T, docLimits)
	require.ErrorIs(t, err, store.ErrForbidden)
	got, err := s.Docs().Get(ctx, st.ID, "c", "d")
	require.NoError(t, err)
	require.JSONEq(t, `{"theirs":true}`, string(got.Data))

	// A user's id is that user's (design section 5.3): only they create under it, a manager included,
	// but a manager may still replace what they put there.
	_, err = s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "c", ID: member.ID, Data: raw(`{}`), CreatedBy: owner.ID, UpdatedBy: owner.ID, CreatedAt: T, UpdatedAt: T}, manager, docLimits)
	require.ErrorIs(t, err, store.ErrReservedID)
	_, _, err = s.Docs().Put(ctx, st.ID, "c", member.ID, raw(`{}`), manager, T, docLimits)
	require.ErrorIs(t, err, store.ErrReservedID)
	_, created, err := s.Docs().Put(ctx, st.ID, "c", member.ID, raw(`{"mine":1}`), mine, T, docLimits)
	require.NoError(t, err)
	require.True(t, created, "their own slot")
	_, created, err = s.Docs().Put(ctx, st.ID, "c", member.ID, raw(`{"by":"manager"}`), manager, T, docLimits)
	require.NoError(t, err)
	require.False(t, created, "a manager replaces it")
}

// A shared collection lets anyone who can open the drop change and delete its documents, not only
// their creator. A document under a member's own id stays that member's, and other collections of
// the drop are untouched.
func testDocSharedCollections(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, member, st := docDrop(t, s)
	mine := store.Actor{UserID: member.ID}
	other := store.Actor{UserID: owner.ID}
	manager := store.Actor{UserID: owner.ID, Editor: true}
	lim := store.DocLimits{MaxCollectionsPerDrop: 10, MaxDocsPerDrop: 100, MaxDocsPerMember: 100, MaxBytesPerDrop: 1 << 20, MaxDocBytes: 4096}
	create := func(coll, id, data string) {
		t.Helper()
		_, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: coll, ID: id, Data: raw(data), CreatedBy: member.ID, UpdatedBy: member.ID, CreatedAt: T, UpdatedAt: T}, mine, lim)
		require.NoError(t, err)
	}
	create("items", "a", `{"text":"Tag the release"}`)
	create("items", "b", `{"text":"Write the notes"}`)
	create("items", "c", `{"text":"Tell the team"}`)
	create("notes", "n", `{"text":"mine"}`)
	create("items", member.ID, `{"seat":4}`)

	_, err := s.Docs().Patch(ctx, st.ID, "items", "a", raw(`{"done":true}`), other, T, lim)
	require.ErrorIs(t, err, store.ErrForbidden, "not shared yet")

	changed, err := s.Docs().SetShared(ctx, st.ID, "items", true, owner.ID, T)
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = s.Docs().SetShared(ctx, st.ID, "items", true, owner.ID, T.Add(time.Hour))
	require.NoError(t, err)
	require.False(t, changed, "sharing it twice changes nothing")

	p, err := s.Docs().Patch(ctx, st.ID, "items", "a", raw(`{"done":true}`), other, T.Add(time.Second), lim)
	require.NoError(t, err, "another member updates it")
	require.Equal(t, owner.ID, p.UpdatedBy, "and is the one recorded")
	require.Equal(t, member.ID, p.CreatedBy)
	_, created, err := s.Docs().Put(ctx, st.ID, "items", "b", raw(`{"text":"Write the release notes"}`), other, T, lim)
	require.NoError(t, err, "replaces it")
	require.False(t, created)
	require.NoError(t, s.Docs().Delete(ctx, st.ID, "items", "c", other), "and deletes it")

	_, err = s.Docs().Patch(ctx, st.ID, "notes", "n", raw(`{"x":1}`), other, T, lim)
	require.ErrorIs(t, err, store.ErrForbidden, "another collection of the drop is not shared")

	// A member's own id is still that member's, shared or not.
	_, err = s.Docs().Patch(ctx, st.ID, "items", member.ID, raw(`{"seat":9}`), other, T, lim)
	require.ErrorIs(t, err, store.ErrForbidden)
	_, _, err = s.Docs().Put(ctx, st.ID, "items", member.ID, raw(`{"seat":9}`), other, T, lim)
	require.ErrorIs(t, err, store.ErrForbidden)
	require.ErrorIs(t, s.Docs().Delete(ctx, st.ID, "items", member.ID, other), store.ErrForbidden)
	_, err = s.Docs().Patch(ctx, st.ID, "items", member.ID, raw(`{"seat":5}`), manager, T, lim)
	require.NoError(t, err, "an editor still may")

	// The listing says which collections are shared, one with no documents included.
	_, err = s.Docs().SetShared(ctx, st.ID, "empty", true, owner.ID, T)
	require.NoError(t, err)
	stats, err := s.Docs().Collections(ctx, st.ID)
	require.NoError(t, err)
	got := map[string]store.CollectionStat{}
	for _, c := range stats {
		got[c.Name] = c
	}
	require.Len(t, stats, 3)
	require.Equal(t, []string{"empty", "items", "notes"}, []string{stats[0].Name, stats[1].Name, stats[2].Name}, "by name")
	require.True(t, got["empty"].Shared)
	require.Zero(t, got["empty"].Docs)
	require.True(t, got["items"].Shared)
	require.Equal(t, 3, got["items"].Docs)
	require.False(t, got["notes"].Shared)

	// A wipe empties the collection and keeps its rule; unsharing restores the default.
	_, err = s.Docs().DeleteCollection(ctx, st.ID, "items")
	require.NoError(t, err)
	create("items", "z", `{"text":"again"}`)
	_, err = s.Docs().Patch(ctx, st.ID, "items", "z", raw(`{"done":true}`), other, T, lim)
	require.NoError(t, err, "still shared after a wipe")
	changed, err = s.Docs().SetShared(ctx, st.ID, "items", false, owner.ID, T)
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = s.Docs().SetShared(ctx, st.ID, "items", false, owner.ID, T)
	require.NoError(t, err)
	require.False(t, changed)
	_, err = s.Docs().Patch(ctx, st.ID, "items", "z", raw(`{"done":false}`), other, T, lim)
	require.ErrorIs(t, err, store.ErrForbidden, "the creator's again")
}

func testDocQuotas(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, member, st := docDrop(t, s)
	mine := store.Actor{UserID: member.ID}
	create := func(collection, id string, data string, by store.Actor) error {
		_, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: collection, ID: id, Data: raw(data), CreatedBy: by.UserID, UpdatedBy: by.UserID, CreatedAt: T, UpdatedAt: T}, by, docLimits)
		return err
	}
	var qe *store.QuotaExceeded

	require.ErrorIs(t, create("c", "big", `{"s":"`+strings.Repeat("x", 600)+`"}`, mine), store.ErrDocTooLarge)

	require.NoError(t, create("a", "1", `{}`, mine))
	require.NoError(t, create("b", "2", `{}`, mine))
	require.NoError(t, create("c", "3", `{}`, mine))
	require.ErrorAs(t, create("d", "4", `{}`, mine), &qe, "a fourth collection")
	require.Equal(t, "collections", qe.Quota)
	require.ErrorAs(t, create("a", "4", `{}`, mine), &qe, "the member's share is three")
	require.Equal(t, "memberDocs", qe.Quota)
	ownerActor := store.Actor{UserID: owner.ID, Editor: true}
	require.NoError(t, create("a", "4", `{}`, ownerActor))
	require.ErrorAs(t, create("a", "5", `{}`, ownerActor), &qe, "the drop holds four")
	require.Equal(t, "docs", qe.Quota)

	u, err := s.Docs().Usage(ctx, st.ID)
	require.NoError(t, err)
	require.Equal(t, 4, u.Docs)
	require.Equal(t, 3, u.Collections)
	require.Positive(t, u.Bytes)

	// The byte cap counts jsonb's own text form and a growing patch is checked against it. Each
	// padded document is about 411 bytes, so two fit under 1024 and the third patch does not.
	require.NoError(t, s.Docs().Delete(ctx, st.ID, "a", "4", ownerActor))
	tight := docLimits
	tight.MaxBytesPerDrop = 1024
	_, err = s.Docs().Patch(ctx, st.ID, "a", "1", raw(`{"pad":"`+strings.Repeat("x", 400)+`"}`), mine, T, tight)
	require.NoError(t, err)
	_, err = s.Docs().Patch(ctx, st.ID, "b", "2", raw(`{"pad":"`+strings.Repeat("x", 400)+`"}`), mine, T, tight)
	require.NoError(t, err)
	_, err = s.Docs().Patch(ctx, st.ID, "c", "3", raw(`{"pad":"`+strings.Repeat("x", 400)+`"}`), mine, T, tight)
	require.ErrorAs(t, err, &qe)
	require.Equal(t, "bytes", qe.Quota)
	_, err = s.Docs().Patch(ctx, st.ID, "a", "1", raw(`{"more":"`+strings.Repeat("x", 400)+`"}`), mine, T, docLimits)
	require.ErrorIs(t, err, store.ErrDocTooLarge, "a patch that takes the document over maxDocBytes")
}

// Two members create at once with room for one document on the drop: the usage row serialises them,
// exactly one lands, and the other is refused for the drop's cap, not a member's share.
func testDocConcurrentCreates(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	owner, member, st := docDrop(t, s)
	lim := docLimits
	lim.MaxDocsPerDrop = 1
	lim.MaxDocsPerMember = 3
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i, who := range []*store.User{owner, member} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "c", ID: "d" + string(rune('0'+i)), Data: raw(`{}`), CreatedBy: who.ID, UpdatedBy: who.ID, CreatedAt: T, UpdatedAt: T}, store.Actor{UserID: who.ID}, lim)
			results <- err
		}()
	}
	wg.Wait()
	var ok, refused int
	for range 2 {
		err := <-results
		var qe *store.QuotaExceeded
		switch {
		case err == nil:
			ok++
		case errors.As(err, &qe):
			require.Equal(t, "docs", qe.Quota, "the drop is full, not the member")
			refused++
		default:
			require.NoError(t, err)
		}
	}
	require.Equal(t, 1, ok)
	require.Equal(t, 1, refused)
}

// Revisions grow in commit order whatever the callers' clocks say.
func testDocRevOrder(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	_, member, st := docDrop(t, s)
	by := store.Actor{UserID: member.ID}
	d, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "c", ID: "d", Data: raw(`{"n":0}`), CreatedBy: member.ID, UpdatedBy: member.ID, CreatedAt: T, UpdatedAt: T}, by, docLimits)
	require.NoError(t, err)
	last := d.Rev
	for i, at := range []time.Time{T.Add(time.Hour), T.Add(-time.Hour), T} {
		p, err := s.Docs().Patch(ctx, st.ID, "c", "d", raw(`{"n":`+string(rune('1'+i))+`}`), by, at, docLimits)
		require.NoError(t, err)
		require.Greater(t, p.Rev, last, "clocks set backwards do not move the revision backwards")
		last = p.Rev
	}
}

func seedVotes(t *testing.T, s store.Store, st *store.Drop, by string) {
	t.Helper()
	ctx := context.Background()
	lim := store.DocLimits{MaxCollectionsPerDrop: 10, MaxDocsPerDrop: 100, MaxBytesPerDrop: 1 << 20, MaxDocBytes: 4096}
	rows := []struct{ id, data string }{
		{"a", `{"place":"Taco Truck","score":3,"open":true}`},
		{"b", `{"place":"Salad Bar","score":5}`},
		{"c", `{"place":"Taco Truck","score":null}`},
		{"d", `{"place":"Pho","score":"n/a"}`},
		{"e", `{"place":"Taco Truck"}`},
		{"f", `{"place":"Salad Bar","score":5}`},
	}
	for i, r := range rows {
		_, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "votes", ID: r.id, Data: raw(r.data), CreatedBy: by, UpdatedBy: by, CreatedAt: T.Add(time.Duration(i) * time.Second), UpdatedAt: T.Add(time.Duration(i) * time.Second)}, store.Actor{UserID: by}, lim)
		require.NoError(t, err)
	}
}

func ids(p store.DocPage) []string {
	out := []string{}
	for _, d := range p.Items {
		out = append(out, d.ID)
	}
	return out
}

func testDocListing(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	_, member, st := docDrop(t, s)
	seedVotes(t, s, st, member.ID)
	list := func(q store.DocQuery) store.DocPage {
		p, err := s.Docs().List(ctx, st.ID, "votes", q)
		require.NoError(t, err)
		return p
	}
	require.Equal(t, []string{"a", "b", "c", "d", "e", "f"}, ids(list(store.DocQuery{})), "createdAt ascending by default")
	require.Equal(t, []string{"f", "e", "d", "c", "b", "a"}, ids(list(store.DocQuery{OrderBy: "createdAt", Desc: true})))
	require.Equal(t, []string{"a", "c", "e"}, ids(list(store.DocQuery{Where: []store.DocCond{{Field: "place", Op: "eq", Value: raw(`"Taco Truck"`)}}})))
	require.Equal(t, []string{"b", "d", "f"}, ids(list(store.DocQuery{Where: []store.DocCond{{Field: "score", Op: "gte", Value: raw(`5`)}}})), "the string \"n/a\" ranks above 5")
	require.Equal(t, []string{"c", "e"}, ids(list(store.DocQuery{Where: []store.DocCond{{Field: "score", Op: "eq", Value: raw(`null`)}}})), "missing and null are one value")
	require.Equal(t, []string{"a", "b", "d", "f"}, ids(list(store.DocQuery{Where: []store.DocCond{{Field: "score", Op: "ne", Value: raw(`null`)}}})))
	require.Equal(t, []string{"d"}, ids(list(store.DocQuery{Where: []store.DocCond{{Field: "score", Op: "gt", Value: raw(`100`)}}})), "a string ranks above every number")
	require.Equal(t, []string{"b", "f"}, ids(list(store.DocQuery{Where: []store.DocCond{{Field: "place", Op: "in", Value: raw(`["Salad Bar","Nowhere"]`)}}})))
	require.Equal(t, []string{"a"}, ids(list(store.DocQuery{Where: []store.DocCond{{Field: "open", Op: "eq", Value: raw(`true`)}}})))
	require.Equal(t, []string{"a", "b"}, ids(list(store.DocQuery{Where: []store.DocCond{{Field: "id", Op: "in", Value: raw(`["a","b"]`)}}})))
	require.Equal(t, []string{"c", "d", "e", "f"}, ids(list(store.DocQuery{Where: []store.DocCond{{Field: "createdAt", Op: "gte", Value: raw(`"` + T.Add(2*time.Second).UTC().Format("2006-01-02T15:04:05.000Z07:00") + `"`)}}})))

	// Ordering by a data field: null/missing first, then numbers, then strings; ties broken by id.
	require.Equal(t, []string{"c", "e", "a", "b", "f", "d"}, ids(list(store.DocQuery{OrderBy: "score"})))
	require.Equal(t, []string{"d", "f", "b", "a", "e", "c"}, ids(list(store.DocQuery{OrderBy: "score", Desc: true})))

	// Keyset paging over a sort with duplicates, nulls and missing fields sees every row once.
	var seen []string
	q := store.DocQuery{OrderBy: "score", Limit: 2}
	for {
		p := list(q)
		seen = append(seen, ids(p)...)
		if p.Next == "" {
			break
		}
		q.After = p.Next
	}
	require.Equal(t, []string{"c", "e", "a", "b", "f", "d"}, seen)
	seen = nil
	q = store.DocQuery{OrderBy: "score", Desc: true, Limit: 4}
	for {
		p := list(q)
		seen = append(seen, ids(p)...)
		if p.Next == "" {
			break
		}
		q.After = p.Next
	}
	require.Equal(t, []string{"d", "f", "b", "a", "e", "c"}, seen)

	// A cursor is only good for the query that minted it.
	first := list(store.DocQuery{OrderBy: "score", Limit: 2})
	_, err := s.Docs().List(ctx, st.ID, "votes", store.DocQuery{OrderBy: "createdAt", Limit: 2, After: first.Next})
	require.ErrorIs(t, err, store.ErrInvalidCursor)
	_, err = s.Docs().List(ctx, st.ID, "votes", store.DocQuery{Limit: 2, After: "garbage"})
	require.ErrorIs(t, err, store.ErrInvalidCursor)
	require.Len(t, list(store.DocQuery{Limit: 1000}).Items, 6, "limit is clamped, not refused")
}

func testDocCollectionsExportAndWipe(t *testing.T, open Opener) {
	s := openStore(t, open)
	ctx := context.Background()
	_, member, st := docDrop(t, s)
	seedVotes(t, s, st, member.ID)
	lim := store.DocLimits{MaxCollectionsPerDrop: 10, MaxDocsPerDrop: 100, MaxBytesPerDrop: 1 << 20, MaxDocBytes: 4096}
	_, err := s.Docs().Create(ctx, &store.Doc{DropID: st.ID, Collection: "config", ID: "c", Data: raw(`{"open":true}`), CreatedBy: member.ID, UpdatedBy: member.ID, CreatedAt: T, UpdatedAt: T}, store.Actor{UserID: member.ID}, lim)
	require.NoError(t, err)

	stats, err := s.Docs().Collections(ctx, st.ID)
	require.NoError(t, err)
	require.Len(t, stats, 2)
	require.Equal(t, "config", stats[0].Name)
	require.Equal(t, 1, stats[0].Docs)
	require.Equal(t, "votes", stats[1].Name)
	require.Equal(t, 6, stats[1].Docs)
	require.Positive(t, stats[1].Bytes)

	var order []string
	require.NoError(t, s.Docs().Export(ctx, st.ID, "votes", func(d *store.Doc) error { order = append(order, d.ID); return nil }))
	require.Equal(t, []string{"a", "b", "c", "d", "e", "f"}, order, "createdAt then id")

	n, err := s.Docs().DeleteCollection(ctx, st.ID, "votes")
	require.NoError(t, err)
	require.Equal(t, 6, n)
	u, err := s.Docs().Usage(ctx, st.ID)
	require.NoError(t, err)
	require.Equal(t, 1, u.Docs)
	require.Equal(t, 1, u.Collections)
	n, err = s.Docs().DeleteCollection(ctx, st.ID, "votes")
	require.NoError(t, err)
	require.Zero(t, n, "wiping nothing is not an error")

	require.NoError(t, s.Docs().DeleteByDrop(ctx, st.ID))
	u, err = s.Docs().Usage(ctx, st.ID)
	require.NoError(t, err)
	require.Equal(t, store.DocUsage{}, u)
}
