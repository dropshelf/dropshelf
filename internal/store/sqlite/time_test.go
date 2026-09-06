package sqlite

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTimeEncodingIsFixedWidthUTC(t *testing.T) {
	in := time.Date(2026, 9, 5, 12, 30, 45, 123_000_000, time.FixedZone("CEST", 2*3600))
	s := enc(in)
	require.Equal(t, "2026-09-05T10:30:45.123Z", s)
	require.Len(t, s, 24)
	out, err := dec(s)
	require.NoError(t, err)
	require.True(t, out.Equal(in))
	require.Nil(t, encPtr(nil))
}

func TestTimeEncodingSortsLexically(t *testing.T) {
	a := enc(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	b := enc(time.Date(2026, 1, 1, 0, 0, 0, 1_000_000, time.UTC))
	c := enc(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	require.Less(t, a, b)
	require.Less(t, b, c)
}
