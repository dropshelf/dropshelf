package deploy

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// From the branch review of drop-cli.

// A push whose sends take longer than the plan's lifetime is still committed: every send that
// arrives keeps the plan open for another PlanTTL.
func TestSendsKeepThePlanOpen(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "slowsend", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"a.bin": byHash("a"), "b.bin": byHash("b")})
	at := e.now
	e.svc.Now = func() time.Time { return at }
	at = at.Add(PlanTTL - time.Minute)
	e.send(t, res, "a.bin", "a")
	at = at.Add(PlanTTL - time.Minute)
	e.send(t, res, "b.bin", "b")
	d := e.commit(t, res)
	require.Equal(t, store.DeployReady, d.Status, d.Error)
}

// An abandoned or expired plan never became a version: it is not listed, and no number reaches it.
func TestAnAbandonedPlanIsNoVersion(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	drop, v1 := e.liveDrop(t, "abandoned", site...)
	res := e.plan(t, drop, v1.ID, map[string]PlanChange{"a.bin": byHash("a")})
	require.NoError(t, e.svc.Abandon(ctx, e.user, res.Deploy.ID))
	list, err := e.st.Deploys().ListByDrop(ctx, drop.ID)
	require.NoError(t, err)
	for _, d := range list {
		require.NotEqual(t, res.Deploy.ID, d.ID, "listed as v%d %s", d.Version, d.Status)
	}
	_, err = e.st.Deploys().DeployByVersion(ctx, drop.ID, 0)
	require.ErrorIs(t, err, store.ErrNotFound)
}
