package serve

import (
	"errors"
	"fmt"
	"io"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/diskcache"
)

// cachedReader resumes a failed local read from the immutable bucket object. Recovery happens
// inside Read/Seek, even after response headers are sent. Only the existing streaming buffers are
// needed. Cache reader faults have already been reported by diskcache; source errors stay unchanged.
type cachedReader struct {
	local  io.ReadSeekCloser
	source *blob.RangeReader
	size   int64
	off    int64
}

func (r *cachedReader) Read(p []byte) (int, error) {
	if r.local == nil {
		return r.readSource(p)
	}
	n, err := r.local.Read(p)
	r.off += int64(n)
	if !errors.Is(err, diskcache.ErrCache) {
		return n, err
	}
	if switchErr := r.useSource(r.off); switchErr != nil {
		return n, switchErr
	}
	if n > 0 {
		// Bytes returned alongside the fault are valid. Return them once and resume after them on
		// the next call, rather than replaying them or exposing the recovered local error.
		return n, nil
	}
	return r.readSource(p)
}

func (r *cachedReader) readSource(p []byte) (int, error) {
	n, err := r.source.Read(p)
	r.off += int64(n)
	return n, err
}

func (r *cachedReader) Seek(offset int64, whence int) (int64, error) {
	abs := offset
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		abs += r.off
	case io.SeekEnd:
		abs += r.size // The manifest is authoritative even if the local file was truncated.
	default:
		return 0, fmt.Errorf("cached reader: bad whence %d", whence)
	}
	if abs < 0 {
		return 0, errors.New("cached reader: negative position")
	}
	if r.local != nil {
		off, err := r.local.Seek(abs, io.SeekStart)
		if err == nil {
			r.off = off
			return off, nil
		}
		if !errors.Is(err, diskcache.ErrCache) {
			return off, err
		}
		if err := r.useSource(abs); err != nil {
			return 0, err
		}
	}
	off, err := r.source.Seek(abs, io.SeekStart)
	if err == nil {
		r.off = off
	}
	return off, err
}

func (r *cachedReader) useSource(offset int64) error {
	// The cache reports any close failure. This handle is read-only and its close cannot affect
	// the source bytes, so it must not prevent recovery of the response.
	_ = r.local.Close()
	r.local = nil
	_, err := r.source.Seek(offset, io.SeekStart)
	return err
}

func (r *cachedReader) Close() error {
	if r.local != nil {
		return r.local.Close()
	}
	return r.source.Close()
}
