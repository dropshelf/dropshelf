package obs

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLogEventWritesTheFixedFieldSet(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))

	LogEvent(log, Event{Name: "drop.delete", ActorKind: ActorUser, ActorID: "01J", Source: SourceAPI,
		TargetKind: "drop", Target: "lunch-votes", RequestID: "r1", IP: "10.0.0.9", UserAgent: "curl/8",
		Details: map[string]any{"reason": "deleted"}})

	var rec map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &rec))
	require.Equal(t, "event", rec["msg"])
	require.Equal(t, "INFO", rec["level"])
	for k, want := range map[string]any{"event": "drop.delete", "actor_kind": "user", "actor": "01J", "source": "api",
		"target_kind": "drop", "target": "lunch-votes", "request_id": "r1", "ip": "10.0.0.9", "ua": "curl/8"} {
		require.Equal(t, want, rec[k], k)
	}
	require.Equal(t, map[string]any{"reason": "deleted"}, rec["details"])
}

func TestLogEventOmitsWhatIsEmpty(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	LogEvent(log, Event{Name: "drop.expire", ActorKind: ActorSystem, Source: SourceReaper, TargetKind: "drop", Target: "old"})
	var rec map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &rec))
	for _, absent := range []string{"actor", "request_id", "ip", "ua", "details"} {
		_, has := rec[absent]
		require.False(t, has, "%s should be absent when empty", absent)
	}
	require.Equal(t, "system", rec["actor_kind"])
}
