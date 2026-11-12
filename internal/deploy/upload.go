package deploy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/obs"
)

// Uploader inflates entries to disk under the limits, hashes them, and uploads them with a worker pool.
type Uploader struct {
	Blob        blob.Store
	Concurrency int
	SpoolDir    string
	Metrics     *obs.Metrics
}

// defaultConcurrency is used when Concurrency is not set. errgroup.SetLimit(0) admits no goroutine at
// all, so a zero value would hang rather than run one entry at a time.
const defaultConcurrency = 4

// sniffBytes is what http.DetectContentType reads. Nothing larger is ever held for an entry.
const sniffBytes = 512

// supplement covers types missing from Go's built-in table (the distroless image has no /etc/mime.types).
var supplement = map[string]string{
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".ttf":         "font/ttf",
	".otf":         "font/otf",
	".webmanifest": "application/manifest+json",
	".map":         "application/json",
	".md":          "text/markdown; charset=utf-8",
	".yaml":        "application/yaml",
	".yml":         "application/yaml",
	".webm":        "video/webm",
}

// ContentTypeFor picks a content type from the extension, then a sniff of the first bytes, then octet-stream.
func ContentTypeFor(p string, sniff []byte) string {
	ext := strings.ToLower(path.Ext(p))
	if ct, ok := supplement[ext]; ok {
		return ct
	}
	if ext != "" {
		if ct := mime.TypeByExtension(ext); ct != "" {
			if strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "charset") {
				ct += "; charset=utf-8"
			}
			return ct
		}
	}
	if len(sniff) > 0 {
		ct := http.DetectContentType(sniff)
		if ct != "application/octet-stream" && !strings.HasPrefix(ct, "text/plain") {
			return ct
		}
	}
	return "application/octet-stream"
}

// inflate copies src to dst while enforcing the declared size and the per-file cap, hashing as it goes.
// It returns the byte count, the hex SHA-256 and up to 512 sniff bytes.
//
// The declared size comes from the zip's central directory, which the uploader wrote, so it is a claim
// and not a fact. Reading one byte past the smaller of the two limits is what turns the claim into a
// rejection: nothing downstream ever sees more bytes than the limits allow, whatever the header said.
func inflate(src io.Reader, declared, maxFile int64, dst io.Writer) (int64, string, []byte, error) {
	h := sha256.New()
	var sniff bytes.Buffer
	limit := declared
	if maxFile < limit {
		limit = maxFile
	}
	w := io.MultiWriter(dst, h, &sniffWriter{buf: &sniff})
	n, err := io.Copy(w, io.LimitReader(src, limit+1))
	if err != nil {
		return n, "", nil, err
	}
	switch {
	case n > maxFile:
		return n, "", nil, invalid("entry expanded beyond the per-file limit of %d bytes", maxFile)
	case n > declared:
		return n, "", nil, invalid("entry expanded beyond its declared size of %d bytes", declared)
	case n < declared:
		return n, "", nil, invalid("entry is shorter than its declared size (%d of %d bytes)", n, declared)
	}
	return n, hex.EncodeToString(h.Sum(nil)), sniff.Bytes(), nil
}

// sniffWriter keeps the first sniffBytes it is handed and drops the rest. The count it reports is the
// length it was given, not the length it kept: io.MultiWriter turns any smaller number into
// io.ErrShortWrite, which would fail every entry larger than the window.
type sniffWriter struct{ buf *bytes.Buffer }

func (s *sniffWriter) Write(p []byte) (int, error) {
	n := len(p)
	if room := sniffBytes - s.buf.Len(); room > 0 {
		if len(p) > room {
			p = p[:room]
		}
		_, _ = s.buf.Write(p)
	}
	return n, nil
}

// Upload processes every entry and writes the manifest last, so a manifest only ever describes a
// complete deploy. A failure part way through leaves the objects already uploaded behind; removing
// them is the caller's job, through DeleteDeployObjects.
func (u *Uploader) Upload(ctx context.Context, t Tree, insp *Inspection, dropID, deployID string, limits Limits) (*Manifest, error) {
	m := &Manifest{Version: 1, DeployID: deployID, Files: make(map[string]FileEntry, len(insp.Entries))}
	var mu sync.Mutex
	var total int64

	g, gctx := errgroup.WithContext(ctx)
	limit := u.Concurrency
	if limit <= 0 {
		limit = defaultConcurrency
	}
	g.SetLimit(limit)
	entries := insp.Entries
	if insp.HasQueries {
		for _, e := range t.Entries() {
			if e.Path == connector.QueriesPath {
				entries = append(append([]Entry(nil), entries...), e)
			}
		}
	}
	for _, e := range entries {
		g.Go(func() error {
			// Not every driver's Put consults the context, so an abandoned deploy would otherwise keep
			// inflating entries after the caller has gone.
			if err := gctx.Err(); err != nil {
				return err
			}
			fe, n, err := u.one(gctx, t, e, dropID, deployID, limits)
			if err != nil {
				return err
			}
			fe.Reserved = e.Path == connector.QueriesPath
			mu.Lock()
			defer mu.Unlock()
			total += n
			if total > limits.MaxTotalBytes {
				return invalid("uncompressed total exceeded the limit of %d bytes during upload", limits.MaxTotalBytes)
			}
			if limits.QuotaBytes > 0 && total > limits.QuotaBytes {
				return invalid("uncompressed total exceeded your storage quota with %d bytes left during upload", limits.QuotaBytes)
			}
			m.Files[e.Path] = fe
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	m.FileCount = len(m.Files)
	m.TotalBytes = total
	if _, ok := m.Files["index.html"]; !ok {
		m.Warnings = append(m.Warnings, "No index.html at the site root")
	} else {
		m.Title, m.Description = pageMetaOf(ctx, t, insp)
	}
	body, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if err := u.put(ctx, ManifestKey(dropID, deployID), bytes.NewReader(body), int64(len(body)), "application/json"); err != nil {
		return nil, fmt.Errorf("write manifest: %w", err)
	}
	return m, nil
}

// one inflates a single entry to a spool file, then uploads that file. The spool is what lets the
// store be handed an exact size it can verify: the bytes are counted before the first one is sent.
func (u *Uploader) one(ctx context.Context, t Tree, e Entry, dropID, deployID string, limits Limits) (FileEntry, int64, error) {
	rc, err := t.Open(ctx, e.Path)
	if err != nil {
		return FileEntry{}, 0, fmt.Errorf("open %s: %w", e.Path, err)
	}
	// The zip entry reader is read-only, so its close reports nothing about the bytes already read.
	defer func() { _ = rc.Close() }()
	spool, err := os.CreateTemp(u.SpoolDir, "inflate-*")
	if err != nil {
		return FileEntry{}, 0, err
	}
	// Both are best effort. This function has its result by the time these run, and neither a failed
	// close nor a failed removal changes it or is something a caller could act on. A spool file that
	// survives a failed removal is bounded to one process lifetime, because the spool directory is
	// emptied at startup.
	defer func() { _ = os.Remove(spool.Name()) }()
	defer func() { _ = spool.Close() }()

	n, sum, sniff, err := inflate(rc, e.DeclaredSize, limits.MaxFileBytes, spool)
	if err != nil {
		var ve *ValidationError
		if errors.As(err, &ve) {
			return FileEntry{}, 0, invalid("%s: %s", e.Path, ve.Msg)
		}
		// archive/zip's own reader is what an entry that disagrees with its central directory hits
		// first: ErrFormat when the stream runs past the declared size, io.ErrUnexpectedEOF when it
		// stops short, ErrChecksum when the CRC does not match. All three describe the client's
		// archive, not this server, so they carry the 422 that inflate's own counters would have.
		// Only the inflate step is mapped: the same errors out of Put would be a storage fault.
		if errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) {
			return FileEntry{}, 0, invalid("%s: compressed data does not match its directory entry", e.Path)
		}
		return FileEntry{}, 0, fmt.Errorf("inflate %s: %w", e.Path, err)
	}
	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return FileEntry{}, 0, err
	}
	ct := ContentTypeFor(e.Path, sniff)
	if err := u.put(ctx, ObjectKey(dropID, deployID, e.Path), spool, n, ct); err != nil {
		return FileEntry{}, 0, fmt.Errorf("upload %s: %w", e.Path, err)
	}
	return FileEntry{Size: n, SHA256: sum, ContentType: ct}, n, nil
}

func (u *Uploader) put(ctx context.Context, key string, r io.Reader, size int64, ct string) error {
	start := time.Now()
	err := u.Blob.Put(ctx, key, r, size, blob.PutOptions{ContentType: ct})
	if u.Metrics != nil {
		u.Metrics.ObserveBlob("put", time.Since(start), err)
	}
	return err
}

// DeleteDeployObjects removes everything under one deploy prefix in 1000-key batches.
func DeleteDeployObjects(ctx context.Context, b blob.Store, dropID, deployID string) error {
	return deletePrefix(ctx, b, DeployPrefix(dropID, deployID))
}

// DeleteDropObjects removes everything under a drop prefix.
func DeleteDropObjects(ctx context.Context, b blob.Store, dropID string) error {
	return deletePrefix(ctx, b, DropPrefix(dropID))
}

func deletePrefix(ctx context.Context, b blob.Store, prefix string) error {
	var batch []string
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := b.Delete(ctx, batch)
		batch = batch[:0]
		return err
	}
	err := b.List(ctx, prefix, func(i blob.Info) error {
		batch = append(batch, i.Key)
		if len(batch) == 1000 {
			return flush()
		}
		return nil
	})
	if err != nil {
		return err
	}
	return flush()
}

// pageMetaOf opens the root index.html a second time, after it has been uploaded, and reads what it
// says about itself. A page that cannot be opened says nothing: the version is already stored, and
// a name is not worth failing it over.
func pageMetaOf(ctx context.Context, t Tree, insp *Inspection) (title, description string) {
	for _, e := range insp.Entries {
		if e.Path != "index.html" {
			continue
		}
		rc, err := t.Open(ctx, e.Path)
		if err != nil {
			return "", ""
		}
		defer func() { _ = rc.Close() }()
		return PageMeta(rc)
	}
	return "", ""
}
