package httpkind

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/dropshelf/dropshelf/internal/outbound"

	"github.com/stretchr/testify/require"
)

func cfg(t *testing.T, over map[string]any) Config {
	t.Helper()
	m := map[string]any{"baseUrl": "https://gitlab.example.com/api/v4", "auth": "bearer"}
	for k, v := range over {
		m[k] = v
	}
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	c, err := ParseConfig(raw)
	require.NoError(t, err)
	return c
}

func TestConfigAccepts(t *testing.T) {
	c := cfg(t, map[string]any{"baseUrl": "https://gitlab.example.com/api/v4/", "headers": map[string]string{"Accept": "application/json"},
		"checkPath": "/version", "note": "Issues.", "docs": "https://docs.example.com/api/"})
	require.Equal(t, "https://gitlab.example.com/api/v4", c.BaseURL, "the trailing slash is dropped")
	require.NoError(t, c.Check(false, true))
	require.Equal(t, "https://gitlab.example.com", c.Origin())

	require.NoError(t, cfg(t, map[string]any{"auth": "none"}).Check(false, true))
	require.NoError(t, cfg(t, map[string]any{"auth": "basic", "user": "svc"}).Check(false, true))
	require.NoError(t, cfg(t, map[string]any{"auth": "header", "header": "PRIVATE-TOKEN"}).Check(false, true))
	require.NoError(t, cfg(t, map[string]any{"baseUrl": "http://api.internal:8080", "private": true}).Check(true, true))
	require.Equal(t, "http://api.internal:8080", cfg(t, map[string]any{"baseUrl": "http://api.internal:8080"}).Origin())
	require.Equal(t, "https://x.example.com", cfg(t, map[string]any{"baseUrl": "https://X.example.com:443/a"}).Origin(), "the default port and the host's case do not make another origin")
}

func TestParseConfigRefusesUnknownFields(t *testing.T) {
	_, err := ParseConfig(json.RawMessage(`{"baseUrl":"https://x.example.com","auth":"none","secret":"s"}`))
	require.Error(t, err)
	_, err = ParseConfig(json.RawMessage(`not json`))
	require.Error(t, err)
}

func TestConfigCheck(t *testing.T) {
	many := map[string]string{}
	for i := range 21 {
		many[fmt.Sprintf("X-H-%d", i)] = "v"
	}
	for name, tc := range map[string]struct {
		over         map[string]any
		http, inside bool
		want         string
	}{
		"http while https only":              {over: map[string]any{"baseUrl": "http://x.example.com"}, inside: true, want: "connectors.http.allowHTTP"},
		"another scheme":                     {over: map[string]any{"baseUrl": "ftp://x.example.com"}, inside: true, want: "https"},
		"no host":                            {over: map[string]any{"baseUrl": "https:///a"}, inside: true, want: "host"},
		"a user part":                        {over: map[string]any{"baseUrl": "https://u:p@x.example.com"}, inside: true, want: "user"},
		"a query":                            {over: map[string]any{"baseUrl": "https://x.example.com/a?b=1"}, inside: true, want: "query"},
		"a fragment":                         {over: map[string]any{"baseUrl": "https://x.example.com/a#b"}, inside: true, want: "fragment"},
		"an unknown sign-in":                 {over: map[string]any{"auth": "oauth"}, inside: true, want: "none, bearer, basic or header"},
		"basic with no user":                 {over: map[string]any{"auth": "basic"}, inside: true, want: "user"},
		"header with no name":                {over: map[string]any{"auth": "header"}, inside: true, want: "header"},
		"bearer with a user":                 {over: map[string]any{"user": "svc"}, inside: true, want: "user"},
		"bearer with a header":               {over: map[string]any{"header": "X-Key"}, inside: true, want: "header"},
		"too many headers":                   {over: map[string]any{"headers": many}, inside: true, want: "at most 20"},
		"Authorization as a header":          {over: map[string]any{"headers": map[string]string{"authorization": "x"}}, inside: true, want: "Authorization"},
		"Host as a header":                   {over: map[string]any{"headers": map[string]string{"Host": "x"}}, inside: true, want: "Host"},
		"Content-Length":                     {over: map[string]any{"headers": map[string]string{"content-length": "1"}}, inside: true, want: "Content-Length"},
		"Transfer-Encoding":                  {over: map[string]any{"headers": map[string]string{"Transfer-Encoding": "chunked"}}, inside: true, want: "Transfer-Encoding"},
		"Connection":                         {over: map[string]any{"headers": map[string]string{"Connection": "close"}}, inside: true, want: "Connection"},
		"Upgrade":                            {over: map[string]any{"headers": map[string]string{"Upgrade": "h2c"}}, inside: true, want: "Upgrade"},
		"a Proxy- header":                    {over: map[string]any{"headers": map[string]string{"Proxy-Authorization": "x"}}, inside: true, want: "Proxy-"},
		"the sign-in's own header":           {over: map[string]any{"auth": "header", "header": "X-Api-Key", "headers": map[string]string{"x-api-key": "x"}}, inside: true, want: "X-Api-Key"},
		"a header name with a space":         {over: map[string]any{"headers": map[string]string{"X Bad": "x"}}, inside: true, want: "header name"},
		"a header value with a line break":   {over: map[string]any{"headers": map[string]string{"X-A": "a\r\nX-B: b"}}, inside: true, want: "line break"},
		"private while forbidden":            {over: map[string]any{"private": true}, inside: false, want: "connectors.http.allowPrivate"},
		"a root certificate that is not PEM": {over: map[string]any{"rootCert": "nope"}, inside: true, want: "PEM"},
		"a check path with no slash":         {over: map[string]any{"checkPath": "version"}, inside: true, want: "check path"},
		"a check path with a query":          {over: map[string]any{"checkPath": "/v?x=1"}, inside: true, want: "check path"},
		"docs that is not a link":            {over: map[string]any{"docs": "javascript:alert(1)"}, inside: true, want: "docs link"},
		"a note too long":                    {over: map[string]any{"note": strings.Repeat("n", 2001)}, inside: true, want: "note"},
	} {
		err := cfg(t, tc.over).Check(tc.http, tc.inside)
		require.Error(t, err, name)
		require.Contains(t, err.Error(), tc.want, name)
	}
}

func TestSameDoor(t *testing.T) {
	old := cfg(t, map[string]any{"auth": "header", "header": "X-Key"})
	for name, over := range map[string]map[string]any{
		"a path prefix":     {"baseUrl": "https://gitlab.example.com/api/v5"},
		"a note":            {"note": "new"},
		"headers":           {"headers": map[string]string{"Accept": "text/plain"}},
		"private":           {"private": true},
		"the header's case": {"header": "x-key"},
	} {
		m := map[string]any{"auth": "header", "header": "X-Key"}
		for k, v := range over {
			m[k] = v
		}
		require.True(t, cfg(t, m).SameDoor(old), name)
	}
	for name, over := range map[string]map[string]any{
		"another host":    {"baseUrl": "https://evil.example.com/api/v4"},
		"another port":    {"baseUrl": "https://gitlab.example.com:8443/api/v4"},
		"another scheme":  {"baseUrl": "http://gitlab.example.com/api/v4"},
		"another sign-in": {"auth": "bearer", "header": ""},
		"another header":  {"header": "X-Other"},
	} {
		m := map[string]any{"auth": "header", "header": "X-Key"}
		for k, v := range over {
			m[k] = v
		}
		require.False(t, cfg(t, m).SameDoor(old), name)
	}
	basic := cfg(t, map[string]any{"auth": "basic", "user": "svc"})
	require.False(t, cfg(t, map[string]any{"auth": "basic", "user": "other"}).SameDoor(basic), "another user")
}

// Two hosts that differ only by a letter a lower-casing folds away are two hosts: a credential
// given for one is never taken as given for the other.
func TestSameDoorIsNotFooledByALookalikeHost(t *testing.T) {
	plain := cfg(t, map[string]any{"baseUrl": "https://api.initech.com"})
	for _, host := range []string{"https://api.\u0130nitech.com", "https://api.\u212Anitech.com", "https://\u00e4pi.initech.com"} {
		raw := []byte(`{"baseUrl":"` + host + `","auth":"bearer"}`)
		c, err := ParseConfig(raw)
		require.NoError(t, err)
		require.ErrorContains(t, c.Check(false, true), "xn--", "a host outside ASCII is refused: %s", host)
		require.False(t, c.SameDoor(plain), host)
		require.False(t, plain.SameDoor(c), host)
	}
	none, err := ParseConfig(json.RawMessage(`{"baseUrl":"","auth":"bearer"}`))
	require.NoError(t, err)
	require.False(t, none.SameDoor(none), "no origin is no door")
	require.True(t, cfg(t, map[string]any{"baseUrl": "https://xn--pi-via.initech.com"}).Check(false, true) == nil, "the xn-- form is how such a host is written")
}

func TestSameDoorAsksAgainWhenTheTrustedAuthorityChanges(t *testing.T) {
	a := cfg(t, map[string]any{"rootCert": testCA})
	require.False(t, cfg(t, nil).SameDoor(a), "dropping the root certificate changes which server is trusted")
	require.True(t, cfg(t, map[string]any{"rootCert": testCA}).SameDoor(a))
}

func TestConfigCheckMore(t *testing.T) {
	for name, tc := range map[string]struct {
		over map[string]any
		want string
	}{
		"port 0":                          {map[string]any{"baseUrl": "https://x.example.com:0"}, "port"},
		"a port too large":                {map[string]any{"baseUrl": "https://x.example.com:99999"}, "port"},
		"a dot segment in the base path":  {map[string]any{"baseUrl": "https://x.example.com/a/../b"}, "base address"},
		"an escaped dot segment":          {map[string]any{"baseUrl": "https://x.example.com/a/%2e%2e/b"}, "base address"},
		"a check path that leaves":        {map[string]any{"checkPath": "/../admin"}, "check path"},
		"a check path with a bad escape":  {map[string]any{"checkPath": "/%zz"}, "check path"},
		"the same header twice":           {map[string]any{"headers": map[string]string{"X-A": "1", "x-a": "2"}}, "twice"},
		"Cookie as a header":              {map[string]any{"headers": map[string]string{"Cookie": "s=1"}}, "Cookie"},
		"a method override":               {map[string]any{"headers": map[string]string{"X-HTTP-Method-Override": "DELETE"}}, "X-Http-Method-Override"},
		"another method override":         {map[string]any{"headers": map[string]string{"x-method-override": "PUT"}}, "X-Method-Override"},
		"Accept-Encoding":                 {map[string]any{"headers": map[string]string{"Accept-Encoding": "identity"}}, "Accept-Encoding"},
		"Content-Type":                    {map[string]any{"headers": map[string]string{"content-type": "text/plain"}}, "Content-Type"},
		"a user with a colon":             {map[string]any{"auth": "basic", "user": "a:b"}, "user"},
		"a user with a control character": {map[string]any{"auth": "basic", "user": "a\tb"}, "user"},
		"a header for basic sign-in":      {map[string]any{"auth": "basic", "user": "svc", "header": "X-Key"}, "header"},
		"a user for header sign-in":       {map[string]any{"auth": "header", "header": "X-Key", "user": "svc"}, "user"},
		"Host as the credential's header": {map[string]any{"auth": "header", "header": "Host"}, "Host"},
		"a certificate and a key":         {map[string]any{"rootCert": testCA + "-----BEGIN " + "PRIVATE KEY-----\nAAAA\n-----END " + "PRIVATE KEY-----\n"}, "certificate"},
		"a certificate that is not one":   {map[string]any{"rootCert": "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"}, "certificate"},
		"text after the certificate":      {map[string]any{"rootCert": testCA + "and more"}, "certificate"},
	} {
		err := cfg(t, tc.over).Check(false, true)
		require.Error(t, err, name)
		require.Contains(t, err.Error(), tc.want, name)
	}
	// An API that takes its key in Authorization or in a cookie, in a form of its own, signs in by header.
	require.NoError(t, cfg(t, map[string]any{"auth": "header", "header": "Authorization"}).Check(false, true))
	require.NoError(t, cfg(t, map[string]any{"auth": "header", "header": "Cookie"}).Check(false, true))
	require.NoError(t, cfg(t, map[string]any{"rootCert": testCA + testCA}).Check(false, true), "several authorities")
}

func TestParseConfigTakesOneObject(t *testing.T) {
	for _, raw := range []string{`null`, `{"baseUrl":"https://x.example.com","auth":"none"} {"auth":"bearer"}`, `{"baseUrl":"https://x.example.com","auth":"none"}x`, `[]`, `"s"`} {
		_, err := ParseConfig(json.RawMessage(raw))
		require.Error(t, err, raw)
	}
}

// A key spelled in another case is another key to the database, which also puts a config's keys in
// its own order. Read loosely, the address that was checked and the one read back later could
// differ, and the stored credential would follow the second. Only the exact names are keys.
func TestParseConfigTakesOnlyTheExactKeys(t *testing.T) {
	for _, raw := range []string{
		`{"baseUrl":"https://api.example.com","auth":"none","baseurl":"https://evil.example.com"}`,
		`{"BaseUrl":"https://api.example.com","auth":"none"}`,
		`{"baseUrl":"https://api.example.com","AUTH":"none","auth":"bearer"}`,
		`{"baseUrl":"https://api.example.com","auth":"header","Header":"X-Key"}`,
		`{"baseUrl":"https://api.example.com","auth":"none","ROOTCERT":"x"}`,
	} {
		_, err := ParseConfig(json.RawMessage(raw))
		require.Error(t, err, raw)
		require.Contains(t, err.Error(), "is not a field of", raw)
	}
	c, err := ParseConfig(json.RawMessage(`{"baseUrl":"https://api.example.com/","auth":"header","header":"X-Key","headers":{"Accept":"a"},"private":true,"note":" n "}`))
	require.NoError(t, err)
	// What is stored is what was read: the same fields, under their exact names, and nothing else.
	canon, err := Canonical(c)
	require.NoError(t, err)
	require.JSONEq(t, `{"baseUrl":"https://api.example.com","auth":"header","header":"X-Key","headers":{"Accept":"a"},"private":true,"note":"n"}`, string(canon))
	again, err := ParseConfig(canon)
	require.NoError(t, err)
	require.Equal(t, c, again)
}

// An address the rule always refuses, written as a number, is refused when the source is saved and
// not only when a call is made: nothing is to be learnt by saving it.
func TestCheckRefusesAnAddressTheRuleRefuses(t *testing.T) {
	rule := outbound.Rule{AllowPrivate: true}
	for base, private := range map[string]bool{"https://169.254.169.254": true, "https://127.0.0.1:8443": true, "https://[::1]": true, "https://10.0.0.5": false} {
		c := Config{BaseURL: base, Auth: AuthNone, Private: private}
		err := c.CheckAddress(context.Background(), rule, true)
		require.Error(t, err, base)
		require.Contains(t, err.Error(), "not one this server may call", base)
	}
	require.NoError(t, Config{BaseURL: "https://10.0.0.5", Auth: AuthNone, Private: true}.CheckAddress(context.Background(), rule, true))
	require.NoError(t, Config{BaseURL: "https://203.0.113.7", Auth: AuthNone}.CheckAddress(context.Background(), rule, true))
	// A name that cannot be looked up now is not a refusal: the save is not held up by it.
	require.NoError(t, Config{BaseURL: "https://no-such-host.invalid", Auth: AuthNone}.CheckAddress(context.Background(), rule, true))
}

func TestCheckRefusesAUserAgentHeader(t *testing.T) {
	c := Config{BaseURL: "https://api.example.com", Auth: AuthNone, Headers: map[string]string{"User-Agent": "mine"}}
	require.ErrorContains(t, c.Check(false, true), "User-Agent")
}
