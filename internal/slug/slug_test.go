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

// The word lists are the whole namespace the generator draws from, and any pair of them is shown
// to a user as a hostname, so both stay at 200 unique lowercase words.
func TestWordLists(t *testing.T) {
	word := regexp.MustCompile(`^[a-z]+$`)
	for name, list := range map[string][]string{"adjectives": adjectives, "nouns": nouns} {
		require.Len(t, list, 200, name)
		seen := map[string]bool{}
		for _, w := range list {
			require.Regexp(t, word, w, name)
			require.False(t, seen[w], "%s: %q appears twice", name, w)
			seen[w] = true
		}
	}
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
