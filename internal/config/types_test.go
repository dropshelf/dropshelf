package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBytesUnmarshal(t *testing.T) {
	cases := map[string]int64{
		"1024":         1024,
		"1KB":          1024,
		"100MB":        100 << 20,
		"5MiB":         5 << 20,
		"2GB":          2 << 30,
		"512 kb":       512 << 10,
		"8589934591GB": 8589934591 << 30, // the largest GB value that fits in an int64
	}
	for in, want := range cases {
		var b Bytes
		require.NoError(t, b.UnmarshalText([]byte(in)), in)
		require.Equal(t, want, int64(b), in)
	}
	for _, bad := range []string{"", "abc", "-1MB", "1.5MB", "1TB", "8589934592GB", "9999999999GB"} {
		var b Bytes
		require.Error(t, b.UnmarshalText([]byte(bad)), bad)
	}
	require.Equal(t, "100MB", Bytes(100<<20).String())
	require.Equal(t, "1536", Bytes(1536).String())
}

func TestDurationUnmarshal(t *testing.T) {
	cases := map[string]time.Duration{
		"30s":     30 * time.Second,
		"24h":     24 * time.Hour,
		"7d":      7 * 24 * time.Hour,
		"90d":     90 * 24 * time.Hour,
		"106751d": 106751 * 24 * time.Hour, // the largest day count that fits in an int64
	}
	for in, want := range cases {
		var d Duration
		require.NoError(t, d.UnmarshalText([]byte(in)), in)
		require.Equal(t, want, d.D(), in)
	}
	for _, bad := range []string{"", "7", "1w", "-5m", "106752d", "999999d"} {
		var d Duration
		require.Error(t, d.UnmarshalText([]byte(bad)), bad)
	}
	require.Equal(t, "7d", Duration(7*24*time.Hour).String())
	require.Equal(t, "36h0m0s", Duration(36*time.Hour).String())
}
