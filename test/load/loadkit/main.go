// Command loadkit is the Go half of the data-path load run (make load-data): it fills the load
// stack with members and drops, holds event streams open while documents are written, records what
// the server and its database did during a run, and puts the result on one page. test/load/data.js
// is the other half, the request and response traffic, which k6 generates.
//
// It lives in the repository's module so that it can use the store and the cookie codec as the
// server does: a seeder written against the schema would break silently when a column changed, and
// this one stops compiling instead.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "seed":
		err = runSeed(os.Args[2:])
	case "streams":
		err = runStreams(os.Args[2:])
	case "capture":
		err = runCapture(os.Args[2:])
	case "summary":
		err = runSummary(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "loadkit:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: loadkit seed|streams|capture|summary [flags]")
	os.Exit(2)
}
