package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// RangeReader adapts a Store into an io.ReadSeeker of known size so http.ServeContent can serve large
// objects without buffering them. Seek is arithmetic. The first Read after a Seek opens one ranged Get
// from the current offset to the end of the object; sequential Reads continue on that body.
type RangeReader struct {
	ctx  context.Context
	s    Store
	key  string
	size int64
	off  int64
	body io.ReadCloser
	// bodyOff is the object offset the open body is positioned at, or -1 when no body is open.
	bodyOff int64
}

// NewRangeReader returns a reader over key. size must be the object's exact size (from the manifest).
func NewRangeReader(ctx context.Context, s Store, key string, size int64) *RangeReader {
	return &RangeReader{ctx: ctx, s: s, key: key, size: size, bodyOff: -1}
}

func (r *RangeReader) Read(p []byte) (int, error) {
	if r.off >= r.size {
		return 0, io.EOF
	}
	if r.body == nil || r.bodyOff != r.off {
		r.closeBody()
		obj, err := r.s.Get(r.ctx, r.key, GetOptions{Range: &ByteRange{Start: r.off, End: -1}})
		if err != nil {
			return 0, err
		}
		r.body, r.bodyOff = obj.Body, r.off
	}
	n, err := r.body.Read(p)
	r.off += int64(n)
	r.bodyOff += int64(n)
	if errors.Is(err, io.EOF) && r.off < r.size {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (r *RangeReader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = r.off + offset
	case io.SeekEnd:
		abs = r.size + offset
	default:
		return 0, fmt.Errorf("rangereader: bad whence %d", whence)
	}
	if abs < 0 {
		return 0, errors.New("rangereader: negative position")
	}
	r.off = abs
	return abs, nil
}

func (r *RangeReader) closeBody() {
	if r.body != nil {
		// The body is a read-only stream being discarded, either because Read is about to open the
		// next range or because the reader is closing. Nothing was written through it, so its close
		// has no outcome to report: Read has no way to return one without failing a read that
		// succeeded, and Close's own nil says the same thing to every caller.
		_ = r.body.Close()
		r.body, r.bodyOff = nil, -1
	}
}

// Close releases any open body.
func (r *RangeReader) Close() error {
	r.closeBody()
	return nil
}
