// Package limits answers the limits that apply to one member and to one drop (design 2026-10-04
// section 14.1). The drop host, the control plane, the deploy service and the API all ask here, so
// the page, the dashboard and the enforcement agree on one number.
//
// The answer starts from the instance's configuration. A resolver registered from init may refine it
// for one member or one drop, for example from settings stored per member; with none registered, the
// configuration is the answer.
package limits

import (
	"context"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Defaults are the instance's drop limits: platform.assets.maxFileBytes, platform.assets.maxBytesPerDrop
// and platform.db.maxBytesPerDrop.
type Defaults struct{ MaxAssetSize, MaxAssetBytes, MaxDocBytes int64 }

// Effective are one drop's limits.
type Effective struct{ MaxAssetSize, MaxAssetBytes, MaxDocBytes int64 }

// Member is one member's caps: limits.maxDropsPerUser and limits.maxLiveBytesPerUser, 0 meaning
// unlimited as the configuration keys read.
type Member struct {
	MaxDrops     int
	MaxLiveBytes int64
}

// DropResolver answers one drop's limits from the instance's defaults d.
type DropResolver func(ctx context.Context, st store.Store, dropID string, d Defaults) (Effective, error)

// MemberResolver answers one member's caps from the instance's caps d. It reads through st, the store
// it is given: the deploy service calls it inside a transaction behind the member's owner lock, and a
// read through any other store would be outside both.
type MemberResolver func(ctx context.Context, st store.Store, userID string, d Member) (Member, error)

var (
	dropResolver   DropResolver   = instanceDrop
	memberResolver MemberResolver = instanceMember
)

// RegisterDrop replaces the drop resolver. It is called from init, before any request; nil restores
// the configuration's answer.
func RegisterDrop(r DropResolver) {
	if r == nil {
		r = instanceDrop
	}
	dropResolver = r
}

// RegisterMember replaces the member resolver. It is called from init, before any request; nil
// restores the configuration's answer.
func RegisterMember(r MemberResolver) {
	if r == nil {
		r = instanceMember
	}
	memberResolver = r
}

// For answers one drop's limits.
func For(ctx context.Context, st store.Store, dropID string, d Defaults) (Effective, error) {
	return dropResolver(ctx, st, dropID, d)
}

// ForMember answers one member's caps.
func ForMember(ctx context.Context, st store.Store, userID string, d Member) (Member, error) {
	return memberResolver(ctx, st, userID, d)
}

// instanceDrop and instanceMember are the configuration's answers.
func instanceDrop(_ context.Context, _ store.Store, _ string, d Defaults) (Effective, error) {
	return Effective(d), nil
}

func instanceMember(_ context.Context, _ store.Store, _ string, d Member) (Member, error) {
	return d, nil
}
