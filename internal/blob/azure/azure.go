// Package azure implements blob.Store on Azure Blob Storage through the native client (design
// 2026-10-04 section 13). Objects live at <prefix><key> in one container; the prefix is a
// configuration detail callers never see. Credentials come from DefaultAzureCredential, which covers
// AKS Workload Identity and managed identity, unless a connection string is configured, which is what
// Azurite and clusters outside Azure use.
package azure

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	azblobblob "github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/bloberror"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	"golang.org/x/sync/errgroup"

	"github.com/dropshelf/dropshelf/internal/blob"
)

type Config struct {
	Account          string
	Container        string
	Prefix           string // optional key prefix inside the container; slashes at either end are ignored
	Endpoint         string // the service URL, which names the account, for Azurite or a sovereign cloud; empty for Azure public
	ConnectionString string // overrides Account, Endpoint and the credential chain
}

const (
	// singleShotMax is the largest object sent from one buffer. Above it the upload is streamed in
	// blockSize blocks one at a time, so a write holds at most one block in memory. 2 MiB because the
	// deploy service runs 16 writers per deploy and 4 deploys at once: 64 buffers in a 512 MiB pod.
	singleShotMax = 2 << 20
	blockSize     = 2 << 20
	// deleteConcurrency bounds the deletes in flight. Azure has a batch API, but Azurite supports it
	// unevenly and the conformance suite runs there, so deletes are individual.
	deleteConcurrency = 16
)

type Store struct {
	c      *container.Client
	prefix string // normalised: empty, or ending in "/"
}

func serviceURL(cfg Config) string {
	if cfg.Endpoint != "" {
		return strings.TrimRight(cfg.Endpoint, "/") + "/"
	}
	return "https://" + cfg.Account + ".blob.core.windows.net/"
}

// New builds the store. It contacts no container: a wrong name is found by the readiness probe.
func New(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.Container == "" {
		return nil, errors.New("azure: container is required")
	}
	var svc *azblob.Client
	var err error
	if cfg.ConnectionString != "" {
		svc, err = azblob.NewClientFromConnectionString(cfg.ConnectionString, nil)
	} else {
		if cfg.Account == "" && cfg.Endpoint == "" {
			return nil, errors.New("azure: account is required without a connection string")
		}
		var cred azcore.TokenCredential
		if cred, err = azidentity.NewDefaultAzureCredential(nil); err != nil {
			return nil, fmt.Errorf("azure: credential: %w", err)
		}
		svc, err = azblob.NewClient(serviceURL(cfg), cred, nil)
	}
	if err != nil {
		return nil, fmt.Errorf("azure: client: %w", err)
	}
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &Store{c: svc.ServiceClient().NewContainerClient(cfg.Container), prefix: prefix}, nil
}

func (s *Store) full(key string) string   { return s.prefix + key }
func (s *Store) strip(full string) string { return strings.TrimPrefix(full, s.prefix) }

func notFound(err error) bool { return bloberror.HasCode(err, bloberror.BlobNotFound) }

func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) error {
	if err := blob.ValidateKey(key); err != nil {
		return err
	}
	if size < 0 {
		return fmt.Errorf("azure: put %s: the size must be known, got %d", key, size)
	}
	ct := opts.ContentType
	headers := &azblobblob.HTTPHeaders{BlobContentType: &ct}
	bb := s.c.NewBlockBlobClient(s.full(key))
	if size <= singleShotMax {
		// Exactly size bytes, as S3 enforces through Content-Length: one more is read so a longer
		// body is caught as well as a shorter one.
		// Allocated once at its final size, never grown, then one more byte is asked for to catch a
		// longer body as well as a shorter one.
		buf := make([]byte, size)
		if _, err := io.ReadFull(r, buf); err != nil {
			return fmt.Errorf("azure: put %s: the body ended before the declared %d bytes: %w", key, size, err)
		}
		if n, _ := r.Read(make([]byte, 1)); n > 0 {
			return fmt.Errorf("azure: put %s: the body is longer than the declared %d bytes", key, size)
		}
		if _, err := bb.UploadBuffer(ctx, buf, &blockblob.UploadBufferOptions{BlockSize: blockSize, Concurrency: 1, HTTPHeaders: headers}); err != nil {
			return fmt.Errorf("azure: put %s: %w", key, err)
		}
		return nil
	}
	// Staged blocks are committed only by the final commit, so a reader that fails part way leaves
	// uncommitted blocks Azure discards on its own rather than a partial object. exactly turns a body
	// of the wrong length into such a failure.
	r = &exactly{r: r, left: size}
	if _, err := bb.UploadStream(ctx, r, &blockblob.UploadStreamOptions{BlockSize: blockSize, Concurrency: 1, HTTPHeaders: headers}); err != nil {
		return fmt.Errorf("azure: put %s: %w", key, err)
	}
	return nil
}

// Get returns the object, or the requested inclusive byte range of it. On a ranged answer the size is
// the total after the slash in Content-Range, never the range's own length.
func (s *Store) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	if err := blob.ValidateKey(key); err != nil {
		return nil, err
	}
	o := &azblobblob.DownloadStreamOptions{}
	if rg := opts.Range; rg != nil {
		o.Range = azblobblob.HTTPRange{Offset: rg.Start}
		if rg.End >= 0 {
			o.Range.Count = rg.End - rg.Start + 1
		}
	}
	res, err := s.c.NewBlobClient(s.full(key)).DownloadStream(ctx, o)
	if notFound(err) {
		return nil, blob.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("azure: get %s: %w", key, err)
	}
	size := deref(res.ContentLength)
	if cr := deref(res.ContentRange); cr != "" {
		if i := strings.LastIndexByte(cr, '/'); i >= 0 {
			if n, perr := strconv.ParseInt(cr[i+1:], 10, 64); perr == nil {
				size = n
			}
		}
	}
	return &blob.Object{Info: blob.Info{Key: key, Size: size, ContentType: deref(res.ContentType),
		ETag: strings.Trim(string(deref(res.ETag)), `"`), ModTime: deref(res.LastModified)}, Body: res.Body}, nil
}

func (s *Store) Head(ctx context.Context, key string) (*blob.Info, error) {
	if err := blob.ValidateKey(key); err != nil {
		return nil, err
	}
	p, err := s.c.NewBlobClient(s.full(key)).GetProperties(ctx, nil)
	if notFound(err) {
		return nil, blob.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("azure: head %s: %w", key, err)
	}
	return &blob.Info{Key: key, Size: deref(p.ContentLength), ContentType: deref(p.ContentType),
		ETag: strings.Trim(string(deref(p.ETag)), `"`), ModTime: deref(p.LastModified)}, nil
}

// copyPoll is how often Copy asks whether the service has finished a copy.
var copyPoll = 100 * time.Millisecond

// Copy starts the service's asynchronous copy inside the account and waits for it. The synchronous
// Copy From URL would need its source authorised separately and stops at 256 MiB, which a version's
// largest file may pass. The content type is set once the copy has landed.
func (s *Store) Copy(ctx context.Context, from, to string, opts blob.PutOptions) error {
	if err := blob.ValidateKey(from); err != nil {
		return err
	}
	if err := blob.ValidateKey(to); err != nil {
		return err
	}
	src := s.c.NewBlobClient(s.full(from))
	if _, err := src.GetProperties(ctx, nil); notFound(err) {
		return blob.ErrNotFound
	} else if err != nil {
		return fmt.Errorf("azure: copy %s: %w", from, err)
	}
	dst := s.c.NewBlobClient(s.full(to))
	started, err := dst.StartCopyFromURL(ctx, src.URL(), nil)
	if err != nil {
		if notFound(err) {
			return blob.ErrNotFound
		}
		return fmt.Errorf("azure: copy %s to %s: %w", from, to, err)
	}
	if err := s.finishCopy(ctx, dst, deref(started.CopyID), opts); err != nil {
		// A copy that failed, was cancelled or could not take its content type leaves no
		// destination: a half-made object would be read with the wrong type, or empty. The cleanup
		// outlives a cancelled caller.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if id := deref(started.CopyID); id != "" {
			_, _ = dst.AbortCopyFromURL(cleanup, id, nil)
		}
		_, _ = dst.Delete(cleanup, nil)
		return fmt.Errorf("azure: copy %s to %s: %w", from, to, err)
	}
	return nil
}

// finishCopy waits for the copy with this id to land on dst and sets its content type. A
// destination whose copy id is no longer this one was replaced meanwhile.
func (s *Store) finishCopy(ctx context.Context, dst *azblobblob.Client, id string, opts blob.PutOptions) error {
	for {
		p, err := dst.GetProperties(ctx, nil)
		if err != nil {
			return err
		}
		if id != "" && deref(p.CopyID) != id {
			return errors.New("the destination was replaced while the copy ran")
		}
		st := deref(p.CopyStatus)
		if st == azblobblob.CopyStatusTypeSuccess {
			break
		}
		if st != azblobblob.CopyStatusTypePending {
			return fmt.Errorf("the copy ended %s: %s", st, deref(p.CopyStatusDescription))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(copyPoll):
		}
	}
	ct := opts.ContentType
	if _, err := dst.SetHTTPHeaders(ctx, azblobblob.HTTPHeaders{BlobContentType: &ct}, nil); err != nil {
		return fmt.Errorf("content type: %w", err)
	}
	return nil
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
			_, err := s.c.NewBlobClient(s.full(k)).Delete(ctx, nil)
			if err == nil || notFound(err) {
				return nil
			}
			return fmt.Errorf("azure: delete %s: %w", k, err)
		})
	}
	return g.Wait()
}

// List walks every blob under prefix, one page at a time, and stops at the first error fn returns.
func (s *Store) List(ctx context.Context, prefix string, fn func(blob.Info) error) error {
	full := s.full(prefix)
	pg := s.c.NewListBlobsFlatPager(&container.ListBlobsFlatOptions{Prefix: &full})
	for pg.More() {
		page, err := pg.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("azure: list %s: %w", prefix, err)
		}
		for _, it := range page.Segment.BlobItems {
			p := it.Properties
			i := blob.Info{Key: s.strip(deref(it.Name)), Size: deref(p.ContentLength), ContentType: deref(p.ContentType),
				ETag: strings.Trim(string(deref(p.ETag)), `"`), ModTime: deref(p.LastModified)}
			if err := fn(i); err != nil {
				return err
			}
		}
	}
	return nil
}

// Health lists at most one blob under the prefix: one page, one result. It needs only data-plane read
// permission, answers an empty container with success and a missing one with ContainerNotFound.
func (s *Store) Health(ctx context.Context) error {
	one := int32(1)
	pg := s.c.NewListBlobsFlatPager(&container.ListBlobsFlatOptions{Prefix: &s.prefix, MaxResults: &one})
	if _, err := pg.NextPage(ctx); err != nil {
		return fmt.Errorf("azure: health: %w", err)
	}
	return nil
}

// exactly passes through a body that must be left bytes long, and fails the read that shows it is
// not: a non-EOF error aborts the staged upload before its commit.
type exactly struct {
	r    io.Reader
	left int64
}

func (e *exactly) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	e.left -= int64(n)
	switch {
	case e.left < 0:
		return n, errors.New("the body is longer than declared")
	case err == io.EOF && e.left > 0:
		return n, fmt.Errorf("the body ended %d bytes short of the declared size", e.left)
	}
	return n, err
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

var _ blob.Store = (*Store)(nil)
