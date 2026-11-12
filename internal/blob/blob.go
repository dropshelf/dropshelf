// Package blob defines the object storage interface (spec section 6) and shared helpers.
package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// ErrNotFound is returned by Get and Head for missing keys.
var ErrNotFound = errors.New("blob: not found")

type Info struct {
	Key         string
	Size        int64
	ContentType string
	ETag        string
	ModTime     time.Time
}

// Object is a Get result. Info describes the whole object; Body holds the requested range, or everything.
type Object struct {
	Info
	Body io.ReadCloser
}

type PutOptions struct {
	ContentType string
}

// ByteRange is inclusive. End < 0 means through the last byte.
type ByteRange struct {
	Start, End int64
}

type GetOptions struct {
	Range *ByteRange
}

type Store interface {
	Put(ctx context.Context, key string, r io.Reader, size int64, opts PutOptions) error
	Get(ctx context.Context, key string, opts GetOptions) (*Object, error)
	Head(ctx context.Context, key string) (*Info, error)
	// Copy writes the object at from to the key to inside the same store, without the bytes passing
	// through this process where the backend can copy on its own side, and gives the copy the content
	// type in opts (design 2026-11-11 section 6.5). An existing destination is replaced. A missing
	// source is ErrNotFound and leaves no destination.
	Copy(ctx context.Context, from, to string, opts PutOptions) error
	Delete(ctx context.Context, keys []string) error
	List(ctx context.Context, prefix string, fn func(Info) error) error
	// Health establishes that the container the objects live in is there and answers this client. It
	// is the readiness probe's, and it exists because no key-level operation can answer the
	// question: a missing object is the ordinary case for Head, so every driver maps it to
	// ErrNotFound, and on S3 a missing bucket and an endpoint that is not the bucket's answer a bare
	// 404 that is indistinguishable from it. Readiness therefore passed for a bucket that did not
	// exist while no upload could work.
	//
	// It must require a positive answer, never treat an absence as one, and it runs at the kubelet's
	// interval on every replica, so it has to be one cheap call.
	Health(ctx context.Context) error
}

// MaxKeyBytes is S3's limit and therefore ours everywhere.
const MaxKeyBytes = 1024

// ValidateKey rejects keys no backend should ever see.
func ValidateKey(key string) error {
	if key == "" {
		return fmt.Errorf("blob: empty key")
	}
	if len(key) > MaxKeyBytes {
		return fmt.Errorf("blob: key longer than %d bytes", MaxKeyBytes)
	}
	if strings.HasPrefix(key, "/") {
		return fmt.Errorf("blob: key must not start with /")
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("blob: key %q has an empty, . or .. segment", key)
		}
	}
	return nil
}
