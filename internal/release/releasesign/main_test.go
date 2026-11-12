package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/release"
)

func TestGenerateSignAndVerify(t *testing.T) {
	var out, errOut bytes.Buffer
	require.Equal(t, 0, run([]string{"-generate"}, func(string) string { return "" }, &out, &errOut))
	var pub, priv string
	for _, l := range strings.Split(out.String(), "\n") {
		if v, ok := strings.CutPrefix(l, "public key:  "); ok {
			pub = v
		}
		if v, ok := strings.CutPrefix(l, "private key: "); ok {
			priv = v
		}
	}
	require.NotEmpty(t, pub)
	require.NotEmpty(t, priv)

	dir := t.TempDir()
	sums := filepath.Join(dir, "SHA256SUMS")
	require.NoError(t, os.WriteFile(sums, []byte("abc  dropshelf_v1_linux_amd64.tar.gz\n"), 0o644))
	env := func(k string) string {
		if k == "DROPSHELF_RELEASE_SIGNING_KEY" {
			return priv
		}
		return ""
	}
	out.Reset()
	require.Equal(t, 0, run([]string{"-sign", sums}, env, &out, &errOut), errOut.String())
	sig, err := os.ReadFile(sums + ".sig")
	require.NoError(t, err)

	trusted := release.TrustedKeys
	t.Cleanup(func() { release.TrustedKeys = trusted })
	release.TrustedKeys = []string{pub}
	require.Equal(t, 0, run([]string{"-verify", sums}, env, &out, &errOut), errOut.String())
	release.TrustedKeys = nil
	errOut.Reset()
	require.Equal(t, 1, run([]string{"-verify", sums}, env, &out, &errOut))
	require.Contains(t, errOut.String(), "no key")
	require.NotEmpty(t, sig)
}

func TestSignWithoutAKeyFails(t *testing.T) {
	var out, errOut bytes.Buffer
	sums := filepath.Join(t.TempDir(), "SHA256SUMS")
	require.NoError(t, os.WriteFile(sums, []byte("x\n"), 0o644))
	require.Equal(t, 1, run([]string{"-sign", sums}, func(string) string { return "" }, &out, &errOut))
	require.Contains(t, errOut.String(), "DROPSHELF_RELEASE_SIGNING_KEY")
}

func TestIndexReadsTagsFromStdin(t *testing.T) {
	var out, errOut bytes.Buffer
	stdin = strings.NewReader("v1.2.0\nv1.3.0-rc.1\nv1.1.0\n")
	t.Cleanup(func() { stdin = os.Stdin })
	require.Equal(t, 0, run([]string{"-index", "v1.3.0"}, func(string) string { return "" }, &out, &errOut), errOut.String())
	require.Equal(t, "v1.1.0\nv1.2.0\nv1.3.0\n", out.String())
}
