package connector

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/lifecycletest"
)

func TestInvalidationCrossesReplicas(t *testing.T) {
	if os.Getenv("DROPSHELF_TEST_POSTGRES_URL") == "" {
		t.Skip("DROPSHELF_TEST_POSTGRES_URL is not set")
	}
	db := lifecycletest.Postgres(t)
	resetFake(t, nil)
	listener, _, _ := newTestRuntime(t, 1000)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, ok := db.(interface {
		URL() string
		ConnectorsChannel() string
	})
	require.True(t, ok)
	go func() { _ = listener.Listen(ctx, ch.URL(), ch.ConnectorsChannel()) }()

	src := fakeSourceRow("S")
	_, err := listener.Run(ctx, request(src, "h"))
	require.NoError(t, err)
	require.EqualValues(t, 1, fake.runs.Load())

	deadline := time.Now().Add(5 * time.Second)
	for {
		require.NoError(t, Notify(ctx, db, Invalidation{SourceID: "S", SQLHash: "h"}))
		time.Sleep(50 * time.Millisecond)
		_, err := listener.Run(ctx, request(src, "h"))
		require.NoError(t, err)
		if fake.runs.Load() > 1 {
			break
		}
		require.True(t, time.Now().Before(deadline), "the other replica never dropped its answer")
	}
}
