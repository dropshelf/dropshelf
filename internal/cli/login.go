package cli

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/client"
	"github.com/dropshelf/dropshelf/internal/pagetheme"
)

// loginTimeout is how long login waits for the browser to come back; a variable for tests.
var loginTimeout = 5 * time.Minute

// login signs in: in a browser through the instance's OAuth server, or with a personal access token
// read from stdin (section 7.2).
func (a *app) login(args []string) error {
	fs := a.flags("login")
	withToken := fs.Bool("token", false, "read a personal access token from stdin instead of signing in in a browser")
	skillsMode := fs.String("skills", "ask", "the dropshelf-cli skill for agents that lack it: ask, yes or no")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if *skillsMode != "ask" && *skillsMode != "yes" && *skillsMode != "no" {
		return usage("--skills is ask, yes or no, not %q", *skillsMode)
	}
	if len(pos) > 1 {
		return usage("login takes at most one instance URL")
	}
	if len(pos) == 1 {
		a.instance = pos[0]
	}
	instance, err := a.instanceURL()
	if err != nil {
		return err
	}
	if *withToken && a.linked {
		// A token goes only to an instance someone named: a folder's link can name any host.
		return usage("this folder's link names %s; to send it a token, name it: dropshelf login %s --token", instance, instance)
	}
	var cred *Credentials
	if *withToken {
		var line string
		if a.env.ReadSecret != nil {
			// A person at a terminal is told what the command waits for, and the token is not shown.
			a.note("Paste your personal access token and press Enter. It is not shown as you type.")
			line, err = a.env.ReadSecret()
			if errors.Is(err, ErrCancelled) {
				return usage("login cancelled; nothing was stored")
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return fmt.Errorf("the token could not be read: %w", err)
			}
			if line = strings.TrimSpace(line); line == "" {
				return usage("no token was entered; nothing was stored")
			}
		} else {
			line, err = a.input().ReadString('\n')
		}
		line = strings.TrimSpace(line)
		if line == "" {
			if err != nil {
				return usage("login --token reads the token from stdin: echo \"$TOKEN\" | dropshelf login --token")
			}
			return usage("the token on stdin is empty")
		}
		cred = &Credentials{AccessToken: line, PAT: true}
	} else {
		if cred, err = a.browserLogin(instance); err != nil {
			return err
		}
	}
	c := &client.Client{BaseURL: instance, HTTP: a.env.HTTP, UserAgent: "dropshelf-cli/" + a.env.Version,
		Token: func(context.Context) (string, error) { return cred.AccessToken, nil }}
	me, err := c.Me(a.ctx)
	if err != nil {
		return err
	}
	if err := a.env.Creds.Put(instance, cred); err != nil {
		return err
	}
	conf := a.readConfig()
	conf.Instance = instance
	if err := a.writeConfig(conf); err != nil {
		return err
	}
	hint, sources, _ := a.sourcesHint(c)
	if !a.json {
		if _, err := fmt.Fprintf(a.env.Stdout, "Signed in to %s as %s.\n", instance, who(me)); err != nil {
			return err
		}
		if hint != "" {
			if _, err := fmt.Fprintln(a.env.Stdout, hint); err != nil {
				return err
			}
		}
	}
	skills := a.loginSkills(*skillsMode)
	if !a.json {
		return nil
	}
	out := map[string]any{"instance": instance, "id": me.ID, "email": me.Email, "name": me.Name, "skills": skills}
	if sources != nil {
		out["sources"] = sources
	}
	return a.out(out, "")
}

func who(m *client.Me) string {
	if m.Name != "" && m.Name != m.Email {
		return fmt.Sprintf("%s <%s>", m.Name, m.Email)
	}
	return m.Email
}

// browserLogin runs authorization code with PKCE and a loopback redirect on 127.0.0.1 and an
// ephemeral port (RFC 8252).
func (a *app) browserLogin(instance string) (*Credentials, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer func() { _ = ln.Close() }()
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port)
	pkce, err := client.NewPKCE()
	if err != nil {
		return nil, err
	}
	state, err := client.RandomState()
	if err != nil {
		return nil, err
	}
	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("state") != state {
			// Not this login's answer: a stray request, or a page probing local ports. It is refused
			// and the login keeps waiting for its own.
			http.Error(w, "This is not the sign-in this login started.", http.StatusBadRequest)
			return
		}
		var res result
		switch {
		case q.Get("error") != "":
			res.err = failure("the sign-in was refused: %s %s", q.Get("error"), q.Get("error_description"))
		case q.Get("code") == "":
			res.err = failure("the sign-in came back with no code")
		default:
			res.code = q.Get("code")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, callbackPage(res.err))
		select {
		case done <- res:
		default:
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	u := client.AuthorizeURL(instance, redirect, state, pkce)
	a.note("Opening your browser to sign in to %s. If it does not open, visit:\n%s", instance, u)
	if a.env.OpenBrowser != nil {
		if err := a.env.OpenBrowser(u); err != nil {
			a.note("Could not open a browser: %v", err)
		}
	}
	ctx, cancel := context.WithTimeout(a.ctx, loginTimeout)
	defer cancel()
	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		return nil, failure("the sign-in did not come back within %s", loginTimeout)
	}
	if res.err != nil {
		return nil, res.err
	}
	c := &client.Client{BaseURL: instance, HTTP: a.env.HTTP}
	t, err := c.ExchangeCode(a.ctx, res.code, redirect, pkce, a.env.Now())
	if err != nil {
		return nil, failure("the sign-in could not be completed: %v", err)
	}
	return &Credentials{AccessToken: t.AccessToken, RefreshToken: t.RefreshToken, ExpiresAt: t.ExpiresAt}, nil
}

// logout revokes the stored sign-in on the instance and forgets it.
func (a *app) logout(args []string) error {
	fs := a.flags("logout")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	instance, err := a.instanceURL()
	if err != nil {
		return err
	}
	cred, err := a.env.Creds.Get(instance)
	if err != nil {
		return err
	}
	if cred == nil {
		return a.out(map[string]any{"instance": instance, "signedOut": true}, "Not signed in to "+instance+".")
	}
	if !cred.PAT {
		tok := cred.RefreshToken
		if tok == "" {
			tok = cred.AccessToken
		}
		c := &client.Client{BaseURL: instance, HTTP: a.env.HTTP}
		if err := c.Revoke(a.ctx, tok); err != nil {
			return failure("the sign-in could not be revoked on %s, so it is kept here; try again: %v", instance, err)
		}
	}
	if err := a.env.Creds.Delete(instance); err != nil {
		return err
	}
	msg := "Signed out of " + instance + "."
	if cred.PAT {
		msg += " The personal access token itself still works until you delete it in the dashboard."
	}
	return a.out(map[string]any{"instance": instance, "signedOut": true}, msg)
}

// whoami prints the member and instance this machine signs in as.
func (a *app) whoami(args []string) error {
	fs := a.flags("whoami")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c, instance, err := a.client()
	if err != nil {
		return err
	}
	me, err := c.Me(a.ctx)
	if err != nil {
		return err
	}
	out := map[string]any{"instance": instance, "id": me.ID, "email": me.Email, "name": me.Name}
	text := fmt.Sprintf("%s on %s\nMember id: %s", who(me), instance, me.ID)
	if hint, sources, _ := a.sourcesHint(c); hint != "" {
		out["sources"] = sources
		text += "\n" + hint
	}
	return a.out(out, text)
}

// callbackPage is what the browser shows when the sign-in comes back to the loopback: the terminal
// takes it from there, or err says why it stopped. It wears the instance's sign-in pages' theme.
func callbackPage(err error) string {
	title, body := "Back to the terminal", `<p class="muted">You can close this tab; the terminal finishes signing in.</p>`
	if err != nil {
		title, body = "Sign-in stopped", `<p class="note danger">`+html.EscapeString(err.Error())+`</p>`
	}
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + title + ` - dropshelf</title>
` + pagetheme.Style + `
</head>
<body>
<main>
` + pagetheme.Brand + `
<div class="card">
<h1>` + title + `</h1>
` + body + `
</div>
</main>
</body>
</html>
`
}
