package obs

import (
	"runtime/debug"
	"strconv"
	"strings"
)

// memLimitFraction leaves the rest of the container to the page cache, goroutine stacks and the
// runtime's own overhead. Spec 15 sizes the caches against 40 percent of the container.
const memLimitFraction = 0.8

// cgroupV1NoLimit is the floor above which a cgroup value means "no limit". cgroup v1 reports that as
// a number near the address-space maximum rather than a word, and no real container is given a
// gibibyte-scale limit anywhere near it.
const cgroupV1NoLimit = int64(1) << 60

// ApplyMemoryLimit sets the Go soft memory limit from the container's cgroup when GOMEMLIMIT is not
// set. The runtime honours GOMEMLIMIT on its own, so an operator's explicit value is never
// overridden. It returns the limit applied in bytes and where it came from: "env" (left to the
// runtime), "cgroup-v2", "cgroup-v1", or "none" (no limit found, nothing applied).
func ApplyMemoryLimit(lookupEnv func(string) (string, bool), readFile func(string) ([]byte, error)) (int64, string) {
	if v, ok := lookupEnv("GOMEMLIMIT"); ok && v != "" {
		return 0, "env"
	}
	if limit, ok := readLimit(readFile, "/sys/fs/cgroup/memory.max"); ok {
		return applyMemLimit(limit), "cgroup-v2"
	}
	if limit, ok := readLimit(readFile, "/sys/fs/cgroup/memory/memory.limit_in_bytes"); ok {
		return applyMemLimit(limit), "cgroup-v1"
	}
	return 0, "none"
}

// readLimit reads one cgroup limit file. Anything that is not a usable byte count, a missing file on
// a host with no cgroups, an unlimited cgroup, or a value that is really a sentinel, is reported as
// no limit rather than as an error: there is nothing for the caller to do about it either way.
func readLimit(readFile func(string) ([]byte, error), path string) (int64, bool) {
	b, err := readFile(path)
	if err != nil {
		return 0, false
	}
	s := strings.TrimSpace(string(b))
	if s == "" || s == "max" {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 || n >= cgroupV1NoLimit {
		return 0, false
	}
	return n, true
}

func applyMemLimit(limit int64) int64 {
	n := int64(float64(limit) * memLimitFraction)
	debug.SetMemoryLimit(n)
	return n
}
