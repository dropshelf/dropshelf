// Package client is the dropshelf CLI's HTTP client for an instance's API (design 2026-11-11
// section 7.1). It knows the routes and their shapes and nothing about folders or terminals.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Client calls one instance. Token answers the bearer credential for each request, "" for none (an
// instance with sign-in off).
type Client struct {
	BaseURL   string
	Token     func(ctx context.Context) (string, error)
	HTTP      *http.Client
	UserAgent string
}

// Problem is an API refusal, an application/problem+json answer. Extra holds its other members,
// such as a refusal's live, changed and yours, or a taken name's suggestions.
type Problem struct {
	Status        int
	Title, Detail string
	Extra         map[string]json.RawMessage
}

func (p *Problem) Error() string {
	if p.Detail != "" {
		return p.Title + ": " + p.Detail
	}
	if p.Title != "" {
		return p.Title
	}
	return fmt.Sprintf("the server answered %d", p.Status)
}

// Field decodes one extra member into v, reporting whether it was there.
func (p *Problem) Field(name string, v any) bool {
	raw, ok := p.Extra[name]
	return ok && json.Unmarshal(raw, v) == nil
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// Request sends one request and answers the response, whatever its status. The caller closes it.
func (c *Client) Request(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	return c.request(ctx, method, path, body, contentType, -1)
}

// request is Request with the body's length when the caller knows it (-1 when not), so a stream is
// sent with Content-Length, which the API's limits check before reading it.
func (c *Client) request(ctx context.Context, method, path string, body io.Reader, contentType string, size int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(c.BaseURL, "/")+path, body)
	if err != nil {
		return nil, err
	}
	if size >= 0 {
		req.ContentLength = size
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	tok := ""
	if c.Token != nil {
		if tok, err = c.Token(ctx); err != nil {
			return nil, err
		}
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	} else if method != http.MethodGet && method != http.MethodHead {
		// A write is never sent without a sign-in: the server would refuse it, and as a request with
		// no credential it is refused by the cross-origin check rather than as not signed in.
		return nil, ErrNotSignedIn
	}
	return c.http().Do(req)
}

// Instance is the instance's public description, its version among it.
func (c *Client) Instance(ctx context.Context) (*Instance, error) {
	var i Instance
	if err := c.Do(ctx, http.MethodGet, "/api/v1/instance", nil, "", &i); err != nil {
		return nil, err
	}
	return &i, nil
}

// ErrNotSignedIn is a write the client refused to send because it holds no credential.
var ErrNotSignedIn = errors.New("not signed in: run dropshelf login <instance>, or set DROPSHELF_TOKEN")

// Do sends one request and decodes a 2xx answer into out (nil discards it). Any other answer is a
// *Problem.
func (c *Client) Do(ctx context.Context, method, path string, body io.Reader, contentType string, out any) error {
	res, err := c.Request(ctx, method, path, body, contentType)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		return ProblemOf(res)
	}
	if out == nil || res.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, res.Body)
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// JSON is Do with v encoded as the body.
func (c *Client) JSON(ctx context.Context, method, path string, v, out any) error {
	b, err := Encode(v)
	if err != nil {
		return err
	}
	return c.Do(ctx, method, path, bytes.NewReader(b), "application/json", out)
}

// ProblemOf reads a refusal. A body that is not a problem document still has its status.
func ProblemOf(res *http.Response) *Problem {
	p := &Problem{Status: res.StatusCode}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) == nil {
		for k, v := range m {
			switch k {
			case "title":
				_ = json.Unmarshal(v, &p.Title)
			case "detail":
				_ = json.Unmarshal(v, &p.Detail)
			case "status", "type", "instance":
			default:
				if p.Extra == nil {
					p.Extra = map[string]json.RawMessage{}
				}
				p.Extra[k] = v
			}
		}
	}
	if p.Title == "" {
		p.Title = http.StatusText(res.StatusCode)
	}
	return p
}

// Me reads the member the client signs in as.
func (c *Client) Me(ctx context.Context) (*Me, error) {
	var m Me
	if err := c.Do(ctx, http.MethodGet, "/api/v1/me", nil, "", &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// Encode is v as the API takes it: JSON with markup left as written. Escaping < > & would grow a
// page near the inline budget past the API's body cap.
func Encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
