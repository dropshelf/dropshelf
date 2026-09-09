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
//
// It is for the invariants that define the defect and for nothing else. A read the body needs before
// it can assert one goes through Prereq, and everything a test can establish before it calls
// KnownFailing belongs on *testing.T. The two kinds of assertion are separate because they mean
// opposite things: a broken invariant is the defect reproducing, and a prerequisite that could not
// be established is a test that has demonstrated nothing.
type Known struct {
	name    string
	mu      sync.Mutex
	msgs    []string
	prereqs []string
}

// Errorf records one failed assertion about the defect.
func (k *Known) Errorf(format string, args ...any) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.msgs = append(k.msgs, strings.TrimRight(fmt.Sprintf(format, args...), "\n"))
}

// Prereq is the loud target, for the reads and the arrangement a body needs before it can assert
// anything about the defect. What it records fails the test rather than skipping it, and it wins
// over every invariant the body recorded first, because a body that could not reach its backend has
// established nothing about the defect whatever else it got through.
//
// Most prerequisites do not need this: they can be read before KnownFailing is called, on
// *testing.T, which is where they belong. This is for the ones that cannot, because what they read
// exists only on the path a correct fix takes.
//
// Use it with require rather than assert, since the point of a prerequisite is that what follows it
// cannot be read without it.
func (k *Known) Prereq() *Prereq { return &Prereq{k: k} }

// Prereq is Known's loud half. It satisfies require.TestingT the same way, and records into the list
// KnownFailing turns into a failure.
type Prereq struct{ k *Known }

// Errorf records one prerequisite that could not be established.
func (p *Prereq) Errorf(format string, args ...any) {
	p.k.mu.Lock()
	defer p.k.mu.Unlock()
	p.k.prereqs = append(p.k.prereqs, strings.TrimRight(fmt.Sprintf(format, args...), "\n"))
}

// FailNow ends the body, like Known.FailNow: nothing after a failed prerequisite is readable.
func (p *Prereq) FailNow() { runtime.Goexit() }

// Name is what testify puts in the "Test:" line of its report.
func (p *Prereq) Name() string { return p.k.name }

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
// The state of it is one of four, and each says something different:
//
//   - The body records assertions through k. The test skips, and the skip carries the finding, the
//     one-line defect and every assertion that failed. That is the defect reproducing.
//   - The body records nothing. The test passes, and says so in a log line: the defect is fixed and
//     this marker can come off. Fixing the defect is all that takes, which is the point of reporting
//     through a skip rather than through an inverted assertion nobody could then turn green.
//   - The body records a prerequisite through k.Prereq(). The test fails, because a body that could
//     not read what it needed has established nothing about the defect. A prerequisite wins over
//     every invariant the body recorded before it, so a backend problem can never be reported as a
//     defect reproducing, and the strict integration gate can never count it as one of the expected
//     skips.
//   - The body panics. The panic is reported as an ordinary failure, because a test that cannot run
//     is not a known failure.
//
// What must never go in the body is the assertion that the interleaving happened at all. That one
// belongs on *testing.T, before this is called, so that a test which stopped reproducing because its
// barrier stopped firing fails instead of announcing a fix. Nor may a prerequisite read go against
// k: everything a test can read before this is called belongs on *testing.T, and what it cannot
// belongs on k.Prereq(). Nothing may use *testing.T inside the body: the body runs on its own
// goroutine, and t.FailNow from there is not the test's to call.
//
// No test uses this at the moment, which is the state it is meant to be left in: the five findings
// it was built for are fixed and each took its marker off in the commit that made its test pass.
// It stays because the next defect of that class will be found the same way, by someone reading
// code, and because make integration-strict is written to count markers rather than to forbid them,
// so a reproduction can be committed ahead of its fix without a red suite. Read the four outcomes
// above before adding one.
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
	msgs, prereqs := k.msgs, k.prereqs
	k.mu.Unlock()
	if len(prereqs) > 0 {
		t.Fatalf("%s (%s) could not establish what it needs before asserting the defect, so this is a failure and not a known failure:\n\n%s",
			finding, defect, strings.Join(prereqs, "\n\n"))
	}
	if len(msgs) == 0 {
		t.Logf("%s no longer reproduces: %s. The defect is fixed, so this test's KnownFailing marker can go.", finding, defect)
		return
	}
	t.Skipf("%s %s: %s\n\n%s", Marker, finding, defect, strings.Join(msgs, "\n\n"))
}
