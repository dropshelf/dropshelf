package lifecycletest

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"

	"github.com/dropshelf/dropshelf/internal/blob"
)

// HeldBlob is an object store whose Put waits until the test lets it through, and can be made to
// fail. Holding a deploy there holds it exactly where a real one spends its time, between the
// pending row a request answers 202 with and the flip that points the drop at it, and it holds it
// for as long as a test needs rather than for as long as a sleep guesses. Nothing else about the
// deploy changes: the same uploader writes the same objects through the same flip once the hold is
// released.
//
// With no hold and no failure set it is a pass-through, so a fixture can wrap every test's object
// store in one and leave the tests that do not care unchanged.
type HeldBlob struct {
	blob.Store
	mu         sync.Mutex
	hold       *Barrier
	holdSuffix string
	failErr    error
	failSuffix string
}

func NewHeldBlob(inner blob.Store) *HeldBlob { return &HeldBlob{Store: inner} }

// Hold parks every Put whose key ends in suffix from now on and returns the release. An empty
// suffix holds every Put; naming the manifest instead holds a deploy that has to have written its
// entries first, because the uploader writes the manifest last.
//
// Calling the release lets the held deploy finish. Waiting for the flip it then makes is the
// caller's, through the deploy service's own Wait.
func (h *HeldBlob) Hold(suffix string) (release func()) {
	b := NewBarrier()
	h.mu.Lock()
	h.hold, h.holdSuffix = b, suffix
	h.mu.Unlock()
	return b.Release
}

// Fail makes every Put whose key ends in suffix return err instead of writing. An empty suffix
// fails every Put; naming the manifest is how a test gets real objects into the store before the
// deploy goes wrong. Set it before the run starts, never while it is going.
func (h *HeldBlob) Fail(err error, suffix string) {
	h.mu.Lock()
	h.failErr, h.failSuffix = err, suffix
	h.mu.Unlock()
}

// Arrived blocks until a Put has parked at the hold, so a test can be sure the deploy it is about to
// interleave with is genuinely stopped inside its upload.
func (h *HeldBlob) Arrived(ctx context.Context) error {
	h.mu.Lock()
	b := h.hold
	h.mu.Unlock()
	if b == nil {
		return errors.New("lifecycletest: Arrived called with no hold in place")
	}
	return b.Arrived(ctx)
}

// Held reports whether a Put ever parked at the hold. A test whose interleaving depends on the
// deploy stopping asserts this, so that it cannot pass because the deploy sailed through.
func (h *HeldBlob) Held() bool {
	h.mu.Lock()
	b := h.hold
	h.mu.Unlock()
	return b != nil && b.Reached()
}

func (h *HeldBlob) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) error {
	h.mu.Lock()
	hold, holdSuffix, failErr, failSuffix := h.hold, h.holdSuffix, h.failErr, h.failSuffix
	h.mu.Unlock()
	if hold != nil && strings.HasSuffix(key, holdSuffix) {
		// The hold gives up when the caller's context does, which is what a driver that honours its
		// context does and what lets a shutdown cancel an upload that is still in flight.
		if err := hold.Wait(ctx); err != nil {
			return err
		}
	}
	if failErr != nil && strings.HasSuffix(key, failSuffix) {
		return failErr
	}
	return h.Store.Put(ctx, key, r, size, opts)
}
