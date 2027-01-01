// Package httpkind is the connector kind of sources that are JSON APIs read over HTTP: a base address
// an admin approved, one sealed credential, and calls declared in a drop's queries file, each held
// to a grant's methods and paths.
package httpkind

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dropshelf/dropshelf/internal/outbound"

	"golang.org/x/net/http/httpguts"
)

// Kind is the name of the kind, and Driver the one driver name its sources have.
const (
	Kind   = "http"
	Driver = "http"
)

// How a source signs in to its API.
const (
	AuthNone   = "none"
	AuthBearer = "bearer"
	AuthBasic  = "basic"
	AuthHeader = "header"
)

// The most fixed headers a source sends, and the longest note an admin leaves for authors.
const (
	MaxHeaders = 20
	MaxNote    = 2000
)

// Config is a source's config: where its API is, how it signs in, and what it sends on every call.
// The credential is not here: it is sealed beside it.
type Config struct {
	// BaseURL is the address every call is sent under, with no trailing slash. It may carry a path.
	BaseURL string `json:"baseUrl"`
	// Auth is none, bearer, basic or header.
	Auth string `json:"auth"`
	// User is the user name of basic sign-in; the credential is the password.
	User string `json:"user,omitempty"`
	// Header names the header the credential is sent in, for header sign-in.
	Header string `json:"header,omitempty"`
	// Headers are sent on every call. They are not secret.
	Headers map[string]string `json:"headers,omitempty"`
	// Private is the admin's word that the host is inside the company's network.
	Private bool `json:"private,omitempty"`
	// RootCert is a PEM certificate authority for an API served under a private one.
	RootCert string `json:"rootCert,omitempty"`
	// CheckPath is the path Test sends a GET to, under the base address.
	CheckPath string `json:"checkPath,omitempty"`
	// Note and Docs are for the people and agents who write calls: what the API holds, and where
	// its own documentation is.
	Note string `json:"note,omitempty"`
	Docs string `json:"docs,omitempty"`
}

// ParseConfig reads a source's config as sent or stored. A field it does not know is refused. The
// base address comes back without a trailing slash.
func ParseConfig(raw json.RawMessage) (Config, error) {
	var c Config
	if t := bytes.TrimSpace(raw); len(t) == 0 || t[0] != '{' {
		return Config{}, errors.New("the source's configuration cannot be read: it is not an object")
	}
	// The decoder below matches a field whatever the case of its key, and the database keeps a
	// config's keys in an order of its own: a second key spelled in another case could be the
	// address that was checked when the source was saved and not the one read back later. Only
	// the exact names are keys.
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return Config{}, fmt.Errorf("the source's configuration cannot be read: %v", err)
	}
	for k := range keys {
		if !slices.Contains(configKeys, k) {
			return Config{}, fmt.Errorf("the source's configuration cannot be read: %q is not a field of a source that calls an API", k)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("the source's configuration cannot be read: %v", err)
	}
	if dec.More() {
		return Config{}, errors.New("the source's configuration cannot be read: there is more after the object")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("the source's configuration cannot be read: there is more after the object")
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.Note = strings.TrimSpace(c.Note)
	return c, nil
}

// configKeys are a config's fields, by the names they are sent and stored under.
var configKeys = []string{"baseUrl", "auth", "user", "header", "headers", "private", "rootCert", "checkPath", "note", "docs"}

// Canonical is a config as it is stored: the fields that were read, under their exact names, so
// that what is read back is what was checked.
func Canonical(c Config) (json.RawMessage, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(b.Bytes()), nil
}

// connectionHeaders are the headers no source sets, as a fixed header or as the one that carries
// its credential: the connection, the request's own framing, and the name dropshelf calls under.
var connectionHeaders = []string{"Host", "Content-Length", "Transfer-Encoding", "Connection", "Upgrade", "Content-Type", "Accept-Encoding", "User-Agent"}

// fixedOnlyRefused are refused as fixed headers only. Authorization and Cookie are credentials,
// and a fixed header is not secret: an API that takes its key in one of them signs in by header,
// which seals it. A method override could turn a call that reads into one that writes.
var fixedOnlyRefused = []string{"Authorization", "Cookie", "X-Http-Method-Override", "X-Method-Override", "X-Http-Method"}

// Check holds a config to what a source may be (design section 7). allowHTTP and allowPrivate are
// the instance's connectors.http settings.
func (c Config) Check(allowHTTP, allowPrivate bool) error {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return errors.New("the base address is not an address")
	}
	switch {
	case u.Scheme == "http" && !allowHTTP:
		return errors.New("the base address must be https; an operator can allow http with connectors.http.allowHTTP")
	case u.Scheme != "https" && u.Scheme != "http":
		return fmt.Errorf("the base address must be https, not %q", u.Scheme)
	case u.Hostname() == "":
		return errors.New("the base address names no host")
	case !ascii(u.Hostname()):
		return errors.New("the base address's host is written in ASCII: give a name with other letters in its xn-- form, so that what is saved is what is called")
	case !validPort(u.Port()):
		return errors.New("the base address's port is a number from 1 to 65535")
	case u.User != nil:
		return errors.New("the base address may not carry a user or a password: the sign-in is set beside it")
	case u.RawQuery != "" || u.ForceQuery:
		return errors.New("the base address may not carry a query")
	case u.Fragment != "" || strings.Contains(c.BaseURL, "#"):
		return errors.New("the base address may not carry a fragment")
	}
	if p := u.EscapedPath(); p != "" {
		if err := safePath(p); err != nil {
			return fmt.Errorf("the base address's path cannot be used: %v", err)
		}
	}
	switch c.Auth {
	case AuthNone, AuthBearer:
		if c.User != "" {
			return fmt.Errorf("a user is for basic sign-in, not %s", c.Auth)
		}
		if c.Header != "" {
			return fmt.Errorf("a header name is for header sign-in, not %s", c.Auth)
		}
	case AuthBasic:
		if c.User == "" {
			return errors.New("basic sign-in needs a user")
		}
		if strings.ContainsRune(c.User, ':') || strings.IndexFunc(c.User, unicode.IsControl) >= 0 {
			return errors.New("the user of basic sign-in may not hold a colon or a control character")
		}
		if c.Header != "" {
			return errors.New("a header name is for header sign-in, not basic")
		}
	case AuthHeader:
		if c.Header == "" {
			return errors.New("header sign-in needs the name of the header the credential is sent in")
		}
		if c.User != "" {
			return errors.New("a user is for basic sign-in, not header")
		}
		if err := headerName(c.Header, false); err != nil {
			return err
		}
	default:
		return fmt.Errorf("the sign-in is one of none, bearer, basic or header, not %q", c.Auth)
	}
	if len(c.Headers) > MaxHeaders {
		return fmt.Errorf("a source sends at most %d headers, not %d", MaxHeaders, len(c.Headers))
	}
	seen := map[string]bool{}
	for name, value := range c.Headers {
		if err := headerName(name, true); err != nil {
			return err
		}
		if canon := http.CanonicalHeaderKey(name); seen[canon] {
			return fmt.Errorf("%s is set twice; a header is set once", canon)
		} else {
			seen[canon] = true
		}
		if c.Auth == AuthHeader && strings.EqualFold(name, c.Header) {
			return fmt.Errorf("%s carries the credential: it is not also a header to set", http.CanonicalHeaderKey(c.Header))
		}
		if strings.ContainsAny(value, "\r\n") || !httpguts.ValidHeaderFieldValue(value) {
			return fmt.Errorf("the value of %s may not hold a line break or a control character", name)
		}
	}
	if c.Private && !allowPrivate {
		return errors.New("this instance lets no source reach a private address: an operator allows it with connectors.http.allowPrivate")
	}
	if c.RootCert != "" {
		if err := certificates(c.RootCert); err != nil {
			return err
		}
	}
	if c.CheckPath != "" {
		if err := safePath(c.CheckPath); err != nil {
			return fmt.Errorf("the check path cannot be used: %v", err)
		}
	}
	if utf8.RuneCountInString(c.Note) > MaxNote {
		return fmt.Errorf("the note is at most %d characters", MaxNote)
	}
	if c.Docs != "" {
		d, err := url.Parse(c.Docs)
		if err != nil || (d.Scheme != "https" && d.Scheme != "http") || d.Host == "" {
			return errors.New("the docs link is an http or https address")
		}
	}
	return nil
}

// headerName refuses a name that is not a header's, and one a source may not set. fixed is a
// header sent as it is; otherwise the name is the one the credential is sent in.
func headerName(name string, fixed bool) error {
	if !httpguts.ValidHeaderFieldName(name) {
		return fmt.Errorf("%q is not a header name", name)
	}
	canon := http.CanonicalHeaderKey(name)
	refused := connectionHeaders
	if fixed {
		refused = append(append([]string{}, connectionHeaders...), fixedOnlyRefused...)
	}
	for _, r := range refused {
		if canon == r {
			return fmt.Errorf("%s is not a header a source sets", r)
		}
	}
	if strings.HasPrefix(canon, "Proxy-") {
		return fmt.Errorf("%s is not a header a source sets: no Proxy- header is", canon)
	}
	return nil
}

// ascii is whether s holds only ASCII: a host outside it is one name to this code and may be
// another to the resolver.
func ascii(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// validPort is an empty port or a number from 1 to 65535.
func validPort(p string) bool {
	if p == "" {
		return true
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535
}

// safePath holds a path an admin typed, the base address's or the check path, to the rules a call's
// path is held to: no dot segment in any spelling, no bad escape, nothing a URL does not take.
func safePath(path string) error {
	segs, err := split(path)
	if err != nil {
		return err
	}
	for _, s := range segs {
		if err := literal(s); err != nil {
			return err
		}
	}
	return nil
}

// certificates holds a root certificate to one or more PEM certificates and nothing else: a key
// pasted beside one would be stored unsealed.
func certificates(text string) error {
	rest := []byte(text)
	n := 0
	for len(bytes.TrimSpace(rest)) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" {
			return errors.New("the root certificate holds PEM certificates and nothing else")
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return errors.New("the root certificate holds a block that is not a certificate")
		}
		n++
	}
	if n == 0 {
		return errors.New("the root certificate is not a PEM certificate")
	}
	return nil
}

// Origin is the base address's scheme, host and port, lower-cased and with a default port left out: what
// a credential was given for.
func (c Config) Origin() string {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return ""
	}
	if !ascii(u.Hostname()) || u.Hostname() == "" {
		// A host outside ASCII has no origin here: lower-casing it could make it another host's.
		return ""
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port == "" || (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		return scheme + "://" + host
	}
	return scheme + "://" + host + ":" + port
}

// SameDoor reports whether c sends its credential where, and as, old sent it: the same origin, the
// same sign-in, the same user, the same header, and the same authority trusted to say who answers.
// A credential stored for old may then stay.
func (c Config) SameDoor(old Config) bool {
	return c.Origin() != "" && c.Origin() == old.Origin() && c.Auth == old.Auth && c.User == old.User && strings.EqualFold(c.Header, old.Header) &&
		strings.TrimSpace(c.RootCert) == strings.TrimSpace(old.RootCert)
}

// CheckAddress reports a base address the rule refuses before any call is made, so that saving a
// source says so at once: an address written as a number is held to the rule, and a name is looked
// up and each address it has now is. A name that cannot be looked up now is no refusal, and the
// rule is applied again where every call connects, whatever was found here.
func (c Config) CheckAddress(ctx context.Context, rule outbound.Checker, allowPrivate bool) error {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Hostname() == "" || rule == nil {
		return nil
	}
	var refused *outbound.Refused
	if err := outbound.CheckHost(ctx, rule, u.Hostname(), c.Private && allowPrivate); errors.As(err, &refused) {
		return fmt.Errorf("the base address is not one this server may call: %v", refused)
	}
	return nil
}
