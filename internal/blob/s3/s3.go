// Package s3 implements blob.Store on any S3-compatible object store through the AWS SDK v2.
// Objects live at <prefix><key>; the prefix is a configuration detail callers never see.
package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	awshttp "github.com/aws/smithy-go/transport/http"

	"github.com/dropshelf/dropshelf/internal/blob"
)

type Config struct {
	Bucket         string
	Region         string
	Endpoint       string // MinIO and other S3-compatible stores; empty for AWS
	Prefix         string // optional key prefix inside the bucket, without a trailing slash
	ForcePathStyle bool
	Checksums      string // auto, whenRequired, whenSupported
}

// deleteBatch is S3's per-request ceiling for DeleteObjects.
const deleteBatch = 1000

type Store struct {
	c      *s3.Client
	bucket string
	prefix string // normalised: empty, or ending in "/"
}

// checksumMode resolves "auto": AWS itself supports request checksums everywhere, so the SDK's default
// (whenSupported) stands; a custom endpoint means a compatible store that may not, so the checksum is
// computed only when the operation requires one.
func checksumMode(cfg Config) string {
	switch cfg.Checksums {
	case "whenRequired", "whenSupported":
		return cfg.Checksums
	}
	if cfg.Endpoint != "" {
		return "whenRequired"
	}
	return "whenSupported"
}

func New(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.Bucket == "" {
		return nil, errors.New("s3: bucket is required")
	}
	var opts []func(*awsconfig.LoadOptions) error
	if cfg.Region != "" {
		opts = append(opts, awsconfig.WithRegion(cfg.Region))
	}
	ac, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("s3: load config: %w", err)
	}
	mode := checksumMode(cfg)
	client := s3.NewFromConfig(ac, func(o *s3.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
		}
		o.UsePathStyle = cfg.ForcePathStyle
		if mode == "whenRequired" {
			o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
			o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		} else {
			o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenSupported
			o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenSupported
		}
	})
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &Store{c: client, bucket: cfg.Bucket, prefix: prefix}, nil
}

func (s *Store) full(key string) string { return s.prefix + key }

func (s *Store) strip(full string) string { return strings.TrimPrefix(full, s.prefix) }

// isNotFound recognises the three shapes a missing key takes: GetObject's NoSuchKey, HeadObject's
// NotFound (HEAD has no body to carry a code), and a bare 404 from a compatible store.
func isNotFound(err error) bool {
	var nsk *types.NoSuchKey
	var nf *types.NotFound
	if errors.As(err, &nsk) || errors.As(err, &nf) {
		return true
	}
	var re *awshttp.ResponseError
	if errors.As(err, &re) && re.HTTPStatusCode() == http.StatusNotFound {
		return true
	}
	var ae smithy.APIError
	return errors.As(err, &ae) && (ae.ErrorCode() == "NoSuchKey" || ae.ErrorCode() == "NotFound")
}

// Put uploads r, which must supply exactly size bytes. The SDK needs a seekable body to sign and to
// retry, so a plain reader is buffered once; the deploy pipeline always hands over a spool file, which
// seeks, so the copy only happens in tests.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) error {
	if err := blob.ValidateKey(key); err != nil {
		return err
	}
	body, ok := r.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(io.LimitReader(r, size+1))
		if err != nil {
			return err
		}
		if int64(len(data)) != size {
			return fmt.Errorf("s3: read %d bytes, expected %d", len(data), size)
		}
		body = bytes.NewReader(data)
	}
	in := &s3.PutObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(s.full(key)), Body: body, ContentLength: aws.Int64(size)}
	if opts.ContentType != "" {
		in.ContentType = aws.String(opts.ContentType)
	}
	if _, err := s.c.PutObject(ctx, in); err != nil {
		return fmt.Errorf("s3: put %s: %w", key, err)
	}
	return nil
}

// Copy is one CopyObject inside the bucket. The metadata is replaced rather than copied, so the
// destination takes the content type it is given. A key escapes per segment in the copy source.
func (s *Store) Copy(ctx context.Context, from, to string, opts blob.PutOptions) error {
	if err := blob.ValidateKey(from); err != nil {
		return err
	}
	if err := blob.ValidateKey(to); err != nil {
		return err
	}
	in := &s3.CopyObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(s.full(to)),
		CopySource: aws.String(s.bucket + "/" + escapeKey(s.full(from))), MetadataDirective: types.MetadataDirectiveReplace}
	if opts.ContentType != "" {
		in.ContentType = aws.String(opts.ContentType)
	}
	if _, err := s.c.CopyObject(ctx, in); err != nil {
		if isNotFound(err) {
			return blob.ErrNotFound
		}
		return fmt.Errorf("s3: copy %s to %s: %w", from, to, err)
	}
	return nil
}

// escapeKey URL-escapes each segment of a key and keeps the slashes, which is what CopySource takes.
// A + is escaped too: S3 reads it as a space there.
func escapeKey(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(url.PathEscape(p), "+", "%2B")
	}
	return strings.Join(parts, "/")
}

// Health answers only for a bucket that exists and that this client may read. HeadBucket is the one
// operation that separates the three cases object-level HEAD folds together: it answers 200 for the
// configured bucket, 404 for a bucket that is not there, 403 when the credentials cannot reach it,
// and a transport error for an endpoint that is not a bucket's at all. Nothing here is mapped to
// blob.ErrNotFound, deliberately: an absence is the failure, not the answer.
//
// It needs s3:ListBucket, which object-level operations do not. That is the cost of being able to
// tell "the object is not there" from "the bucket is not there", and a deployment whose credentials
// are scoped to objects alone will now be told it is not ready rather than told it is ready and
// then failing every deploy.
func (s *Store) Health(ctx context.Context) error {
	if _, err := s.c.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.bucket)}); err != nil {
		return fmt.Errorf("s3: head bucket %s: %w", s.bucket, err)
	}
	return nil
}

func (s *Store) Head(ctx context.Context, key string) (*blob.Info, error) {
	if err := blob.ValidateKey(key); err != nil {
		return nil, err
	}
	out, err := s.c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(s.full(key))})
	if err != nil {
		if isNotFound(err) {
			return nil, blob.ErrNotFound
		}
		return nil, fmt.Errorf("s3: head %s: %w", key, err)
	}
	return &blob.Info{Key: key, Size: aws.ToInt64(out.ContentLength), ContentType: aws.ToString(out.ContentType),
		ETag: strings.Trim(aws.ToString(out.ETag), `"`), ModTime: aws.ToTime(out.LastModified)}, nil
}

// Get returns the object, or the requested inclusive byte range of it. Info always describes the whole
// object: on a ranged response the size comes from Content-Range, since Content-Length is the range's.
func (s *Store) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	if err := blob.ValidateKey(key); err != nil {
		return nil, err
	}
	in := &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(s.full(key))}
	if rg := opts.Range; rg != nil {
		if rg.End < 0 {
			in.Range = aws.String(fmt.Sprintf("bytes=%d-", rg.Start))
		} else {
			in.Range = aws.String(fmt.Sprintf("bytes=%d-%d", rg.Start, rg.End))
		}
	}
	out, err := s.c.GetObject(ctx, in)
	if err != nil {
		if isNotFound(err) {
			return nil, blob.ErrNotFound
		}
		return nil, fmt.Errorf("s3: get %s: %w", key, err)
	}
	size := aws.ToInt64(out.ContentLength)
	if cr := aws.ToString(out.ContentRange); cr != "" {
		if total, ok := totalFromContentRange(cr); ok {
			size = total
		}
	}
	return &blob.Object{
		Info: blob.Info{Key: key, Size: size, ContentType: aws.ToString(out.ContentType),
			ETag: strings.Trim(aws.ToString(out.ETag), `"`), ModTime: aws.ToTime(out.LastModified)},
		Body: out.Body,
	}, nil
}

// totalFromContentRange parses "bytes 2-4/10" and returns 10.
func totalFromContentRange(cr string) (int64, bool) {
	_, total, ok := strings.Cut(cr, "/")
	if !ok || total == "*" {
		return 0, false
	}
	n, err := strconv.ParseInt(total, 10, 64)
	return n, err == nil
}

// Delete removes keys in batches of deleteBatch. S3 reports a missing key as deleted, which is the
// contract. Every key is validated before the first request, so a bad key at position N never leaves
// the first N-1 already gone.
func (s *Store) Delete(ctx context.Context, keys []string) error {
	for _, k := range keys {
		if err := blob.ValidateKey(k); err != nil {
			return err
		}
	}
	for start := 0; start < len(keys); start += deleteBatch {
		end := min(start+deleteBatch, len(keys))
		ids := make([]types.ObjectIdentifier, 0, end-start)
		for _, k := range keys[start:end] {
			ids = append(ids, types.ObjectIdentifier{Key: aws.String(s.full(k))})
		}
		out, err := s.c.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(s.bucket),
			Delete: &types.Delete{Objects: ids, Quiet: aws.Bool(true)}})
		if err != nil {
			return fmt.Errorf("s3: delete batch: %w", err)
		}
		var errs []error
		for _, e := range out.Errors {
			errs = append(errs, fmt.Errorf("s3: delete %s: %s: %s", s.strip(aws.ToString(e.Key)), aws.ToString(e.Code), aws.ToString(e.Message)))
		}
		if err := errors.Join(errs...); err != nil {
			return err
		}
	}
	return nil
}

// List walks every object under prefix, one page at a time, and stops at the first error fn returns.
// Listings carry no content type, so Info.ContentType is empty here.
func (s *Store) List(ctx context.Context, prefix string, fn func(blob.Info) error) error {
	p := s3.NewListObjectsV2Paginator(s.c, &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket), Prefix: aws.String(s.full(prefix))})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("s3: list %s: %w", prefix, err)
		}
		for _, o := range page.Contents {
			info := blob.Info{Key: s.strip(aws.ToString(o.Key)), Size: aws.ToInt64(o.Size),
				ETag: strings.Trim(aws.ToString(o.ETag), `"`), ModTime: aws.ToTime(o.LastModified)}
			if err := fn(info); err != nil {
				return err
			}
		}
	}
	return nil
}
