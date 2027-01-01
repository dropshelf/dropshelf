package httpkind

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/outbound"
)

// maxDetail is the most of an API's own words kept of an answer that was not a result, in
// characters, and errorRead the most of such an answer that is read to find them.
const (
	maxDetail = 300
	errorRead = 4 << 10
)

// Client sends a source's calls. Every request leaves through a connection held to Rule at the
// moment it is made, follows no redirect, and is read up to MaxResponseBytes.
type Client struct {
	// Rule decides which addresses may be connected to.
	Rule outbound.Checker
	// AllowHTTP and AllowPrivate are the instance's connectors.http settings. With AllowPrivate
	// off, a source's own word that it is inside the network counts for nothing.
	AllowHTTP, AllowPrivate bool
	// MaxResponseBytes is the most read of an answer, after decompression.
	MaxResponseBytes int64
	// Version is this server's, for the User-Agent.
	Version string

	mu         sync.Mutex
	transports map[string]*http.Transport
	// Proxy chooses the proxy a request to a source outside the network goes through, nil for
	// none. Left nil it is the one the operator's environment names (HTTPS_PROXY, NO_PROXY).
	Proxy func(*http.Request) (*url.URL, error)
}

// transport is the transport for a source's origin, its trusted authority, whether it may reach a
// private address, and the proxy that serves it: sources share connections only when all four are
// the same, so a source that is not inside the network never rides a connection one that is opened.
//
// A direct transport dials through the address rule. A proxied one dials the proxy, whose address
// the operator set and the rule is not applied to; the destination's own addresses are checked by
// Do before the request goes out.
func (c *Client) transport(cfg Config, inside bool, proxy *url.URL) (*http.Transport, error) {
	via := ""
	if proxy != nil {
		via = proxy.String()
	}
	key := cfg.Origin() + "\x00" + strconv.FormatBool(inside) + "\x00" + strings.TrimSpace(cfg.RootCert) + "\x00" + via
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.transports[key]; ok {
		return t, nil
	}
	t := &http.Transport{
		ForceAttemptHTTP2:      true,
		MaxIdleConnsPerHost:    4,
		IdleConnTimeout:        90 * time.Second,
		TLSHandshakeTimeout:    10 * time.Second,
		ExpectContinueTimeout:  time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	}
	if proxy != nil {
		t.Proxy = http.ProxyURL(proxy)
	} else {
		// The address is checked where the socket connects, so a name that resolves to something
		// else from one moment to the next is still held.
		t.DialContext = outbound.Dialer(c.Rule, inside).DialContext
	}
	if cfg.RootCert != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(cfg.RootCert)) {
			return nil, errors.New("the source's root certificate cannot be read")
		}
		t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	if c.transports == nil {
		c.transports = map[string]*http.Transport{}
	}
	if len(c.transports) > 256 {
		// A changed source leaves its old transport behind: start over rather than grow. A call
		// in flight keeps the transport it holds.
		for k, old := range c.transports {
			old.CloseIdleConnections()
			delete(c.transports, k)
		}
	}
	c.transports[key] = t
	return t, nil
}

// Do sends one request under cfg's base address with its headers and secret, and returns the answer
// parsed as JSON, numbers kept as written; an empty answer is nil. It follows no redirect. An
// answer that is not a result is an *connector.UpstreamError, a refused address included.
func (c *Client) Do(ctx context.Context, cfg Config, secret []byte, req Request) (any, error) {
	v, _, err := c.DoStatus(ctx, cfg, secret, req)
	return v, err
}

// DoStatus is Do with the status the API answered with, 0 when it gave none.
func (c *Client) DoStatus(ctx context.Context, cfg Config, secret []byte, req Request) (any, int, error) {
	raw, status, err := c.Raw(ctx, cfg, secret, req)
	if err != nil {
		return nil, status, err
	}
	v, err := parsed(raw, status, redactions(cfg, secret))
	return v, status, err
}

// Raw is Do before the answer is read as JSON: the bytes of a successful answer, within the read
// cap, with the space around them and a byte order mark taken off, and the status it came with.
// Nothing has been taken out of them: they are not for a page or a person until parsed or
// answerBody has seen them.
func (c *Client) Raw(ctx context.Context, cfg Config, secret []byte, req Request) ([]byte, int, error) {
	var status int
	raw, err := c.exchange(ctx, cfg, secret, req, &status)
	return raw, status, err
}

// parsed reads an answer's bytes as one JSON value, numbers kept as written, with the credential
// taken out of every text in it; no bytes are nil. Bytes that are not one JSON value are an
// *connector.UpstreamError.
func parsed(raw []byte, status int, redact []string) (any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, &connector.UpstreamError{Code: connector.UpstreamNotJSON, Status: status}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		// One value and nothing after it.
		return nil, &connector.UpstreamError{Code: connector.UpstreamNotJSON, Status: status}
	}
	// An API with a route that echoes a request back would hand the credential to a drop's page,
	// or to someone who holds a grant and not the credential: it is taken out of every text in
	// the answer, in each form it was sent in.
	return scrub(v, redact), nil
}

// exchange sends the request and reads the answer's bytes; status is set to the answer's status
// as soon as there is one.
func (c *Client) exchange(ctx context.Context, cfg Config, secret []byte, req Request, status *int) ([]byte, error) {
	if req.Method != connector.MethodGet && req.Method != connector.MethodPost {
		return nil, fmt.Errorf("http: a call is a GET or a POST, not %s", req.Method)
	}
	if err := cfg.Check(c.AllowHTTP, true); err != nil {
		return nil, fmt.Errorf("http: the source's configuration cannot be used: %w", err)
	}
	inside := cfg.Private && c.AllowPrivate
	target := cfg.BaseURL + req.Path
	if len(req.Query) > 0 {
		target += "?" + req.Query.Encode()
	}
	var body io.Reader
	if req.Method == connector.MethodPost && req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	hr, err := http.NewRequestWithContext(ctx, req.Method, target, body)
	if err != nil {
		return nil, fmt.Errorf("http: the call's address cannot be built: %w", err)
	}
	for name, value := range cfg.Headers {
		hr.Header.Set(name, value)
	}
	if hr.Header.Get("Accept") == "" {
		hr.Header.Set("Accept", "application/json")
	}
	hr.Header.Set("User-Agent", "dropshelf/"+c.Version)
	if body != nil {
		hr.Header.Set("Content-Type", "application/json")
	}
	switch cfg.Auth {
	case AuthBearer:
		hr.Header.Set("Authorization", "Bearer "+string(secret))
	case AuthBasic:
		hr.SetBasicAuth(cfg.User, string(secret))
	case AuthHeader:
		hr.Header.Set(cfg.Header, string(secret))
	}
	// A source inside the network is reached directly. Any other goes through the proxy the
	// operator set for its address, if there is one. Through a proxy the socket connects to the
	// proxy, so the check at the connection cannot see where the request ends up: the name's own
	// addresses are checked first, and from there the proxy decides, resolving the name again for
	// itself. For an http target the proxy also sees the request, credential included, in clear.
	var proxy *url.URL
	if !inside {
		choose := c.Proxy
		if choose == nil {
			choose = http.ProxyFromEnvironment
		}
		if p, perr := choose(hr); perr == nil && p != nil {
			if err := outbound.CheckHost(ctx, c.Rule, hr.URL.Hostname(), inside); err != nil {
				return nil, sendError(ctx, err, 0)
			}
			proxy = p
		}
	}
	t, err := c.transport(cfg, inside, proxy)
	if err != nil {
		return nil, err
	}
	// One round trip and no more: a redirect is an answer like any other, and is never followed.
	// Only ctx bounds the call, so the caller sets a deadline.
	res, err := t.RoundTrip(hr)
	if err != nil {
		err = sendError(ctx, err, 0)
		var ue *connector.UpstreamError
		if proxy != nil && errors.As(err, &ue) && ue.Code == connector.UpstreamFailed {
			// Through a proxy, what failed to connect or to be found is the proxy, not the API. It
			// is the operator's, and is not named to whoever tries a call.
			ue.Cause = "the proxy this server sends its requests through gave no answer"
		}
		return nil, err
	}
	if res.StatusCode < 200 {
		// An answer that switches protocols hands over the connection, which nothing here reads.
		_ = res.Body.Close()
		return nil, &connector.UpstreamError{Code: connector.UpstreamFailed, Status: res.StatusCode}
	}
	defer func() { _ = res.Body.Close() }()
	*status = res.StatusCode
	if res.StatusCode > 299 {
		return nil, statusError(res, proxy != nil, redactions(cfg, secret))
	}
	// One byte past the cap tells an answer at the cap from one over it. The transport has already
	// undone any compression, so this counts what the answer really holds. A parsed answer takes
	// several times its own size in memory, which the cap and the source's concurrency bound.
	raw, err := io.ReadAll(io.LimitReader(res.Body, c.MaxResponseBytes+1))
	if err != nil {
		return nil, sendError(ctx, err, res.StatusCode)
	}
	if int64(len(raw)) > c.MaxResponseBytes {
		return nil, &connector.ReadLimitError{Limit: c.MaxResponseBytes}
	}
	return bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))), nil
}

// credentialMark stands where a credential was taken out of what an API said.
const credentialMark = "[credential]"

// scrub replaces every form of the credential in the text values and the keys of an answer.
func scrub(v any, redact []string) any {
	if len(redact) == 0 {
		return v
	}
	clean := func(s string) string {
		for _, secret := range redact {
			if strings.Contains(s, secret) {
				s = strings.ReplaceAll(s, secret, credentialMark)
			}
		}
		return s
	}
	switch x := v.(type) {
	case string:
		return clean(x)
	case []any:
		for i := range x {
			x[i] = scrub(x[i], redact)
		}
		return x
	case map[string]any:
		for k, val := range x {
			val = scrub(val, redact)
			if ck := clean(k); ck != k {
				delete(x, k)
				k = ck
			}
			x[k] = val
		}
		return x
	}
	return v
}

// sendError reads why a request got no answer, or an answer that broke off: the time ran out, the
// address is one the rule refuses, or the API could not be reached. status is the status the
// answer came with before it broke off, 0 when there was none.
func sendError(ctx context.Context, err error, status int) error {
	var refused *outbound.Refused
	switch {
	case errors.As(err, &refused):
		return &connector.UpstreamError{Code: connector.UpstreamAddress, Cause: refused.Error()}
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return connector.ErrTimeout
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return &connector.UpstreamError{Code: connector.UpstreamFailed, Status: status, Cause: cause(err)}
}

// cause is why a request got no answer, in words whoever set the source up can act on. It says the
// kind of failure and never repeats the error's own text, which can hold what was sent.
func cause(err error) string {
	var dns *net.DNSError
	var host x509.HostnameError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var verify *tls.CertificateVerificationError
	switch {
	case errors.As(err, &dns):
		return "the name " + dns.Name + " could not be looked up"
	case errors.As(err, &host):
		return "the API's certificate is for another name than the one in the base address"
	case errors.As(err, &authority), errors.As(err, &invalid), errors.As(err, &verify):
		return "the API's certificate is not one this server trusts; a source can carry the root certificate of a private authority"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "the API's address refused the connection"
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "the connection was closed before an answer came"
	}
	return ""
}

// redactions are the forms the credential was sent in, which are taken out of whatever the API
// says back: an API that echoes a request in its error would otherwise hand the credential to
// someone who holds a grant and not the credential.
func redactions(cfg Config, secret []byte) []string {
	if len(secret) == 0 {
		return nil
	}
	out := []string{string(secret)}
	if cfg.Auth == AuthBasic {
		out = append(out, base64.StdEncoding.EncodeToString([]byte(cfg.User+":"+string(secret))))
	}
	return out
}

// statusError reads an answer that is not a success into what kind of failure it is. viaProxy is a
// request a proxy carried, whose own refusals are not the API's.
func statusError(res *http.Response, viaProxy bool, redact []string) error {
	e := &connector.UpstreamError{Status: res.StatusCode, Detail: detail(res.Body, redact)}
	switch {
	case res.StatusCode == http.StatusProxyAuthRequired && viaProxy:
		e.Code, e.Detail = connector.UpstreamFailed, ""
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		e.Code = connector.UpstreamCredentialRefused
	case res.StatusCode == http.StatusTooManyRequests:
		e.Code = connector.UpstreamRateLimited
		e.Retry = retryAfter(res.Header.Get("Retry-After"))
	case res.StatusCode >= 300 && res.StatusCode < 400:
		e.Code = connector.UpstreamRedirect
		e.Detail = ""
	case res.StatusCode >= 400 && res.StatusCode < 500:
		e.Code = connector.UpstreamRefused
	default:
		e.Code = connector.UpstreamFailed
	}
	return e
}

// detail is the start of what an API said with a failure, as plain text on one line, with the
// credential taken out in every form it was sent in.
func detail(body io.Reader, redact []string) string {
	raw, _ := io.ReadAll(io.LimitReader(body, errorRead))
	// An answer as long as what is read of one may have been cut in the middle of anything.
	cut := len(raw) == errorRead
	text := strings.ToValidUTF8(string(raw), "")
	if len(redact) > 0 {
		// JSON may spell any character with an escape, so a body that is whole JSON is read for
		// what it says: the credential is taken out of its texts, whatever way they were written.
		var v any
		dec := json.NewDecoder(strings.NewReader(text))
		dec.UseNumber()
		if dec.Decode(&v) == nil {
			before, _ := marshalPlain(v)
			if after, err := marshalPlain(scrub(v, redact)); err == nil && !bytes.Equal(before, after) {
				text = string(after)
			}
		}
		// Then the text as it arrived, in the spellings encoders use: a credential may itself
		// hold a backslash, so this reading comes before any that undoes one.
		forms := spellings(redact)
		text = takenOut(text, forms, cut)
		// Then with its escapes undone, since text that is not JSON, JSON cut short, and JSON
		// inside a JSON string all may spell a credential's characters with them, some more than
		// once over. The reading in which a credential was found is the one that is shown.
		probe := text
		for range maxDecodes {
			next := unescaped(probe)
			if next == probe {
				break
			}
			found := takenOut(next, forms, cut)
			if found != next {
				text = found
			}
			probe = found
		}
	}
	text = strings.Map(func(r rune) rune {
		// Line breaks of every kind, and the marks that change which way text runs.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, text)
	text = strings.TrimSpace(text)
	if runes := []rune(text); len(runes) > maxDetail {
		text = string(runes[:maxDetail])
	}
	return text
}

// takenOut is text with every form of the credential replaced by a mark. Where the text was cut,
// the start of a form left at its end is dropped: a credential the cut ran through is not whole,
// and would otherwise be shown as far as it got.
func takenOut(text string, forms []string, cut bool) string {
	for _, form := range forms {
		text = strings.ReplaceAll(text, form, credentialMark)
	}
	if !cut {
		return text
	}
	// An escape the cut ran through says nothing, and would hide what stands before it.
	text = brokenEscape.ReplaceAllString(text, "")
	drop := 0
	for _, form := range forms {
		for k := min(len(form)-1, len(text)); k > drop; k-- {
			if strings.HasSuffix(text, form[:k]) {
				drop = k
				break
			}
		}
	}
	return text[:len(text)-drop]
}

// brokenEscape is a JSON escape that stops before its end, at the end of a text.
var brokenEscape = regexp.MustCompile(`\\(u[0-9a-fA-F]{0,3})?$`)

// unescaped is text with the escapes of a JSON string undone wherever they stand: \uXXXX, a
// surrogate pair of them, and a backslash before a slash, a quote or another backslash. A
// backslash that begins none of these is kept as it is.
func unescaped(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	hex := func(s string) (rune, bool) {
		if len(s) < 4 {
			return 0, false
		}
		n, err := strconv.ParseUint(s[:4], 16, 32)
		return rune(n), err == nil
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c != '\\' || i+1 >= len(text) {
			b.WriteByte(c)
			continue
		}
		switch next := text[i+1]; next {
		case '/', '"', '\\':
			b.WriteByte(next)
			i++
		case 'u':
			r, ok := hex(text[i+2:])
			if !ok {
				b.WriteByte(c)
				continue
			}
			i += 5
			if utf16.IsSurrogate(r) && strings.HasPrefix(text[i+1:], `\u`) {
				if low, ok := hex(text[i+3:]); ok {
					if pair := utf16.DecodeRune(r, low); pair != unicode.ReplacementChar {
						r = pair
						i += 6
					}
				}
			}
			b.WriteRune(r)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// marshalPlain is v as JSON with no character escaped that JSON does not require.
func marshalPlain(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return bytes.TrimSpace(b.Bytes()), err
}

// spellings are the ways a credential's forms are written in text: as they are, as a JSON string
// holds them with and without the characters HTML wants escaped, and each with a slash escaped.
func spellings(redact []string) []string {
	var out []string
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, secret := range redact {
		forms := []string{secret}
		if plain, err := marshalPlain(secret); err == nil && len(plain) >= 2 {
			forms = append(forms, string(plain[1:len(plain)-1]))
		}
		if html, err := json.Marshal(secret); err == nil && len(html) >= 2 {
			forms = append(forms, string(html[1:len(html)-1]))
		}
		for _, f := range forms {
			add(f)
			add(strings.ReplaceAll(f, "/", `\/`))
		}
	}
	return out
}

// retryAfter reads a Retry-After header: a number of seconds, or a date. It answers at most an
// hour, and nothing for a value it cannot read.
func retryAfter(h string) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	if digits := strings.TrimLeft(h, "0123456789"); digits == "" {
		n, err := strconv.ParseInt(h, 10, 64)
		if err != nil || n > int64(time.Hour/time.Second) {
			return time.Hour
		}
		return time.Duration(n) * time.Second
	}
	at, err := http.ParseTime(h)
	if err != nil {
		return 0
	}
	if d := time.Until(at); d > 0 {
		return min(d, time.Hour)
	}
	return 0
}
