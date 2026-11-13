//go:build !windows

package cli

import (
	"os"
	"syscall"
)

// homeOwnedByOther says the home directory belongs to a user other than root.
func homeOwnedByOther(home string) bool {
	fi, err := os.Stat(home)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid != 0
}
