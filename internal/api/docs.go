package api

import (
	"bytes"
	"embed"
	"net/http"
)

//go:embed docs/agents.md docs/scalar.html docs/llms.txt
var docsFS embed.FS

// The Scalar bundle /docs loads is the one third-party script dropshelf serves, and /docs is on the
// control-plane origin: a browser attaches the session cookie to any same-origin request the page
// makes and sets Origin on it, so the CSRF check passes and a hijacked bundle could mint a token as
// whoever opened the documentation. Three things confine it.
//
// The version is exact. A bare .../npm/@scalar/api-reference URL serves whatever the CDN resolves the
// package to today, so an upstream compromise or a malicious release would reach every reader with no
// change here.
//
// scalarIntegrity is the base64 SHA-384 of the pinned file, which the browser checks before it runs
// the bytes. To bump the version, fetch the new file, verify it against the npm registry's own
// checksum, hash it, and replace both constants:
//
//	V=1.68.0; F=@scalar/api-reference@$V/dist/browser/standalone.js
//	curl -sSL -o s.js "https://cdn.jsdelivr.net/npm/$F"
//	curl -sSL "https://registry.npmjs.org/@scalar/api-reference/$V" | grep -o '"integrity":"[^"]*"'
//	tar -xzOf <(curl -sSL "https://registry.npmjs.org/@scalar/api-reference/-/api-reference-$V.tgz") \
//	  package/dist/browser/standalone.js | cmp - s.js
//	openssl dgst -sha384 -binary s.js | openssl base64 -A
//
// Vendoring the bundle into this embed FS is what would end the CDN dependency altogether, and until
// then /docs does not render on an intranet without egress. This comment used to say the next plan
// does it. That plan has now been written and shipped and did not, which is why the deferral is
// recorded under "Left for v1" in the Plan 3 record rather than pointed at a plan by name: a
// deferral addressed to whoever comes next is one nobody is holding.
const (
	// scalarOrigin is the only origin the docs page may load a script from, and the only one named in
	// docsCSP's script-src.
	scalarOrigin    = "https://cdn.jsdelivr.net"
	scalarScript    = scalarOrigin + "/npm/@scalar/api-reference@1.68.0/dist/browser/standalone.js"
	scalarIntegrity = "sha384-PhSzhE9ihf7z/cKeRSKAeP+oJMMzotyFv0EjvNYgL798a2ODBQVuJLTP4Klle6IB"
)

// docsCSP is served on GET /docs alone, replacing the frame-ancestors-only policy SecurityHeaders
// sets. It starts from default-src 'none' and opens only what the bundle was observed to need: the
// pinned origin for the script, inline styles because Scalar injects its stylesheet as a <style>
// element and styles elements inline, its own font host for the Inter faces the injected stylesheet
// names, data: images for the icons it inlines, and same-origin fetches for /openapi.json and for the
// try-it requests a reader sends against this instance. Everything else is closed, which is what
// makes the confinement worth having: with connect-src at 'self' there is nowhere off-origin for a
// compromised bundle to send a token, and no eval, no worker and no plugin content is admitted at all.
// frame-ancestors is repeated because this header replaces rather than joins the one above.
//
// The page was loaded against this policy to find out what it actually needs. It renders and operates
// fully; the only refusals are two fetches to api.scalar.com, Scalar's own public API registry, which
// this page has no use for. Do not widen connect-src to quiet those two console lines: they are the
// policy doing its job.
const docsCSP = "default-src 'none'; script-src " + scalarOrigin + "; style-src 'unsafe-inline'; " +
	"font-src https://fonts.scalar.com data:; img-src 'self' data:; connect-src 'self'; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// Docs serves the public discovery routes of spec 10.1: GET /docs (Scalar), GET /docs/agents.md,
// GET /openapi.json and GET /llms.txt. None needs a credential; the caller mounts it outside auth.
// The bodies are fixed at construction, so a request costs a header write and a copy.
func Docs(publicBaseURL string) (http.Handler, error) {
	spec, err := OpenAPIJSON(publicBaseURL)
	if err != nil {
		return nil, err
	}
	agents, err := docsFS.ReadFile("docs/agents.md")
	if err != nil {
		return nil, err
	}
	scalar, err := docsFS.ReadFile("docs/scalar.html")
	if err != nil {
		return nil, err
	}
	llms, err := docsFS.ReadFile("docs/llms.txt")
	if err != nil {
		return nil, err
	}
	// llms.txt is the one file that has to name absolute URLs: it is read by crawlers and agents that
	// have only the file, not the request that fetched it.
	llms = bytes.ReplaceAll(llms, []byte("{{baseURL}}"), []byte(publicBaseURL))
	// The pinned URL and its hash are substituted rather than written into the HTML, so the page, the
	// policy it is served with and the bump instructions above have one source of truth.
	scalar = bytes.ReplaceAll(scalar, []byte("{{scalarScript}}"), []byte(scalarScript))
	scalar = bytes.ReplaceAll(scalar, []byte("{{scalarIntegrity}}"), []byte(scalarIntegrity))

	files := map[string]docFile{
		"/docs":           {contentType: "text/html; charset=utf-8", body: scalar, csp: docsCSP},
		"/docs/agents.md": {contentType: "text/markdown; charset=utf-8", body: agents},
		"/openapi.json":   {contentType: "application/json", body: spec},
		"/llms.txt":       {contentType: "text/plain; charset=utf-8", body: llms},
	}
	// The four paths are matched here rather than by a ServeMux because ServeMux answers an unmatched
	// path or method in plain text, and spec section 10 allows no error body but problem+json.
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, ok := files[r.URL.Path]
		if !ok {
			WriteProblem(w, r, http.StatusNotFound, "Not found", "The discovery routes are /docs, /docs/agents.md, /openapi.json and /llms.txt.")
			return
		}
		// GET and HEAD only, which is what the ServeMux patterns used to allow: net/http treats a HEAD
		// as a GET whose body it discards.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", docsAllow)
			WriteProblem(w, r, http.StatusMethodNotAllowed, "Method not allowed", "The discovery routes are read-only.")
			return
		}
		w.Header().Set("Content-Type", f.contentType)
		w.Header().Set("Cache-Control", "public, max-age=300")
		if f.csp != "" {
			w.Header().Set("Content-Security-Policy", f.csp)
		}
		_, _ = w.Write(f.body)
	})
	return SecurityHeaders(h), nil
}

// docsAllow is the Allow header of the discovery routes, and the set the handler admits.
const docsAllow = "GET, HEAD"

// docFile is one discovery response, built once at construction. csp is empty for every file that
// needs no policy beyond the one SecurityHeaders sets, which is all of them but the Scalar page.
type docFile struct {
	contentType string
	body        []byte
	csp         string
}
