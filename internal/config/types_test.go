package config

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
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

// A size and a duration marshal as the file writes them, so the admin Settings screen shows the
// configuration in its own vocabulary, and what they marshal to reads back as the same value.
func TestBytesAndDurationMarshalAsTheyParse(t *testing.T) {
	type pair struct {
		Size Bytes    `json:"size" yaml:"size"`
		Wait Duration `json:"wait" yaml:"wait"`
	}
	for _, in := range []pair{
		{Size: Bytes(100 << 20), Wait: Duration(7 * 24 * time.Hour)},
		{Size: Bytes(1536), Wait: Duration(36 * time.Hour)},
		{Size: 0, Wait: 0},
	} {
		j, err := json.Marshal(in)
		require.NoError(t, err)
		var fromJSON pair
		require.NoError(t, json.Unmarshal(j, &fromJSON), string(j))
		require.Equal(t, in, fromJSON, string(j))

		y, err := yaml.Marshal(in)
		require.NoError(t, err)
		var fromYAML pair
		require.NoError(t, yaml.Unmarshal(y, &fromYAML), string(y))
		require.Equal(t, in, fromYAML, string(y))
	}
	j, err := json.Marshal(pair{Size: Bytes(100 << 20), Wait: Duration(7 * 24 * time.Hour)})
	require.NoError(t, err)
	require.JSONEq(t, `{"size":"100MB","wait":"7d"}`, string(j))
}

// The Settings screen is the redacted configuration marshalled to YAML. It reads like the file: sizes
// and durations in units, and it parses back as the configuration it came from.
func TestRedactedConfigMarshalsToReadableYAML(t *testing.T) {
	c := Default()
	c.Server.BaseDomain, c.Server.PublicBaseURL, c.Auth.Provider, c.Storage.Driver = "drop.example.com", "https://drop.example.com", "none", "fs"
	c.Database.URL = "postgres://dropshelf@localhost/dropshelf"
	out, err := yaml.Marshal(c.Redacted())
	require.NoError(t, err)
	require.Contains(t, string(out), "maxZipBytes: 100MB")
	require.Contains(t, string(out), "leaseTTL: 2m0s")
	// Compared as YAML, because an empty list parses back as an empty slice where the defaults hold nil.
	back, err := Parse(out, noEnv)
	require.NoError(t, err, string(out))
	again, err := yaml.Marshal(back.Redacted())
	require.NoError(t, err)
	require.Equal(t, string(out), string(again))
}
