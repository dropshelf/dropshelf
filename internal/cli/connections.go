package cli

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/dropshelf/dropshelf/internal/client"
)

// dropshelf connections (design 2026-11-21 section 12): a member's own connections to the MCP
// servers an admin has connected. A query that calls a server's tools runs with a member's own
// connection.

func init() {
	commands["connections"] = command{(*app).connections, "your connections to MCP servers: connections [connect|disconnect] ..."}
}

const connectionsUsage = `dropshelf connections                               each MCP server, whether you are connected, and how it signs you in
dropshelf connections connect <source>              print the Connections page's link for it, opened in a browser when run in a terminal: sign in there, or paste a token for a server that takes one
dropshelf connections connect <source> --token      connect a server that takes a token, read from stdin without showing it
dropshelf connections disconnect <source>           forget your connection; queries that ran with it are blocked`

func (a *app) connections(args []string) error {
	sub, rest := a.subcommand(args)
	switch sub {
	case "":
		return a.connectionsList(args)
	case "connect":
		return a.connectionsConnect(rest)
	case "disconnect":
		return a.connectionsDisconnect(rest)
	}
	return usage("unknown connections command %q:\n%s", sub, connectionsUsage)
}

func (a *app) connectionsList(args []string) error {
	fs := a.flags("connections")
	if pos, err := parse(fs, args); err != nil {
		return err
	} else if len(pos) > 0 {
		return usage("connections takes no argument:\n%s", connectionsUsage)
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	var out struct {
		Connections []client.Connection `json:"connections"`
	}
	if err := c.Do(a.ctx, "GET", "/api/v1/connections", nil, "", &out); err != nil {
		return err
	}
	if len(out.Connections) == 0 {
		return a.out(out, "No MCP servers are connected to this instance.")
	}
	var b strings.Builder
	for i, conn := range out.Connections {
		if i > 0 {
			b.WriteString("\n")
		}
		state := "not connected"
		switch conn.State {
		case "connected":
			state = "connected"
		case "needs_reauth":
			state = "sign in again"
		}
		how := "signs in in a browser"
		if conn.Auth == "token" {
			how = "takes a token"
		}
		fmt.Fprintf(&b, "%s  %s  %s  %s", conn.Source, state, how, conn.URL)
	}
	return a.out(out, b.String())
}

func (a *app) connectionsConnect(args []string) error {
	fs := a.flags("connections connect")
	token := fs.Bool("token", false, "connect with a token read from stdin, for a server that takes one")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("name one source:\n%s", connectionsUsage)
	}
	source := pos[0]
	c, instance, err := a.client()
	if err != nil {
		return err
	}
	path := "/api/v1/connections/" + url.PathEscape(source) + "/connect"
	if *token {
		tok, err := a.secretLine("Paste the token for " + source + " and press Enter:")
		if err != nil {
			return err
		}
		if tok == "" {
			return usage("no token on stdin")
		}
		if err := c.JSON(a.ctx, "POST", path, map[string]string{"token": tok}, nil); err != nil {
			return err
		}
		return a.out(map[string]any{"source": source, "state": "connected"}, "Connected to "+source+".")
	}
	// A sign-in ends in the browser that holds the member's session, so it is started there: the
	// Connections page begins it for the source named.
	page := strings.TrimSuffix(instance, "/") + "/connections?connect=" + url.QueryEscape(source)
	if a.env.OpenBrowser != nil && a.env.IsTerminal {
		if err := a.env.OpenBrowser(page); err != nil {
			a.note("Could not open a browser: %v", err)
		}
	}
	// The page does what the server asks: a sign-in, or a box for the token it issued. The words say
	// which, when the list says how the server signs members in.
	auth := ""
	var list struct {
		Connections []client.Connection `json:"connections"`
	}
	if err := c.Do(a.ctx, "GET", "/api/v1/connections", nil, "", &list); err == nil {
		for _, conn := range list.Connections {
			if conn.Source == source {
				auth = conn.Auth
			}
		}
	}
	msg := "Sign in to " + source + " in the browser: " + page
	if auth == "token" {
		msg = "Paste the token " + source + " issued you on the Connections page: " + page +
			"\nOr, in your own terminal: dropshelf connections connect " + source + " --token"
	}
	out := map[string]any{"source": source, "url": page}
	if auth != "" {
		out["auth"] = auth
	}
	return a.out(out, msg)
}

func (a *app) connectionsDisconnect(args []string) error {
	fs := a.flags("connections disconnect")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("name one source:\n%s", connectionsUsage)
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	if err := c.Do(a.ctx, "DELETE", "/api/v1/connections/"+url.PathEscape(pos[0]), nil, "", nil); err != nil {
		return err
	}
	return a.out(map[string]any{"source": pos[0], "state": ""}, "Disconnected from "+pos[0]+".")
}

// secretLine reads one line that must not be shown: without echo when stdin is a terminal, and as
// a plain line when it is piped.
func (a *app) secretLine(prompt string) (string, error) {
	if f, ok := a.env.Stdin.(*os.File); ok && a.env.IsTerminal && term.IsTerminal(int(f.Fd())) {
		a.note("%s", prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		if err != nil {
			return "", failure("the token could not be read: %v", err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	line, _ := a.input().ReadString('\n')
	return strings.TrimSpace(line), nil
}
