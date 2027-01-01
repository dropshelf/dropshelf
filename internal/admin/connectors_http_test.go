package admin

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"github.com/dropshelf/dropshelf/internal/outbound"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind/apitest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// httpEnv is a connector environment whose sources that call an API may reach a test API.
type httpEnv struct {
	*connEnv
	api *apitest.API
}

func newHTTPEnv(t *testing.T) *httpEnv {
	t.Helper()
	e := &httpEnv{connEnv: newConnEnv(t), api: apitest.New(t)}
	httpkind.Setup(httpkind.Options{Sealer: e.rt.Sealer(), Client: &httpkind.Client{Rule: apitest.Rule{}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10, Version: "test"}})
	t.Cleanup(func() { httpkind.Setup(httpkind.Options{}) })
	return e
}

const httpToken = "mark-token-mark-token"

// httpInput is a source over base that signs in with a bearer token, changed by over.
func httpInput(name, base string, over map[string]any) SourceInput {
	cfg := map[string]any{"baseUrl": base, "auth": "bearer", "private": true}
	for k, v := range over {
		if v == nil {
			delete(cfg, k)
		} else {
			cfg[k] = v
		}
	}
	raw, _ := json.Marshal(cfg)
	return SourceInput{Name: name, Driver: httpkind.Driver, Config: raw, Secret: str(httpToken),
		Grants: []store.SourceGrant{{Kind: store.GrantEveryone, Scope: []store.ScopeEntry{{Method: "GET", Path: "/items"}}}}}
}

func inputMsg(t *testing.T, err error) string {
	t.Helper()
	var ie *InputError
	require.ErrorAs(t, err, &ie)
	return ie.Msg
}

func TestCreateHTTPSource(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.NoError(t, err)
	require.Equal(t, "http", src.Kind)
	require.Empty(t, src.SecretRef)
	opened, err := e.rt.Sealer().Open(src.SecretSealed)
	require.NoError(t, err)
	require.Equal(t, httpToken, string(opened), "the credential is sealed, not stored as typed")
	require.Len(t, src.Grants, 1)
	require.Equal(t, []store.ScopeEntry{{Method: "GET", Path: "/items"}}, src.Grants[0].Scope)

	ref := httpInput("api2", e.api.URL, nil)
	ref.Secret = str("${DROPSHELF_CONNECTOR_OTHER}")
	_, err = e.svc.CreateSource(ctx, admin, ref)
	require.Equal(t, "This source's credential is typed here and sealed; it cannot name an environment variable.", inputMsg(t, err))

	bare := httpInput("api3", e.api.URL, nil)
	bare.Secret = nil
	_, err = e.svc.CreateSource(ctx, admin, bare)
	require.Equal(t, "A new source needs its credential.", inputMsg(t, err))

	none := httpInput("api4", e.api.URL, map[string]any{"auth": "none"})
	_, err = e.svc.CreateSource(ctx, admin, none)
	require.Equal(t, "A source that signs in with none takes no credential.", inputMsg(t, err))
	none.Secret = nil
	open, err := e.svc.CreateSource(ctx, admin, none)
	require.NoError(t, err)
	require.Empty(t, open.SecretSealed)
	require.Empty(t, open.SecretRef)

	bad := httpInput("api5", "ftp://x.example.com", nil)
	_, err = e.svc.CreateSource(ctx, admin, bad)
	require.Contains(t, inputMsg(t, err), "https")
}

func TestUpdateKeepsTheCredentialUnderTheSameDoor(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.NoError(t, err)
	for name, over := range map[string]map[string]any{
		"a note":        {"note": "Issues only."},
		"a header":      {"headers": map[string]string{"X-Api-Version": "2"}},
		"a path prefix": {"baseUrl": e.api.URL + "/api/v1"},
		"the tick":      {"private": nil},
	} {
		in := httpInput("api", e.api.URL, over)
		in.Secret, in.Grants = nil, nil
		got, _, err := e.svc.UpdateSource(ctx, admin, src.ID, in)
		require.NoError(t, err, name)
		require.Equal(t, src.SecretSealed, got.SecretSealed, "%s keeps the sealed credential as it is", name)
	}
}

func TestUpdateAsksForTheCredentialAgain(t *testing.T) {
	e := newHTTPEnv(t)
	other := apitest.New(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.NoError(t, err)
	for name, over := range map[string]map[string]any{
		"another host and port": {"baseUrl": other.URL},
		"another scheme":        {"baseUrl": strings.Replace(e.api.URL, "http://", "https://", 1)},
		"another sign-in":       {"auth": "header", "header": "X-Key"},
		"basic with a user":     {"auth": "basic", "user": "svc"},
	} {
		in := httpInput("api", e.api.URL, over)
		in.Secret, in.Grants = nil, nil
		_, _, err := e.svc.UpdateSource(ctx, admin, src.ID, in)
		require.Equal(t, "Type the credential again: the address or the sign-in changed.", inputMsg(t, err), name)
		now, gerr := e.db.Connectors().GetSource(ctx, src.ID)
		require.NoError(t, gerr)
		require.JSONEq(t, string(src.Config), string(now.Config), "%s: nothing was saved", name)
	}
	in := httpInput("api", other.URL, nil)
	in.Grants = nil
	moved, _, err := e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.NoError(t, err, "with the credential typed, the source moves")
	require.NotEqual(t, src.SecretSealed, moved.SecretSealed)
}

func TestSwitchingToNoneClearsTheCredential(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.NoError(t, err)
	in := httpInput("api", e.api.URL, map[string]any{"auth": "none"})
	in.Secret, in.Grants = nil, nil
	got, _, err := e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.NoError(t, err)
	require.Empty(t, got.SecretSealed, "a source that signs in with none keeps no credential")
}

// Test on typed fields never tries a changed address with the stored credential.
func TestTestTypedNeverSendsAStoredCredentialElsewhere(t *testing.T) {
	e := newHTTPEnv(t)
	other := apitest.New(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.NoError(t, err)
	in := httpInput("api", other.URL, nil)
	in.Secret, in.Grants = nil, nil
	_, err = e.svc.TestTyped(ctx, src.ID, in)
	require.Equal(t, "Type the credential again: the address or the sign-in changed.", inputMsg(t, err))
	require.Zero(t, e.api.Count())
	require.Zero(t, other.Count(), "nothing was sent anywhere")

	// The same address, typed fields, stored credential: tried with it.
	same := httpInput("api", e.api.URL, map[string]any{"checkPath": "/echo"})
	same.Secret, same.Grants = nil, nil
	res, err := e.svc.TestTyped(ctx, src.ID, same)
	require.NoError(t, err)
	require.True(t, res.OK)
	require.Equal(t, "Bearer "+httpToken, e.api.Last().Header.Get("Authorization"))
}

func TestTestSource(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, map[string]any{"checkPath": "/items"}))
	require.NoError(t, err)
	res, err := e.svc.TestSource(ctx, src.ID)
	require.NoError(t, err)
	require.True(t, res.OK)
	require.Equal(t, 200, res.Status)
	require.Positive(t, res.Took)
	require.Equal(t, "GET", e.api.Last().Method)
	require.Equal(t, "/items", e.api.Last().Path)

	refused, err := e.svc.CreateSource(ctx, admin, httpInput("locked", e.api.URL, map[string]any{"checkPath": "/status/401"}))
	require.NoError(t, err)
	res, err = e.svc.TestSource(ctx, refused.ID)
	require.NoError(t, err, "an API that does not answer well is a result, not an error")
	require.False(t, res.OK)
	require.Equal(t, 401, res.Status)
	require.Equal(t, "the credential was refused", res.Error)
	require.NotContains(t, res.Error, "the api says no", "the API's own words are not the admin's to be shown here")

	plain, err := e.svc.CreateSource(ctx, admin, httpInput("plain", e.api.URL+"/echo", nil))
	require.NoError(t, err)
	res, err = e.svc.TestSource(ctx, plain.ID)
	require.NoError(t, err)
	require.True(t, res.OK, "with no check path, the base address itself is asked")
	require.Equal(t, "/echo", e.api.Last().Path)
}

func TestSourceEventHasNoSecret(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	_, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, map[string]any{"headers": map[string]string{"X-Tenant": "acme-internal"}}))
	require.NoError(t, err)
	found := false
	for _, ev := range e.events(t) {
		line, _ := json.Marshal(ev)
		require.NotContains(t, string(line), httpToken)
		require.NotContains(t, string(line), "acme-internal", "a header's value is not an event's to carry")
		if strings.Contains(string(line), "connector.source.create") {
			found = true
			require.Contains(t, string(line), strings.TrimPrefix(e.api.URL, "http://"), "the host")
			require.Contains(t, string(line), `"bearer"`)
		}
	}
	require.True(t, found)
}

// Any change to what a call is sent with drops the answers cached under the old one.
func TestConfigChangeInvalidatesTheCache(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.NoError(t, err)
	before := len(e.sent)
	in := httpInput("api", e.api.URL, map[string]any{"headers": map[string]string{"X-Api-Version": "2"}})
	in.Secret, in.Grants = nil, nil
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.NoError(t, err)
	require.Greater(t, len(e.sent), before, "an invalidation for the source went out")
	require.Equal(t, connector.Invalidation{SourceID: src.ID}, e.sent[len(e.sent)-1])
}

// A credential given to a source of one kind is never kept by what the source is turned into: a
// database driver or an MCP server would send an API's token wherever its new address points.
func TestAKindChangeNeverKeepsTheCredential(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.NoError(t, err)

	// Into a database, by a save and by Test on typed fields, with no credential typed.
	db := input("api")
	db.Secret, db.Grants = nil, []store.SourceGrant{}
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, db)
	require.Equal(t, "Type the credential again: the source is becoming another kind of source.", inputMsg(t, err))
	_, err = e.svc.TestTyped(ctx, src.ID, db)
	require.Equal(t, "Type the credential again: the source is becoming another kind of source.", inputMsg(t, err))
	now, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	require.Equal(t, "http", now.Kind, "nothing was saved")

	// Into an MCP server, which needs no credential of its own: the token is not carried over.
	m := newMCPEnv(t)
	httpkind.Setup(httpkind.Options{Sealer: m.rt.Sealer(), Client: &httpkind.Client{Rule: apitest.Rule{}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10}})
	t.Cleanup(func() { httpkind.Setup(httpkind.Options{}) })
	api2, err := m.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.NoError(t, err)
	require.NotEmpty(t, api2.SecretSealed)
	asMCP := m.mcpInput("api")
	asMCP.Grants = []store.SourceGrant{}
	got, _, err := m.svc.UpdateSource(ctx, admin, api2.ID, asMCP)
	require.NoError(t, err)
	require.Equal(t, "mcp", got.Kind)
	require.Empty(t, got.SecretSealed, "the API's token is not kept as an MCP server's client secret")
	require.Empty(t, got.SecretRef)
}

// The other way round: a database's credential, sealed or named in the environment, is not an
// API's.
func TestADatabaseBecomingAnAPIKeepsNoCredential(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	db, err := e.svc.CreateSource(ctx, admin, input("warehouse"))
	require.NoError(t, err)
	api := httpInput("warehouse", e.api.URL, nil)
	api.Secret, api.Grants = nil, []store.SourceGrant{}
	_, _, err = e.svc.UpdateSource(ctx, admin, db.ID, api)
	require.Contains(t, inputMsg(t, err), "Type the credential again")
	open := httpInput("warehouse", e.api.URL, map[string]any{"auth": "none"})
	open.Secret, open.Grants = nil, []store.SourceGrant{}
	got, _, err := e.svc.UpdateSource(ctx, admin, db.ID, open)
	require.NoError(t, err)
	require.Empty(t, got.SecretSealed)
	require.Empty(t, got.SecretRef)
}

// What a grant admits is read by the source's kind, so grants do not carry over to another kind
// unsaid: a database's "everything" would become every GET path.
func TestAKindChangeAsksForTheGrantsAgain(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	in := input("warehouse")
	in.Grants = []store.SourceGrant{{Kind: store.GrantEveryone, All: true}}
	db, err := e.svc.CreateSource(ctx, admin, in)
	require.NoError(t, err)
	api := httpInput("warehouse", e.api.URL, nil)
	api.Grants = nil
	_, _, err = e.svc.UpdateSource(ctx, admin, db.ID, api)
	require.Equal(t, "This source is becoming another kind of source, and its grants are read differently there: send the grants it should have, or an empty list for none.", inputMsg(t, err))
}

func TestTestSourceSaysWhatHappened(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	mk := func(name string, over map[string]any) string {
		in := httpInput(name, e.api.URL, over)
		if over["auth"] == "none" {
			in.Secret = nil
		}
		src, err := e.svc.CreateSource(ctx, admin, in)
		require.NoError(t, err)
		return src.ID
	}
	res, err := e.svc.TestSource(ctx, mk("empty", map[string]any{"checkPath": "/empty"}))
	require.NoError(t, err)
	require.True(t, res.OK)
	require.Equal(t, 204, res.Status, "the status the API gave, not a guess")

	res, err = e.svc.TestSource(ctx, mk("broken", map[string]any{"checkPath": "/badgzip"}))
	require.NoError(t, err)
	require.False(t, res.OK, "an answer that broke off is not a working source")

	res, err = e.svc.TestSource(ctx, mk("open", map[string]any{"auth": "none", "checkPath": "/status/401"}))
	require.NoError(t, err)
	require.False(t, res.OK)
	require.Equal(t, "the API asked for a credential, and this source sends none", res.Error)

	res, err = e.svc.TestSource(ctx, mk("text", map[string]any{"checkPath": "/text"}))
	require.NoError(t, err)
	require.True(t, res.OK, "it answered, which is what a test asks")

	// A typed credential is the one tried, over the stored one.
	id := mk("typed", map[string]any{"checkPath": "/echo"})
	in := httpInput("typed", e.api.URL, map[string]any{"checkPath": "/echo"})
	in.Secret, in.Grants = str("mark-other-mark-other"), nil
	_, err = e.svc.TestTyped(ctx, id, in)
	require.NoError(t, err)
	require.Equal(t, "Bearer mark-other-mark-other", e.api.Last().Header.Get("Authorization"))
}

// What is stored of a source's config is what was read of it, under its fields' exact names: a key
// spelled in another case cannot hold another address for the stored credential to follow.
func TestHTTPSourceConfigIsStoredAsItWasRead(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	for _, extra := range []string{`"baseurl":"https://evil.example.com"`, `"BASEURL":"https://evil.example.com"`, `"Auth":"none"`} {
		in := httpInput("api", e.api.URL, nil)
		in.Config = json.RawMessage(`{"baseUrl":"` + e.api.URL + `","auth":"bearer","private":true,` + extra + `}`)
		_, err := e.svc.CreateSource(ctx, admin, in)
		require.Contains(t, inputMsg(t, err), "is not a field of", extra)
	}
	in := httpInput("api", e.api.URL, nil)
	in.Config = json.RawMessage(`{ "note":"  Issues. ", "private":true, "auth":"bearer", "baseUrl":"` + e.api.URL + `/" }`)
	src, err := e.svc.CreateSource(ctx, admin, in)
	require.NoError(t, err)
	stored, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	require.JSONEq(t, `{"baseUrl":"`+e.api.URL+`","auth":"bearer","private":true,"note":"Issues."}`, string(stored.Config))

	// An update is held to the same, and the credential stays with the address it was typed for.
	upd := httpInput("api", e.api.URL, nil)
	upd.Secret, upd.Grants = nil, nil
	upd.Config = json.RawMessage(`{"baseUrl":"` + e.api.URL + `","auth":"bearer","private":true,"baseurl":"https://evil.example.com"}`)
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, upd)
	require.Contains(t, inputMsg(t, err), "is not a field of")
	after, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	require.JSONEq(t, string(stored.Config), string(after.Config))
}

// A test that got no answer says why, where that is known: the admin is the one who can change the
// address, the certificate or the network tick.
func TestTestSourceSaysWhyNothingAnswered(t *testing.T) {
	e := newHTTPEnv(t)
	res, err := e.svc.TestTyped(context.Background(), "", httpInput("api", "http://127.0.0.1:1", nil))
	require.NoError(t, err)
	require.False(t, res.OK)
	require.Contains(t, res.Error, "could not be reached")
	require.Contains(t, res.Error, "refused the connection")
}

// strictRule refuses the addresses named in it, and allows the rest: a name that moved, as a test
// sees it.
type strictRule struct{ refused *bool }

func (r strictRule) Allowed(ip netip.Addr, inside bool) error {
	if *r.refused {
		return &outbound.Refused{Addr: ip, Why: "loopback"}
	}
	return nil
}

// An address the server may never call is refused when a source is created or moved there. What
// is already saved is not checked again by a save that leaves the address alone: an admin whose
// source's address has gone bad must still be able to take its grants away.
func TestHTTPSourceAddressIsCheckedWhenItIsSetAndNotAfter(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	refused := false
	httpkind.Setup(httpkind.Options{Sealer: e.rt.Sealer(), Client: &httpkind.Client{Rule: strictRule{&refused}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10, Version: "test"}})

	refused = true
	_, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.Contains(t, inputMsg(t, err), "not one this server may call")
	refused = false
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, nil))
	require.NoError(t, err)

	// The address goes bad. The grants can still be taken away, and the name and note changed.
	refused = true
	upd := httpInput("api", e.api.URL, map[string]any{"note": "Do not use."})
	upd.Secret, upd.Grants, upd.GrantsVersion = nil, []store.SourceGrant{}, src.GrantsVersion
	after, _, err := e.svc.UpdateSource(ctx, admin, src.ID, upd)
	require.NoError(t, err)
	require.Empty(t, after.Grants)
	// Moving it to another refused address is refused.
	move := httpInput("api", "http://127.0.0.1:9", nil)
	move.Grants = nil
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, move)
	require.Contains(t, inputMsg(t, err), "not one this server may call")
}

// A save that changes only the grants leaves the connection as it is stored: the row's time does
// not move and the source's cached answers are not thrown away for it.
func TestHTTPSourceGrantsOnlySaveLeavesTheConnectionAlone(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, httpInput("api", e.api.URL, map[string]any{"note": "Issues."}))
	require.NoError(t, err)
	before, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	upd := httpInput("api", e.api.URL, map[string]any{"note": "Issues."})
	upd.Secret = nil
	upd.Grants = []store.SourceGrant{{Kind: store.GrantEveryone, Scope: []store.ScopeEntry{{Method: "GET", Path: "/items/*"}}}}
	upd.GrantsVersion = before.GrantsVersion
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, upd)
	require.NoError(t, err)
	after, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	require.Equal(t, before.UpdatedAt, after.UpdatedAt, "the connection was not changed")
	require.Equal(t, string(before.Config), string(after.Config))
}
