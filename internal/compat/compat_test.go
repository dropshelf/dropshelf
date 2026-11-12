package compat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseTakesOnlyReleasedVersions(t *testing.T) {
	v, ok := Parse("v1.2.3")
	require.True(t, ok)
	require.Equal(t, Version{1, 2, 3, ""}, v)
	v, ok = Parse("v0.4.0-rc.1")
	require.True(t, ok)
	require.Equal(t, Version{0, 4, 0, "rc.1"}, v)
	for _, s := range []string{"dev", "test", "1.2.3", "v1.2", "v1.2.3-4-gabcdef-dirty+x", "v1.2.3+build", ""} {
		_, ok := Parse(s)
		require.False(t, ok, s)
	}
}

func TestOrderingFollowsSemver(t *testing.T) {
	order := []string{"v0.9.9", "v1.0.0-rc.1", "v1.0.0-rc.2", "v1.0.0", "v1.0.1", "v1.2.0", "v2.0.0"}
	for i := range order {
		for j := range order {
			a, _ := Parse(order[i])
			b, _ := Parse(order[j])
			require.Equal(t, i < j, a.Less(b), "%s < %s", order[i], order[j])
		}
	}
}

func TestCheckSaysHowFarApartTheyAre(t *testing.T) {
	cases := []struct {
		cli, server, min string
		want             Verdict
	}{
		{"v1.2.0", "v1.2.0", "", Match},
		{"v1.2.0", "v1.2.5", "", Match}, // a patch apart says nothing
		{"v1.2.0", "v1.3.0", "", Differ},
		{"v1.4.0", "v1.3.0", "", Differ},
		{"v0.3.0", "v1.3.0", "", Differ},
		{"v1.2.0", "v1.3.0", "v1.3.0", TooOld},
		{"v1.3.0-rc.1", "v1.3.0", "v1.3.0", TooOld},
		{"dev", "v1.3.0", "v1.3.0", Unknown}, // a build no tag made is never refused or nagged
		{"v1.2.0", "dev", "", Unknown},
	}
	for _, c := range cases {
		require.Equal(t, c.want, Check(c.cli, c.server, c.min), "%+v", c)
	}
}

func TestTheMiddlewareNamesTheVersionOnEveryAnswer(t *testing.T) {
	h := Middleware("v1.3.0", "")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/me", nil))
	require.Equal(t, http.StatusUnauthorized, rr.Code)
	require.Equal(t, "v1.3.0", rr.Header().Get(VersionHeader))
	require.Empty(t, rr.Header().Get(MinCLIHeader), "no minimum, no header")
}

func TestTheMiddlewareRefusesACLIBelowTheMinimum(t *testing.T) {
	reached := 0
	h := Middleware("v1.3.0", "v1.3.0")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached++ }))
	for _, c := range []struct {
		ua   string
		want int
	}{
		{"dropshelf-cli/v1.2.9", http.StatusUpgradeRequired},
		{"dropshelf-cli/v1.3.0", http.StatusOK},
		{"dropshelf-cli/dev", http.StatusOK},
		{"Mozilla/5.0", http.StatusOK},
		{"", http.StatusOK},
	} {
		req := httptest.NewRequest("POST", "/api/v1/drops", nil)
		req.Header.Set("User-Agent", c.ua)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		require.Equal(t, c.want, rr.Code, c.ua)
		require.Equal(t, "v1.3.0", rr.Header().Get(MinCLIHeader))
		if c.want == http.StatusUpgradeRequired {
			require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
			var p map[string]any
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &p))
			require.Equal(t, float64(426), p["status"])
			require.Contains(t, p["detail"], "v1.3.0")
			require.Contains(t, p["detail"], "dropshelf upgrade")
			require.Equal(t, "v1.3.0", p["minimumVersion"])
		}
	}
	require.Equal(t, 4, reached, "the refused request reached nothing")
}
