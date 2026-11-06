// Command mcpgen prints the checked-in MCP description, api/mcp.json: every tool with its schemas,
// annotations and the instance switch it needs, and every resource and resource template. It
// describes the server with every feature switched on (mcpserver.DescribeConfig), so
// the documentation lists every tool.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/dropshelf/dropshelf/internal/mcpserver"
)

func main() {
	d, err := mcpserver.Describe(context.Background(), mcpserver.DescribeConfig())
	if err != nil {
		fail(err)
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		fail(err)
	}
	// make mcp redirects stdout into api/mcp.json, so a write that fails must not exit zero.
	if _, err := os.Stdout.Write(append(b, '\n')); err != nil {
		fail(err)
	}
}

func fail(err error) {
	_, _ = fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
