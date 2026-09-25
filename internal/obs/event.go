package obs

import "log/slog"

// Actor kinds and sources for an Event. They are constants so that every emitter spells them the
// same way; a grep for actor_kind=operator has to find every toolbox write.
const (
	ActorUser     = "user"     // a signed-in member, session or token
	ActorToken    = "token"    // reserved: a token acting for a member is reported as user today
	ActorOperator = "operator" // the toolbox, run inside the cluster with the store's credentials
	ActorSystem   = "system"   // the reaper

	SourceWeb    = "web"
	SourceAPI    = "api"
	SourceMCP    = "mcp"
	SourceCLI    = "cli"
	SourceReaper = "reaper"
)

// Event is one write that changed something a person may later ask about: who deleted my site, who
// disabled this account. There is no audit table (design 2026-09-25 section 6.2); the event is a
// structured log record with a fixed field set, and every Kubernetes install already ships its logs
// somewhere with search. If an in-product history is ever wanted, this struct becomes the row.
type Event struct {
	Name       string // site.delete, user.disable, ...
	ActorKind  string // one of the Actor constants
	ActorID    string // the user id; empty for operator and system
	Source     string // one of the Source constants
	TargetKind string // site, user, token, grant, comment
	Target     string // the slug, user id, token id, email or comment id
	RequestID  string // empty outside HTTP
	IP         string // empty outside HTTP
	UserAgent  string // empty outside HTTP
	Details    map[string]any
}

// LogEvent writes e at Info with the message "event" and the fixed field names. Empty optional
// fields are left off the record rather than written as "", so a query for ip=... never matches a
// toolbox write.
func LogEvent(log *slog.Logger, e Event) {
	attrs := []any{"event", e.Name, "actor_kind", e.ActorKind, "source", e.Source, "target_kind", e.TargetKind, "target", e.Target}
	if e.ActorID != "" {
		attrs = append(attrs, "actor", e.ActorID)
	}
	if e.RequestID != "" {
		attrs = append(attrs, "request_id", e.RequestID)
	}
	if e.IP != "" {
		attrs = append(attrs, "ip", e.IP)
	}
	if e.UserAgent != "" {
		attrs = append(attrs, "ua", e.UserAgent)
	}
	if len(e.Details) > 0 {
		attrs = append(attrs, "details", e.Details)
	}
	log.Info("event", attrs...)
}
