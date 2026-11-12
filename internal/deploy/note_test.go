package deploy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCheckNote: a version's note is one line of at most 200 characters, trimmed (design 2026-11-11
// section 6.10).
func TestCheckNote(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"", "", true},
		{"  fixed the header  ", "fixed the header", true},
		{strings.Repeat("ø", 200), strings.Repeat("ø", 200), true},
		{strings.Repeat("a", 201), "", false},
		{"a\nb", "", false},
		{"a\rb", "", false},
		{"a\x00b", "", false},
		{"a\xffb", "", false},
		{"a\u2028b", "", false},
		{"a\u2029b", "", false},
		{"a\u0085b", "", false},
		{"a\tb", "", false},
		{"a\vb", "", false},
	}
	for _, c := range cases {
		got, err := CheckNote(c.in)
		if !c.ok {
			var ve *ValidationError
			require.ErrorAs(t, err, &ve, "%q is refused", c.in)
			continue
		}
		require.NoError(t, err, "%q is accepted", c.in)
		require.Equal(t, c.want, got)
	}
}
