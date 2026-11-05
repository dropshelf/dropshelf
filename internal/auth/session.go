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
	"github.com/dropshelf/dropshelf/internal/usercache"
)

// SessionAuth authenticates the control-plane session cookie. The cookie proves the login; the user row
// says whether the login is still good.
type SessionAuth struct {
	Codec *Codec
	Store store.Store
	TTL   time.Duration
	Now   func() time.Time
	Log   *slog.Logger
	// Users is the replica's user cache, shared with the drop host so one Invalidate reaches both. Nil
	// builds a cache of this SessionAuth's own over Store on first use.
	Users *usercache.Cache

	once sync.Once
}

func (s *SessionAuth) users() *usercache.Cache {
	s.once.Do(func() {
		if s.Users == nil {
			s.Users = usercache.New(storeUsers{s}, func() time.Time { return s.Now() })
		}
	})
	return s.Users
}

// storeUsers reads through whatever Store holds at the time of the read rather than what it held when
// the cache was built.
type storeUsers struct{ s *SessionAuth }

func (u storeUsers) Get(ctx context.Context, id string) (*store.User, error) {
	return u.s.Store.Users().Get(ctx, id)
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
	u, err := s.user(r.Context(), c.UserID, false)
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
	case SignedOut(c.IssuedAt, u.SessionsValidAfter):
		return nil, ErrUnauthenticated
	}
	return &Principal{UserID: u.ID, Email: u.Email, Name: u.Name, Admin: u.IsAdmin, Kind: KindSession}, nil
}

// user reads the row through the cache. A missing row answers ErrUnauthenticated and every other error
// propagates, so a store outage is not mistaken for a revoked user.
func (s *SessionAuth) user(ctx context.Context, id string, fresh bool) (*store.User, error) {
	read := s.users().Get
	if fresh {
		read = s.users().Fresh
	}
	u, err := read(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrUnauthenticated
	}
	return u, err
}

// Invalidate drops a user from the cache so the next request re-reads the row, here and on the drop
// host, which reads through the same cache.
func (s *SessionAuth) Invalidate(userID string) {
	s.users().Invalidate(userID)
}

// Renew is middleware. A session cookie past half its TTL is re-issued, together with the visitor
// cookie, after the user row is re-read; a missing, disabled or signed-out user has both cookies
// cleared instead.
// It writes headers only, before the handler runs, and never a body or a status.
func (s *SessionAuth) Renew(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c SessionClaims
		now := s.Now()
		if s.Codec.Read(r, CookieSession, &c) == nil && now.Unix() < c.ExpiresAt && c.NeedsRenewal(now, s.TTL) {
			u, err := s.user(r.Context(), c.UserID, true)
			switch {
			case err != nil && !errors.Is(err, ErrUnauthenticated):
				// The store did not answer, which says nothing about this user. Clearing the cookies
				// here would sign every session out over a database blip or a cancelled request and
				// cost each of them a round trip to the identity provider, so the credential is left
				// alone and the next request past half the TTL tries again. Whether this request is
				// served is Authenticate's decision, and it refuses for the same reason.
				logOr(s.Log).Log(r.Context(), LogLevelFor(err), "session renewal: read user", "user_id", c.UserID, "error", err)
			case err != nil || u.DisabledAt != nil || SignedOut(c.IssuedAt, u.SessionsValidAfter):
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
