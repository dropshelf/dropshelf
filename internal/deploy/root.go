package deploy

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/store"
)

// ErrLiveMoved is a draft refused because something was published after it was started (design
// 2026-11-11 section 6.6). The error a refusal carries is a *LiveMovedError.
var ErrLiveMoved = errors.New("deploy: the live version moved on")

// Change is one path that differs between two versions: added, modified or removed.
type Change struct {
	Path   string
	Change string
}

// LiveMovedError says what was published since a draft was started, and what the draft itself
// changed, so a writer with no folder can see both sides.
type LiveMovedError struct {
	Live    *store.Deploy
	RootID  string
	Changed []Change // the root against the live version
	Yours   []string // the root against the draft
	// RootGone is a root whose files are no longer kept, or a draft with none: there is nothing to
	// compare, and Changed and Yours are empty.
	RootGone bool
}

func (e *LiveMovedError) Error() string {
	return fmt.Sprintf("v%d was published after this version was started; bring its changes in first", e.Live.Version)
}

func (e *LiveMovedError) Is(target error) bool { return target == ErrLiveMoved }

// publishable decides whether target may go live on drop now: a version that was live before always
// may (a rollback), as may anything on a drop with no live version; a draft may when the published
// version under it is the live one, or holds exactly the live one's files. Otherwise the answer is a
// *LiveMovedError. The live version is the row whose status says so, the same list swap supersedes
// from, not the drop's pointer, which a read inside a transaction can see before a publish that
// committed under it.
//
// deps is the drop's deploy list when the caller has just read it, so the check adds no read of its
// own inside a publish; nil reads it here.
func (s *Service) publishable(ctx context.Context, tx store.Store, drop *store.Drop, target *store.Deploy, deps []store.Deploy) error {
	if target.Status == store.DeploySuperseded {
		return nil
	}
	if deps == nil {
		var err error
		if deps, err = tx.Deploys().ListByDrop(ctx, drop.ID); err != nil {
			return err
		}
	}
	live := liveOf(deps, target.ID)
	if live == nil {
		return nil
	}
	root, err := tx.Deploys().Root(ctx, target.ID)
	if err != nil {
		return err
	}
	return s.movedSince(ctx, drop, root, live, target)
}

// movedSince compares root, the published version a write started from, with live. It answers nil
// when root is the live version or holds exactly its files, and a *LiveMovedError otherwise; target,
// when not nil, is the draft whose own changes the refusal lists.
func (s *Service) movedSince(ctx context.Context, drop *store.Drop, root, live, target *store.Deploy) error {
	liveID := live.ID
	if root != nil && root.ID == liveID {
		return nil
	}
	refusal := &LiveMovedError{Live: live}
	if root == nil {
		refusal.RootGone = true
		return refusal
	}
	refusal.RootID = root.ID
	if s.Blob == nil {
		// A service with no object store cannot compare files, so it cannot say a draft is safe.
		refusal.RootGone = true
		return refusal
	}
	rm, err := ReadManifest(ctx, s.Blob, drop.ID, root.ID)
	if errors.Is(err, blob.ErrNotFound) {
		refusal.RootGone = true
		return refusal
	}
	if err != nil {
		return err
	}
	lm, err := ReadManifest(ctx, s.Blob, drop.ID, liveID)
	if err != nil {
		return err
	}
	changed := changesBetween(rm, lm)
	if len(changed) == 0 {
		return nil
	}
	refusal.Changed = changed
	if target == nil {
		return refusal
	}
	tm, err := ReadManifest(ctx, s.Blob, drop.ID, target.ID)
	if err != nil {
		return err
	}
	for _, c := range changesBetween(rm, tm) {
		refusal.Yours = append(refusal.Yours, c.Path)
	}
	return refusal
}

// changesBetween lists the paths whose content differs from a to b, sorted by path.
func changesBetween(a, b *Manifest) []Change {
	var out []Change
	for p, fa := range a.Files {
		fb, ok := b.Files[p]
		switch {
		case !ok:
			out = append(out, Change{p, "removed"})
		case fa.SHA256 != fb.SHA256:
			out = append(out, Change{p, "modified"})
		}
	}
	for p := range b.Files {
		if _, ok := a.Files[p]; !ok {
			out = append(out, Change{p, "added"})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// liveOf answers the drop's live version, the row whose status says so, or nil.
func liveOf(deps []store.Deploy, except string) *store.Deploy {
	for i := range deps {
		if deps[i].Status == store.DeployLive && deps[i].ID != except {
			return &deps[i]
		}
	}
	return nil
}

// Preflight is the check an upload asking to go live gets before its body is read: a version built
// on baseID would be held as a draft, so the upload is refused with what was published since (design
// 2026-11-11 section 6.9). A base that is not a finished version of the drop is ErrUnknownBase.
func (s *Service) Preflight(ctx context.Context, drop *store.Drop, baseID string) error {
	base, err := s.resolveBase(ctx, drop, baseID)
	if err != nil {
		return err
	}
	deps, err := s.Store.Deploys().ListByDrop(ctx, drop.ID)
	if err != nil {
		return err
	}
	live := liveOf(deps, "")
	if live == nil {
		return nil
	}
	root, err := s.Store.Deploys().Root(ctx, base.ID)
	if err != nil {
		return err
	}
	return s.movedSince(ctx, drop, root, live, nil)
}

// Publishable answers whether d may be published now without force: a kept version that was live
// before always may; a kept draft may when the check of section 6.6 passes. The live version, a
// pending, failed or purged one may not. A draft that may not answers why.
//
// deps is the drop's deploy list when the caller has it, so a page of versions lists once. The
// draft's own changes are only read for a draft that was held, the one case that shows them.
func (s *Service) Publishable(ctx context.Context, drop *store.Drop, d *store.Deploy, deps []store.Deploy) (bool, *LiveMovedError, error) {
	if d.PurgedAt != nil || d.PurgingAt != nil {
		return false, nil, nil
	}
	switch d.Status {
	case store.DeploySuperseded:
		return true, nil, nil
	case store.DeployReady:
	default:
		return false, nil, nil
	}
	if deps == nil {
		var err error
		if deps, err = s.Store.Deploys().ListByDrop(ctx, drop.ID); err != nil {
			return false, nil, err
		}
	}
	live := liveOf(deps, d.ID)
	if live == nil {
		return true, nil, nil
	}
	root, err := s.Store.Deploys().Root(ctx, d.ID)
	if err != nil {
		return false, nil, err
	}
	var target *store.Deploy
	if d.HeldBy != nil {
		target = d
	}
	err = s.movedSince(ctx, drop, root, live, target)
	var moved *LiveMovedError
	if errors.As(err, &moved) {
		return false, moved, nil
	}
	return err == nil, nil, err
}
