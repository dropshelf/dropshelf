package mcpkind

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseConfigDefaults(t *testing.T) {
	c, err := ParseConfig(json.RawMessage(`{"url":"https://mcp.example.internal/mcp","auth":"oauth","tools":["sales_by_day"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Drops != "any" || c.Policy != "open" || c.Access != "own" {
		t.Fatalf("defaults = drops %q, policy %q, access %q; want any, open, own", c.Drops, c.Policy, c.Access)
	}
	if !c.Allows("sales_by_day") || c.Allows("create_note") {
		t.Fatal("Allows does not follow the tools list")
	}
	if got := c.Origin(); got != "https://mcp.example.internal" {
		t.Fatalf("Origin() = %q", got)
	}
}

func TestParseConfigKeepsPort(t *testing.T) {
	c, err := ParseConfig(json.RawMessage(`{"url":"https://mcp.example.internal:8443/mcp","auth":"token","tools":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Origin(); got != "https://mcp.example.internal:8443" {
		t.Fatalf("Origin() = %q", got)
	}
}

func TestCheckURL(t *testing.T) {
	parse := func(u string) Config {
		c, err := ParseConfig(json.RawMessage(`{"url":"` + u + `","auth":"token","tools":[]}`))
		if err != nil {
			t.Fatalf("%s: %v", u, err)
		}
		return c
	}
	if err := parse("https://a.example/mcp").CheckURL(false); err != nil {
		t.Fatalf("https refused: %v", err)
	}
	if err := parse("http://a.example/mcp").CheckURL(false); err == nil {
		t.Fatal("http accepted while it is not allowed")
	}
	if err := parse("http://a.example/mcp").CheckURL(true); err != nil {
		t.Fatalf("http refused while it is allowed: %v", err)
	}
	if err := parse("ftp://a.example/mcp").CheckURL(true); err == nil {
		t.Fatal("ftp accepted")
	}
}

func TestParseConfigRefuses(t *testing.T) {
	cases := map[string]struct{ raw, want string }{
		"userinfo":        {`{"url":"https://u:p@a.example/mcp","auth":"oauth","tools":[]}`, "user"},
		"fragment":        {`{"url":"https://a.example/mcp#x","auth":"oauth","tools":[]}`, "fragment"},
		"no host":         {`{"url":"https:///mcp","auth":"oauth","tools":[]}`, "host"},
		"not a url":       {`{"url":"::","auth":"oauth","tools":[]}`, "address"},
		"auth":            {`{"url":"https://a.example/mcp","auth":"basic","tools":[]}`, "oauth, token or none"},
		"policy":          {`{"url":"https://a.example/mcp","auth":"oauth","tools":[],"policy":"nope"}`, "policy"},
		"access":          {`{"url":"https://a.example/mcp","auth":"oauth","tools":[],"access":"nope"}`, "access"},
		"drops":           {`{"url":"https://a.example/mcp","auth":"oauth","tools":[],"drops":"some"}`, "any or restricted"},
		"duplicate tool":  {`{"url":"https://a.example/mcp","auth":"oauth","tools":["a","a"]}`, "twice"},
		"empty tool":      {`{"url":"https://a.example/mcp","auth":"oauth","tools":[""]}`, "tool"},
		"unknown field":   {`{"url":"https://a.example/mcp","auth":"oauth","tools":[],"scope":[]}`, "scope"},
		"client on token": {`{"url":"https://a.example/mcp","auth":"token","oauthClientId":"x","tools":[]}`, "oauth"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseConfig(json.RawMessage(tc.raw))
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

// A stored source keeps working on a build that lacks its policy or access mode: the config loads.
func TestStoredConfigToleratesUnknownNames(t *testing.T) {
	raw := json.RawMessage(`{"url":"https://a.example/mcp","auth":"oauth","tools":["t"],"policy":"elsewhere","access":"elsewhere"}`)
	if _, err := ParseConfig(raw); err == nil {
		t.Fatal("ParseConfig, which checks a source being saved, accepted names nothing registered")
	}
	c, err := StoredConfig(raw)
	if err != nil {
		t.Fatalf("StoredConfig refused a saved source: %v", err)
	}
	if !c.Allows("t") {
		t.Fatal("the tools list was lost")
	}
}

// Origin is where a member's token may go, so two spellings of one place must compare equal.
func TestOriginIsCanonical(t *testing.T) {
	for in, want := range map[string]string{
		"HTTPS://MCP.Example.COM/mcp":      "https://mcp.example.com",
		"https://mcp.example.com:443/mcp":  "https://mcp.example.com",
		"http://mcp.example.com:80/mcp":    "http://mcp.example.com",
		"https://mcp.example.com:/mcp":     "https://mcp.example.com",
		"https://mcp.example.com:8443/mcp": "https://mcp.example.com:8443",
		"https://[::1]:8443/mcp":           "https://[::1]:8443",
	} {
		c, err := ParseConfig(json.RawMessage(`{"url":"` + in + `","auth":"token","tools":[]}`))
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got := c.Origin(); got != want {
			t.Errorf("Origin(%s) = %q, want %q", in, got, want)
		}
	}
	if _, err := ParseConfig(json.RawMessage(`{"url":"https://mcp.example.com:99999/mcp","auth":"token","tools":[]}`)); err == nil {
		t.Error("a port above 65535 was accepted")
	}
}

// A source saved by a build with an access mode or a policy this one lacks can still be edited:
// the name it already carries may stay, and no other source may take it.
func TestASavedSourceKeepsARuleThisBuildLacks(t *testing.T) {
	stored := json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"token","tools":["a"],"access":"elsewhere","policy":"elsewhere"}`)
	edited := json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"token","tools":[],"access":"elsewhere","policy":"elsewhere"}`)
	if _, err := ParseConfigOver(edited, stored); err != nil {
		t.Fatal(err)
	}
	for name, was := range map[string]json.RawMessage{"a new source": nil, "a source that did not have it": json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"token","tools":[]}`)} {
		if _, err := ParseConfigOver(edited, was); err == nil || !strings.Contains(err.Error(), "not one this server has") {
			t.Fatalf("%s took the rule: %v", name, err)
		}
	}
}

// A source with no ticked tools allows every tool that says it only reads; one with ticked tools
// allows those and no others, as a source saved before the choice existed does.
func TestAllowDefaultsFromTheTools(t *testing.T) {
	c, err := ParseConfig(json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"oauth","tools":[]}`))
	if err != nil || c.Allow != AllowReadOnly || !c.Allows("anything") {
		t.Fatalf("no tools: allow %q, err %v", c.Allow, err)
	}
	c, err = ParseConfig(json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"oauth","tools":["a"]}`))
	if err != nil || c.Allow != AllowListed || !c.Allows("a") || c.Allows("b") {
		t.Fatalf("ticked tools: allow %q, err %v", c.Allow, err)
	}
	for name, raw := range map[string]string{
		"read-only with a list": `{"url":"https://mcp.example.com/mcp","auth":"oauth","allow":"readonly","tools":["a"]}`,
		"all with a list":       `{"url":"https://mcp.example.com/mcp","auth":"oauth","allow":"all","tools":["a"]}`,
		"an unknown rule":       `{"url":"https://mcp.example.com/mcp","auth":"oauth","allow":"some","tools":[]}`,
	} {
		if _, err := ParseConfig(json.RawMessage(raw)); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	// All is every tool the server has, whatever it says of itself, and only when an admin says so.
	c, err = ParseConfig(json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"oauth","allow":"all","tools":[]}`))
	if err != nil || c.Allow != AllowAll || !c.Allows("anything") {
		t.Fatalf("all: allow %q, err %v", c.Allow, err)
	}
	// Listed with nothing ticked is a source that allows nothing, which an admin may want.
	c, err = ParseConfig(json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"oauth","allow":"listed","tools":[]}`))
	if err != nil || c.Allows("a") {
		t.Fatalf("listed and empty: %v", err)
	}
}

// A server that asks nobody to sign in has no client to sign in as.
func TestAuthNone(t *testing.T) {
	c, err := ParseConfig(json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"none","tools":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !c.NoSignIn() {
		t.Fatal("auth none is a server with no sign-in")
	}
	if _, err := ParseConfig(json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"none","oauthClientId":"x","oauthIssuer":"https://login.example.com","tools":[]}`)); err == nil {
		t.Fatal("a client id with no sign-in was accepted")
	}
}

// A source whose tools were listed stays listed when an edit leaves the rule out, even with no
// tools left: clearing the list must not open the source to every read-only tool.
func TestListedStaysListedWhenTheEditLeavesAllowOut(t *testing.T) {
	stored := json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"token","tools":["a"]}`)
	c, err := ParseConfigOver(json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"token","tools":[]}`), stored)
	if err != nil || c.Allow != AllowListed || c.Allows("a") {
		t.Fatalf("allow %q, err %v", c.Allow, err)
	}
	c, err = ParseConfigOver(json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"token","allow":"readonly","tools":[]}`), stored)
	if err != nil || c.Allow != AllowReadOnly {
		t.Fatalf("said outright: allow %q, err %v", c.Allow, err)
	}
}
