// Command openapigen prints the checked-in API document, api/openapi.yaml. It builds the document
// from package api alone, so what it prints does not depend on what a binary links in; the served
// document is the running binary's own.
package main

import (
	"fmt"
	"os"

	"github.com/dropshelf/dropshelf/internal/api"
)

func main() {
	// The server URL is a placeholder: the served /openapi.json substitutes the instance's own.
	b, err := api.OpenAPIYAML("https://drop.example.com")
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// make openapi redirects stdout into api/openapi.yaml, so a write that fails must not exit zero.
	if _, err := os.Stdout.Write(b); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
