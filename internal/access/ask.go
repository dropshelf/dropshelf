package access

import (
	"context"
	"errors"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/store"
)

// AskWindow is how long an ask stands once its owner has read it (design 2026-12-06, Repeats). An
// ask still unread stands however old it is, so one person clicking again never adds a line.
const AskWindow = 24 * time.Hour

// Asked reports whether userID's ask for drop still stands with its current owner: the owner's latest
// line from userID on the drop is unread, or was written less than AskWindow before now. A transfer
// leaves the new owner with no line, so the person may ask again.
func Asked(ctx context.Context, n store.NotificationRepo, drop *store.Drop, userID string, now time.Time) (bool, error) {
	last, err := n.LatestFrom(ctx, drop.OwnerID, store.NotifyAccessRequest, drop.ID, userID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return last.ReadAt == nil || now.Sub(last.CreatedAt) < AskWindow, nil
}

// Ask tells drop's owner that userID asked for access, unless that ask already stands, and reports
// whether it wrote a line. Nobody and the owner never ask. Whether userID may ask at all is the
// caller's to decide.
func Ask(ctx context.Context, n store.NotificationRepo, drop *store.Drop, userID string, now time.Time) (bool, error) {
	if userID == "" || userID == drop.OwnerID {
		return false, nil
	}
	asked, err := Asked(ctx, n, drop, userID, now)
	if err != nil || asked {
		return false, err
	}
	err = n.Notify(ctx, &store.Notification{ID: ulid.Make().String(), UserID: drop.OwnerID, Kind: store.NotifyAccessRequest,
		DropID: drop.ID, ActorID: userID, CreatedAt: now}, 0)
	if errors.Is(err, store.ErrConflict) {
		// Another ask from the same person landed between the read above and this write.
		return false, nil
	}
	return err == nil, err
}

// NotifyAdded tells addedUserID that actorID added them to drop, and marks every ask they made for it
// answered. Adding yourself, the drop's owner, or an address that belongs to nobody yet tells nobody.
func NotifyAdded(ctx context.Context, n store.NotificationRepo, drop *store.Drop, addedUserID, actorID string, now time.Time) error {
	if addedUserID == "" || addedUserID == actorID || addedUserID == drop.OwnerID {
		return nil
	}
	if err := n.MarkReadFrom(ctx, store.NotifyAccessRequest, drop.ID, addedUserID, now); err != nil {
		return err
	}
	return n.Notify(ctx, &store.Notification{ID: ulid.Make().String(), UserID: addedUserID, Kind: store.NotifyAccessAdded,
		DropID: drop.ID, ActorID: actorID, CreatedAt: now}, 0)
}
