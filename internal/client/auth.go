package client

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The CLI's sign-in through the instance's own OAuth server (design 2026-11-11 section 7.2).

// CLIClientPath is where the instance serves the CLI's client document; its URL is the client id.
const CLIClientPath = "/oauth/clients/dropshelf-cli.json"

// ClientID is the CLI's OAuth client id on an instance.
func ClientID(instance string) string { return strings.TrimSuffix(instance, "/") + CLIClientPath }

// Tokens is what the token endpoint answers.
type Tokens struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresIn    int64     `json:"expires_in"`
	ExpiresAt    time.Time `json:"-"`
}

// PKCE is a code verifier and its S256 challenge (RFC 7636).
type PKCE struct{ Verifier, Challenge string }

// NewPKCE makes a fresh verifier.
func NewPKCE() (PKCE, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return PKCE{}, err
	}
	v := base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(v))
	return PKCE{Verifier: v, Challenge: base64.RawURLEncoding.EncodeToString(sum[:])}, nil
}

// RandomState is an unguessable state parameter.
func RandomState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// AuthorizeURL is where the browser goes to sign in.
func AuthorizeURL(instance, redirect, state string, p PKCE) string {
	q := url.Values{"response_type": {"code"}, "client_id": {ClientID(instance)}, "redirect_uri": {redirect}, "state": {state},
		"code_challenge": {p.Challenge}, "code_challenge_method": {"S256"}, "resource": {strings.TrimSuffix(instance, "/")}}
	return strings.TrimSuffix(instance, "/") + "/oauth/authorize?" + q.Encode()
}

func (c *Client) tokenRequest(ctx context.Context, form url.Values, now time.Time) (*Tokens, error) {
	instance := strings.TrimSuffix(c.BaseURL, "/")
	form.Set("client_id", ClientID(instance))
	form.Set("resource", instance)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, instance+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.NewDecoder(res.Body).Decode(&e)
		return nil, &Problem{Status: res.StatusCode, Title: e.Error, Detail: e.Description}
	}
	var t Tokens
	if err := json.NewDecoder(res.Body).Decode(&t); err != nil {
		return nil, err
	}
	if t.AccessToken == "" {
		return nil, fmt.Errorf("the token endpoint answered no access token")
	}
	t.ExpiresAt = now.Add(time.Duration(t.ExpiresIn) * time.Second)
	return &t, nil
}

// ExchangeCode trades an authorization code for tokens.
func (c *Client) ExchangeCode(ctx context.Context, code, redirect string, p PKCE, now time.Time) (*Tokens, error) {
	return c.tokenRequest(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {p.Verifier}}, now)
}

// Refresh trades a refresh token for new tokens; the refresh token rotates.
func (c *Client) Refresh(ctx context.Context, refresh string, now time.Time) (*Tokens, error) {
	return c.tokenRequest(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}, now)
}

// Revoke ends the grant behind a token (RFC 7009). An unknown token is not an error.
func (c *Client) Revoke(ctx context.Context, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(c.BaseURL, "/")+"/oauth/revoke",
		strings.NewReader(url.Values{"token": {token}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return &Problem{Status: res.StatusCode, Title: "the sign-in could not be revoked", Detail: "try again"}
	}
	return nil
}
