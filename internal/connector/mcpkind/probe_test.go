package mcpkind_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector/mcpkind"
)

func states(p mcpkind.Probe) map[string]string {
	out := map[string]string{}
	for _, s := range p.Steps {
		out[s.ID] = s.State
	}
	return out
}

// A server that describes its sign-in and registers clients itself needs nothing more from the admin.
func TestProbeFindsOAuthWithRegistration(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	p := f.c.Probe(context.Background(), f.srv.URL())
	require.Equal(t, map[string]string{"connect": "ok", "signin": "ok", "provider": "ok"}, states(p))
	require.Equal(t, mcpkind.AuthOAuth, p.Auth)
	require.Equal(t, f.srv.Base, p.Issuer)
	require.True(t, p.RegistersClients)
}

func TestProbeFindsOAuthWithoutRegistration(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.srv.NoRegistration = true
	p := f.c.Probe(context.Background(), f.srv.URL())
	require.Equal(t, "ok", states(p)["provider"])
	require.Equal(t, mcpkind.AuthOAuth, p.Auth)
	require.False(t, p.RegistersClients, "the admin registers a client and enters its id")
}

// A server that answers and describes no sign-in takes a token from each member.
func TestProbeFindsATokenServer(t *testing.T) {
	f := newFixture(t, mcpkind.AuthToken)
	f.srv.NoMetadata = true
	p := f.c.Probe(context.Background(), f.srv.URL())
	require.Equal(t, map[string]string{"connect": "ok", "signin": "none", "provider": "skipped"}, states(p))
	require.Equal(t, mcpkind.AuthToken, p.Auth)
}

func TestProbeNothingAnswers(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	dead := httptest.NewServer(http.NotFoundHandler())
	addr := dead.URL + "/mcp"
	dead.Close()
	p := f.c.Probe(context.Background(), addr)
	require.Equal(t, map[string]string{"connect": "failed", "signin": "skipped", "provider": "skipped"}, states(p))
	require.Empty(t, p.Auth)

	// Something answers there, and it is not an MCP server.
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	p = f.c.Probe(context.Background(), other.URL+"/mcp")
	require.Equal(t, "failed", states(p)["connect"])
}

// The check reaches nothing a source could not: an address the instance would refuse is refused
// before any request, and a redirect is not followed.
func TestProbeKeepsTheInstancesRules(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	strict := &mcpkind.Client{Store: f.c.Store, Sealer: f.c.Sealer, Now: f.c.Now}
	before := len(f.srv.Requests())
	p := strict.Probe(context.Background(), f.srv.URL())
	require.Equal(t, "failed", states(p)["connect"])
	require.Contains(t, p.Steps[0].Detail, "https")
	require.Len(t, f.srv.Requests(), before, "nothing was sent")

	hits := 0
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer target.Close()
	hop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL+"/mcp", http.StatusFound) }))
	defer hop.Close()
	p = f.c.Probe(context.Background(), hop.URL+"/mcp")
	require.Equal(t, "failed", states(p)["connect"])
	require.Zero(t, hits, "a redirect is not followed")

	require.Equal(t, "failed", states(f.c.Probe(context.Background(), "not an address"))["connect"])
}

// A sign-in provider that does not name itself is not one to send a code to.
func TestProbeRefusesAProviderThatLies(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.srv.MetaIssuer = "https://elsewhere.example.com"
	p := f.c.Probe(context.Background(), f.srv.URL())
	require.Equal(t, map[string]string{"connect": "ok", "signin": "ok", "provider": "failed"}, states(p))
	require.Empty(t, p.Auth, "nothing is offered to save from it")
}

// An older server describes its sign-in at the root alone. Found and sound, it is an OAuth server.
// Found and unsound, it is not offered as a token server: the check says what is wrong.
func TestProbeReadsSignInDescribedAtTheRootAlone(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.srv.NoResourceMeta = true
	p := f.c.Probe(context.Background(), f.srv.URL())
	require.Equal(t, map[string]string{"connect": "ok", "signin": "ok", "provider": "ok"}, states(p))
	require.Equal(t, mcpkind.AuthOAuth, p.Auth)

	f.srv.MetaIssuer = "https://elsewhere.example.com"
	p = f.c.Probe(context.Background(), f.srv.URL())
	require.Equal(t, "failed", states(p)["provider"])
	require.Empty(t, p.Auth, "a sign-in that cannot be used is not a server that takes tokens")
}

// An address that carries a name and a password would send them: it is not asked.
func TestProbeSendsNoCredentialFromTheAddress(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	before := len(f.srv.Requests())
	withUser := strings.Replace(f.srv.URL(), "://", "://kari:secret@", 1)
	p := f.c.Probe(context.Background(), withUser)
	require.Equal(t, "failed", states(p)["connect"])
	require.Len(t, f.srv.Requests(), before)
}

// A server that answers anyone and describes no sign-in asks nobody to sign in. One that answers
// anyone and still describes a sign-in is an OAuth server.
func TestProbeFindsAnOpenServer(t *testing.T) {
	f := newFixture(t, mcpkind.AuthToken)
	f.srv.Open, f.srv.NoMetadata = true, true
	p := f.c.Probe(context.Background(), f.srv.URL())
	require.Equal(t, map[string]string{"connect": "ok", "signin": "none", "provider": "skipped"}, states(p))
	require.Equal(t, mcpkind.AuthNone, p.Auth)
	// With nobody to sign in, its tools can be read at once: how many there are, and how many say
	// they only read, which is how many a drop could call as the source stands.
	require.NotNil(t, p.Tools)
	require.Equal(t, 8, p.Tools.Offered)
	require.Equal(t, 6, p.Tools.ReadOnly)

	f.srv.NoMetadata = false
	require.Equal(t, mcpkind.AuthOAuth, f.c.Probe(context.Background(), f.srv.URL()).Auth)
}

// A server that greets anyone and then asks for a credential is not one that asks nobody to sign in.
func TestProbeDoesNotTakeAGreetingForAnOpenServer(t *testing.T) {
	f := newFixture(t, mcpkind.AuthToken)
	f.srv.OpenHandshake, f.srv.NoMetadata = true, true
	p := f.c.Probe(context.Background(), f.srv.URL())
	require.Equal(t, mcpkind.AuthToken, p.Auth)
	require.Nil(t, p.Tools)
}
