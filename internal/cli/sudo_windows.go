//go:build windows

package cli

// homeOwnedByOther is false on Windows, which has no root user to run the CLI as.
func homeOwnedByOther(string) bool { return false }
