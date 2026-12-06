package serve

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/picture"
	"github.com/dropshelf/dropshelf/internal/store"
)

// asToken is a visitor that came with a bearer token, as an agent does: a member, but not a person
// in a browser.
type asToken struct{ id string }

func (a asToken) Authenticate(http.ResponseWriter, *http.Request) (*auth.Principal, error) {
	return &auth.Principal{UserID: a.id, Kind: auth.KindToken}, nil
}
func (asToken) Challenge(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(418) }
func (asToken) StreamCheck(context.Context, *http.Request, *auth.Principal, time.Time) StreamVerdict {
	return StreamKeep
}

// asLink is a browser link's session for one drop.
type asLink struct{ id, dropID string }

func (a asLink) Authenticate(http.ResponseWriter, *http.Request) (*auth.Principal, error) {
	return &auth.Principal{UserID: a.id, Kind: auth.KindSession, DropID: a.dropID}, nil
}
func (asLink) Challenge(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(418) }
func (asLink) StreamCheck(context.Context, *http.Request, *auth.Principal, time.Time) StreamVerdict {
	return StreamKeep
}

// askFixture is a published drop "ask", restricted, owned by U ("Ada Owner"), and a member V who may
// not open it, signed in through visitor.
func askFixture(t *testing.T, visitor VisitorAuth) *fixture {
	t.Helper()
	f := newFixture(t, visitor, 5<<20)
	require.NoError(t, f.st.Users().Create(context.Background(), &store.User{ID: "V", Email: "v@example.com", Name: "Vera", CreatedAt: f.now, LastLoginAt: f.now}))
	f.publish(t, "ask", map[string]string{"index.html": "secret"})
	require.NoError(t, f.st.Drops().SetVisibility(context.Background(), f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("ask")
	return f
}

// ownOrigin is the drop's own origin, which the page's form posts from.
func ownOrigin(slug string) map[string]string {
	return map[string]string{"Origin": "https://" + slug + ".drop.example.com"}
}

// asks counts the access_request lines to userID.
func (f *fixture) asks(t *testing.T, userID string) int {
	t.Helper()
	page, err := f.st.Notifications().List(context.Background(), userID, store.ListOptions{Limit: 50})
	require.NoError(t, err)
	n := 0
	for _, it := range page.Items {
		if it.Kind == store.NotifyAccessRequest {
			n++
		}
	}
	return n
}

func TestAskRoutePostWritesTheLineAndRedirects(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	rr := f.get("POST", "ask", AccessRequestPath, ownOrigin("ask"))
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	require.Equal(t, "/", rr.Header().Get("Location"))
	require.Equal(t, 1, f.asks(t, "U"))

	page := f.get("GET", "ask", "/", nil)
	require.Equal(t, 404, page.Code)
	require.Contains(t, page.Body.String(), "Asked")
	require.Contains(t, page.Body.String(), "You will get a notification when you are added.")
	require.NotContains(t, page.Body.String(), "<form")
	require.NotContains(t, page.Body.String(), "secret")
}

func TestAskRouteTwiceIsOneLine(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	for i := 0; i < 2; i++ {
		rr := f.get("POST", "ask", AccessRequestPath, ownOrigin("ask"))
		require.Equal(t, http.StatusSeeOther, rr.Code)
	}
	require.Equal(t, 1, f.asks(t, "U"))
}

func TestAskRouteNeedsProofOfOrigin(t *testing.T) {
	for _, c := range []struct {
		name string
		hdr  map[string]string
		want int
	}{
		{"another drop's origin", map[string]string{"Origin": "https://other.drop.example.com"}, 403},
		{"no origin and no fetch site", nil, 403},
		{"a same-site fetch", map[string]string{"Origin": "https://ask.drop.example.com", "Sec-Fetch-Site": "same-site"}, 403},
		{"a cross-site fetch with no origin", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"the plain http origin", map[string]string{"Origin": "http://ask.drop.example.com"}, 403},
		{"a same-origin fetch with no origin", map[string]string{"Sec-Fetch-Site": "same-origin"}, 303},
		{"the drop's own origin and fetch site", map[string]string{"Origin": "https://ask.drop.example.com", "Sec-Fetch-Site": "same-origin"}, 303},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := askFixture(t, asUser{"V"})
			rr := f.get("POST", "ask", AccessRequestPath, c.hdr)
			require.Equal(t, c.want, rr.Code, rr.Body.String())
			if c.want == 403 {
				require.Equal(t, 0, f.asks(t, "U"))
				require.Contains(t, rr.Body.String(), "Cross-origin request rejected")
			} else {
				require.Equal(t, 1, f.asks(t, "U"))
			}
		})
	}
}

// requireAnsweredAsToday sends the same request to the ask path and to another platform path, and requires one
// answer from both: what the path answered before the route existed.
func requireAnsweredAsToday(t *testing.T, f *fixture, method, slug string, hdr map[string]string) {
	t.Helper()
	ask := f.get(method, slug, AccessRequestPath, hdr)
	other := f.get(method, slug, PlatformPrefix+"anything-else", hdr)
	require.Equal(t, other.Code, ask.Code)
	require.Equal(t, other.Header(), ask.Header())
	require.Equal(t, strings.ReplaceAll(other.Body.String(), PlatformPrefix+"anything-else", AccessRequestPath), ask.Body.String())
	require.NotEqual(t, http.StatusSeeOther, ask.Code)
}

func TestAskRouteAnswersAsTodayForEveryoneElse(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name    string
		visitor VisitorAuth
		slug    string
		setup   func(t *testing.T, f *fixture)
	}{
		{"a private drop", asUser{"V"}, "ask", func(t *testing.T, f *fixture) {
			require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityPrivate, f.now))
			f.drops.Invalidate("ask")
		}},
		{"an unknown name", asUser{"V"}, "nothing-here", nil},
		{"nobody", asUser{""}, "ask", nil},
		{"a bearer token", asToken{"V"}, "ask", nil},
		{"a browser link's session", nil, "ask", nil},
		{"a deleted drop", asUser{"V"}, "ask", func(t *testing.T, f *fixture) {
			require.NoError(t, f.st.Drops().SoftDelete(ctx, f.drop.ID, store.ReasonDeleted, f.now))
			f.drops.Invalidate("ask")
		}},
		{"an expired drop", asUser{"V"}, "ask", func(t *testing.T, f *fixture) {
			past, days := f.now.Add(-time.Hour), 1
			require.NoError(t, f.st.Drops().SetRetention(ctx, f.drop.ID, &days, &past, f.now))
			f.drops.Invalidate("ask")
		}},
		{"a handler with no asks", asUser{"V"}, "ask", func(t *testing.T, f *fixture) { f.h.SetAsks(nil) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			visitor := c.visitor
			var f *fixture
			if visitor == nil {
				// The link names the drop it is for, which only exists once the fixture has made it.
				lv := &asLink{id: "V"}
				f = askFixture(t, lv)
				lv.dropID = f.drop.ID
				f.h.visitor = *lv
			} else {
				f = askFixture(t, visitor)
			}
			if c.setup != nil {
				c.setup(t, f)
			}
			for _, method := range []string{"POST", "GET"} {
				requireAnsweredAsToday(t, f, method, c.slug, ownOrigin(c.slug))
			}
			require.Equal(t, 0, f.asks(t, "U"))
		})
	}
}

func TestAskRouteAfterTheDropOpened(t *testing.T) {
	ctx := context.Background()

	t.Run("the member was added", func(t *testing.T) {
		f := askFixture(t, asUser{"V"})
		require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "v@example.com", AddedBy: "U", AddedAt: f.now}))
		for _, method := range []string{"POST", "GET"} {
			rr := f.get(method, "ask", AccessRequestPath, ownOrigin("ask"))
			require.Equal(t, http.StatusSeeOther, rr.Code, method)
			require.Equal(t, "/", rr.Header().Get("Location"))
		}
		require.Equal(t, 0, f.asks(t, "U"))
	})

	t.Run("the drop was made public", func(t *testing.T) {
		f := askFixture(t, asUser{"V"})
		require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityPublic, f.now))
		f.drops.Invalidate("ask")
		rr := f.get("POST", "ask", AccessRequestPath, ownOrigin("ask"))
		require.Equal(t, http.StatusSeeOther, rr.Code)
		require.Equal(t, 0, f.asks(t, "U"))
	})

	t.Run("the drop was made private", func(t *testing.T) {
		f := askFixture(t, asUser{"V"})
		require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityPrivate, f.now))
		f.drops.Invalidate("ask")
		ask := f.get("POST", "ask", AccessRequestPath, ownOrigin("ask"))
		unknown := f.get("POST", "nothing-here", AccessRequestPath, ownOrigin("nothing-here"))
		require.Equal(t, unknown.Code, ask.Code)
		require.Equal(t, unknown.Body.String(), ask.Body.String(), "a private name answers as an unknown one")
		require.Equal(t, 0, f.asks(t, "U"))
	})
}

func TestAskRouteGetSendsTheMemberBack(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	rr := f.get("GET", "ask", AccessRequestPath, nil)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Equal(t, "/", rr.Header().Get("Location"))
	require.Equal(t, 0, f.asks(t, "U"))
}

func TestRestrictedPageButtonFollowsWhoMayAsk(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	body := f.get("GET", "ask", "/", nil).Body.String()
	require.Contains(t, body, `action="/_dropshelf/access-request"`)
	require.Contains(t, body, ">Ask for access</button>")
	require.NotContains(t, body, "Ada", "the button never names the owner")

	f = askFixture(t, asToken{"V"})
	body = f.get("GET", "ask", "/", nil).Body.String()
	require.Contains(t, body, "<code>ask</code> is not shared with you")
	require.NotContains(t, body, "<form")
	require.NotContains(t, body, "<button")

	f = askFixture(t, asUser{"V"})
	past, days := f.now.Add(-time.Hour), 1
	require.NoError(t, f.st.Drops().SetRetention(context.Background(), f.drop.ID, &days, &past, f.now))
	f.drops.Invalidate("ask")
	rr := f.get("GET", "ask", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.NotContains(t, rr.Body.String(), "<form")
}

func TestAskRouteHasItsOwnLabel(t *testing.T) {
	r := httptest.NewRequest("POST", "https://ask.drop.example.com"+AccessRequestPath, nil)
	require.Equal(t, "platform.access_request", RouteLabel(r))
}

// failingAsks is a bell that cannot be read or written.
type failingAsks struct{}

func (failingAsks) Asked(context.Context, *store.Drop, string) (bool, error) {
	return false, errors.New("bell down")
}
func (failingAsks) Ask(context.Context, *store.Drop, string) error { return errors.New("bell down") }

// A bell that cannot be read must not cost the page: the button is offered, and the failure logged.
func TestRestrictedPageOffersTheButtonWhenTheBellCannotBeRead(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	logged := f.captureLog(slog.LevelError)
	f.h.SetAsks(failingAsks{})
	rr := f.get("GET", "ask", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), `action="/_dropshelf/access-request"`)
	require.Contains(t, logged.String(), "whether an ask stands could not be read")
}

// An ask that cannot be written answers a person in a tab with the drop host's own page, not JSON.
func TestAskThatCannotBeWrittenIsTheUnavailablePage(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	logged := f.captureLog(slog.LevelError)
	f.h.SetAsks(failingAsks{})
	rr := f.get("POST", "ask", AccessRequestPath, ownOrigin("ask"))
	require.Equal(t, http.StatusServiceUnavailable, rr.Code)
	require.Contains(t, rr.Header().Get("Content-Type"), "text/html")
	require.Equal(t, "5", rr.Header().Get("Retry-After"))
	require.Contains(t, logged.String(), "an ask for access could not be written")
}

// The drop's origin takes the platform's scheme, which on a plain http instance is http.
func TestAskOriginFollowsThePlatformScheme(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	f.plat = NewPlatform(PlatformConfig{PublicBaseURL: "http://drop.example.com", Version: "test"}, f.st, f.nowFn, f.log)
	f.rebind(f.blob, 5<<20)
	refused := f.get("POST", "ask", AccessRequestPath, map[string]string{"Origin": "https://ask.drop.example.com"})
	require.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
	sent := f.get("POST", "ask", AccessRequestPath, map[string]string{"Origin": "http://ask.drop.example.com"})
	require.Equal(t, http.StatusSeeOther, sent.Code, sent.Body.String())
	require.Equal(t, 1, f.asks(t, "U"))
}

// An agent's token and a browser link answer the path as before even on a drop they may open: the
// route is a person's, in a browser.
func TestAskRouteAnswersAsTodayForAViewerWhoIsNotAPerson(t *testing.T) {
	ctx := context.Background()
	t.Run("a bearer token", func(t *testing.T) {
		f := askFixture(t, asToken{"V"})
		require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "v@example.com", AddedBy: "U", AddedAt: f.now}))
		require.Equal(t, 200, f.get("GET", "ask", "/", nil).Code, "the token may open the drop")
		for _, method := range []string{"POST", "GET"} {
			requireAnsweredAsToday(t, f, method, "ask", ownOrigin("ask"))
		}
	})
	t.Run("a browser link's session", func(t *testing.T) {
		lv := &asLink{id: "V"}
		f := askFixture(t, lv)
		lv.dropID = f.drop.ID
		f.h.visitor = *lv
		require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "v@example.com", AddedBy: "U", AddedAt: f.now}))
		require.Equal(t, 200, f.get("GET", "ask", "/", nil).Code, "the link may open the drop")
		for _, method := range []string{"POST", "GET"} {
			requireAnsweredAsToday(t, f, method, "ask", ownOrigin("ask"))
		}
	})
}

// Another replica may still hold the drop's old row for a moment. The ask reads the drop again
// before it writes, so it goes to the owner the drop has now, and a drop made private in the
// meantime gets no line.
func TestAskReadsTheDropAgainBeforeItWrites(t *testing.T) {
	ctx := context.Background()
	t.Run("a new owner", func(t *testing.T) {
		f := askFixture(t, asUser{"V"})
		require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "W", Email: "w@example.com", Name: "Wenche", CreatedAt: f.now, LastLoginAt: f.now}))
		f.get("GET", "ask", "/", nil) // the row is in the slug cache
		require.NoError(t, f.st.Drops().SetOwner(ctx, f.drop.ID, "W", f.now))
		rr := f.get("POST", "ask", AccessRequestPath, ownOrigin("ask"))
		require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
		require.Equal(t, 0, f.asks(t, "U"), "the former owner is not asked")
		require.Equal(t, 1, f.asks(t, "W"))
	})
	t.Run("made private", func(t *testing.T) {
		f := askFixture(t, asUser{"V"})
		f.get("GET", "ask", "/", nil)
		require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityPrivate, f.now))
		rr := f.get("POST", "ask", AccessRequestPath, ownOrigin("ask"))
		require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
		require.Equal(t, 0, f.asks(t, "U"))
	})
}

// A first name with no space in it wraps inside the button instead of running out of it.
func TestAskButtonWrapsALongName(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	body := f.get("GET", "ask", "/", nil).Body.String()
	require.Regexp(t, `\.btn \{[^}]*min-height: 32px;[^}]*max-width: 100%;[^}]*overflow-wrap: anywhere;`, body)
	require.NotRegexp(t, `\.btn \{[^}]*[^-]height: 32px;`, body)
}

// After a transfer the new owner has no line, so the member is offered the button again, and their
// ask goes to the new owner.
func TestAskAfterATransferOnTheDropHost(t *testing.T) {
	ctx := context.Background()
	f := askFixture(t, asUser{"V"})
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "W", Email: "w@example.com", Name: "Wenche", CreatedAt: f.now, LastLoginAt: f.now}))
	require.Equal(t, http.StatusSeeOther, f.get("POST", "ask", AccessRequestPath, ownOrigin("ask")).Code)
	require.Contains(t, f.get("GET", "ask", "/", nil).Body.String(), "Asked")

	require.NoError(t, f.st.Drops().SetOwner(ctx, f.drop.ID, "W", f.now))
	f.drops.Invalidate("ask")
	page := f.get("GET", "ask", "/", nil).Body.String()
	require.Contains(t, page, ">Ask for access</button>")
	require.NotContains(t, page, "Wenche", "nor the new owner")
	require.Equal(t, http.StatusSeeOther, f.get("POST", "ask", AccessRequestPath, ownOrigin("ask")).Code)
	require.Equal(t, 1, f.asks(t, "U"))
	require.Equal(t, 1, f.asks(t, "W"))
}

// The not-shared page shows the drop's card, its picture and its address and nothing else about it
// (design 2026-12-06, no-access card).
func TestRestrictedPageShowsTheDropsCard(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	body := f.get("GET", "ask", "/", nil).Body.String()
	require.Contains(t, body, `<div class="card">`)
	require.Contains(t, body, string(picture.SVG("ask")))
	require.Contains(t, body, `<span class="addr"><b>ask</b>.drop.example.com</span>`)
	card := body[strings.Index(body, `<div class="card">`):strings.Index(body, "</h1>")]
	require.NotContains(t, card, "Ada")

	req := httptest.NewRequest("GET", "https://ask.drop.example.com/", nil)
	req.Host = "ASK.drop.example.com:8443"
	req = req.WithContext(WithSlug(req.Context(), "ask"))
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	require.Contains(t, rr.Body.String(), `<span class="addr"><b>ask</b>.drop.example.com:8443</span>`)
}

// A host that does not begin with the name shows the name alone.
func TestCardAddressFallsBackToTheName(t *testing.T) {
	require.Equal(t, ".drop.example.com:8443", hostRest("ask", "ASK.drop.example.com:8443"))
	require.Equal(t, "", hostRest("ask", "other.example.com"))
	require.Equal(t, "", hostRest("ask", "askme.example.com"))
	require.Equal(t, ".drop.example.com", hostRest("ask", "v3--ask.drop.example.com"))
	require.Equal(t, "", hostRest("ask", "ask"))
}

func TestOnlyTheRestrictedPageHasACard(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	require.NotContains(t, f.get("GET", "nothing-here", "/", nil).Body.String(), `class="card"`)
	// The owner is past the visibility check, so an expired drop gives them the expired page. A member
	// without access is still told it is not shared, card and all, which is that page's own rule.
	f = askFixture(t, asUser{"U"})
	past, days := f.now.Add(-time.Hour), 1
	require.NoError(t, f.st.Drops().SetRetention(context.Background(), f.drop.ID, &days, &past, f.now))
	f.drops.Invalidate("ask")
	expired := f.get("GET", "ask", "/", nil).Body.String()
	require.Contains(t, expired, "This drop expired")
	require.NotContains(t, expired, `class="card"`)
}

func TestCardFitsANarrowScreen(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	body := f.get("GET", "ask", "/", nil).Body.String()
	require.Regexp(t, `\.card \{[^}]*width: 320px;[^}]*max-width: 100%;`, body)
	require.Regexp(t, `\.addr \{[^}]*overflow-wrap: anywhere;`, body)
	// main is a grid item in an auto column, both sized to their content unless told otherwise, so
	// the card's 320px would hold them open past a phone's screen and take the heading with it.
	require.Regexp(t, `body \{[^}]*grid-template-columns: minmax\(0, 1fr\);`, body)
	require.Regexp(t, `main \{[^}]*width: 100%;[^}]*box-sizing: border-box;`, body)
}

func TestCardHasBothThemes(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	body := f.get("GET", "ask", "/", nil).Body.String()
	light := regexp.MustCompile(`\.pic \{[^}]*--gp0: var\(--gl0\);`).FindStringIndex(body)
	dark := regexp.MustCompile(`@media \(prefers-color-scheme: dark\) \{[^@]*\.pic \{[^}]*--gp0: var\(--gd0\);`).FindAllStringIndex(body, -1)
	require.NotNil(t, light)
	require.NotEmpty(t, dark)
	// The dark set has to come after the light one: the two rules are equally specific, so the later
	// one wins, and a dark rule written first would leave a dark page with the light picture.
	require.Greater(t, dark[len(dark)-1][0], light[0], "the dark .pic rule comes after the light one")
	lightCard := strings.Index(body, ".card { width: 320px;")
	darkCard := strings.LastIndex(body, ".card { box-shadow: 0 0 0 1px var(--line), 0 1px 2px rgba(0,0,0,.3); }")
	require.Greater(t, darkCard, lightCard, "the dark card shadow comes after the light one")
}

// The picture sits on the sunken surface with the e1 shadow under the card, as the dashboard's card
// draws them (DropCard), so the same address looks the same in both places.
func TestCardMatchesTheDashboardsCard(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	body := f.get("GET", "ask", "/", nil).Body.String()
	require.Regexp(t, `\.pic \{[^}]*background: var\(--sunken\);`, body)
	require.Regexp(t, `\.card \{[^}]*box-shadow: 0 0 0 1px var\(--line\), 0 1px 2px rgba\(11,18,32,\.06\);`, body)
	require.Regexp(t, `\.addr-row \{[^}]*padding: 12px 12px 10px;[^}]*line-height: 18px;`, body)
	// The hairline under the picture is the card's inset line, as x-card .media draws it, not a border
	// that would take a pixel from the picture.
	require.Regexp(t, `\.pic::after \{[^}]*box-shadow: inset 0 -1px 0 var\(--line\);`, body)
	require.NotRegexp(t, `\.pic \{[^}]*border-bottom`, body)
}

// The rest of the page follows the system too: the button's shadow is e1 in each theme, as x-btn
// primary's var(--e1) is; the line under Asked is x-meta; and the address row is exactly its line.
func TestRestrictedPageFollowsTheSystem(t *testing.T) {
	f := askFixture(t, asUser{"V"})
	body := f.get("GET", "ask", "/", nil).Body.String()
	require.Regexp(t, `@media \(prefers-color-scheme: dark\) \{[^@]*\.btn \{ box-shadow: inset 0 1px 0 rgba\(255,255,255,\.12\), 0 1px 2px rgba\(0,0,0,\.3\); \}`, body)
	require.Regexp(t, `\.note \{[^}]*font-size: 12px;[^}]*line-height: 16px;`, body)
	require.Regexp(t, `\.addr \{[^}]*display: block;`, body)
}
