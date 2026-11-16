// Command chartgen prints the checked-in reference of the Helm chart, api/chart.json: every documented
// value with its type, default and description, and every example values file. With -schema it also
// writes the chart's values.schema.json, from the same comments. See package chartdoc for how
// values.yaml is documented.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/dropshelf/dropshelf/internal/chartdoc"
)

func main() {
	chart := flag.String("chart", "charts/dropshelf", "the chart directory")
	schemaPath := flag.String("schema", "", "also write the values schema to this file")
	flag.Parse()

	doc, schema, err := chartdoc.Load(*chart)
	if err != nil {
		fail(err)
	}
	if *schemaPath != "" {
		b, err := chartdoc.JSON(schema)
		if err != nil {
			fail(err)
		}
		if err := os.WriteFile(*schemaPath, b, 0o644); err != nil {
			fail(err)
		}
	}
	b, err := chartdoc.JSON(doc)
	if err != nil {
		fail(err)
	}
	// make chart-docs redirects stdout into api/chart.json, so a write that fails must not exit zero.
	if _, err := os.Stdout.Write(b); err != nil {
		fail(err)
	}
}

func fail(err error) {
	_, _ = fmt.Fprintln(os.Stderr, "chartgen:", err)
	os.Exit(1)
}
