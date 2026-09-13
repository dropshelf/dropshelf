package diskcache

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// reader classifies local I/O failures at the cache boundary. Once failed it is terminal, so a
// caller can fall back without counting the same fault twice. It never changes the index: its file
// may already have been evicted and its key refilled while this descriptor was still open.
type reader struct {
	file  *os.File
	cache *Cache
	key   string
	size  int64
	off   int64
	err   error
}

func (r *reader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	n, err := r.file.Read(p)
	r.off += int64(n)
	if errors.Is(err, io.EOF) && r.off < r.size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && !errors.Is(err, io.EOF) {
		err = r.fail("read", err)
	}
	return n, err
}

func (r *reader) Seek(offset int64, whence int) (int64, error) {
	if r.err != nil {
		return 0, r.err
	}
	off, err := r.file.Seek(offset, whence)
	if err != nil {
		return off, r.fail("seek", err)
	}
	r.off = off
	return off, nil
}

func (r *reader) Close() error {
	err := r.file.Close()
	if err != nil && !errors.Is(err, os.ErrClosed) {
		return r.cache.failed("open", fmt.Errorf("%w: close %s: %w", ErrCache, r.key, err))
	}
	return nil
}

func (r *reader) fail(action string, err error) error {
	r.err = r.cache.failed("open", fmt.Errorf("%w: %s %s: %w", ErrCache, action, r.key, err))
	return r.err
}
