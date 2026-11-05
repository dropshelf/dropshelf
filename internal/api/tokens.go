package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/store"
)

// maxTokenName bounds the label a user gives a token.
const maxTokenName = 64

type TokenRepr struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	// OAuth is set on a token an MCP client got by signing in (design 2026-10-03). The entry stands for
	// the sign-in rather than for one access token: createdAt is when the member approved it, and the
	// client renews expiresAt by itself until renewsUntil. Revoking it ends the sign-in.
	OAuth *TokenOAuthRepr `json:"oauth,omitempty"`
}

// TokenOAuthRepr is what the Tokens page says about a sign-in from an MCP client.
type TokenOAuthRepr struct {
	Client      string    `json:"client"`
	RenewsUntil time.Time `json:"renewsUntil"`
}

// NewTokenRepr is the one response that carries the plaintext.
type NewTokenRepr struct {
	TokenRepr
	Token string `json:"token"`
}

func tokenRepr(t *store.Token) TokenRepr {
	r := TokenRepr{ID: t.ID, Name: t.Name, Prefix: t.Prefix, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, ExpiresAt: t.ExpiresAt}
	if t.Grant != nil {
		r.CreatedAt = t.Grant.CreatedAt
		r.OAuth = &TokenOAuthRepr{Client: t.Name, RenewsUntil: t.Grant.ExpiresAt}
	}
	return r
}

// requireSession refuses token management to a bearer token. A stolen token must not be able to mint
// a longer-lived replacement for itself or revoke the ones a person can see.
func requireSession(w http.ResponseWriter, r *http.Request) bool {
	if principal(r).Kind == auth.KindToken {
		WriteProblem(w, r, http.StatusForbidden, "Forbidden", "Tokens are managed from a signed-in session, not with a token.")
		return false
	}
	return true
}

func (h *handlers) listTokens(w http.ResponseWriter, r *http.Request) {
	toks, err := h.Store.Tokens().ListByUser(r.Context(), principal(r).UserID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out := PageRepr[TokenRepr]{Items: make([]TokenRepr, 0, len(toks))}
	for i := range toks {
		out.Items = append(out.Items, tokenRepr(&toks[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *handlers) createToken(w http.ResponseWriter, r *http.Request) {
	if !requireSession(w, r) {
		return
	}
	var body struct {
		Name      string  `json:"name"`
		ExpiresIn *string `json:"expiresIn"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid body", `Expected {"name": "ci", "expiresIn": "90d"}.`)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > maxTokenName {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid name", "name is required and is at most 64 characters.")
		return
	}
	ttl := h.TokenDefaultTTL
	if body.ExpiresIn != nil {
		var d config.Duration
		if err := d.UnmarshalText([]byte(*body.ExpiresIn)); err != nil || d.D() <= 0 {
			WriteProblem(w, r, http.StatusBadRequest, "Invalid expiresIn", "expiresIn must be a positive duration such as 30d or 12h.")
			return
		}
		ttl = d.D()
	}
	// Spec 10: a longer request is capped, not refused. The response says when the token expires.
	if ttl > h.TokenMaxTTL {
		ttl = h.TokenMaxTTL
	}
	plain, hash, prefix, err := auth.NewToken()
	if err != nil {
		writeErr(w, r, err)
		return
	}
	now := h.Now()
	tok := &store.Token{ID: ulid.Make().String(), UserID: principal(r).UserID, Name: name, TokenHash: hash, Prefix: prefix,
		ExpiresAt: now.Add(ttl), CreatedAt: now}
	if err := h.Store.Tokens().Create(r.Context(), tok); err != nil {
		writeErr(w, r, err)
		return
	}
	h.event(r, "token.create", "token", tok.ID, map[string]any{"name": name, "expiresAt": tok.ExpiresAt})
	writeJSON(w, http.StatusCreated, NewTokenRepr{TokenRepr: tokenRepr(tok), Token: plain})
}

// deleteToken revokes one of the caller's tokens. The store scopes the delete to the caller, so a
// token that exists but belongs to someone else is a 404, the same answer as one that never existed.
func (h *handlers) deleteToken(w http.ResponseWriter, r *http.Request) {
	if !requireSession(w, r) {
		return
	}
	if err := h.Store.Tokens().Delete(r.Context(), r.PathValue("id"), principal(r).UserID); err != nil {
		writeErr(w, r, err)
		return
	}
	h.event(r, "token.revoke", "token", r.PathValue("id"), nil)
	w.WriteHeader(http.StatusNoContent)
}
