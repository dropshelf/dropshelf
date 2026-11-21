package mcpkind

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// A probe is what an admin is shown before adding a server: whether anything answers MCP at an
// address, whether it says where members sign in, and whether that sign-in server is one dropshelf
// would use. It sends no credential and saves nothing. It keeps the rules of a real sign-in
// (CheckURL, no redirect followed, answers capped), so it reaches nothing a source could not.

// The states of a step.
const (
	StepOK      = "ok"
	StepFailed  = "failed"
	StepNone    = "none"    // looked, and the server describes none
	StepSkipped = "skipped" // not looked at, because an earlier step settled it
)

// The steps, in order.
const (
	StepConnect  = "connect"
	StepSignIn   = "signin"
	StepProvider = "provider"
)

// ProbeStep is one step of a probe and one sentence about how it went.
type ProbeStep struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	// anonymous is the connect step having been answered with no credential asked for.
	anonymous bool
}

// Probe is what was found. Auth is how members would sign in, empty when the probe cannot say;
// Issuer is the sign-in server found, and RegistersClients whether it registers dropshelf itself.
type Probe struct {
	Steps            []ProbeStep `json:"steps"`
	Auth             string      `json:"auth"`
	Issuer           string      `json:"issuer"`
	RegistersClients bool        `json:"registersClients"`
	// Tools is how many tools the server offers and how many say they only read, when they could
	// be read with no credential; nil when somebody has to sign in first.
	Tools *ProbeTools `json:"tools,omitempty"`
}

// ProbeTools counts a server's tools.
type ProbeTools struct {
	Offered  int `json:"offered"`
	ReadOnly int `json:"readOnly"`
}

const probeTimeout = 10 * time.Second

// Probe checks the server at rawURL.
func (c *Client) Probe(ctx context.Context, rawURL string) Probe {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	skipped := func(id string) ProbeStep { return ProbeStep{ID: id, State: StepSkipped, Detail: "Skipped"} }
	p := Probe{}
	connect := c.probeConnect(ctx, rawURL)
	p.Steps = append(p.Steps, connect)
	if connect.State != StepOK {
		p.Steps = append(p.Steps, skipped(StepSignIn), skipped(StepProvider))
		return p
	}
	cfg := Config{URL: rawURL, Auth: AuthOAuth}
	named := c.namesSignIn(ctx, rawURL)
	meta, err := c.discover(ctx, cfg)
	switch {
	case err == nil:
		where := "The server signs members in itself"
		if named {
			where = "Members sign in at " + strings.TrimSuffix(meta.Issuer, "/")
		}
		registers := "It registers dropshelf by itself"
		if meta.RegistrationEndpoint == "" {
			registers = "It does not register clients, so you enter a client id"
		}
		p.Steps = append(p.Steps, ProbeStep{ID: StepSignIn, State: StepOK, Detail: where},
			ProbeStep{ID: StepProvider, State: StepOK, Detail: registers})
		p.Auth, p.Issuer, p.RegistersClients = AuthOAuth, strings.TrimSuffix(meta.Issuer, "/"), meta.RegistrationEndpoint != ""
	case named || !errors.Is(err, errNoSignIn):
		// Something was found, or looking failed: either way this is not a server known to take
		// tokens, and saying so would add it wrongly.
		found := ProbeStep{ID: StepSignIn, State: StepOK, Detail: "The server says where members sign in"}
		if !named {
			found.Detail = "Sign-in settings were looked for at the server itself"
		}
		p.Steps = append(p.Steps, found, ProbeStep{ID: StepProvider, State: StepFailed, Detail: probeWords(err)})
	case connect.anonymous:
		// It answered a request that carried no credential, and describes no sign-in: nobody signs in.
		p.Steps = append(p.Steps, ProbeStep{ID: StepSignIn, State: StepNone, Detail: "None found, and the server asks for none"}, skipped(StepProvider))
		// A greeting is not service: the server asks nobody to sign in only if it also lists its
		// tools for nobody. One that asks for a credential then takes a token from each member.
		tools, err := c.list(ctx, Config{URL: rawURL, Auth: AuthNone}, "")
		if errors.Is(err, ErrNeedsReauth) {
			p.Steps[len(p.Steps)-2].Detail = "None found, so each member pastes a token"
			p.Auth = AuthToken
			break
		}
		p.Auth = AuthNone
		if err == nil {
			p.Tools = &ProbeTools{Offered: len(tools)}
			for _, t := range tools {
				if t.ReadOnly {
					p.Tools.ReadOnly++
				}
			}
		}
	default:
		p.Steps = append(p.Steps, ProbeStep{ID: StepSignIn, State: StepNone, Detail: "None found, so each member pastes a token"}, skipped(StepProvider))
		p.Auth = AuthToken
	}
	return p
}

// probeConnect asks the address what an MCP client asks first, with no credential.
func (c *Client) probeConnect(ctx context.Context, rawURL string) ProbeStep {
	failed := func(format string, args ...any) ProbeStep {
		return ProbeStep{ID: StepConnect, State: StepFailed, Detail: fmt.Sprintf(format, args...)}
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return failed("This is not an address")
	}
	if u.User != nil || u.Fragment != "" {
		// A name and a password in an address would be sent with the request.
		return failed("An address carries no user name, password or fragment")
	}
	if err := (Config{URL: rawURL}).CheckURL(c.AllowHTTP); err != nil {
		return failed("%s", brief(err.Error()))
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"dropshelf","version":"probe"}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(body))
	if err != nil {
		return failed("This is not an address")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := c.plain().Do(req)
	if err != nil {
		return failed("Couldn't reach this address")
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	kind := resp.Header.Get("Content-Type")
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ProbeStep{ID: StepConnect, State: StepOK, Detail: "It answers, and asks members to sign in"}
	case resp.StatusCode == http.StatusOK && (strings.HasPrefix(kind, "application/json") || strings.HasPrefix(kind, "text/event-stream")):
		return ProbeStep{ID: StepConnect, State: StepOK, Detail: "It answers without asking anyone to sign in", anonymous: true}
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return failed("It sends the request to another address, which is not followed")
	}
	return failed("Something answers there, but not as an MCP server (%s)", resp.Status)
}

// namesSignIn reports whether the server's own description names a sign-in server (RFC 9728).
func (c *Client) namesSignIn(ctx context.Context, rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	base := u.Scheme + "://" + u.Host
	for _, at := range []string{base + "/.well-known/oauth-protected-resource" + strings.TrimSuffix(u.Path, "/"), base + "/.well-known/oauth-protected-resource"} {
		var prm struct {
			AuthorizationServers []string `json:"authorization_servers"`
		}
		if ok, err := c.getJSON(ctx, at, &prm); err == nil && ok && len(prm.AuthorizationServers) > 0 {
			return true
		}
	}
	return false
}

// probeWords is why a sign-in server cannot be used, in words fit to show. What a failed request
// says of the network (an address, a certificate's names) stays in the server's log.
func probeWords(err error) string {
	msg := strings.TrimPrefix(err.Error(), "mcp: ")
	if strings.Contains(msg, "did not answer") || errors.Is(err, context.DeadlineExceeded) {
		return "The sign-in server could not be reached"
	}
	return brief(msg)
}
