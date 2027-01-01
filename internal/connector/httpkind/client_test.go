package httpkind

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind/apitest"
	"github.com/dropshelf/dropshelf/internal/outbound"
)

func testClient() *Client {
	return &Client{Rule: apitest.Rule{}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10, Version: "1.2.3"}
}

func apiCfg(api *apitest.API, over func(*Config)) Config {
	c := Config{BaseURL: api.URL, Auth: AuthBearer, Private: true}
	if over != nil {
		over(&c)
	}
	return c
}

func get(path string) Request { return Request{Method: "GET", Path: path, Query: url.Values{}} }

func upstream(t *testing.T, err error) *connector.UpstreamError {
	t.Helper()
	var ue *connector.UpstreamError
	require.True(t, errors.As(err, &ue), "an upstream error: %v", err)
	return ue
}

func TestDoSignsIn(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	ctx := context.Background()

	_, err := c.Do(ctx, apiCfg(api, func(c *Config) { c.Headers = map[string]string{"X-Api-Version": "2"} }), []byte("tok"), get("/echo"))
	require.NoError(t, err)
	h := api.Last().Header
	require.Equal(t, "Bearer tok", h.Get("Authorization"))
	require.Equal(t, "2", h.Get("X-Api-Version"), "fixed headers are sent")
	require.Equal(t, "dropshelf/1.2.3", h.Get("User-Agent"))
	require.Equal(t, "application/json", h.Get("Accept"))
	require.Empty(t, h.Get("Cookie"))

	_, err = c.Do(ctx, apiCfg(api, func(c *Config) { c.Auth, c.User = AuthBasic, "svc" }), []byte("pw"), get("/echo"))
	require.NoError(t, err)
	user, pass, ok := (&apitestReq{api.Last().Header}).basic()
	require.True(t, ok)
	require.Equal(t, "svc", user)
	require.Equal(t, "pw", pass)

	_, err = c.Do(ctx, apiCfg(api, func(c *Config) { c.Auth, c.Header = AuthHeader, "PRIVATE-TOKEN" }), []byte("key"), get("/echo"))
	require.NoError(t, err)
	require.Equal(t, "key", api.Last().Header.Get("Private-Token"))
	require.Empty(t, api.Last().Header.Get("Authorization"))

	_, err = c.Do(ctx, apiCfg(api, func(c *Config) { c.Auth = AuthNone }), nil, get("/echo"))
	require.NoError(t, err)
	require.Empty(t, api.Last().Header.Get("Authorization"), "no sign-in sends none")

	_, err = c.Do(ctx, apiCfg(api, func(c *Config) { c.Headers = map[string]string{"accept": "application/vnd.api+json"} }), []byte("tok"), get("/echo"))
	require.NoError(t, err)
	require.Equal(t, "application/vnd.api+json", api.Last().Header.Get("Accept"), "the source's own Accept stands")
}

func TestDoBuildsTheURL(t *testing.T) {
	api := apitest.New(t)
	cfg := apiCfg(api, func(c *Config) { c.BaseURL = api.URL + "/api/v1" })
	r := Request{Method: "GET", Path: "/echo/a%20b", Query: url.Values{"x": {"1", "2"}, "q": {"a&b"}}}
	_, err := testClient().Do(context.Background(), cfg, []byte("tok"), r)
	require.NoError(t, err)
	last := api.Last()
	require.Equal(t, "/api/v1/echo/a%20b", last.RawPath, "the base path, then the call's path, as written")
	require.Equal(t, "q=a%26b&x=1&x=2", last.RawQuery)
}

func TestDoSendsNoBodyWithGet(t *testing.T) {
	api := apitest.New(t)
	r := get("/echo")
	r.Body = []byte(`{"a":1}`)
	_, err := testClient().Do(context.Background(), apiCfg(api, nil), []byte("tok"), r)
	require.NoError(t, err)
	require.Empty(t, api.Last().Body)
	require.Empty(t, api.Last().Header.Get("Content-Type"))
}

func TestDoPostsJSON(t *testing.T) {
	api := apitest.New(t)
	_, err := testClient().Do(context.Background(), apiCfg(api, nil), []byte("tok"), Request{Method: "POST", Path: "/echo", Body: []byte(`{"jql":"x"}`)})
	require.NoError(t, err)
	require.Equal(t, "POST", api.Last().Method)
	require.Equal(t, `{"jql":"x"}`, api.Last().Body)
	require.Equal(t, "application/json", api.Last().Header.Get("Content-Type"))
}

func TestDoRefusesAnotherMethod(t *testing.T) {
	api := apitest.New(t)
	_, err := testClient().Do(context.Background(), apiCfg(api, nil), []byte("tok"), Request{Method: "DELETE", Path: "/echo"})
	require.Error(t, err)
	require.Zero(t, api.Count(), "nothing but GET and POST is ever sent")
}

func TestDoAnswers(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	ctx := context.Background()
	v, err := c.Do(ctx, apiCfg(api, nil), []byte("tok"), get("/items"))
	require.NoError(t, err)
	require.Len(t, v, 3)
	require.Equal(t, json.Number("1"), v.([]any)[0].(map[string]any)["id"], "numbers are kept as written")

	v, err = c.Do(ctx, apiCfg(api, nil), []byte("tok"), get("/empty"))
	require.NoError(t, err)
	require.Nil(t, v)

	_, err = c.Do(ctx, apiCfg(api, nil), []byte("tok"), get("/text"))
	ue := upstream(t, err)
	require.Equal(t, connector.UpstreamNotJSON, ue.Code)
	require.Equal(t, 200, ue.Status)
}

func TestDoStatuses(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	for path, want := range map[string]struct {
		code   string
		status int
	}{
		"/status/401": {connector.UpstreamCredentialRefused, 401},
		"/status/403": {connector.UpstreamCredentialRefused, 403},
		"/status/404": {connector.UpstreamRefused, 404},
		"/status/422": {connector.UpstreamRefused, 422},
		"/status/500": {connector.UpstreamFailed, 500},
		"/status/503": {connector.UpstreamFailed, 503},
	} {
		_, err := c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get(path))
		ue := upstream(t, err)
		require.Equal(t, want.code, ue.Code, path)
		require.Equal(t, want.status, ue.Status, path)
		require.True(t, strings.HasPrefix(ue.Detail, `{"message":"the api says no`), "the start of what the API said: %q", ue.Detail)
		require.LessOrEqual(t, len([]rune(ue.Detail)), 300)
		require.NotContains(t, ue.Error(), "the api says no", "the API's words are in Detail, for a try to show, and not in the error's own text")
	}
	_, err := c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/status/429"))
	ue := upstream(t, err)
	require.Equal(t, connector.UpstreamRateLimited, ue.Code)
	require.Equal(t, 7*time.Second, ue.Retry)
}

func TestDoFollowsNoRedirect(t *testing.T) {
	api := apitest.New(t)
	for _, path := range []string{"/redirect", "/redirect-away"} {
		before := api.Count()
		_, err := testClient().Do(context.Background(), apiCfg(api, nil), []byte("tok"), get(path))
		ue := upstream(t, err)
		require.Equal(t, connector.UpstreamRedirect, ue.Code)
		require.Equal(t, 302, ue.Status)
		require.Equal(t, before+1, api.Count(), "the target got no request, and so no credential")
	}
}

func TestDoReadCap(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	_, err := c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/large/70000"))
	require.ErrorIs(t, err, connector.ErrTooLarge)
	var read *connector.ReadLimitError
	require.ErrorAs(t, err, &read, "stopped by what the server reads, not by the source's limit")
	require.EqualValues(t, 64<<10, read.Limit)
	_, err = c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/large/1000"))
	require.NoError(t, err)
	// A small compressed answer that inflates past the cap: counted after decompression.
	_, err = c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/gzip/5000000"))
	require.ErrorIs(t, err, connector.ErrTooLarge)
	_, err = c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/gzip/1000"))
	require.NoError(t, err, "a compressed answer within the cap is read")
}

func TestDoTimeout(t *testing.T) {
	api := apitest.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := testClient().Do(ctx, apiCfg(api, nil), []byte("tok"), get("/slow"))
	require.ErrorIs(t, err, connector.ErrTimeout)
}

// The product's rule refuses this machine, whatever the source says of itself.
func TestDoRefusesAnAddress(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	c.Rule = outbound.Rule{AllowPrivate: true}
	_, err := c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/items"))
	ue := upstream(t, err)
	require.Equal(t, connector.UpstreamAddress, ue.Code)
	require.Zero(t, api.Count(), "no request reached it")
}

// The rule is held where the connection is made: a name is not trusted for what it resolved to
// when the source was saved.
func TestDoHoldsTheRuleAtConnect(t *testing.T) {
	api := apitest.New(t)
	u, err := url.Parse(api.URL)
	require.NoError(t, err)
	c := testClient()
	c.Rule = outbound.Rule{AllowPrivate: true}
	cfg := apiCfg(api, func(c *Config) { c.BaseURL = "http://localhost:" + u.Port() })
	_, err = c.Do(context.Background(), cfg, []byte("tok"), get("/items"))
	ue := upstream(t, err)
	require.Equal(t, connector.UpstreamAddress, ue.Code)
	require.Zero(t, api.Count())
}

// With the instance's switch off, the source's own word that it is inside the network counts for
// nothing at the connection.
func TestDoIgnoresPrivateWhenTheInstanceForbidsIt(t *testing.T) {
	c := testClient()
	c.AllowPrivate = false
	seen := &recordingRule{}
	c.Rule = seen
	api := apitest.New(t)
	_, _ = c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/items"))
	require.NotEmpty(t, seen.inside)
	for _, inside := range seen.inside {
		require.False(t, inside)
	}
}

func TestDoRootCert(t *testing.T) {
	api := apitest.NewTLS(t)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Server.Certificate().Raw}))
	c := testClient()
	_, err := c.Do(context.Background(), apiCfg(api, func(c *Config) { c.RootCert = ca }), []byte("tok"), get("/items"))
	require.NoError(t, err, "an API under a private authority answers when the source carries it")
	_, err = c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/items"))
	ue := upstream(t, err)
	require.Equal(t, connector.UpstreamFailed, ue.Code, "and is not trusted without it")
}

func TestDoNeverSendsTheSecretElsewhere(t *testing.T) {
	api := apitest.New(t)
	_, err := testClient().Do(context.Background(), apiCfg(api, nil), []byte("s3cret-token"), get("/status/500"))
	require.Error(t, err)
	require.NotContains(t, err.Error(), "s3cret-token")
	require.NotContains(t, upstream(t, err).Detail, "s3cret-token")
}

// An API that echoes the request back in an error cannot hand the credential to whoever tries a
// call: they hold a grant, not the credential.
func TestDoKeepsTheCredentialOutOfWhatTheAPISaid(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	_, err := c.Do(context.Background(), apiCfg(api, nil), []byte("s3cret-token"), get("/reflect/400"))
	ue := upstream(t, err)
	require.NotContains(t, ue.Detail, "s3cret-token")
	require.Contains(t, ue.Detail, "bad request", "the rest of what it said is kept")

	_, err = c.Do(context.Background(), apiCfg(api, func(c *Config) { c.Auth, c.User = AuthBasic, "svc" }), []byte("pw-0123456789"), get("/reflect/400"))
	ue = upstream(t, err)
	require.NotContains(t, ue.Detail, "pw-0123456789")
	require.NotContains(t, ue.Detail, "c3ZjOnB3LTAxMjM0NTY3ODk=", "nor its form in basic sign-in")
}

// An answer that switches protocols is not a result, and is not waited on.
func TestDoDoesNotWaitOnAnUpgrade(t *testing.T) {
	api := apitest.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := testClient().Do(ctx, apiCfg(api, nil), []byte("tok"), get("/upgrade"))
		done <- err
	}()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("the call outlived its deadline")
	}
}

// A source that is not marked as inside the network never rides a connection one that is opened.
func TestDoKeepsConnectionsApartByWhatTheSourceMayReach(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	seen := &recordingRule{}
	c.Rule = seen
	_, err := c.Do(context.Background(), apiCfg(api, func(c *Config) { c.Private = true }), []byte("tok"), get("/items"))
	require.NoError(t, err)
	_, err = c.Do(context.Background(), apiCfg(api, func(c *Config) { c.Private = false }), []byte("tok"), get("/items"))
	require.NoError(t, err)
	require.Equal(t, []bool{true, false}, seen.inside, "the second source connects for itself, and is checked as what it is")
}

func TestDoAnswersStrictly(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	_, err := c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/trailing"))
	require.Equal(t, connector.UpstreamNotJSON, upstream(t, err).Code, "one JSON value and nothing after it")
	v, err := c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/bom"))
	require.NoError(t, err, "a byte order mark in front is not part of the answer")
	require.Equal(t, map[string]any{"a": json.Number("1")}, v)
	_, err = c.Do(context.Background(), apiCfg(api, nil), []byte("tok"), get("/badgzip"))
	ue := upstream(t, err)
	require.Equal(t, connector.UpstreamFailed, ue.Code)
	require.Equal(t, 200, ue.Status, "an answer that broke off keeps the status it came with")
}

func TestRetryAfter(t *testing.T) {
	require.Equal(t, 7*time.Second, retryAfter("7"))
	require.Equal(t, time.Hour, retryAfter("9999999999"), "never more than an hour, however large")
	require.Equal(t, time.Hour, retryAfter("99999999999999999999999"))
	require.Zero(t, retryAfter("-5"))
	require.Zero(t, retryAfter("soon"))
	require.Zero(t, retryAfter(""))
	require.Zero(t, retryAfter("Wed, 21 Oct 2015 07:28:00 GMT"), "a date in the past")
}

func TestDoPostIsNotResentOnARedirect(t *testing.T) {
	api := apitest.New(t)
	for _, path := range []string{"/redirect/307", "/redirect/308"} {
		before := api.Count()
		_, err := testClient().Do(context.Background(), apiCfg(api, nil), []byte("tok"), Request{Method: "POST", Path: path, Body: []byte(`{"a":1}`)})
		require.Equal(t, connector.UpstreamRedirect, upstream(t, err).Code)
		require.Equal(t, before+1, api.Count())
	}
}

// An API with a route that echoes a request back, in an answer that is a result, cannot hand the
// credential to a drop's page or to whoever tries a call.
func TestDoKeepsTheCredentialOutOfAResult(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	v, err := c.Do(context.Background(), apiCfg(api, nil), []byte("mark-token-mark-token"), get("/echo"))
	require.NoError(t, err)
	raw, _ := json.Marshal(v)
	require.NotContains(t, string(raw), "mark-token-mark-token")
	require.Contains(t, string(raw), "[credential]", "what stood there is marked, and the rest of the answer is kept")
	require.Contains(t, string(raw), `"method":"GET"`)

	v, err = c.Do(context.Background(), apiCfg(api, func(c *Config) { c.Auth, c.User = AuthBasic, "svc" }), []byte("mark-word-mark-word"), get("/echo"))
	require.NoError(t, err)
	raw, _ = json.Marshal(v)
	require.NotContains(t, string(raw), "mark-word-mark-word")
	require.NotContains(t, string(raw), "c3ZjOm1hcmstd29yZC1tYXJrLXdvcmQ=", "nor its form in basic sign-in")
}

// What a failing API says is shown to the person trying a call, so the credential is taken out of
// it however the API spelled it: JSON may escape any character.
func TestDoKeepsAnEscapedCredentialOutOfWhatTheAPISaid(t *testing.T) {
	api := apitest.New(t)
	c := testClient()
	for _, secret := range []string{"ab/cd+ef/mark-token", "mark-token-mark-token"} {
		_, err := c.Do(context.Background(), apiCfg(api, nil), []byte(secret), get("/escaped/400"))
		var ue *connector.UpstreamError
		require.ErrorAs(t, err, &ue)
		require.Contains(t, ue.Detail, "bad header", "what the API said is kept")
		require.Contains(t, ue.Detail, "[credential]")
		for _, form := range []string{secret, strings.ReplaceAll(secret, "/", `\/`), "mark", "token"} {
			require.NotContains(t, ue.Detail, form, secret)
		}
	}
	_, err := c.Do(context.Background(), apiCfg(api, func(c *Config) { c.Auth, c.User = AuthBasic, "svc" }), []byte("mark-word/mark-word"), get("/escaped/403"))
	var ue *connector.UpstreamError
	require.ErrorAs(t, err, &ue)
	require.NotContains(t, ue.Detail, base64.StdEncoding.EncodeToString([]byte("svc:mark-word/mark-word")))
	require.Contains(t, ue.Detail, "[credential]")
}

// A body that is cut short is not JSON any more, and the credential in it is still taken out in
// the spellings JSON encoders use.
func TestDetailRedactsEscapedFormsInTextThatIsNotJSON(t *testing.T) {
	redact := []string{"ab/cd+ef&x"}
	for _, text := range []string{
		`{"sent":"Bearer ab\/cd+ef&x`,
		`{"sent":"Bearer ab/cd+ef\u0026x`,
		`{"sent":"Bearer ab\/cd+ef\u0026x`,
		`sent Bearer ab/cd+ef&x and more`,
	} {
		got := detail(strings.NewReader(text), redact)
		require.Contains(t, got, "[credential]", text)
		require.NotContains(t, got, "cd+ef", text)
	}
}

// An answer cut off at the read limit is not JSON any more, and JSON may spell any character of the
// credential with an escape: what is shown is read with its escapes undone before the credential is
// taken out.
func TestDetailRedactsAnEscapedCredentialInAnAnswerCutShort(t *testing.T) {
	secret := "mark-token-mark-token"
	var escaped strings.Builder
	for _, r := range secret {
		fmt.Fprintf(&escaped, `\u%04x`, r)
	}
	long := `{"sent":"Bearer ` + escaped.String() + `","also":"Bearer mark\u002dtoken-mark\/token","pad":"` + strings.Repeat("x", 8<<10) + `"}`
	got := detail(strings.NewReader(long), []string{secret, "mark-token-mark/token"})
	require.Contains(t, got, "[credential]")
	require.NotContains(t, got, "mark")
	require.NotContains(t, got, `\u006d`)
	// A surrogate pair and a stray backslash do not break the reading.
	got = detail(strings.NewReader(`{"a":"\ud83d\ude00 \q \\ `+escaped.String()+` end`), []string{secret})
	require.Contains(t, got, "[credential]")
	require.NotContains(t, got, "mark")
}

// Through an operator's proxy the socket connects to the proxy, so the address is checked before
// the request is handed over: a source at an address the rule refuses is never sent to the proxy,
// and a source on the private network is reached directly and never through it.
func TestDoThroughAProxy(t *testing.T) {
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// An http target reaches a proxy as an absolute address.
		seen = append(seen, r.Method+" "+r.URL.String()+" "+r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"via":"proxy"}`)
	}))
	defer proxy.Close()
	purl, err := url.Parse(proxy.URL)
	require.NoError(t, err)
	asked := 0
	c := &Client{Rule: outbound.Rule{AllowPrivate: true}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10, Version: "t",
		Proxy: func(*http.Request) (*url.URL, error) { asked++; return purl, nil }}

	// A public address goes through the proxy, with the credential.
	v, err := c.Do(context.Background(), Config{BaseURL: "http://203.0.113.7", Auth: AuthBearer}, []byte("mark-token-mark-token"), get("/items"))
	require.NoError(t, err)
	require.Equal(t, map[string]any{"via": "proxy"}, v)
	require.Equal(t, []string{"GET http://203.0.113.7/items Bearer mark-token-mark-token"}, seen)

	// An address the rule refuses is refused here, and the proxy is handed nothing.
	for _, base := range []string{"http://10.0.0.5", "http://169.254.169.254", "http://127.0.0.1:9", "http://[::1]:9"} {
		_, err = c.Do(context.Background(), Config{BaseURL: base, Auth: AuthBearer}, []byte("mark-token-mark-token"), get("/items"))
		ue := upstream(t, err)
		require.Equal(t, connector.UpstreamAddress, ue.Code, base)
		require.NotEmpty(t, ue.Cause, base)
	}
	require.Len(t, seen, 1)

	// A source on the private network is reached directly: the proxy is not asked about it.
	before := asked
	api := apitest.New(t)
	direct := &Client{Rule: apitest.Rule{}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10, Version: "t",
		Proxy: func(*http.Request) (*url.URL, error) { asked++; return purl, nil }}
	_, err = direct.Do(context.Background(), apiCfg(api, nil), []byte("mark-token-mark-token"), get("/items"))
	require.NoError(t, err)
	require.Equal(t, before, asked)
	require.Equal(t, 1, api.Count())
	require.Len(t, seen, 1)
}

// Why a call got no answer is kept for whoever tests the source or tries a call, who can act on
// it, and is no part of what a page is told.
func TestDoSaysWhyNothingAnswered(t *testing.T) {
	api := apitest.NewTLS(t)
	c := &Client{Rule: apitest.Rule{}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10, Version: "t"}
	// The test API's certificate is signed by an authority this client was not given.
	_, err := c.Do(context.Background(), Config{BaseURL: api.URL, Auth: AuthNone, Private: true}, nil, get("/items"))
	ue := upstream(t, err)
	require.Equal(t, connector.UpstreamFailed, ue.Code)
	require.Contains(t, ue.Cause, "certificate")
	_, _, _, told, _ := ue.Told("api")
	require.NotContains(t, told, "certificate", "a page is told which way it failed, not why")

	// Nothing listens there.
	_, err = c.Do(context.Background(), Config{BaseURL: "http://127.0.0.1:1", Auth: AuthNone, Private: true}, nil, get("/items"))
	ue = upstream(t, err)
	require.Contains(t, ue.Cause, "refused the connection")

	// An address the rule refuses says which address and why.
	strict := &Client{Rule: outbound.Rule{}, AllowHTTP: true, MaxResponseBytes: 64 << 10, Version: "t"}
	_, err = strict.Do(context.Background(), Config{BaseURL: "http://10.1.2.3", Auth: AuthNone}, nil, get("/items"))
	ue = upstream(t, err)
	require.Equal(t, connector.UpstreamAddress, ue.Code)
	require.Contains(t, ue.Cause, "10.1.2.3")
}

// A credential that itself holds a backslash before a slash, a quote or another backslash is taken
// out of plain text as it arrived: undoing escapes is an extra reading, never the only one.
func TestDetailRedactsACredentialThatHoldsAnEscape(t *testing.T) {
	for _, secret := range []string{`pa\\ss-Secret-99`, `pa\/ss-Secret-99`, `pa\"ss-Secret-99`, `pa\u0041ss-Secret-99`} {
		got := detail(strings.NewReader("bad login with "+secret), []string{secret})
		require.Equal(t, "bad login with [credential]", got, secret)
	}
}

// What is read of an answer is cut at a size. A credential the cut runs through is not whole, so
// it matches no form: the start of one left at the end of what was read is dropped.
func TestDetailDropsACredentialTheCutRunsThrough(t *testing.T) {
	long := "S3cr3t-" + strings.Repeat("k", 1500)
	got := detail(strings.NewReader(`{"a":"`+long+`","b":"`+long+`","c":"`+long+`"}`), []string{long})
	require.NotContains(t, got, "S3cr3t")
	require.NotContains(t, got, "kkkk")
	require.Contains(t, got, "[credential]")
	// One that is longer than what is read is dropped too.
	huge := "S3cr3t-" + strings.Repeat("k", 6000)
	got = detail(strings.NewReader("token "+huge), []string{huge})
	require.Equal(t, "token", got)
}

// JSON inside a JSON string is escaped twice over. The credential is found there as well.
func TestDetailRedactsACredentialEscapedTwice(t *testing.T) {
	got := detail(strings.NewReader(`{"error":"{\"token\":\"\\u0073ecret-token-value\"}"}`), []string{"secret-token-value"})
	require.NotContains(t, got, "ecret-token")
	require.Contains(t, got, "[credential]")
	// An answer that holds no credential is shown as it was written, escapes and all.
	require.Equal(t, `{"error":"say \"hi\""}`, detail(strings.NewReader(`{"error":"say \"hi\""}`), []string{"secret-token-value"}))
}

// A failure on the way through the operator's proxy is the proxy's, and is said so without naming
// it: whoever tries a call is not told where the operator's proxy is, nor sent to look at the API.
func TestDoSaysWhenTheProxyGaveNoAnswer(t *testing.T) {
	purl, err := url.Parse("http://proxy.corp.invalid:3128")
	require.NoError(t, err)
	c := &Client{Rule: outbound.Rule{}, AllowHTTP: true, MaxResponseBytes: 64 << 10, Version: "t",
		Proxy: func(*http.Request) (*url.URL, error) { return purl, nil }}
	_, err = c.Do(context.Background(), Config{BaseURL: "http://203.0.113.7", Auth: AuthNone}, nil, get("/items"))
	ue := upstream(t, err)
	require.Equal(t, connector.UpstreamFailed, ue.Code)
	require.NotContains(t, ue.Cause, "proxy.corp.invalid")
	require.Contains(t, ue.Cause, "proxy")
}
