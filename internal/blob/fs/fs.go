// Package fs implements blob.Store on a local directory: <root>/objects/<key> holds an object's
// bytes, <root>/meta/<key> holds its content type, and <root>/tmp holds writes in progress.
// Intended for development and tests.
package fs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/dropshelf/dropshelf/internal/blob"
)

const (
	objectsDir = "objects"
	metaDir    = "meta"
	// tmpDir holds half written files. It is outside objects/ so that a key beginning with the
	// scratch prefix cannot be confused with a write in progress, and so List needs no filter.
	tmpDir = "tmp"

	tmpPrefix = "put-"
	dirPerm   = 0o755
	filePerm  = 0o644
)

type FS struct {
	objects string
	meta    string
	tmp     string
}

// New creates the directories if needed.
func New(root string) (*FS, error) {
	f := &FS{
		objects: filepath.Join(root, objectsDir),
		meta:    filepath.Join(root, metaDir),
		tmp:     filepath.Join(root, tmpDir),
	}
	for _, d := range []string{f.objects, f.meta, f.tmp} {
		if err := os.MkdirAll(d, dirPerm); err != nil {
			return nil, fmt.Errorf("fs: %w", err)
		}
	}
	return f, nil
}

func (f *FS) paths(key string) (obj, meta string, err error) {
	if err := blob.ValidateKey(key); err != nil {
		return "", "", err
	}
	rel := filepath.FromSlash(key)
	return filepath.Join(f.objects, rel), filepath.Join(f.meta, rel), nil
}

func (f *FS) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) error {
	obj, meta, err := f.paths(key)
	if err != nil {
		return err
	}
	for _, p := range []string{obj, meta} {
		if err := os.MkdirAll(filepath.Dir(p), dirPerm); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(f.tmp, tmpPrefix+"*")
	if err != nil {
		return err
	}
	n, err := io.Copy(tmp, r)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = fmt.Errorf("fs: wrote %d bytes, expected %d", n, size)
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), filePerm)
	}
	// On every failure below, the scratch file is removed on a best effort basis: the error being
	// returned is what went wrong, and a scratch file that also resists removal adds nothing a caller
	// could act on. It is left under tmp/, which List does not read and no key can name.
	if err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	// The metadata lands first. An interruption between the two renames leaves an unreferenced meta
	// file, which nothing reads, rather than a readable object whose content type is missing.
	if err := writeFileAtomic(f.tmp, meta, []byte(opts.ContentType)); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), obj); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// writeFileAtomic writes data through a scratch file in scratch, so a reader of path sees either
// the old contents or the new ones, never a half written file. scratch and path must share a
// filesystem, which they do because both live under the store root.
func writeFileAtomic(scratch, path string, data []byte) error {
	tmp, err := os.CreateTemp(scratch, tmpPrefix+"*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), filePerm)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		// Best effort for the same reason as in Put: err is what the caller needs.
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// notFound reports whether an operating system error means no object is stored at that key. A path
// component that is itself a file reports ENOTDIR rather than ErrNotExist, and either way the key
// names nothing.
func notFound(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// stat returns the object's info and the path holding its bytes. A key naming a directory is not an
// object, and the content type is best effort: an object whose meta file is gone still reads.
func (f *FS) stat(key string) (*blob.Info, string, error) {
	obj, meta, err := f.paths(key)
	if err != nil {
		return nil, "", err
	}
	st, err := os.Stat(obj)
	if notFound(err) {
		return nil, "", blob.ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	if st.IsDir() {
		return nil, "", blob.ErrNotFound
	}
	ct, _ := os.ReadFile(meta)
	return &blob.Info{Key: key, Size: st.Size(), ContentType: string(ct), ModTime: st.ModTime()}, obj, nil
}

// Health establishes that the three directories New created are still there and are still
// directories. That is this driver's version of "the bucket exists": a root on a mount that went
// away, or a path replaced by a file, is the shape a missing bucket takes here, and Head would
// report both as a missing object.
//
// It stops at the directory entries and does not attempt a write. The spool probe in
// internal/server already writes a file per readiness cycle, and it does so because Docker's tmpfs
// remount trap makes an unwritable spool a real and recurring failure; nothing analogous is known
// for the blob root, and one stat per directory is what keeps this affordable at the kubelet's
// interval on every replica.
func (f *FS) Health(ctx context.Context) error {
	for _, d := range []string{f.objects, f.meta, f.tmp} {
		st, err := os.Stat(d)
		if err != nil {
			return fmt.Errorf("fs: %w", err)
		}
		if !st.IsDir() {
			return fmt.Errorf("fs: %s is not a directory", d)
		}
	}
	return nil
}

// Copy reads the source object and writes it through Put, so the destination appears whole or not
// at all, as every write here does.
func (f *FS) Copy(ctx context.Context, from, to string, opts blob.PutOptions) error {
	obj, _, err := f.paths(from)
	if err != nil {
		return err
	}
	src, err := os.Open(obj)
	if errors.Is(err, fs.ErrNotExist) {
		return blob.ErrNotFound
	}
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	st, err := src.Stat()
	if err != nil {
		return err
	}
	return f.Put(ctx, to, src, st.Size(), opts)
}

func (f *FS) Head(ctx context.Context, key string) (*blob.Info, error) {
	info, _, err := f.stat(key)
	return info, err
}

func (f *FS) Get(ctx context.Context, key string, opts blob.GetOptions) (*blob.Object, error) {
	info, obj, err := f.stat(key)
	if err != nil {
		return nil, err
	}
	fh, err := os.Open(obj)
	if err != nil {
		if notFound(err) {
			return nil, blob.ErrNotFound // deleted between the stat and the open
		}
		return nil, err
	}
	var body io.ReadCloser = fh
	if rg := opts.Range; rg != nil {
		if rg.Start < 0 || rg.Start >= info.Size {
			// The handle was only opened for reading and nothing has been read from it, so closing it
			// can report nothing the caller needs alongside the error being returned.
			_ = fh.Close()
			return nil, fmt.Errorf("fs: range start %d outside object of %d bytes", rg.Start, info.Size)
		}
		end := rg.End
		if end < 0 || end >= info.Size {
			end = info.Size - 1
		}
		if _, err := fh.Seek(rg.Start, io.SeekStart); err != nil {
			_ = fh.Close()
			return nil, err
		}
		body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(fh, end-rg.Start+1), fh}
	}
	// Info describes the whole object even when Body holds only part of it.
	return &blob.Object{Info: *info, Body: body}, nil
}

func (f *FS) Delete(ctx context.Context, keys []string) error {
	for _, key := range keys {
		obj, meta, err := f.paths(key)
		if err != nil {
			return err
		}
		// Bytes first: an interruption leaves an unreferenced meta file, never the reverse.
		for _, p := range []string{obj, meta} {
			if err := os.Remove(p); err != nil && !notFound(err) {
				return err
			}
		}
	}
	return nil
}

func (f *FS) List(ctx context.Context, prefix string, fn func(blob.Info) error) error {
	// Walk the deepest directory that fully contains the prefix, then filter by string prefix.
	dir := f.objects
	if i := strings.LastIndex(prefix, "/"); i >= 0 {
		dir = filepath.Join(f.objects, filepath.FromSlash(prefix[:i]))
		// The prefix is not a key, so ValidateKey does not apply, but its directory part must still
		// not climb out of the store.
		if dir != f.objects && !strings.HasPrefix(dir, f.objects+string(filepath.Separator)) {
			return fmt.Errorf("fs: prefix %q escapes the store root", prefix)
		}
	}
	if _, err := os.Stat(dir); notFound(err) {
		return nil // nothing is stored under that prefix
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(f.objects, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if !strings.HasPrefix(key, prefix) {
			return nil
		}
		info, _, err := f.stat(key)
		if errors.Is(err, blob.ErrNotFound) {
			return nil // deleted while walking
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return fn(*info)
	})
}
