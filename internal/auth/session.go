package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// userCacheTTL is how long a user row is trusted before it is re-read on the control plane (spec 9.3
// step 6). Disabling a user or changing the admin flag takes effect within this window everywhere, and
// at once on the replica that made the change, which calls Invalidate. Both writers of a user row do:
// PATCH /admin/users owns disabled_at, and a login is the only path that rewrites is_admin.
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
	Log   *slog.Logger

	mu sync.Mutex
	// gen counts invalidations. A read captures it before it goes to the store and only populates the
	// cache if it has not moved, so a read that started before an Invalidate cannot write its stale row
	// back afterwards. See user.
	gen   uint64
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
	switch {
	case errors.Is(err, ErrUnauthenticated):
		// The row is genuinely gone: a definitive refusal.
		return nil, ErrUnauthenticated
	case err != nil:
		// The store did not answer. The request is still refused, but the error is reported as itself
		// rather than as a rejected credential, so an outage is not recorded as a bad cookie.
		logOr(s.Log).Log(r.Context(), LogLevelFor(err), "session authenticate: read user", "user_id", c.UserID, "error", err)
		return nil, fmt.Errorf("auth: read user %s: %w", c.UserID, err)
	case u.DisabledAt != nil:
		return nil, ErrUnauthenticated
	}
	return &Principal{UserID: u.ID, Email: u.Email, Name: u.Name, Admin: u.IsAdmin, Kind: KindSession}, nil
}

// user reads the row through the cache. A missing row answers ErrUnauthenticated and every other error
// propagates, so a store outage is not mistaken for a revoked user. A cached row is shared by every
// concurrent request for that user and is only ever read, so the mutex covers the map alone.
func (s *SessionAuth) user(ctx context.Context, id string, now time.Time) (*store.User, error) {
	s.mu.Lock()
	if e, ok := s.cache[id]; ok && now.Sub(e.at) < userCacheTTL {
		s.mu.Unlock()
		return e.u, nil
	}
	gen := s.gen
	s.mu.Unlock()
	u, err := s.Store.Users().Get(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrUnauthenticated
		}
		return nil, err
	}
	s.mu.Lock()
	// An Invalidate landed while this read was in flight, so the row in hand may already be stale.
	// This request uses what it read, because that is the best it can know, but it must not seed the
	// cache: spec 9.3 step 6 makes an admin's change immediate on this replica, and a stale row put
	// back here would hold the old privileges for the whole 30 second window.
	if s.gen == gen {
		if s.cache == nil {
			s.cache = map[string]cachedUser{}
		}
		s.cache[id] = cachedUser{u: u, at: now}
	}
	s.mu.Unlock()
	return u, nil
}

// Invalidate drops a user from the cache so the next request re-reads the row, and bumps the generation
// so reads already in flight cannot repopulate it. Bumping one counter for every user costs an extra
// row read for the few reads racing an invalidation, which is cheaper than reasoning about per-user
// counters at an authorization boundary.
func (s *SessionAuth) Invalidate(userID string) {
	s.mu.Lock()
	s.gen++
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
			switch {
			case err != nil && !errors.Is(err, ErrUnauthenticated):
				// The store did not answer, which says nothing about this user. Clearing the cookies
				// here would sign every session out over a database blip or a cancelled request and
				// cost each of them a round trip to the identity provider, so the credential is left
				// alone and the next request past half the TTL tries again. Whether this request is
				// served is Authenticate's decision, and it refuses for the same reason.
				logOr(s.Log).Log(r.Context(), LogLevelFor(err), "session renewal: read user", "user_id", c.UserID, "error", err)
			case err != nil || u.DisabledAt != nil:
				s.Codec.Clear(w, CookieSession)
				s.Codec.Clear(w, CookieVisitor)
			default:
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
