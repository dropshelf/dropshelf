// Command dropshelf is the dropshelf server and tooling binary.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/server"
	"github.com/dropshelf/dropshelf/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run dispatches the subcommand and returns the process exit code.
//
// A command line binary's stdout and stderr are the only channel it has for reporting anything, so a
// write to one of them that fails cannot be reported anywhere: every fmt.Fprint here and below
// discards its error for that reason. The exception is the openapi document, which is this command's
// whole output rather than a message about it, and is checked.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: dropshelf <version|migrate|serve|backup|openapi> [--config path] [args]")
		return 2
	}
	switch args[0] {
	case "version":
		_, _ = fmt.Fprintf(stdout, "dropshelf %s (%s)\n", version.Version, version.Commit)
		return 0
	case "migrate", "serve", "backup":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		fs.SetOutput(stderr)
		path := fs.String("config", os.Getenv("DROPSHELF_CONFIG"), "path to config.yaml")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		cfg, err := config.Load(*path, os.LookupEnv)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 1
		}
		if args[0] == "migrate" {
			return migrate(cfg, stdout, stderr)
		}
		if args[0] == "backup" {
			if fs.NArg() != 1 {
				_, _ = fmt.Fprintln(stderr, "usage: dropshelf backup [--config path] <destination>")
				return 2
			}
			return backup(cfg, fs.Arg(0), stdout, stderr)
		}
		return serve(cfg, obs.NewLogger(cfg.Log.Level, cfg.Log.Format, stderr), stderr)
	case "openapi":
		// The server URL is a placeholder: the served /openapi.json substitutes the instance's own.
		b, err := api.OpenAPIYAML("https://drop.example.com")
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 1
		}
		// make openapi redirects stdout into api/openapi.yaml, so a discarded write error would leave a
		// truncated document behind an exit code of zero.
		if _, err := stdout.Write(b); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		return 2
	}
}

// migrate applies the schema and exits. It never starts a listener, so it is safe to run as an init
// container or a job before the deployment rolls.
func migrate(cfg *config.Config, stdout, stderr io.Writer) int {
	st, err := server.OpenStore(cfg)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	if err := st.Migrate(context.Background()); err != nil {
		// The migration failure is what this command reports, so a close that fails on the way out
		// carries nothing an operator can act on beyond it.
		_ = st.Close()
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	// Closing a sqlite store checkpoints the WAL, so a failure here means the new schema is not yet
	// durable in the main database file. A migration that is not durable has not been applied, and
	// the next thing to run is a deployment that assumes it has, so this is reported rather than
	// swallowed.
	if err := st.Close(); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, "migrations applied")
	return 0
}

// backup copies the metadata store. Only the sqlite driver can; the postgres driver answers with an
// error that names pg_dump, which is the tool for that job.
func backup(cfg *config.Config, path string, stdout, stderr io.Writer) int {
	st, err := server.OpenStore(cfg)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	// Unlike migrate, a close failure here cannot make this command's output wrong: Backup writes a
	// complete database file of its own and has returned by the time this runs. So it is a warning on
	// stderr and not an exit code, because the file the operator asked for is there either way.
	defer func() {
		if err := st.Close(); err != nil {
			_, _ = fmt.Fprintln(stderr, "warning: closing the store:", err)
		}
	}()
	b, ok := st.(interface {
		Backup(context.Context, string) error
	})
	if !ok {
		_, _ = fmt.Fprintf(stderr, "database.driver %s does not support dropshelf backup\n", cfg.Database.Driver)
		return 1
	}
	if err := b.Backup(context.Background(), path); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "backup written to %s\n", path)
	return 0
}

// runtimeMemoryLimit reports the Go soft memory limit currently in force. A negative argument only
// reads the limit, it does not change it.
func runtimeMemoryLimit() int64 { return debug.SetMemoryLimit(-1) }

// memoryLimitFields builds the fields of the startup memory-limit line from what
// obs.ApplyMemoryLimit reported, and returns false when there is no line to log.
//
// The "env" source is the case worth the seam. The runtime parses GOMEMLIMIT and applies it before
// main runs, so ApplyMemoryLimit deliberately touches nothing and returns no byte count of its own:
// logging that zero would report a limit of zero bytes, which is neither the limit in force nor
// nothing. current reads the limit back from the runtime instead, so every source reports the number
// the process is actually running under and the two can be compared.
func memoryLimitFields(limit int64, src string, current func() int64) ([]any, bool) {
	switch src {
	case "none":
		return nil, false
	case "env":
		return []any{"source", src, "bytes", current()}, true
	default:
		return []any{"source", src, "bytes", limit}, true
	}
}

// serve runs until SIGINT or SIGTERM, then drains. The store is closed after Run returns, which is
// after the listeners have drained and every background deploy has finished.
func serve(cfg *config.Config, log *slog.Logger, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	limit, src := obs.ApplyMemoryLimit(os.LookupEnv, os.ReadFile)
	if fields, ok := memoryLimitFields(limit, src, runtimeMemoryLimit); ok {
		log.Info("memory limit", fields...)
	}
	app, err := server.Build(ctx, cfg, log)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	log.Info("effective configuration", "config", fmt.Sprintf("%+v", cfg.Redacted()))
	runErr := app.Run(ctx)
	// Run returns after the listeners have drained and every background deploy has finished, so this
	// is where the store is closed. Closing a sqlite store checkpoints the WAL, and a failure means
	// the writes of the run that just ended are not yet durable in the main database file: it is
	// logged, and when the run itself succeeded it becomes what this command exits on.
	if err := app.Close(); err != nil {
		log.Error("closing the store", "error", err)
		if runErr == nil {
			runErr = err
		}
	}
	if runErr != nil {
		_, _ = fmt.Fprintln(stderr, runErr)
		return 1
	}
	return 0
}
