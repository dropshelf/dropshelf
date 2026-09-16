package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/retention"
)

func TestInstanceFromConfig(t *testing.T) {
	c := config.Default()
	c.Server.BaseDomain = "drop.example.com"
	c.Auth.Provider = "none"
	c.Retention.Presets = []config.Duration{config.Duration(24 * time.Hour), config.Duration(30 * 24 * time.Hour)}
	got := InstanceFromConfig(c, "1.2.3")
	require.Equal(t, "1.2.3", got.Version)
	require.Equal(t, "none", got.AuthProvider)
	require.Equal(t, "drop.example.com", got.BaseDomain)
	require.Equal(t, RetentionRulesRepr{Default: "7d", Presets: []string{"1d", "30d"}, MaxCustom: "365d", AllowPinned: true}, got.Retention)
	require.Equal(t, LimitsRepr{MaxZipBytes: 100 << 20, MaxFiles: 5000, MaxFileBytes: 25 << 20, MaxTotalBytes: 500 << 20, MaxSitesPerUser: 100}, got.Limits)
	require.Equal(t, TokenRulesRepr{DefaultTTL: "90d", MaxTTL: "365d"}, got.Tokens)
	require.Equal(t, DeployRulesRepr{KeepHistory: 5}, got.Deploy)
	require.Equal(t, SocialRulesRepr{MaxCommentBytes: 4096}, got.Social)
}

// The dashboard says how many versions a site keeps, and the reaper reads the same field off the
// same Config. So the answer has to be this instance's configured count rather than the default,
// including the 0 that means no history at all.
func TestInstanceReportsTheConfiguredKeepHistory(t *testing.T) {
	c := config.Default()
	c.Deploy.KeepHistory = 3
	require.Equal(t, 3, InstanceFromConfig(c, "1.2.3").Deploy.KeepHistory)
	c.Deploy.KeepHistory = 0
	require.Equal(t, 0, InstanceFromConfig(c, "1.2.3").Deploy.KeepHistory,
		"an instance that keeps nothing says so rather than falling back to the default")
}

// The endpoint is worth having only if what it reports is what the server enforces, rather than a
// second copy of the rules that can drift from them. Both are read from one Config, and this pins
// the consequence: every retention the dashboard offers is one retention.Rules accepts, the maximum
// it bounds a custom field with is really the maximum, the default it preselects is what an omitted
// retention resolves to, and the token lifetimes it renders parse back through the same type
// createToken reads expiresIn with.
func TestInstanceReportsWhatTheServerEnforces(t *testing.T) {
	c := config.Default()
	c.Retention.Default = config.Duration(2 * 24 * time.Hour)
	c.Retention.MaxCustom = config.Duration(30 * 24 * time.Hour)
	c.Retention.Presets = []config.Duration{config.Duration(24 * time.Hour), config.Duration(30 * 24 * time.Hour)}
	c.Tokens.DefaultTTL = config.Duration(12 * time.Hour)
	got := InstanceFromConfig(c, "1.2.3")
	rules := retention.RulesFrom(c.Retention)

	offers := append([]string{}, got.Retention.Presets...)
	for _, offered := range append(offers, got.Retention.MaxCustom) {
		policy, err := rules.Parse(offered)
		require.NoError(t, err, "the endpoint offers %s but the rules refuse it", offered)
		require.Equal(t, offered, policy.String())
	}
	_, err := rules.Parse("31d")
	require.ErrorIs(t, err, retention.ErrInvalid, "maxCustom is the largest the rules take, not a suggestion")
	def, err := rules.Parse("")
	require.NoError(t, err)
	require.Equal(t, got.Retention.Default, def.String())
	pinned, err := rules.Parse("pinned")
	require.NoError(t, err)
	require.Nil(t, pinned.Days)
	require.True(t, got.Retention.AllowPinned, "the option is offered exactly when the rules allow it")

	// The other half of "exactly when": on an instance that forbids pinned retention the endpoint must
	// not offer it, and the rules must refuse it if something asks anyway. One test for both, because
	// the point of the endpoint is that the two cannot disagree.
	noPinned := *c
	noPinned.Retention.AllowPinned = false
	require.False(t, InstanceFromConfig(&noPinned, "1.2.3").Retention.AllowPinned,
		"the option is not offered when the rules refuse it")
	_, err = retention.RulesFrom(noPinned.Retention).Parse("pinned")
	require.ErrorIs(t, err, retention.ErrInvalid, "and the rules refuse it when it is not offered")

	// A lifetime renders in the configuration's own vocabulary, whole days as Nd and anything finer in
	// Go's format, and both are read back by the type createToken parses expiresIn with.
	require.Equal(t, "365d", got.Tokens.MaxTTL)
	require.Equal(t, "12h0m0s", got.Tokens.DefaultTTL)
	for rendered, want := range map[string]config.Duration{
		got.Tokens.DefaultTTL: c.Tokens.DefaultTTL,
		got.Tokens.MaxTTL:     c.Tokens.MaxTTL,
	} {
		var back config.Duration
		require.NoError(t, back.UnmarshalText([]byte(rendered)), "createToken would refuse the lifetime the form shows")
		require.Equal(t, want, back, "and it reads back as the lifetime configured")
	}
}

func TestInstanceRoute(t *testing.T) {
	f := newFixture(t)
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/instance", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "test", out["authProvider"])
	ret := out["retention"].(map[string]any)
	require.Equal(t, "7d", ret["default"])
	require.Equal(t, []any{"1d", "7d"}, ret["presets"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/instance", user: "nobody"})
	require.Equal(t, 401, rr.Code, "authenticated like the rest of the API")
}

// The comment cap the endpoint reports has to be this instance's, because addComment enforces the
// same field of the same Config: a dashboard told 4096 by an instance that refuses everything over
// 500 would let a person write a comment the server then rejects.
func TestInstanceReportsTheConfiguredCommentCap(t *testing.T) {
	c := config.Default()
	c.Social.MaxCommentBytes = 500
	require.Equal(t, 500, InstanceFromConfig(c, "1.2.3").Social.MaxCommentBytes)
}
