package api

import (
	"context"
	"log/slog"
	"net/http"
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
	Bio     string `json:"bio"`
	// AvatarURL is where the uploaded picture is served, or null when there is none. It is a pointer
	// rather than an omitted empty string because the dashboard chooses between it and Picture, and
	// "absent" and "none uploaded" have to be the same answer for that choice to be made once.
	AvatarURL *string `json:"avatarUrl"`
}

// ProfileRepr is a member as anyone may see them. Picture is the identity provider's URL and
// AvatarURL the uploaded one; the dashboard prefers the second. SiteCount counts what the caller may
// see, so it agrees with the list under it.
type ProfileRepr struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Picture   string    `json:"picture,omitempty"`
	AvatarURL *string   `json:"avatarUrl"`
	Bio       string    `json:"bio"`
	SiteCount int       `json:"siteCount"`
	CreatedAt time.Time `json:"createdAt"`
}

// avatarURL is where a member's uploaded picture is served, with the hash as the cache key, or nil.
// The hash in the query is what makes the year-long private cache safe: a replaced picture is a new
// address, so nothing has to expire for the new one to be seen.
func avatarURL(u *store.User) *string {
	if u.AvatarHash == nil {
		return nil
	}
	s := "/api/v1/users/" + u.ID + "/avatar?v=" + *u.AvatarHash
	return &s
}

// userRepr renders the caller. admin comes from the principal rather than the row, because that is
// what every authorisation decision this request could still make is based on.
func userRepr(u *store.User, admin bool) UserRepr {
	return UserRepr{ID: u.ID, Email: u.Email, Name: u.Name, Picture: u.Picture, Admin: admin,
		Bio: u.Bio, AvatarURL: avatarURL(u)}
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
	Version    int        `json:"version"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Site       *SiteRepr  `json:"site,omitempty"`
}

// SocialRepr is what a site says about reactions: the counts everyone who can see the site sees, and
// two facts about the member who asked. A page of sites fills it from one query (D29).
//
// Its fields are store.SocialSummary's, in the same order and of the same types, so one converts to
// the other. Keep them aligned.
type SocialRepr struct {
	Likes          int  `json:"likes"`
	Comments       int  `json:"comments"`
	LikedByMe      bool `json:"likedByMe"`
	BookmarkedByMe bool `json:"bookmarkedByMe"`
}

// CommentRepr is one remark on a site. Body is text and nothing interprets it.
type CommentRepr struct {
	ID        string    `json:"id"`
	Author    OwnerRepr `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}

type SiteRepr struct {
	Slug          string      `json:"slug"`
	URL           string      `json:"url"`
	Owner         OwnerRepr   `json:"owner"`
	Visibility    string      `json:"visibility"`
	Social        SocialRepr  `json:"social"`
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
		Version: d.Version, Error: d.Error, CreatedAt: d.CreatedAt, FinishedAt: d.FinishedAt}
}

// reprBuilder resolves owners, current deploys and social summaries with per-request memoisation, so
// a page of sites owned by one user reads that user once.
//
// viewerID is the member the representation is being built for, and it is a field rather than an
// argument because every site representation carries a social block and two of that block's four
// fields are about whoever asked. Holding it here means no caller can render a site for nobody by
// forgetting to pass it: newReprBuilder takes it, so a handler that renders a site has to say who is
// looking.
type reprBuilder struct {
	st         store.Store
	siteURL    func(string) string
	previewURL func(slug string, version int) string
	viewerID   string
	log        *slog.Logger
	users      map[string]*store.User
	social     map[string]store.SocialSummary
}

func newReprBuilder(st store.Store, siteURL func(string) string, previewURL func(string, int) string, viewerID string, log *slog.Logger) *reprBuilder {
	if log == nil {
		log = slog.Default()
	}
	return &reprBuilder{st: st, siteURL: siteURL, previewURL: previewURL, viewerID: viewerID, log: log,
		users: map[string]*store.User{}, social: map[string]store.SocialSummary{}}
}

// repr is the builder for this request: the store, the site URL function, the caller, who is the
// viewer every social block is answered for, and the logger a degraded rendering reports through.
func (h *handlers) repr(r *http.Request) *reprBuilder {
	return newReprBuilder(h.Store, h.SiteURL, h.PreviewURL, principal(r).UserID, h.logger())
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

// loadSocial reads the summaries of the ids it has not seen yet, in one call. A summary that cannot
// be read is memoised as zeroes rather than failing the answer, for the reason owner() renders an
// unreadable user row as its id alone: the sites are still the answer to the question that was
// asked. Memoising the failure matters as much as memoising the success, because it is what keeps
// one failed query for a page from becoming one failed query per site in it.
func (b *reprBuilder) loadSocial(ctx context.Context, ids []string) {
	missing := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := b.social[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return
	}
	sums, err := b.st.Social().Summaries(ctx, missing, b.viewerID)
	if err != nil {
		// Logged rather than swallowed, because this degradation is invisible in the answer: a site
		// whose summary could not be read is rendered exactly like a site nobody has reacted to, so
		// without this line an outage of those tables reads as a quiet afternoon. It is an error and
		// not a warning for the reason the visibility decision is: the store did not answer.
		b.log.Error("social summaries could not be read", "sites", len(missing), "error", err)
	}
	for _, id := range missing {
		b.social[id] = sums[id] // the zero value when the query failed or the row has gone
	}
}

// sites renders a page of sites, reading every social block in one query. site() renders one site
// and reads that site's alone, so a caller holding a page uses this instead.
func (b *reprBuilder) sites(ctx context.Context, items []store.Site) []SiteRepr {
	ids := make([]string, 0, len(items))
	for i := range items {
		ids = append(ids, items[i].ID)
	}
	b.loadSocial(ctx, ids)
	out := make([]SiteRepr, 0, len(items))
	for i := range items {
		out = append(out, b.site(ctx, &items[i]))
	}
	return out
}

func (b *reprBuilder) site(ctx context.Context, s *store.Site) SiteRepr {
	// A stored empty visibility cannot occur once the column has a default, but a Site literal built
	// in a test or restored from an older row can carry one, and access.CanView reads that empty as
	// public. Rendering it as public keeps the two readings of the same row in agreement.
	visibility := s.Visibility
	if visibility == "" {
		visibility = store.VisibilityPublic
	}
	// The social block is filled here rather than by the handlers, so that every site representation
	// carries it and no answer can silently drop it. A page has already loaded its summaries in one
	// query by the time this runs.
	b.loadSocial(ctx, []string{s.ID})
	r := SiteRepr{Slug: s.Slug, URL: b.siteURL(s.Slug), Owner: b.owner(ctx, s.OwnerID), Visibility: visibility,
		Social:    SocialRepr(b.social[s.ID]),
		Retention: retention.FromDays(s.RetentionDays).String(), ExpiresAt: s.ExpiresAt, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt}
	if s.CurrentDeployID != nil {
		if d, err := b.st.Deploys().Get(ctx, *s.CurrentDeployID); err == nil {
			r.CurrentDeploy = deployRepr(d)
		}
	}
	return r
}
