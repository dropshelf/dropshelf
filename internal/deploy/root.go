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
	return fmt.Sprintf("v%d was published after this version was started; take its changes first, or publish anyway", e.Live.Version)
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
	var live *store.Deploy
	for i := range deps {
		if deps[i].Status == store.DeployLive && deps[i].ID != target.ID {
			live = &deps[i]
			break
		}
	}
	if live == nil {
		return nil
	}
	liveID := live.ID
	root, err := tx.Deploys().Root(ctx, target.ID)
	if err != nil {
		return err
	}
	if root != nil && root.ID == liveID {
		return nil
	}
	refusal := &LiveMovedError{Live: live}
	if root == nil {
		refusal.RootGone = true
		return refusal
	}
	refusal.RootID = root.ID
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
	tm, err := ReadManifest(ctx, s.Blob, drop.ID, target.ID)
	if err != nil {
		return err
	}
	refusal.Changed = changed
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
