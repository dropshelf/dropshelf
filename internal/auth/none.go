package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/store"
)

const (
	// LocalSubject is the identity subject of the single user the none driver authenticates as.
	LocalSubject = "none|local"
	// LocalEmail is that user's placeholder address, on a domain that can never receive mail.
	LocalEmail = "local@dropshelf.invalid"
)

// None is the open-access authenticator (spec section 7.1): every request is the local admin.
type None struct{ p Principal }

// NewNone ensures the local user and identity exist and returns the authenticator. It is idempotent,
// a second call finds the identity written by the first and reuses its user.
func NewNone(ctx context.Context, st store.Store, now time.Time) (*None, error) {
	var user *store.User
	err := st.Tx(ctx, func(tx store.Store) error {
		id, err := tx.Identities().Get(ctx, LocalSubject)
		switch {
		case err == nil:
			user, err = tx.Users().Get(ctx, id.UserID)
			return err
		case errors.Is(err, store.ErrNotFound):
			user = &store.User{
				ID:          ulid.Make().String(),
				Email:       LocalEmail,
				Name:        "Local user",
				IsAdmin:     true,
				CreatedAt:   now,
				LastLoginAt: now,
			}
			if err := tx.Users().Create(ctx, user); err != nil {
				return err
			}
			return tx.Identities().Create(ctx, &store.Identity{
				Subject:     LocalSubject,
				UserID:      user.ID,
				CreatedAt:   now,
				LastLoginAt: now,
			})
		default:
			return err
		}
	})
	if err != nil {
		return nil, fmt.Errorf("auth: none driver: %w", err)
	}
	return &None{p: Principal{UserID: user.ID, Email: user.Email, Name: user.Name, Admin: true, Kind: KindNone}}, nil
}

// Authenticate returns a copy of the local principal, so a handler cannot mutate the shared one.
func (n *None) Authenticate(r *http.Request) (*Principal, error) {
	p := n.p
	return &p, nil
}
