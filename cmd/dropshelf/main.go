// Command dropshelf is the user CLI (design 2026-11-11 section 7). It builds its environment from
// the process and runs internal/cli; it never contains the server.
package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"time"

	"golang.org/x/term"

	"github.com/dropshelf/dropshelf/internal/cli"
	"github.com/dropshelf/dropshelf/internal/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	dir, _ := os.Getwd()
	env := cli.Env{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin, Dir: dir, Getenv: os.Getenv,
		IsTerminal:  term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())),
		OpenBrowser: openBrowser, Version: version.Version, Commit: version.Commit, Executable: os.Executable,
		HTTP: newHTTPClient()}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		env.ReadSecret = readSecret
	}
	os.Exit(cli.Run(ctx, env, os.Args[1:]))
}

// dialTimeout bounds connecting to the instance.
const dialTimeout = 10 * time.Second

// newHTTPClient is the CLI's client: a stalled instance cannot hang an agent, since connecting, the
// TLS handshake and the wait for an answer's first byte are bounded, the last past the instance's
// 60-second long-poll. There is no total timeout, so a long upload or download still finishes.
func newHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext
	tr.TLSHandshakeTimeout = 10 * time.Second
	tr.ResponseHeaderTimeout = 90 * time.Second
	return &http.Client{Transport: tr}
}

// readSecret reads a token typed at the terminal: in raw mode, so nothing is echoed and Ctrl-C and
// Ctrl-D reach cli.ReadHiddenLine as keys, then the terminal is put back as it was.
func readSecret() (string, error) {
	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = term.Restore(fd, old)
		_, _ = fmt.Fprintln(os.Stderr)
	}()
	return cli.ReadHiddenLine(os.Stdin)
}

// openBrowser opens a URL in the person's browser.
func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
