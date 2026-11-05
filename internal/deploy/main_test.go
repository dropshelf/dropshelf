package deploy

import (
	"context"
	"os"
	"testing"

	"github.com/dropshelf/dropshelf/internal/limits"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The caps tests give one member caps of their own by writing the store's per-member row, so this
// package's tests run with a member resolver that reads it, as a registered resolver may. The lock
// tests in interleaving_test.go need a resolver that reads the store inside the transaction, which
// is the case they guard.
func TestMain(m *testing.M) {
	limits.RegisterMember(storedMemberLimits)
	os.Exit(m.Run())
}

func storedMemberLimits(ctx context.Context, st store.Store, userID string, d limits.Member) (limits.Member, error) {
	q, err := st.Quotas().Get(ctx, userID)
	if err != nil {
		return limits.Member{}, err
	}
	if q.MaxDrops != nil {
		d.MaxDrops = *q.MaxDrops
	}
	if q.MaxLiveBytes != nil {
		d.MaxLiveBytes = *q.MaxLiveBytes
	}
	return d, nil
}
