package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRunVersion(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"version"}, &out, &errb)
	require.Equal(t, 0, code)
	require.Contains(t, out.String(), "dropshelf dev")
}

func TestRunUnknownCommand(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"bogus"}, &out, &errb)
	require.Equal(t, 2, code)
	require.Contains(t, errb.String(), "unknown command")
}
