// Command releasesign makes the release signing keys and signs and verifies a release's SHA256SUMS
// (package release says why). make release-key runs -generate once; make cli-dist runs -sign when
// DROPSHELF_RELEASE_SIGNING_KEY holds a key; the release workflow runs -verify against the keys
// compiled into the CLI, so a secret that does not match them fails the release rather than every
// upgrade after it.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dropshelf/dropshelf/internal/release"
)

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("releasesign", flag.ContinueOnError)
	fs.SetOutput(stderr)
	generate := fs.Bool("generate", false, "make a key pair and print it")
	sign := fs.String("sign", "", "write FILE.sig, signed with every key in DROPSHELF_RELEASE_SIGNING_KEY")
	verify := fs.String("verify", "", "check FILE.sig against the keys compiled into the CLI")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	var err error
	switch {
	case *generate:
		err = generateKey(stdout, stderr)
	case *sign != "":
		err = signFile(*sign, getenv("DROPSHELF_RELEASE_SIGNING_KEY"))
	case *verify != "":
		err = verifyFile(*verify)
	default:
		fs.Usage()
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "releasesign:", err)
		return 1
	}
	return 0
}

func generateKey(stdout, stderr io.Writer) error {
	pub, seed, err := release.GenerateKey()
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "public key:  %s\nprivate key: %s\n", pub, seed)
	_, _ = fmt.Fprintln(stderr, "Add the public key to release.TrustedKeys in internal/release/release.go. Store the private"+
		" key as the repository secret DROPSHELF_RELEASE_SIGNING_KEY, or offline if it is the spare, and nowhere else.")
	return nil
}

func signFile(path, keys string) error {
	if strings.TrimSpace(keys) == "" {
		return errors.New("DROPSHELF_RELEASE_SIGNING_KEY holds no key")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var sig []byte
	for _, k := range strings.FieldsFunc(keys, func(r rune) bool { return r == ',' || r == '\n' || r == ' ' }) {
		priv, err := release.ParsePrivateKey(k)
		if err != nil {
			return err
		}
		sig = append(sig, release.Sign(data, priv)...)
	}
	return os.WriteFile(path+".sig", sig, 0o644)
}

func verifyFile(path string) error {
	if len(release.TrustedKeys) == 0 {
		return errors.New("the CLI trusts no key: add the public keys to release.TrustedKeys")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(path + ".sig")
	if err != nil {
		return err
	}
	return release.Verify(data, sig, release.TrustedKeys)
}
