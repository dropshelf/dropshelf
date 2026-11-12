package naming

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOffendersFindsSiteInAnyCase(t *testing.T) {
	got := Offenders([]string{"listDrops", "listSites", "SiteDB", "/api/v1/sites", "upload_site", "SameSite", "maxDropsPerUser"})
	require.Equal(t, []string{"/api/v1/sites", "SiteDB", "listSites", "upload_site"}, got)
}

func TestOffendersLeavesCookieAndWebWordsAlone(t *testing.T) {
	got := Offenders([]string{"sameSite", "samesite", "same-site", "cross-site", "website", "SameSiteSite"})
	require.Equal(t, []string{"SameSiteSite"}, got, "only a site that is not part of one of those words is an offender")
}

func TestPropertyNamesWalksEveryDepth(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"oneOf": []any{
			map[string]any{"properties": map[string]any{"drop": map[string]any{"properties": map[string]any{"siteUrl": map[string]any{}}}}},
			map[string]any{"properties": map[string]any{"items": map[string]any{"type": "array", "items": map[string]any{"properties": map[string]any{"site": map[string]any{}}}}}},
		},
		"additionalProperties": map[string]any{"properties": map[string]any{"extra": map[string]any{}}},
	}
	require.ElementsMatch(t, []string{"drop", "siteUrl", "items", "site", "extra"}, PropertyNames(schema))
}

func TestNoPerTypeNameIsAllowed(t *testing.T) {
	require.Empty(t, Allowed)
}
