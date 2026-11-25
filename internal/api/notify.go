package api

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Notifications for comments (design 2026-10-24 section 4.3). Repeats from one actor within the
// window join one unread row, and an excerpt is the start of the comment as one line.
const (
	notifyGroupWindow  = 10 * time.Minute
	notifyExcerptRunes = 140
)

// excerpt is body as one line: whitespace runs collapsed to a space, the ends trimmed, cut to at most
// notifyExcerptRunes runes. A cut that would leave a combining or spacing mark, a skin tone, a
// variation selector, a tag, half of a joined emoji or half of a flag behind moves back to before
// the character they belong to. It does not know every script's clusters (Hangul jamo, for one),
// so it is a good cut for the common cases rather than a full grapheme segmentation.
func excerpt(body string) string {
	r := []rune(strings.Join(strings.Fields(body), " "))
	if len(r) <= notifyExcerptRunes {
		return string(r)
	}
	cut := notifyExcerptRunes
	for cut > 0 && (extends(r[cut]) || r[cut-1] == zwj || splitsFlag(r, cut)) {
		cut--
	}
	return strings.TrimRight(string(r[:cut]), " ")
}

const zwj = '\u200d'

// regional reports whether r is a regional indicator, half of a flag.
func regional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

// splitsFlag reports whether a cut before r[cut] falls between the two halves of a flag: the
// regional indicators before it pair up from the start of their run, so an odd run ends mid-flag.
func splitsFlag(r []rune, cut int) bool {
	if !regional(r[cut]) {
		return false
	}
	n := 0
	for i := cut - 1; i >= 0 && regional(r[i]); i-- {
		n++
	}
	return n%2 == 1
}

// extends reports whether r belongs to the character before it rather than starting one.
func extends(r rune) bool {
	return r == zwj || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Mc, r) ||
		(r >= 0xfe00 && r <= 0xfe0f) || (r >= 0x1f3fb && r <= 0x1f3ff) || (r >= 0xe0020 && r <= 0xe007f)
}

// recipients is who hears of kind on drop about c, which for a reply is the reply itself:
//
//   - comment, change_request: the owner and every editor added to the drop;
//   - reply: the thread's author, everyone who replied before, and the owner;
//   - resolved, reopened: the comment's author;
//   - mention: the people c tags, who are left out of the comment and reply lines for c so that
//     each hears of it once, as the line that names them (design 2026-10-24 section 17).
//
// The actor is never among them, and the admin flag makes nobody a recipient: the list comes from the
// drop's owner, its grants and the thread.
func (h *handlers) recipients(ctx context.Context, tx store.Store, kind string, drop *store.Drop, c *store.Comment, actor string) ([]string, error) {
	var ids []string
	switch kind {
	case store.NotifyComment, store.NotifyChangeRequest:
		ids = append(ids, drop.OwnerID)
		grants, err := tx.Grants().ListByDrop(ctx, drop.ID)
		if err != nil {
			return nil, err
		}
		for _, g := range grants {
			if g.Role == store.RoleEditor && g.UserID != nil {
				ids = append(ids, *g.UserID)
			}
		}
	case store.NotifyReply:
		parent, err := tx.Social().GetComment(ctx, *c.ParentID)
		if err != nil {
			return nil, err
		}
		ids = append(ids, parent.UserID)
		replies, err := tx.Social().ListReplies(ctx, parent.ID)
		if err != nil {
			return nil, err
		}
		for _, r := range replies {
			ids = append(ids, r.UserID)
		}
		ids = append(ids, drop.OwnerID)
	case store.NotifyMention:
		ids = append(ids, c.Mentions...)
	default:
		ids = append(ids, c.UserID)
	}
	seen := map[string]bool{actor: true}
	if kind == store.NotifyComment || kind == store.NotifyChangeRequest || kind == store.NotifyReply {
		for _, id := range c.Mentions {
			seen[id] = true
		}
	}
	out := ids[:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// notify writes kind's notifications about c in tx, so they and the write that caused them land
// together or not at all. Every notification names the thread's top-level comment, which is what the
// dashboard opens; the excerpt is of c itself.
func (h *handlers) notify(ctx context.Context, tx store.Store, kind string, drop *store.Drop, c *store.Comment, actor string, at time.Time) error {
	to, err := h.recipients(ctx, tx, kind, drop, c, actor)
	if err != nil {
		return err
	}
	thread := c.ID
	if c.ParentID != nil {
		thread = *c.ParentID
	}
	for _, user := range to {
		n := &store.Notification{ID: ulid.Make().String(), UserID: user, Kind: kind, DropID: drop.ID, CommentID: thread,
			SourceID: c.ID, ActorID: actor, Excerpt: excerpt(c.Body), CreatedAt: at}
		if err := tx.Notifications().Notify(ctx, n, notifyGroupWindow); err != nil {
			return err
		}
	}
	return nil
}
