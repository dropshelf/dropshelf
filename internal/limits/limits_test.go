package limits

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func TestTheConfigurationIsTheAnswerWithNoResolver(t *testing.T) {
	ctx := context.Background()
	d := Defaults{MaxAssetSize: 25, MaxAssetBytes: 500, MaxDocBytes: 64}
	e, err := For(ctx, nil, "S", d)
	require.NoError(t, err)
	require.Equal(t, Effective(d), e)

	m, err := ForMember(ctx, nil, "U", Member{MaxDrops: 3, MaxLiveBytes: 10})
	require.NoError(t, err)
	require.Equal(t, Member{MaxDrops: 3, MaxLiveBytes: 10}, m)
}

func TestARegisteredResolverAnswers(t *testing.T) {
	drop, member := dropResolver, memberResolver
	t.Cleanup(func() { dropResolver, memberResolver = drop, member })
	ctx := context.Background()

	RegisterDrop(func(_ context.Context, _ store.Store, dropID string, d Defaults) (Effective, error) {
		require.Equal(t, "S", dropID)
		return Effective{MaxAssetSize: d.MaxAssetSize, MaxAssetBytes: d.MaxAssetBytes, MaxDocBytes: 7}, nil
	})
	RegisterMember(func(_ context.Context, _ store.Store, userID string, d Member) (Member, error) {
		require.Equal(t, "U", userID)
		return Member{MaxDrops: 0, MaxLiveBytes: d.MaxLiveBytes}, nil
	})

	e, err := For(ctx, nil, "S", Defaults{MaxAssetSize: 25, MaxAssetBytes: 500, MaxDocBytes: 64})
	require.NoError(t, err)
	require.Equal(t, Effective{MaxAssetSize: 25, MaxAssetBytes: 500, MaxDocBytes: 7}, e)

	m, err := ForMember(ctx, nil, "U", Member{MaxDrops: 3, MaxLiveBytes: 10})
	require.NoError(t, err)
	require.Equal(t, Member{MaxDrops: 0, MaxLiveBytes: 10}, m)
}
