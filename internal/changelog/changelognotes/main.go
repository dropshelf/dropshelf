// Command changelognotes checks the release files in docs/changelog/ and prints one release's notes,
// the text of its GitHub release. The release workflow runs it for the tag it is building, and
// make release-notes runs it for a person who wants to read the notes before tagging.
//
//	go run ./internal/changelog/changelognotes -version v0.2.0
//
// Without -version it only checks the files.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dropshelf/dropshelf/internal/changelog"
)

func main() {
	dir := flag.String("dir", "docs/changelog", "the directory of release files")
	docs := flag.String("docs", "docs", "the documentation tree an href leads into")
	tag := flag.String("version", "", "print the notes of this release, such as v0.2.0")
	flag.Parse()

	releases, err := changelog.Load(*dir, *docs)
	if err != nil {
		fail(err)
	}
	if *tag == "" {
		fmt.Fprintf(os.Stderr, "changelognotes: %d release files in %s are sound\n", len(releases), *dir)
		return
	}
	r, first, ok := changelog.Find(releases, *tag)
	if !ok {
		fail(fmt.Errorf("%s has no changelog entry: write %s before tagging it",
			*tag, filepath.Join(*dir, trimV(*tag)+".json")))
	}
	if newest := releases[0]; newest.Tag() != r.Tag() {
		// A patch to an older line is a release too, so this is said and not refused.
		fmt.Fprintf(os.Stderr, "changelognotes: %s is not the newest entry, which is %s\n", r.Tag(), newest.Tag())
	}
	fmt.Print(changelog.Notes(r, first))
}

func trimV(tag string) string {
	if len(tag) > 0 && tag[0] == 'v' {
		return tag[1:]
	}
	return tag
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "changelognotes:", err)
	os.Exit(1)
}
