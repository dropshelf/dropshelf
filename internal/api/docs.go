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

	mux := http.NewServeMux()
	serve := func(path, contentType string, body []byte) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "public, max-age=300")
			_, _ = w.Write(body)
		})
	}
	serve("/docs", "text/html; charset=utf-8", scalar)
	serve("/docs/agents.md", "text/markdown; charset=utf-8", agents)
	serve("/openapi.json", "application/json", spec)
	serve("/llms.txt", "text/plain; charset=utf-8", llms)
	return SecurityHeaders(mux), nil
}
