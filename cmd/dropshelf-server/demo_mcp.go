package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/connector/mcpkind/mcptest"
)

// demo mcp-server is a small MCP server for the development stack: a few read tools with answers
// that are easy to recognise, one tool that writes, and a token for each demo user. An admin adds
// it as a source and members connect with their token, so the whole of MCP sources can be tried
// without a real server. Beside it, at /tracker/mcp, is the demo tracker, which asks nobody to sign
// in and which the demo-issues drop reads (demo_tracker.go). It keeps nothing and is not for
// production.

const usageDemoMCP = `usage: dropshelf-server demo mcp-server [--addr :8090] [--base http://demo-mcp:8090] [--users admin,user]
       serves a demo MCP server at <base>/mcp; the token of user <name> is demo-<name>
       and a demo issue tracker that asks for no token at <base>/tracker/mcp`

// demoMCPHandler is the demo server at base, with the token demo-<name> for each user.
func demoMCPHandler(base string, users []string) http.Handler {
	s := mcptest.New()
	s.Base = strings.TrimSuffix(base, "/")
	// It takes the demo tokens and describes no sign-in of its own, so a check of its address finds
	// a server whose members paste a token.
	s.NoMetadata = true
	for _, u := range users {
		if u = strings.TrimSpace(u); u != "" {
			s.AddToken("demo-"+u, u)
		}
	}
	mux := http.NewServeMux()
	mux.Handle(trackerPath, trackerHandler())
	mux.Handle("/", s.Handler())
	return mux
}

func demoMCPCommand(args []string, _, stderr io.Writer) int {
	fs := flag.NewFlagSet("demo mcp-server", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", ":8090", "address to listen on")
	base := fs.String("base", "http://demo-mcp:8090", "the server's own address, as the instance reaches it")
	users := fs.String("users", "admin,user,viewer,marketer", "the users who get a token, demo-<name> each")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, usageDemoMCP)
		return 2
	}
	srv := &http.Server{Addr: *addr, Handler: demoMCPHandler(*base, strings.Split(*users, ",")), ReadHeaderTimeout: 10 * time.Second}
	b := strings.TrimSuffix(*base, "/")
	_, _ = fmt.Fprintf(stderr, "demo MCP server on %s, at %s/mcp, and the demo tracker at %s%s\n", *addr, b, b, trackerPath)
	if err := srv.ListenAndServe(); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
