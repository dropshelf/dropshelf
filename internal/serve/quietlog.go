package serve

import (
	"context"
	"errors"
	"log/slog"
)

// A visitor who closes the tab or moves on mid-request cancels the request's context, and whatever
// the request was waiting on, a store read, an object fetch, answers with that cancellation. Nothing
// failed, so the drop host does not report it as an error: cancelQuiet writes a record at Error whose
// "error" is only a cancelled context at Debug instead. A deadline that ran out is still an error.

type cancelQuiet struct{ slog.Handler }

func (h cancelQuiet) Handle(ctx context.Context, r slog.Record) error {
	if r.Level < slog.LevelError {
		return h.Handler.Handle(ctx, r)
	}
	cancelled := false
	r.Attrs(func(a slog.Attr) bool {
		if a.Key != "error" {
			return true
		}
		if err, ok := a.Value.Any().(error); ok && errors.Is(err, context.Canceled) {
			cancelled = true
		}
		return false
	})
	if !cancelled {
		return h.Handler.Handle(ctx, r)
	}
	if !h.Enabled(ctx, slog.LevelDebug) {
		return nil
	}
	quiet := r.Clone()
	quiet.Level = slog.LevelDebug
	return h.Handler.Handle(ctx, quiet)
}

func (h cancelQuiet) WithAttrs(attrs []slog.Attr) slog.Handler {
	return cancelQuiet{h.Handler.WithAttrs(attrs)}
}

func (h cancelQuiet) WithGroup(name string) slog.Handler {
	return cancelQuiet{h.Handler.WithGroup(name)}
}

// quietCancel is log with cancelled requests kept out of its errors.
func quietCancel(log *slog.Logger) *slog.Logger {
	if log == nil {
		return nil
	}
	if _, ok := log.Handler().(cancelQuiet); ok {
		return log
	}
	return slog.New(cancelQuiet{log.Handler()})
}
