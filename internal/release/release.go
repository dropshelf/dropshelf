// Package release signs and verifies a release's SHA256SUMS, so dropshelf upgrade installs only a
// binary the project published. A checksum alone proves a download is intact, not who made it:
// anyone able to change a release could change its checksums too. The signature is Ed25519 over
// SHA256SUMS, in SHA256SUMS.sig, one line per signing key:
//
//	<key id> <base64 signature>
//
// The key id is the first 16 hex digits of the public key's SHA-256. A release carries a line per key
// while keys rotate, and the CLI needs one line from a key it trusts. It uses the standard library
// only, as the CLI does.
package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/dropshelf/dropshelf/internal/compat"
)

// DownloadURL is where releases are published: <base>/download/<tag>/<file>, and
// <base>/latest/download/<file> for the newest. The CLI's upgrade and the instance's start.md both
// read from it, or from a mirror with the same layout.
const DownloadURL = "https://github.com/dropshelf/dropshelf/releases"

var (
	// ErrUntrusted is a signature file with no line from a trusted key.
	ErrUntrusted = errors.New("SHA256SUMS is not signed by a key this CLI trusts")
	// ErrBadSignature is a line from a trusted key that does not verify: the file was changed.
	ErrBadSignature = errors.New("SHA256SUMS does not match its signature")
)

// TrustedKeys are the public keys, base64, whose signatures dropshelf upgrade accepts: the key
// releases are signed with and a second one kept offline, so a lost or exposed key can be replaced
// without stranding the CLIs already installed. Both were made with make release-key; a CLI built
// with none refuses to upgrade itself.
var TrustedKeys = []string{
	"RusjdWea+3AujVK3h5y76UycbdKyCjj/DtG2bR5VtuA=", // the signing key, DROPSHELF_RELEASE_SIGNING_KEY
	"4xCvCW93dmg5OvZ8vZlLMxQgs1bZvQn6gyR13kODwrE=", // the spare, kept offline
}

// GenerateKey makes a key pair: the public key and the private key's seed, both base64.
func GenerateKey() (pub, seed string, err error) {
	p, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(p), base64.StdEncoding.EncodeToString(priv.Seed()), nil
}

// ParsePrivateKey reads a base64 seed, as GenerateKey writes it.
func ParsePrivateKey(seed string) (ed25519.PrivateKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(seed))
	if err != nil || len(b) != ed25519.SeedSize {
		return nil, errors.New("a signing key is the base64 of a 32-byte Ed25519 seed")
	}
	return ed25519.NewKeyFromSeed(b), nil
}

// KeyID names a public key in a signature line.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// Sign is one signature line for data.
func Sign(data []byte, priv ed25519.PrivateKey) []byte {
	pub := priv.Public().(ed25519.PublicKey)
	return fmt.Appendf(nil, "%s %s\n", KeyID(pub), base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data)))
}

// Verify checks that sig holds a line from one of trusted (base64 public keys) that verifies data.
// A line from a trusted key that does not verify fails at once rather than being passed over.
func Verify(data, sig []byte, trusted []string) error {
	keys := map[string]ed25519.PublicKey{}
	for _, t := range trusted {
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(t))
		if err != nil || len(b) != ed25519.PublicKeySize {
			return fmt.Errorf("a trusted key is not a base64 Ed25519 public key: %q", t)
		}
		keys[KeyID(b)] = b
	}
	lines := bytes.Split(bytes.TrimSpace(sig), []byte("\n"))
	for _, l := range lines {
		id, s, ok := strings.Cut(strings.TrimSpace(string(l)), " ")
		if !ok {
			return errors.New("SHA256SUMS.sig is not in the form <key id> <signature>")
		}
		pub, trustedKey := keys[id]
		if !trustedKey {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil || !ed25519.Verify(pub, data, raw) {
			return ErrBadSignature
		}
		return nil
	}
	return ErrUntrusted
}

// Index is the RELEASES file's list: every released version among tags, and current when it is one,
// once each, oldest first. A pre-release is never listed, so nothing installs one unless named. Each
// release attaches the list as it stood when it was made, covered by SHA256SUMS and its signature,
// and the CLI reads the newest release's copy to find the newest patch of a line.
func Index(tags []string, current string) []string {
	seen := map[string]compat.Version{}
	for _, t := range append(append([]string{}, tags...), current) {
		if v, ok := compat.Parse(strings.TrimSpace(t)); ok && v.Pre == "" {
			seen[strings.TrimSpace(t)] = v
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return seen[out[i]].Less(seen[out[j]]) })
	return out
}

// ParseIndex reads a RELEASES file, keeping the lines that are released versions.
func ParseIndex(b []byte) []string {
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := compat.Parse(strings.TrimSpace(l)); ok && v.Pre == "" {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return out
}
