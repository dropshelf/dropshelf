package auth

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/lifecycletest"
)

func TestNoneCreatesLocalAdminOnce(t *testing.T) {
	db := lifecycletest.Postgres(t)
	ctx := context.Background()
	now := time.Now()

	n1, err := NewNone(ctx, db, now)
	require.NoError(t, err)
	n2, err := NewNone(ctx, db, now.Add(time.Hour))
	require.NoError(t, err)

	p1, _ := n1.Authenticate(httptest.NewRequest("GET", "/", nil))
	p2, _ := n2.Authenticate(httptest.NewRequest("GET", "/", nil))
	require.Equal(t, p1.UserID, p2.UserID, "same user across restarts")
	require.True(t, p1.Admin)
	require.Equal(t, KindNone, p1.Kind)
	require.Equal(t, LocalEmail, p1.Email)

	u, err := db.Users().Get(ctx, p1.UserID)
	require.NoError(t, err)
	require.True(t, u.IsAdmin)
	id, err := db.Identities().Get(ctx, LocalSubject)
	require.NoError(t, err)
	require.Equal(t, u.ID, id.UserID)
}
