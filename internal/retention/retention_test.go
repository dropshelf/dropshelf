package retention

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func rules() Rules { return Rules{Default: 7, MaxCustom: 365, AllowPinned: true} }

func TestParse(t *testing.T) {
	p, err := rules().Parse("")
	require.NoError(t, err)
	require.Equal(t, 7, *p.Days)

	p, err = rules().Parse("30d")
	require.NoError(t, err)
	require.Equal(t, 30, *p.Days)
	require.Equal(t, "30d", p.String())

	p, err = rules().Parse("pinned")
	require.NoError(t, err)
	require.Nil(t, p.Days)
	require.Equal(t, "pinned", p.String())

	for _, bad := range []string{"0d", "366d", "7", "1w", "PINNED "} {
		_, err := rules().Parse(bad)
		require.ErrorIs(t, err, ErrInvalid, bad)
	}
	r := rules()
	r.AllowPinned = false
	_, err = r.Parse("pinned")
	require.ErrorIs(t, err, ErrInvalid)
}

func TestExpiresAt(t *testing.T) {
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	p, _ := rules().Parse("7d")
	require.Equal(t, now.Add(7*24*time.Hour), *p.ExpiresAt(now))
	pinned, _ := rules().Parse("pinned")
	require.Nil(t, pinned.ExpiresAt(now))
}
