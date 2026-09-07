package obs

import (
	"errors"
	"os"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyMemoryLimit(t *testing.T) {
	prev := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
	noEnv := func(string) (string, bool) { return "", false }
	files := func(m map[string]string) func(string) ([]byte, error) {
		return func(p string) ([]byte, error) {
			if v, ok := m[p]; ok {
				return []byte(v), nil
			}
			return nil, os.ErrNotExist
		}
	}

	n, src := ApplyMemoryLimit(func(k string) (string, bool) { return "256MiB", k == "GOMEMLIMIT" }, files(nil))
	require.Equal(t, "env", src)
	require.Equal(t, int64(0), n, "the runtime already applied it")

	// The expected byte counts are written out rather than as int64(536870912*0.8): Go rejects a
	// constant conversion that truncates, and a literal pins the number the runtime is handed
	// instead of restating the formula under test.
	n, src = ApplyMemoryLimit(noEnv, files(map[string]string{"/sys/fs/cgroup/memory.max": "536870912\n"}))
	require.Equal(t, "cgroup-v2", src)
	require.Equal(t, int64(429496729), n, "80 percent of a 512 MiB container")
	require.Equal(t, n, debug.SetMemoryLimit(-1))

	n, src = ApplyMemoryLimit(noEnv, files(map[string]string{"/sys/fs/cgroup/memory.max": "max\n"}))
	require.Equal(t, "none", src)
	require.Equal(t, int64(0), n, "an unlimited cgroup applies nothing")

	n, src = ApplyMemoryLimit(noEnv, files(map[string]string{"/sys/fs/cgroup/memory/memory.limit_in_bytes": "1073741824\n"}))
	require.Equal(t, "cgroup-v1", src)
	require.Equal(t, int64(858993459), n, "80 percent of a 1 GiB container")

	_, src = ApplyMemoryLimit(noEnv, files(map[string]string{"/sys/fs/cgroup/memory/memory.limit_in_bytes": "9223372036854771712\n"}))
	require.Equal(t, "none", src, "v1 reports no limit as a huge number")

	_, src = ApplyMemoryLimit(noEnv, func(string) ([]byte, error) { return nil, errors.New("boom") })
	require.Equal(t, "none", src)
}
