package httpkind

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func pat(t *testing.T, s string) Pattern {
	t.Helper()
	p, err := ParsePattern(s)
	require.NoError(t, err, s)
	return p
}

func callPath(t *testing.T, s string) CallPath {
	t.Helper()
	c, err := ParseCallPath(s)
	require.NoError(t, err, s)
	return c
}

func TestParsePattern(t *testing.T) {
	for _, ok := range []string{"/", "/a", "/a/*/b", "/a/**", "/**", "/a/", "/rest/api/3/search", "/a.b/c-d_e~f", "/a/%20b", "/users/@me", "/a:b"} {
		p, err := ParsePattern(ok)
		require.NoError(t, err, ok)
		require.Equal(t, ok, p.String(), "a pattern is kept as written")
	}
	for _, bad := range []string{"", "a", "a/b", "/a//b", "//a", "/a/./b", "/a/../b", "/..", "/a/**/b", "/**/a", "/a/v*", "/a/*b", "/a/***", "/a?x=1", "/a#x",
		"/a/%2e%2e", "/a/%2E", "/a/%2F", "/a/%2fb", "/a/%5c", "/a/%5C", "/a b", "/a\\b", "/a/%zz", "/a/%2", "/a/{{id}}", "/a\n", "/a/\x00"} {
		_, err := ParsePattern(bad)
		require.Error(t, err, "%q is not a pattern", bad)
	}
	require.Equal(t, 2, pat(t, "/p/*/issues").Literals())
	require.Equal(t, 1, pat(t, "/p/**").Literals())
	require.Equal(t, 0, pat(t, "/**").Literals())
	require.Equal(t, 0, pat(t, "/").Literals())
}

func TestParseCallPath(t *testing.T) {
	c := callPath(t, "/projects/{{project}}/issues/{{viewer_id}}")
	require.Equal(t, []string{"project", "viewer_id"}, c.Placeholders())
	require.Equal(t, "/projects/{{project}}/issues/{{viewer_id}}", c.String())
	require.Empty(t, callPath(t, "/").Placeholders())
	for _, bad := range []string{"", "items", "/a//b", "/a/../b", "/a/.", "/a?x=1", "/a#x", "/a/x{{id}}", "/a/{{id}}.json", "/a/{{id}}{{b}}", "/a/{{ID}}", "/a/{{}}",
		"/a/*", "/a/**", "/a/%2e%2e", "/a/%2F", "/a b", "/a\\b"} {
		_, err := ParseCallPath(bad)
		require.Error(t, err, "%q is not a call's path", bad)
	}
}

func TestCovers(t *testing.T) {
	for _, tc := range []struct {
		pattern, call string
		want          bool
	}{
		{"/p/*/issues", "/p/12/issues", true},
		{"/p/*/issues", "/p/{{id}}/issues", true},
		{"/p/*/issues", "/p/12/notes", false},
		{"/p/*/issues", "/p/12", false},
		{"/p/*/issues", "/p/12/issues/3", false},
		{"/p/*/issues", "/p/12/issues/", false},
		{"/p/12/issues", "/p/12/issues", true},
		{"/p/12/issues", "/p/{{id}}/issues", false},
		{"/p/12/issues", "/P/12/issues", false},
		{"/p/**", "/p", true},
		{"/p/**", "/p/", true},
		{"/p/**", "/p/1/2", true},
		{"/p/**", "/p/{{a}}/{{b}}", true},
		{"/p/**", "/q/1", false},
		{"/p/**", "/{{a}}/1", false},
		{"/**", "/", true},
		{"/**", "/anything/{{x}}", true},
		{"/", "/", true},
		{"/", "/a", false},
		{"/a/", "/a", false},
		{"/a", "/a/", false},
		{"/a/", "/a/", true},
		{"/a/*", "/a/", false},
		{"/a/%20b", "/a/%20b", true},
		{"/a/%20b", "/a/ b", false},
	} {
		c, err := ParseCallPath(tc.call)
		if err != nil {
			require.False(t, tc.want, "%s does not parse: %v", tc.call, err)
			continue
		}
		require.Equal(t, tc.want, pat(t, tc.pattern).Covers(c), "%s covers %s", tc.pattern, tc.call)
	}
}

// A path two systems could read differently is refused, whichever of them is the upstream: a
// server that drops ;parameters before it normalises, a proxy that decodes once more, a decoder
// that takes an overlong form, one that trims spaces.
func TestPathsThatCouldBeReadTwoWaysAreRefused(t *testing.T) {
	for _, seg := range []string{"..;", "..;x=1", ".;", "a;b", "%3b", "..%3B", "%252e%252e", "%25252e%25252e", "%252f", "%255c", "%c0%ae%c0%ae", "%c0%af",
		"..%00", "%00", "..%20", "%20..", "%20", "%0d%0a", "%09", "%7f", "%ef%bc%8e%ef%bc%8e", "%e2%80%a5", "%ef%bc%8f", "%ff"} {
		_, err := ParsePattern("/a/" + seg + "/admin")
		require.Error(t, err, "pattern segment %q", seg)
		_, err = ParseCallPath("/a/" + seg + "/admin")
		require.Error(t, err, "call segment %q", seg)
	}
	for _, ok := range []string{"/a/%20b", "/a/b%20c", "/a/caf%C3%A9", "/a/50%25", "/a/x.y", "/a/..b", "/a/b..", "/a/..."} {
		_, err := ParseCallPath(ok)
		require.NoError(t, err, ok)
	}
}
