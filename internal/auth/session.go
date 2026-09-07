package auth

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// userCacheTTL is how long a user row is trusted before it is re-read on the control plane (spec 9.3
// step 6). Disabling a user or changing the admin flag takes effect within this window everywhere, and
// at once on the replica that made the change, which calls Invalidate.
const userCacheTTL = 30 * time.Second

type cachedUser struct {
	u  *store.User
	at time.Time
}

// SessionAuth authenticates the control-plane session cookie. The cookie proves the login; the user row
// says whether the login is still good.
type SessionAuth struct {
	Codec *Codec
	Store store.Store
	TTL   time.Duration
	Now   func() time.Time

	mu    sync.Mutex
	cache map[string]cachedUser
}

func (s *SessionAuth) Authenticate(r *http.Request) (*Principal, error) {
	var c SessionClaims
	if err := s.Codec.Read(r, CookieSession, &c); err != nil {
		return nil, ErrUnauthenticated
	}
	now := s.Now()
	if now.Unix() >= c.ExpiresAt {
		return nil, ErrUnauthenticated
	}
	u, err := s.user(r.Context(), c.UserID, now)
	if err != nil || u.DisabledAt != nil {
		return nil, ErrUnauthenticated
	}
	return &Principal{UserID: u.ID, Email: u.Email, Name: u.Name, Admin: u.IsAdmin, Kind: KindSession}, nil
}

// user reads the row through the cache. Errors other than not-found propagate, so a store outage is
// not mistaken for a revoked user. A cached row is shared by every concurrent request for that user
// and is only ever read, so the mutex covers the map alone.
func (s *SessionAuth) user(ctx context.Context, id string, now time.Time) (*store.User, error) {
	s.mu.Lock()
	if e, ok := s.cache[id]; ok && now.Sub(e.at) < userCacheTTL {
		s.mu.Unlock()
		return e.u, nil
	}
	s.mu.Unlock()
	u, err := s.Store.Users().Get(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrUnauthenticated
		}
		return nil, err
	}
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[string]cachedUser{}
	}
	s.cache[id] = cachedUser{u: u, at: now}
	s.mu.Unlock()
	return u, nil
}

// Invalidate drops a user from the cache so the next request re-reads the row.
func (s *SessionAuth) Invalidate(userID string) {
	s.mu.Lock()
	delete(s.cache, userID)
	s.mu.Unlock()
}

// Renew is middleware. A session cookie past half its TTL is re-issued, together with the visitor
// cookie, after the user row is re-read; a missing or disabled user has both cookies cleared instead.
// It writes headers only, before the handler runs, and never a body or a status.
func (s *SessionAuth) Renew(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c SessionClaims
		now := s.Now()
		if s.Codec.Read(r, CookieSession, &c) == nil && now.Unix() < c.ExpiresAt && c.NeedsRenewal(now, s.TTL) {
			s.Invalidate(c.UserID)
			u, err := s.user(r.Context(), c.UserID, now)
			if err != nil || u.DisabledAt != nil {
				s.Codec.Clear(w, CookieSession)
				s.Codec.Clear(w, CookieVisitor)
			} else {
				fresh := SessionClaims{UserID: u.ID, IssuedAt: now.Unix(), ExpiresAt: now.Add(s.TTL).Unix()}
				// Both cookies are sealed before either is written. Middleware has no error channel of
				// its own, and issuing one of the pair alone would leave the visitor cookie expiring
				// under a live session; skipping the renewal instead costs nothing, because every
				// later request past half the TTL tries again.
				session, errSession := s.Codec.Seal(CookieSession, fresh)
				visitor, errVisitor := s.Codec.Seal(CookieVisitor, fresh)
				if errSession == nil && errVisitor == nil {
					s.Codec.Set(w, CookieSession, session, s.TTL)
					s.Codec.Set(w, CookieVisitor, visitor, s.TTL)
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}
