package api

import (
	"context"
	"time"

	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The JSON shapes are spec section 10. Timestamps marshal as RFC 3339 in UTC, which is what the
// store hands back.

type UserRepr struct {
	ID      string `json:"id"`
	Email   string `json:"email"`
	Name    string `json:"name"`
	Picture string `json:"picture,omitempty"`
	Admin   bool   `json:"admin"`
}

// OwnerRepr is the owner as it appears on a site. It is deliberately narrower than UserRepr: any
// authenticated user may read a site, and none of them needs another user's admin flag.
type OwnerRepr struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

type DeployRepr struct {
	ID         string     `json:"id"`
	Status     string     `json:"status"`
	FileCount  int        `json:"fileCount"`
	TotalBytes int64      `json:"totalBytes"`
	Source     string     `json:"source"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Site       *SiteRepr  `json:"site,omitempty"`
}

type SiteRepr struct {
	Slug          string      `json:"slug"`
	URL           string      `json:"url"`
	Owner         OwnerRepr   `json:"owner"`
	Visibility    string      `json:"visibility"`
	Retention     string      `json:"retention"`
	ExpiresAt     *time.Time  `json:"expiresAt"`
	CurrentDeploy *DeployRepr `json:"currentDeploy"`
	CreatedAt     time.Time   `json:"createdAt"`
	UpdatedAt     time.Time   `json:"updatedAt"`
}

type PageRepr[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// SlugAvailabilityRepr is the answer to the name check. Suggestions is present only when the reason
// is taken, and it may be empty when nothing free was found.
type SlugAvailabilityRepr struct {
	Available   bool     `json:"available"`
	Reason      string   `json:"reason,omitempty"`
	Suggestions []string `json:"suggestions,omitempty"`
}

func deployRepr(d *store.Deploy) *DeployRepr {
	if d == nil {
		return nil
	}
	return &DeployRepr{ID: d.ID, Status: string(d.Status), FileCount: d.FileCount, TotalBytes: d.TotalBytes, Source: d.Source,
		Error: d.Error, CreatedAt: d.CreatedAt, FinishedAt: d.FinishedAt}
}

// reprBuilder resolves owners and current deploys with per-request memoisation, so a page of sites
// owned by one user reads that user once.
type reprBuilder struct {
	st      store.Store
	siteURL func(string) string
	users   map[string]*store.User
}

func newReprBuilder(st store.Store, siteURL func(string) string) *reprBuilder {
	return &reprBuilder{st: st, siteURL: siteURL, users: map[string]*store.User{}}
}

// owner renders a site's owner. A user row that cannot be read yields the id alone rather than
// failing the whole listing: the site is still the answer to the question that was asked.
func (b *reprBuilder) owner(ctx context.Context, id string) OwnerRepr {
	u, ok := b.users[id]
	if !ok {
		var err error
		u, err = b.st.Users().Get(ctx, id)
		if err != nil {
			u = &store.User{ID: id}
		}
		b.users[id] = u
	}
	return OwnerRepr{ID: u.ID, Email: u.Email, Name: u.Name}
}

func (b *reprBuilder) site(ctx context.Context, s *store.Site) SiteRepr {
	// A stored empty visibility cannot occur once the column has a default, but a Site literal built
	// in a test or restored from an older row can carry one, and access.CanView reads that empty as
	// public. Rendering it as public keeps the two readings of the same row in agreement.
	visibility := s.Visibility
	if visibility == "" {
		visibility = store.VisibilityPublic
	}
	r := SiteRepr{Slug: s.Slug, URL: b.siteURL(s.Slug), Owner: b.owner(ctx, s.OwnerID), Visibility: visibility,
		Retention: retention.FromDays(s.RetentionDays).String(), ExpiresAt: s.ExpiresAt, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt}
	if s.CurrentDeployID != nil {
		if d, err := b.st.Deploys().Get(ctx, *s.CurrentDeployID); err == nil {
			r.CurrentDeploy = deployRepr(d)
		}
	}
	return r
}
