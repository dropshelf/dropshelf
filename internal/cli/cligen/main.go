// Command cligen prints the checked-in reference of the dropshelf CLI, api/cli.json: every command
// and subcommand with its call, its flags and their defaults, the flags every command takes, and the
// exit codes. It reads the CLI's own command table and flag sets (cli.Describe), so the reference
// cannot drift from the binary.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"

	"github.com/dropshelf/dropshelf/internal/cli"
)

func main() {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cli.Describe()); err != nil {
		fail(err)
	}
	// make cli-docs redirects stdout into api/cli.json, so a write that fails must not exit zero.
	if _, err := os.Stdout.Write(buf.Bytes()); err != nil {
		fail(err)
	}
}

func fail(err error) {
	_, _ = fmt.Fprintln(os.Stderr, "cligen:", err)
	os.Exit(1)
}
