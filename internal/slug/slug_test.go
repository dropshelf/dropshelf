package slug

import (
	"crypto/rand"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidate(t *testing.T) {
	for _, ok := range []string{"a", "a1", "brave-otter-42", "x-y", "abc123"} {
		require.NoError(t, Validate(ok), ok)
	}
	for _, bad := range []string{"", "-a", "a-", "A", "a_b", "a--b", "a.b", "_x", "xn--foo",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		require.ErrorIs(t, Validate(bad), ErrInvalid, bad)
	}
}

func TestCheckerReserved(t *testing.T) {
	c := NewChecker([]string{"www", "Login"})
	require.ErrorIs(t, c.Check("www"), ErrReserved)
	require.ErrorIs(t, c.Check("login"), ErrReserved, "reserved list is case-insensitive")
	require.ErrorIs(t, c.Check("-bad"), ErrInvalid)
	require.NoError(t, c.Check("fine"))
	require.Equal(t, "reserved", c.Reason("www"))
	require.Equal(t, "invalid", c.Reason("-bad"))
	require.Equal(t, "", c.Reason("fine"))
}

func TestGenerateShape(t *testing.T) {
	shape := regexp.MustCompile(`^[a-z]+-[a-z]+-\d{2}$`)
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		s := Generate(rand.Reader)
		require.Regexp(t, shape, s)
		require.NoError(t, Validate(s))
		seen[s] = true
	}
	require.Greater(t, len(seen), 150, "generator should not repeat often")
}
