package api

import (
	"bytes"
	"embed"
	"net/http"
)

//go:embed docs/agents.md docs/scalar.html docs/llms.txt
var docsFS embed.FS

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

	files := map[string]docFile{
		"/docs":           {"text/html; charset=utf-8", scalar},
		"/docs/agents.md": {"text/markdown; charset=utf-8", agents},
		"/openapi.json":   {"application/json", spec},
		"/llms.txt":       {"text/plain; charset=utf-8", llms},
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
		_, _ = w.Write(f.body)
	})
	return SecurityHeaders(h), nil
}

// docsAllow is the Allow header of the discovery routes, and the set the handler admits.
const docsAllow = "GET, HEAD"

// docFile is one discovery response, built once at construction.
type docFile struct {
	contentType string
	body        []byte
}
