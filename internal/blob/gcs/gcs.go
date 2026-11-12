// Package gcs implements blob.Store on Google Cloud Storage through the native client (design
// 2026-10-04 section 13). Objects live at <prefix><key>; the prefix is a configuration detail callers
// never see. Credentials come from Application Default Credentials, which covers GKE Workload
// Identity and a key file named by GOOGLE_APPLICATION_CREDENTIALS; with Endpoint set the client talks
// to an emulator without authentication.
package gcs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"cloud.google.com/go/storage"
	"golang.org/x/sync/errgroup"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"

	"github.com/dropshelf/dropshelf/internal/blob"
)

type Config struct {
	Bucket   string
	Prefix   string // optional key prefix inside the bucket; slashes at either end are ignored
	Endpoint string // an emulator such as fake-gcs-server, reached without credentials; empty for Google Cloud
}

// deleteConcurrency bounds the deletes in flight. GCS has no batch delete in this client, and the
// emulators the conformance suite runs on support the batch API unevenly, so deletes are individual.
const deleteConcurrency = 16

// maxAttempts bounds every operation's tries, the first included. The client's default is unlimited,
// which would hold a reaper pass on one step for as long as GCS answers 503.
const maxAttempts = 5

type Store struct {
	c      *storage.Client
	b      *storage.BucketHandle
	prefix string // normalised: empty, or ending in "/"
}

// newClient builds the client. Reads go through the JSON API everywhere, the path the emulator
// suites exercise, rather than the XML host the default reader uses only in production. Against an
// emulator the JSON API is the endpoint and no credentials are looked for.
func newClient(ctx context.Context, endpoint string) (*storage.Client, error) {
	if endpoint == "" {
		return storage.NewClient(ctx, storage.WithJSONReads())
	}
	return storage.NewClient(ctx, option.WithEndpoint(strings.TrimRight(endpoint, "/")+"/storage/v1/"),
		option.WithoutAuthentication(), storage.WithJSONReads())
}

// New builds the store. It contacts no bucket: a wrong bucket name is found by the readiness probe.
func New(ctx context.Context, cfg Config) (*Store, error) { return newStore(ctx, cfg) }

// newStore is New with extra retry options, which the tests use to make the backoff short.
func newStore(ctx context.Context, cfg Config, retry ...storage.RetryOption) (*Store, error) {
	if cfg.Bucket == "" {
		return nil, errors.New("gcs: bucket is required")
	}
	c, err := newClient(ctx, cfg.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("gcs: client: %w", err)
	}
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	// RetryAlways, because every write here is an overwrite of a key and every delete treats a missing
	// object as done, so repeating either is safe. The client's default retries nothing that carries
	// no precondition, which would let one transient 503 fail a deploy or a purge.
	b := c.Bucket(cfg.Bucket).Retryer(append([]storage.RetryOption{storage.WithPolicy(storage.RetryAlways), storage.WithMaxAttempts(maxAttempts)}, retry...)...)
	return &Store{c: c, b: b, prefix: prefix}, nil
}

// Close releases the client. The server holds one store for its lifetime and never calls it; tests do.
func (s *Store) Close() error { return s.c.Close() }

func (s *Store) full(key string) string   { return s.prefix + key }
func (s *Store) strip(full string) string { return strings.TrimPrefix(full, s.prefix) }

// chunkSize sizes the writer's buffer to the object, at most 2 MiB. The deploy service writes
// deploy.uploadConcurrency objects at once per deploy (16) and runs deploy.maxConcurrentDeploys
// deploys (4), so 64 buffers can be live inside a 512 MiB pod: 2 MiB each is 128 MiB at worst, and a
// site's many small files hold only what they are. GCS wants a multiple of 256 KiB.
func chunkSize(size int64) int {
	const unit, max = 256 << 10, 2 << 20
	if size >= max {
		return max
	}
	n := (size + unit - 1) / unit * unit
	if n < unit {
		n = unit
	}
	return int(n)
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) error {
	if err := blob.ValidateKey(key); err != nil {
		return err
	}
	if size < 0 {
		return fmt.Errorf("gcs: put %s: the size must be known, got %d", key, size)
	}
	// A writer whose copy failed is abandoned by cancelling its context, never closed: closing it
	// would commit whatever part of the object had been written.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := s.b.Object(s.full(key)).NewWriter(ctx)
	w.ContentType = opts.ContentType
	w.ChunkSize = chunkSize(size)
	// Exactly size bytes, as S3 enforces through Content-Length: one more than declared is read so a
	// longer body is caught, and a short or long one is abandoned before Close can commit it.
	n, err := io.Copy(w, io.LimitReader(r, size+1))
	if err != nil {
		return fmt.Errorf("gcs: put %s: %w", key, err)
	}
	if n != size {
		return fmt.Errorf("gcs: put %s: the body was %d bytes, not the declared %d", key, n, size)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("gcs: put %s: %w", key, err)
	}
	return nil
}

// Get returns the object, or the requested inclusive byte range of it. Info always describes the whole
// object: the reader's attributes carry the object's size whatever the range.
func (s *Store) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	if err := blob.ValidateKey(key); err != nil {
		return nil, err
	}
	var off, length int64 = 0, -1
	if rg := opts.Range; rg != nil {
		off = rg.Start
		if rg.End >= 0 {
			length = rg.End - rg.Start + 1
		}
	}
	rd, err := s.b.Object(s.full(key)).NewRangeReader(ctx, off, length)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil, blob.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("gcs: get %s: %w", key, err)
	}
	a := rd.Attrs
	return &blob.Object{Info: blob.Info{Key: key, Size: a.Size, ContentType: a.ContentType,
		ETag: strconv.FormatInt(a.Generation, 10), ModTime: a.LastModified}, Body: rd}, nil
}

// Copy is one server-side rewrite inside the bucket, with the content type set on the copy.
func (s *Store) Copy(ctx context.Context, from, to string, opts blob.PutOptions) error {
	if err := blob.ValidateKey(from); err != nil {
		return err
	}
	if err := blob.ValidateKey(to); err != nil {
		return err
	}
	c := s.b.Object(s.full(to)).CopierFrom(s.b.Object(s.full(from)))
	c.ContentType = opts.ContentType
	if _, err := c.Run(ctx); err != nil {
		if errors.Is(err, storage.ErrObjectNotExist) {
			return blob.ErrNotFound
		}
		return fmt.Errorf("gcs: copy %s to %s: %w", from, to, err)
	}
	return nil
}

func (s *Store) Head(ctx context.Context, key string) (*blob.Info, error) {
	if err := blob.ValidateKey(key); err != nil {
		return nil, err
	}
	a, err := s.b.Object(s.full(key)).Attrs(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil, blob.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("gcs: head %s: %w", key, err)
	}
	return info(key, a), nil
}

// info is one object's attributes as blob.Info. ETag is the object's generation, GCS's own version
// identifier, so Head and Get agree; nothing in dropshelf compares ETags across drivers.
func info(key string, a *storage.ObjectAttrs) *blob.Info {
	return &blob.Info{Key: key, Size: a.Size, ContentType: a.ContentType, ETag: strconv.FormatInt(a.Generation, 10), ModTime: a.Updated}
}

func (s *Store) Delete(ctx context.Context, keys []string) error {
	for _, k := range keys {
		if err := blob.ValidateKey(k); err != nil {
			return err
		}
	}
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(deleteConcurrency)
	for _, k := range keys {
		g.Go(func() error {
			err := s.b.Object(s.full(k)).Delete(ctx)
			if err == nil || errors.Is(err, storage.ErrObjectNotExist) {
				return nil
			}
			return fmt.Errorf("gcs: delete %s: %w", k, err)
		})
	}
	return g.Wait()
}

// List walks every object under prefix and stops at the first error fn returns.
func (s *Store) List(ctx context.Context, prefix string, fn func(blob.Info) error) error {
	q := &storage.Query{Prefix: s.full(prefix)}
	if err := q.SetAttrSelection([]string{"Name", "Size", "ContentType", "Generation", "Updated"}); err != nil {
		return err
	}
	it := s.b.Objects(ctx, q)
	for {
		a, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("gcs: list %s: %w", prefix, err)
		}
		if err := fn(*info(s.strip(a.Name), a)); err != nil {
			return err
		}
	}
}

// Health lists at most one object under the prefix. The bucket role a deployment usually grants,
// roles/storage.objectAdmin, does not include storage.buckets.get, so reading the bucket's attributes
// would fail on a correctly configured instance. A listing needs only object permissions, answers an
// empty bucket with success, and answers a missing bucket with an error.
func (s *Store) Health(ctx context.Context) error {
	it := s.b.Objects(ctx, &storage.Query{Prefix: s.prefix})
	it.PageInfo().MaxSize = 1
	if _, err := it.Next(); err != nil && !errors.Is(err, iterator.Done) {
		return fmt.Errorf("gcs: health: %w", err)
	}
	return nil
}

var _ blob.Store = (*Store)(nil)
