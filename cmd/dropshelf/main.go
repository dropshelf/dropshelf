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

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: dropshelf <version|migrate|serve|openapi> [--config path]")
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintf(stdout, "dropshelf %s (%s)\n", version.Version, version.Commit)
		return 0
	case "migrate", "serve":
		fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
		fs.SetOutput(stderr)
		path := fs.String("config", os.Getenv("DROPSHELF_CONFIG"), "path to config.yaml")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		cfg, err := config.Load(*path, os.LookupEnv)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if args[0] == "migrate" {
			return migrate(cfg, stdout, stderr)
		}
		return serve(cfg, obs.NewLogger(cfg.Log.Level, cfg.Log.Format, stderr), stderr)
	case "openapi":
		// The server URL is a placeholder: the served /openapi.json substitutes the instance's own.
		b, err := api.OpenAPIYAML("https://drop.example.com")
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		// make openapi redirects stdout into api/openapi.yaml, so a discarded write error would leave a
		// truncated document behind an exit code of zero.
		if _, err := stdout.Write(b); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		return 2
	}
}

// migrate applies the schema and exits. It never starts a listener, so it is safe to run as an init
// container or a job before the deployment rolls.
func migrate(cfg *config.Config, stdout, stderr io.Writer) int {
	st, err := server.OpenStore(cfg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer st.Close()
	if err := st.Migrate(context.Background()); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, "migrations applied")
	return 0
}

// serve runs until SIGINT or SIGTERM, then drains. The store is closed after Run returns, which is
// after the listeners have drained and every background deploy has finished.
func serve(cfg *config.Config, log *slog.Logger, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app, err := server.Build(ctx, cfg, log)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer app.Close()
	log.Info("effective configuration", "config", fmt.Sprintf("%+v", cfg.Redacted()))
	if err := app.Run(ctx); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
