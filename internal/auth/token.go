package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// TokenPrefix marks every personal access token so secret scanners can recognise one.
const TokenPrefix = "odp_"

// touchInterval bounds how often a token's last_used_at is written.
const touchInterval = time.Minute

// NewToken mints a plaintext token with 32 random bytes, the hex SHA-256 the store keeps, and the
// eight-character prefix the dashboard shows.
func NewToken() (plaintext, hash, prefix string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", "", err
	}
	body := base64.RawURLEncoding.EncodeToString(b)
	plaintext = TokenPrefix + body
	return plaintext, HashToken(plaintext), body[:8], nil
}

// HashToken is the storage form. SHA-256 is enough because the input is 256 random bits, not a password.
func HashToken(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// TokenAuth authenticates a bearer token against api_tokens (spec 9.3). The lookup is by hash, expired
// tokens and disabled users are refused, and last_used_at is written at most once a minute per token.
type TokenAuth struct {
	Store store.Store
	Now   func() time.Time

	mu      sync.Mutex
	touched map[string]time.Time
}

// bearer returns the credential after the Bearer scheme. It defers to HasBearer for the scheme itself,
// so what routes a request to this authenticator and what this authenticator then reads cannot drift.
func bearer(r *http.Request) (string, bool) {
	if !HasBearer(r) {
		return "", false
	}
	// HasBearer matched a 7-character prefix, so the slice below is in range.
	return strings.TrimSpace(r.Header.Get("Authorization")[7:]), true
}

func (t *TokenAuth) Authenticate(r *http.Request) (*Principal, error) {
	plain, ok := bearer(r)
	if !ok || !strings.HasPrefix(plain, TokenPrefix) {
		return nil, ErrUnauthenticated
	}
	ctx := r.Context()
	// GetByHash is deliberately not expiry-aware, so the expiry is checked here.
	tok, err := t.Store.Tokens().GetByHash(ctx, HashToken(plain))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		return nil, ErrUnauthenticated
	}
	now := t.Now()
	if !now.Before(tok.ExpiresAt) {
		return nil, ErrUnauthenticated
	}
	u, err := t.Store.Users().Get(ctx, tok.UserID)
	if err != nil || u.DisabledAt != nil {
		return nil, ErrUnauthenticated
	}
	t.touch(r, tok.ID, now)
	return &Principal{UserID: u.ID, Email: u.Email, Name: u.Name, Admin: u.IsAdmin, Kind: KindToken}, nil
}

// touch writes last_used_at when a minute has passed since this process last wrote it. A failure is
// not the caller's problem; the request has already authenticated.
func (t *TokenAuth) touch(r *http.Request, id string, now time.Time) {
	t.mu.Lock()
	if t.touched == nil {
		t.touched = map[string]time.Time{}
	}
	last, seen := t.touched[id]
	if seen && now.Sub(last) < touchInterval {
		t.mu.Unlock()
		return
	}
	t.touched[id] = now
	t.mu.Unlock()
	_ = t.Store.Tokens().TouchUsed(r.Context(), id, now)
}
