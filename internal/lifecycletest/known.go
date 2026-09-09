package lifecycletest

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// Marker is the phrase every known failure's report carries, exactly once. It is a contract and not
// decoration: make integration-strict counts skips and counts this, and fails when the two differ,
// which is how a known failure's skip is told apart from a backend that was never configured. Do not
// put it in an assertion message.
const Marker = "KNOWN FAILING"

// Known is the assertion target inside a KnownFailing body. It satisfies testify's require.TestingT,
// so the assertions read exactly as they would against *testing.T, and it records what failed
// instead of failing the run.
type Known struct {
	name string
	mu   sync.Mutex
	msgs []string
}

// Errorf records one failed assertion.
func (k *Known) Errorf(format string, args ...any) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.msgs = append(k.msgs, strings.TrimRight(fmt.Sprintf(format, args...), "\n"))
}

// FailNow ends the body at the first failed assertion, which is what require means by require. It
// runs on a goroutine of KnownFailing's own, so Goexit stops the body and nothing else.
func (k *Known) FailNow() { runtime.Goexit() }

// Name is what testify puts in the "Test:" line of its report.
func (k *Known) Name() string { return k.name }

// KnownFailing runs body and turns the assertions it records into a skip that carries them verbatim.
// It is how a test that reproduces a defect nobody has fixed yet stays in the suite: the
// interleaving is driven, the invariant is asserted, and the failure is on the record, without a red
// suite that would block the work that comes next.
//
// The state of it is one of three, and each says something different:
//
//   - The body records assertions. The test skips, and the skip carries the finding, the one-line
//     defect and every assertion that failed. That is the defect reproducing.
//   - The body records nothing. The test passes, and says so in a log line: the defect is fixed and
//     this marker can come off. Fixing the defect is all that takes, which is the point of reporting
//     through a skip rather than through an inverted assertion nobody could then turn green.
//   - The body panics. The panic is reported as an ordinary failure, because a test that cannot run
//     is not a known failure.
//
// What must never go in the body is the assertion that the interleaving happened at all. That one
// belongs on *testing.T, before this is called, so that a test which stopped reproducing because its
// barrier stopped firing fails instead of announcing a fix. Nothing else may use *testing.T inside
// the body either: the body runs on its own goroutine, and t.FailNow from there is not the test's to
// call.
//
// This skips the test, so it is the last thing a test does.
func KnownFailing(t *testing.T, finding, defect string, body func(k *Known)) {
	t.Helper()
	k := &Known{name: t.Name()}
	var panicked any
	var stack []byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if p := recover(); p != nil {
				panicked, stack = p, debug.Stack()
			}
		}()
		body(k)
	}()
	<-done
	if panicked != nil {
		t.Fatalf("%s (%s) panicked rather than reproducing: %v\n%s", finding, defect, panicked, stack)
	}
	k.mu.Lock()
	msgs := k.msgs
	k.mu.Unlock()
	if len(msgs) == 0 {
		t.Logf("%s no longer reproduces: %s. The defect is fixed, so this test's KnownFailing marker can go.", finding, defect)
		return
	}
	t.Skipf("%s %s: %s\n\n%s", Marker, finding, defect, strings.Join(msgs, "\n\n"))
}
