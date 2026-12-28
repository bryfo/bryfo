package storage

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const copyBufSize = 32 * 1024

var copyBufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, copyBufSize)
		return &buf
	},
}

func copyWithPool(dst io.Writer, src io.Reader) (int64, error) {
	bufPtr := copyBufPool.Get().(*[]byte)
	defer copyBufPool.Put(bufPtr)
	return io.CopyBuffer(dst, src, *bufPtr)
}

type Store interface {
	Put(userID, category string, data []byte) (string, error)
	Open(key string) (io.ReadCloser, error)
	Delete(key string) error
}

// WalkableStore is optionally implemented by storage backends that support enumerating stored blobs (e.g. for orphan GC).
type WalkableStore interface {
	Store
	Walk(fn func(key string, modTime time.Time, size int64) error) error
}

type LocalStore struct {
	baseDir string
}

func NewLocalStore(baseDir string) (*LocalStore, error) {
	abs, err := filepath.Abs(baseDir)
	if err != nil {
		return nil, fmt.Errorf("storage.NewLocalStore: resolve path %q: %w", baseDir, err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("storage.NewLocalStore: mkdir %q: %w", abs, err)
	}
	return &LocalStore{baseDir: abs}, nil
}

// ProbeDirWritable verifies that dir can accept newly created files and removes the probe immediately.
func ProbeDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".write-probe-*")
	if err != nil {
		return fmt.Errorf("storage.ProbeDirWritable(%q): %w", dir, err)
	}
	probeName := f.Name()
	_ = f.Close()
	if rErr := os.Remove(probeName); rErr != nil && !os.IsNotExist(rErr) {
		return fmt.Errorf("storage.ProbeDirWritable(%q): remove probe: %w", dir, rErr)
	}
	return nil
}

// ProbeWritable checks whether the local blob directory is writable by the running process user.
func (s *LocalStore) ProbeWritable() error {
	return ProbeDirWritable(s.baseDir)
}

func (s *LocalStore) Put(userID, category string, data []byte) (string, error) {
	now := time.Now().UTC()
	key := filepath.ToSlash(filepath.Join(
		sanitizeSegment(userID),
		sanitizeSegment(category),
		now.Format("2006"),
		now.Format("01"),
		uuid.NewString(),
	))
	fullPath, err := s.resolve(key)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(fullPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("storage.Put: mkdir %q: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("storage.Put: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("storage.Put: write data: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("storage.Put: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, fullPath); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("storage.Put: rename temp file: %w", err)
	}
	return key, nil
}

// PutReader streams data from r into local blob storage using a pooled 32 KiB buffer.
func (s *LocalStore) PutReader(userID, category string, r io.Reader) (string, int64, error) {
	if r == nil {
		return "", 0, fmt.Errorf("storage.PutReader: reader is nil")
	}
	now := time.Now().UTC()
	key := filepath.ToSlash(filepath.Join(
		sanitizeSegment(userID),
		sanitizeSegment(category),
		now.Format("2006"),
		now.Format("01"),
		uuid.NewString(),
	))
	fullPath, err := s.resolve(key)
	if err != nil {
		return "", 0, err
	}
	dir := filepath.Dir(fullPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", 0, fmt.Errorf("storage.PutReader: mkdir %q: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", 0, fmt.Errorf("storage.PutReader: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	n, err := copyWithPool(tmp, r)
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("storage.PutReader: copy data: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("storage.PutReader: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, fullPath); err != nil {
		_ = os.Remove(tmpName)
		return "", 0, fmt.Errorf("storage.PutReader: rename temp file: %w", err)
	}
	return key, n, nil
}

func (s *LocalStore) Open(key string) (io.ReadCloser, error) {
	fullPath, err := s.resolve(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(fullPath)
	if err != nil {
		return nil, fmt.Errorf("storage.Open(%q): %w", key, err)
	}
	return f, nil
}

func (s *LocalStore) Delete(key string) error {
	if key == "" {
		return nil
	}
	fullPath, err := s.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("storage.Delete(%q): %w", key, err)
	}
	// Best-effort prune empty parent directories up to baseDir.
	dir := filepath.Dir(fullPath)
	for dir != s.baseDir && strings.HasPrefix(dir, s.baseDir+string(os.PathSeparator)) {
		if err := os.Remove(dir); err != nil {
			break
		}
		dir = filepath.Dir(dir)
	}
	return nil
}

// Walk visits every regular blob file stored under baseDir, yielding its normalized slash key, modTime, and size.
func (s *LocalStore) Walk(fn func(key string, modTime time.Time, size int64) error) error {
	return filepath.WalkDir(s.baseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(s.baseDir, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		return fn(filepath.ToSlash(rel), info.ModTime(), info.Size())
	})
}

func (s *LocalStore) resolve(key string) (string, error) {
	cleaned := filepath.Clean(filepath.FromSlash(key))
	if cleaned == "." || strings.HasPrefix(cleaned, "..") || filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("storage.resolve: invalid blob key %q", key)
	}
	full := filepath.Join(s.baseDir, cleaned)
	rel, err := filepath.Rel(s.baseDir, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("storage.resolve: path escapes base dir: %q", key)
	}
	return full, nil
}

func sanitizeSegment(seg string) string {
	seg = strings.TrimSpace(seg)
	seg = strings.ReplaceAll(seg, "/", "_")
	seg = strings.ReplaceAll(seg, "\\", "_")
	seg = strings.ReplaceAll(seg, "..", "_")
	if seg == "" {
		return "misc"
	}
	return seg
}
