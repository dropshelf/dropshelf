// Package scripts_test holds the tests for the shell scripts in this directory. There is no Go
// source here, only these tests, which is all go test ./... needs to run them.
package scripts_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// curlStub stands in for curl so this test needs no network, no docker and no stack. It is faithful
// to the two things the wait depends on: it reads -m and, unless STUB_HONOR_M=0 tells it to overrun
// that bound the way a stalled connection can, ends the probe there with curl's own exit 28; and it
// walks a scripted list of answers, one per invocation, so a test can say "one slow failure, then a
// success".
//
// STUB_DIR/steps holds one step per line, "SLEEP CODE BODY", where code 000 means the connection
// failed. STUB_DIR/count is how many probes were made, which is how a test asserts that no probe
// was started after the deadline had passed.
const curlStub = `#!/bin/sh
m=0
out=/dev/null
while [ $# -gt 0 ]; do
	case $1 in
	-m) m=$2; shift 2 ;;
	-o) out=$2; shift 2 ;;
	-w) shift 2 ;;
	*) shift ;;
	esac
done
n=$(cat "$STUB_DIR/count" 2>/dev/null || echo 0)
n=$((n + 1))
printf '%s\n' "$n" >"$STUB_DIR/count"
step=$(sed -n "${n}p" "$STUB_DIR/steps")
[ -n "$step" ] || step=$(tail -1 "$STUB_DIR/steps")
set -- $step
s=$1
code=$2
shift 2
body="$*"
if [ "${STUB_HONOR_M:-1}" = 1 ] && [ "$s" -gt "$m" ]; then
	sleep "$m"
	echo "curl: (28) Operation timed out after ${m}000 milliseconds with 0 bytes received" >&2
	exit 28
fi
sleep "$s"
if [ "$code" = 000 ]; then
	echo "curl: (7) Failed to connect to 127.0.0.1: Connection refused" >&2
	exit 7
fi
printf '%s' "$body" >"$out"
printf '%s' "$code"
`

// dockerStub prints nothing for every call, so compose ps -a -q finds no container id. That sends
// give_up down its "the stack is not up" branch, which is reporting rather than anything this test
// asserts on, and it keeps docker out of the test entirely.
const dockerStub = `#!/bin/sh
exit 0
`

// edit is one textual change to compose-wait.sh.
type edit struct{ old, replacement string }

// staleDeadline restores the shape the script had before the deadline fix: the clock read once,
// before a probe that can take five seconds of its own, and the deadline judged afterwards against
// that stale reading. Each edit asserts that the text it replaces appears exactly once, so an edit
// that no longer applies fails this test rather than quietly testing nothing.
var staleDeadline = []edit{
	// The deadline was not checked before probing, so the loop could start a probe it had no time
	// left for.
	{old: `	if [ "$remaining" -le 0 ]; then
		give_up "$SERVICE did not answer ready within ${TIMEOUT}s"
	fi
`},
	// A probe got its full five seconds however little of the wait was left.
	{old: `	[ "$budget" -le "$remaining" ] || budget=$remaining
`},
	// And the clock was not re-read after the probe, which is what let a late answer pass for a
	// timely one.
	{old: `	# Re-read the clock: the probe above consumed some of the wait.
	now=$(date +%s)
`},
	// A 200 was accepted whenever it arrived, with no deadline between the probe and "ready".
	{
		old: `	if [ "$ready" -eq 1 ]; then
		if [ "$now" -lt "$deadline" ]; then
			say "$SERVICE is ready after ${elapsed}s ($STATUS)"
			exit 0
		fi
		# curl honours its own -m, so reaching here means the answer overran the budget it was
		# given. A readiness that arrives after the deadline is refused rather than reported as
		# ready, because a caller that is told ready acts immediately.
		give_up "$SERVICE answered ready only after ${elapsed}s, past its ${TIMEOUT}s deadline"
	fi
`,
		replacement: `	if [ "$ready" -eq 1 ]; then
		say "$SERVICE is ready after ${elapsed}s ($STATUS)"
		exit 0
	fi
`,
	},
	// The only deadline check was here, at the foot of the loop, against that stale reading.
	{
		old: `	sleep "$INTERVAL"`,
		replacement: `	if [ "$now" -ge "$deadline" ]; then
		give_up "$SERVICE did not answer ready within ${TIMEOUT}s"
	fi
	sleep "$INTERVAL"`,
	},
}

func mutate(t *testing.T, src string, edits []edit) string {
	t.Helper()
	for i, e := range edits {
		if n := strings.Count(src, e.old); n != 1 {
			t.Fatalf("edit %d applies %d times, want exactly 1; the script has changed under this test:\n%s", i, n, e.old)
		}
		src = strings.Replace(src, e.old, e.replacement, 1)
	}
	return src
}

// probeResult is what one run of the script did.
type probeResult struct {
	output string
	code   int
	probes int
}

// runWait runs script against the stubs with the given scripted answers and returns what it did.
func runWait(t *testing.T, script, steps, honorM, timeout string) probeResult {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatalf("bin dir: %v", err)
	}
	for name, body := range map[string]string{"curl": curlStub, "docker": dockerStub} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatalf("writing %s stub: %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "steps"), []byte(steps), 0o644); err != nil {
		t.Fatalf("writing steps: %v", err)
	}

	cmd := exec.Command("/bin/sh", script, "dropshelf")
	cmd.Env = []string{
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"STUB_DIR=" + dir,
		"STUB_HONOR_M=" + honorM,
		"DROPSHELF_READY_TIMEOUT=" + timeout,
	}
	out, err := cmd.CombinedOutput()
	res := probeResult{output: string(out)}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		res.code = exit.ExitCode()
	default:
		t.Fatalf("running %s: %v", script, err)
	}
	// No count file means the stub was never called, which is a probe count of zero.
	if b, err := os.ReadFile(filepath.Join(dir, "count")); err == nil {
		n, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil {
			t.Fatalf("probe count %q: %v", b, err)
		}
		res.probes = n
	}
	return res
}

// TestComposeWaitHonoursItsDeadline pins the wait's promise: when it says ready, the stack answered
// ready inside the timeout. Task 13's browser suite runs with retries at zero partly because this
// polling exists, so a wait that accepted a readiness arriving after its own deadline would be
// worse than no wait at all.
//
// Every case runs twice, against the script and against the pre-fix shape staleDeadline restores.
// The two agree on a stack that comes up in time, so the disagreement in the first two cases is
// exactly the late readiness and nothing about the stubs.
func TestComposeWaitHonoursItsDeadline(t *testing.T) {
	src, err := os.ReadFile("compose-wait.sh")
	if err != nil {
		t.Fatalf("reading compose-wait.sh: %v", err)
	}
	mutant := filepath.Join(t.TempDir(), "compose-wait-stale-deadline.sh")
	if err := os.WriteFile(mutant, []byte(mutate(t, string(src), staleDeadline)), 0o755); err != nil {
		t.Fatalf("writing the mutant: %v", err)
	}

	type want struct {
		output string
		code   int
		probes int
	}
	cases := []struct {
		name    string
		steps   string
		honorM  string
		timeout string
		fixed   want
		preFix  want
	}{
		{
			// A probe that eats the whole wait, and then an app that answers ready one second
			// later. The second probe must never be made: by the time it would start, the deadline
			// has passed.
			name:    "no probe is started once the deadline has passed",
			steps:   "4 000\n0 200 ready\n",
			honorM:  "1",
			timeout: "3",
			fixed:   want{output: "did not answer ready within 3s", code: 1, probes: 1},
			preFix:  want{output: "is ready after", code: 0, probes: 2},
		},
		{
			// One probe that overruns the bound it was given, the way a connection that stalls
			// mid-body can, and answers 200 after the deadline. curl -m is the first guard and the
			// clock read after the probe is the second.
			name:    "an answer that arrives after the deadline is refused",
			steps:   "4 200 ready\n",
			honorM:  "0",
			timeout: "3",
			fixed:   want{output: "past its 3s deadline", code: 1, probes: 1},
			preFix:  want{output: "is ready after", code: 0, probes: 1},
		},
		{
			// The ordinary case, so that the two above are about lateness rather than about a
			// harness that fails everything.
			name:    "a stack that is ready inside the deadline is ready",
			steps:   "0 503 not ready\n0 200 ready\n",
			honorM:  "1",
			timeout: "30",
			fixed:   want{output: "is ready after", code: 0, probes: 2},
			preFix:  want{output: "is ready after", code: 0, probes: 2},
		},
	}

	for _, c := range cases {
		for _, v := range []struct {
			label  string
			script string
			want   want
		}{
			{"fixed", "compose-wait.sh", c.fixed},
			{"pre-fix", mutant, c.preFix},
		} {
			t.Run(c.name+"/"+v.label, func(t *testing.T) {
				t.Parallel()
				got := runWait(t, v.script, c.steps, c.honorM, c.timeout)
				if got.code != v.want.code {
					t.Errorf("exit code %d, want %d; output:\n%s", got.code, v.want.code, got.output)
				}
				if !strings.Contains(got.output, v.want.output) {
					t.Errorf("output does not mention %q:\n%s", v.want.output, got.output)
				}
				if got.probes != v.want.probes {
					t.Errorf("made %d probes, want %d; output:\n%s", got.probes, v.want.probes, got.output)
				}
			})
		}
	}
}
