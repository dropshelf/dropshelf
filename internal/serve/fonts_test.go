package serve

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// fontURLs are the font files a page's stylesheet asks for.
var fontURLs = regexp.MustCompile(`url\((` + regexp.QuoteMeta(FontsPrefix) + `[^)]+\.woff2)\)`)

// The design system's two faces are served by the drop host itself, before any credential is asked
// for: the sign-in page asks for them too, and they are public files under their own licence.
func TestFontsAreServedWithoutACredential(t *testing.T) {
	f := newFixture(t, denyVisitor{}, 5<<20)
	for _, name := range []string{fontSans, fontMono} {
		rr := f.get("GET", "drop", FontsPrefix+name, nil)
		require.Equal(t, http.StatusOK, rr.Code, name)
		require.Equal(t, "font/woff2", rr.Header().Get("Content-Type"))
		require.Equal(t, "public, max-age=31536000, immutable", rr.Header().Get("Cache-Control"))
		require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
		require.True(t, strings.HasPrefix(rr.Body.String(), "wOF2"), "%s is a woff2 file", name)

		head := f.get("HEAD", "drop", FontsPrefix+name, nil)
		require.Equal(t, http.StatusOK, head.Code)
		require.Empty(t, head.Body.String())
		require.Equal(t, rr.Header().Get("Content-Length"), head.Header().Get("Content-Length"))
	}
	require.Equal(t, http.StatusNotFound, f.get("GET", "drop", FontsPrefix+"nope.woff2", nil).Code)
	require.Equal(t, http.StatusNotFound, f.get("GET", "drop", FontsPrefix+"OFL-instrument-sans.txt", nil).Code, "only the fonts, not what sits beside them")
	post := f.get("POST", "drop", FontsPrefix+fontSans, nil)
	require.Equal(t, http.StatusMethodNotAllowed, post.Code)
	require.Equal(t, "GET, HEAD", post.Header().Get("Allow"))
}

func TestFontRouteHasItsOwnLabel(t *testing.T) {
	r := httptest.NewRequest("GET", "https://ask.drop.example.com"+FontsPrefix+fontSans, nil)
	require.Equal(t, "platform.fonts", RouteLabel(r))
}

// Every page the drop host writes loads the two faces it names, from files the drop host serves.
func TestEveryPageLoadsTheFontsItNames(t *testing.T) {
	f := newFixture(t, denyVisitor{}, 5<<20)
	pages := map[string]func(w http.ResponseWriter){
		"notfound": func(w http.ResponseWriter) {
			RenderNotFound(w, 404, NotFoundData{Slug: "x", Reason: "restricted", CanAsk: true})
		},
		"error":      func(w http.ResponseWriter) { RenderError(w, ErrorData{Status: 503, Title: "Temporarily unavailable"}) },
		"publishing": func(w http.ResponseWriter) { RenderPublishing(w, PublishingData{Slug: "x"}) },
	}
	for name, render := range pages {
		rr := httptest.NewRecorder()
		render(rr)
		body := rr.Body.String()
		require.Regexp(t, `@font-face \{[^}]*font-family: "Instrument Sans";`, body, name)
		require.Regexp(t, `@font-face \{[^}]*font-family: "Geist Mono";`, body, name)
		urls := fontURLs.FindAllStringSubmatch(body, -1)
		require.Len(t, urls, 2, name)
		for _, u := range urls {
			require.Equal(t, http.StatusOK, f.get("GET", "drop", u[1], nil).Code, "%s asks for %s", name, u[1])
		}
	}
}

// Each face ships with the licence it is distributed under.
func TestEachFontCarriesItsLicence(t *testing.T) {
	for _, name := range []string{"OFL-instrument-sans.txt", "OFL-geist-mono.txt"} {
		b, err := fontFiles.ReadFile("fonts/" + name)
		require.NoError(t, err, name)
		require.Contains(t, string(b), "SIL Open Font License, Version 1.1", name)
	}
}
