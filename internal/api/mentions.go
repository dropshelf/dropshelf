package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/dropshelf/dropshelf/internal/access"
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Mentions (design 2026-10-24 section 17): a comment tags people who can already open its drop, and
// tagging never shares it.
const (
	maxMentions = 10
	// mentionsMaxBytes bounds the mentions array on the wire beside a comment: ten ids, each at most
	// a quoted ULID-sized string with room to spare, escaped.
	mentionsMaxBytes = 1024
	// mentionableLimit is how many people the @ list offers at once.
	mentionableLimit = 8
)

// mayOpen answers whether a user can open drop, the rule access.CanView applies, with the drop's
// grants read once for however many people are asked about. A disabled account opens nothing.
func (h *handlers) mayOpen(ctx context.Context, drop *store.Drop) (func(*store.User) bool, error) {
	grants, err := h.Store.Grants().ListByDrop(ctx, drop.ID)
	if err != nil {
		return nil, err
	}
	roles := map[string]string{}
	for _, g := range grants {
		if g.UserID != nil && roles[*g.UserID] != store.RoleEditor {
			roles[*g.UserID] = g.Role
		}
	}
	return func(u *store.User) bool {
		return u.DisabledAt == nil && access.CanViewWithRole(auth.Principal{UserID: u.ID, Admin: u.IsAdmin}, drop, roles[u.ID])
	}, nil
}

// mentionsFor keeps the ids of people who can open drop, once each and in the order given. Anyone
// else, an id that names no one included, is left out without an error: access can change between
// picking someone in the list and posting.
func (h *handlers) mentionsFor(ctx context.Context, drop *store.Drop, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	may, err := h.mayOpen(ctx, drop)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		u, err := h.Store.Users().Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if may(u) {
			out = append(out, id)
		}
	}
	return out, nil
}

// listMentionable is the @ list: the people the caller may tag on the drop, never the caller, whose
// name or email holds q in any case, by name, at most mentionableLimit. It is for anyone who can see
// the drop, and a drop they cannot see is the usual 404.
func (h *handlers) listMentionable(w http.ResponseWriter, r *http.Request) {
	drop, ok := h.dropFor(w, r)
	if !ok {
		return
	}
	may, err := h.mayOpen(r.Context(), drop)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	users, err := h.Store.Users().List(r.Context())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	me := principal(r).UserID
	writeJSON(w, http.StatusOK, map[string]any{"items": matchingPeople(users, r.URL.Query().Get("q"), func(u *store.User) bool { return u.ID != me && may(u) })})
}

// listInvitable is the invite field's suggestions: the members the owner or an admin may add to the
// drop, so a restricted drop can be shared by name as well as by address. Active accounts only, never
// the caller, the owner or anyone already added, whose name or email holds q in any case, by name, at
// most mentionableLimit. Every member already shows in the @ list of any public drop, so this tells
// whoever manages a drop nothing new about who is a member.
func (h *handlers) listInvitable(w http.ResponseWriter, r *http.Request) {
	drop, ok := h.administeredDrop(w, r)
	if !ok {
		return
	}
	grants, err := h.Store.Grants().ListByDrop(r.Context(), drop.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	added := map[string]bool{}
	for _, g := range grants {
		added[g.Email] = true
	}
	users, err := h.Store.Users().List(r.Context())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	me := principal(r).UserID
	writeJSON(w, http.StatusOK, map[string]any{"items": matchingPeople(users, r.URL.Query().Get("q"), func(u *store.User) bool {
		return u.ID != me && u.ID != drop.OwnerID && u.DisabledAt == nil && !added[store.CanonicalEmail(u.Email)]
	})})
}

// listInvitableMembers is the publish dialog's invite suggestions, for a drop that does not exist yet:
// the active members other than the caller, who will own it, whose name or email holds q in any case,
// by name, at most mentionableLimit. Any member may ask, as any member who can publish may add people
// to their own drop; every member already shows in the @ list of any public drop, so this tells the
// caller nothing new about who is a member.
func (h *handlers) listInvitableMembers(w http.ResponseWriter, r *http.Request) {
	users, err := h.Store.Users().List(r.Context())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	me := principal(r).UserID
	writeJSON(w, http.StatusOK, map[string]any{"items": matchingPeople(users, r.URL.Query().Get("q"), func(u *store.User) bool {
		return u.ID != me && u.DisabledAt == nil
	})})
}

// matchingPeople is the users keep allows whose name or email holds q in any case, by name (the email
// for someone without one), at most mentionableLimit.
func matchingPeople(users []store.User, q string, keep func(*store.User) bool) []OwnerRepr {
	q = strings.ToLower(strings.TrimSpace(q))
	items := []OwnerRepr{}
	for i := range users {
		u := &users[i]
		if !keep(u) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(u.Name), q) && !strings.Contains(strings.ToLower(u.Email), q) {
			continue
		}
		items = append(items, OwnerRepr{ID: u.ID, Email: u.Email, Name: u.Name})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return strings.ToLower(nameOrEmail(items[i])) < strings.ToLower(nameOrEmail(items[j]))
	})
	if len(items) > mentionableLimit {
		items = items[:mentionableLimit]
	}
	return items
}

func nameOrEmail(o OwnerRepr) string {
	if o.Name != "" {
		return o.Name
	}
	return o.Email
}
