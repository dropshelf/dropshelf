package release

import (
	"crypto/ed25519"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func keypair(t *testing.T) (pub string, priv ed25519.PrivateKey) {
	t.Helper()
	pub, seed, err := GenerateKey()
	require.NoError(t, err)
	priv, err = ParsePrivateKey(seed)
	require.NoError(t, err)
	return pub, priv
}

func TestASignatureVerifiesWithItsKey(t *testing.T) {
	pub, priv := keypair(t)
	sums := []byte("abc  dropshelf_v1.2.0_linux_amd64.tar.gz\n")
	sig := Sign(sums, priv)
	require.NoError(t, Verify(sums, sig, []string{pub}))
}

func TestATamperedFileOrAnotherKeyFails(t *testing.T) {
	pub, priv := keypair(t)
	other, _ := keypair(t)
	sums := []byte("abc  dropshelf_v1.2.0_linux_amd64.tar.gz\n")
	sig := Sign(sums, priv)
	require.ErrorIs(t, Verify([]byte("abd  dropshelf_v1.2.0_linux_amd64.tar.gz\n"), sig, []string{pub}), ErrBadSignature)
	require.ErrorIs(t, Verify(sums, sig, []string{other}), ErrUntrusted)
	require.ErrorIs(t, Verify(sums, sig, nil), ErrUntrusted)
	require.Error(t, Verify(sums, []byte("garbage"), []string{pub}))
}

// A release may carry a signature per key while keys rotate; one trusted signature is enough.
func TestOneTrustedSignatureAmongSeveralIsEnough(t *testing.T) {
	oldPub, oldPriv := keypair(t)
	newPub, newPriv := keypair(t)
	sums := []byte("sums\n")
	sig := append(Sign(sums, oldPriv), Sign(sums, newPriv)...)
	require.Equal(t, 2, strings.Count(string(sig), "\n"))
	require.NoError(t, Verify(sums, sig, []string{oldPub}))
	require.NoError(t, Verify(sums, sig, []string{newPub}))
}

// A signature that names a trusted key but does not verify is a failure, never skipped for another.
func TestABadSignatureFromATrustedKeyFails(t *testing.T) {
	pub, priv := keypair(t)
	sig := Sign([]byte("other\n"), priv)
	require.ErrorIs(t, Verify([]byte("sums\n"), sig, []string{pub}), ErrBadSignature)
}

func TestIndexListsReleasesInOrder(t *testing.T) {
	tags := []string{"v1.10.0", "v1.2.0", "v1.3.0-rc.1", "v1.2.1", "dev", "v1.3.0", "v1.2.1", "v0.9.0-4-gabc"}
	require.Equal(t, []string{"v1.2.0", "v1.2.1", "v1.3.0", "v1.10.0", "v1.11.0"}, Index(tags, "v1.11.0"))
	require.Equal(t, []string{"v1.2.0", "v1.2.1", "v1.3.0", "v1.10.0"}, Index(tags, "v1.4.0-rc.1"), "a pre-release is never listed")
	require.Empty(t, Index(nil, "dev"))
}

func TestParseIndexSkipsWhatIsNotARelease(t *testing.T) {
	require.Equal(t, []string{"v1.2.0", "v1.3.0"}, ParseIndex([]byte("v1.2.0\n\nnonsense\nv1.3.0-rc.1\nv1.3.0\n")))
	// make cli-dist opens RELEASES with a comment, so a pre-release before the first release still
	// uploads a file that is not empty.
	header := "# Every released version of dropshelf, oldest first. dropshelf upgrade reads this list.\n"
	require.Empty(t, ParseIndex([]byte(header)))
	require.Equal(t, []string{"v0.1.0"}, ParseIndex([]byte(header+"v0.1.0\n")))
}
