package serve

import (
	"path"
	"strings"

	"github.com/dropshelf/dropshelf/internal/deploy"
)

// Resolution is the outcome of matching a URL against a manifest.
type Resolution struct {
	Path      string
	Entry     deploy.FileEntry
	Redirect  string
	Custom404 bool
}

// reservedName is deploy.ReservedPrefix without its trailing slash. deploy refuses an upload that
// occupies that exact name, because it is the directory the manifest itself lives in, so serving
// refuses it too. The pair of checks in servable is the serve-side mirror of the upload-side rule.
var reservedName = strings.TrimSuffix(deploy.ReservedPrefix, "/")

// servable reports whether a manifest path may be handed to a visitor. Only the reserved directory
// at the deploy root and its contents are refused, exactly the set deploy rejects at upload, so
// every path a deploy can legally hold stays reachable, including "_dropshelf.html" and a nested
// "assets/_dropshelf/x".
func servable(p string) bool {
	return p != reservedName && !strings.HasPrefix(p, deploy.ReservedPrefix)
}

// Resolve implements spec section 9.2 step 4. urlPath is the decoded path, rawPath the encoded one
// (may be ""). The manifest is the only authority: a path it does not list does not exist, whatever
// the object store happens to hold.
func Resolve(m *deploy.Manifest, urlPath, rawPath string) Resolution {
	// An encoded slash means the visitor is trying to say something about path structure that
	// decoding would erase, so the request is answered as a miss rather than guessed at.
	if strings.Contains(strings.ToLower(rawPath), "%2f") {
		return notFound(m)
	}
	// Cleaning against a leading "/" collapses ".", "..", and duplicate slashes, and any walk above
	// the root stops at the root, so p is always a relative path that cannot climb out of the deploy
	// prefix. Clean also drops a trailing slash, which is the one thing the branch below still needs
	// from the request, hence the separate test on urlPath. A path that cleans to the site root, "/",
	// "", "/." or "/a/..", takes the index branch as well.
	p := strings.TrimPrefix(path.Clean("/"+urlPath), "/")
	trailing := p == "" || strings.HasSuffix(urlPath, "/")

	// Every lookup goes through try, so no branch can reach a path serving refuses.
	try := func(cand string) (Resolution, bool) {
		if !servable(cand) {
			return Resolution{}, false
		}
		if e, ok := m.Lookup(cand); ok {
			return Resolution{Path: cand, Entry: e}, true
		}
		return Resolution{}, false
	}
	if trailing {
		cand := "index.html"
		if p != "" {
			cand = p + "/index.html"
		}
		if r, ok := try(cand); ok {
			return r
		}
		return notFound(m)
	}
	if r, ok := try(p); ok {
		return r
	}
	if r, ok := try(p + ".html"); ok {
		return r
	}
	if _, ok := try(p + "/index.html"); ok {
		return Resolution{Redirect: "/" + p + "/"}
	}
	return notFound(m)
}

func notFound(m *deploy.Manifest) Resolution {
	if e, ok := m.Lookup("404.html"); ok {
		return Resolution{Path: "404.html", Entry: e, Custom404: true}
	}
	return Resolution{}
}
