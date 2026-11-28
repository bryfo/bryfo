package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"bryfo/internal/netguard"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// BackendAwareStore allows DedupStore to route reads, deletes, and presigned URLs to the
// physical backend ("local" or "s3") recorded on each blob_objects row, enabling zero-downtime
// runtime switching between LocalStore and S3Store without breaking previously stored blobs.
type BackendAwareStore interface {
	FixedKeyStore
	OpenFromBackend(backend, key string) (io.ReadCloser, error)
	DeleteFromBackend(backend, key string) error
	PresignFromBackend(ctx context.Context, backend, key string, ttl time.Duration, filename, contentType string, forceAttachment bool) (string, error)
}

type dynamicState struct {
	activeBackend string // "local" | "s3"
	s3            *S3Store
	s3Cfg         S3Config
}

// DynamicStore wraps a permanent LocalStore and an optional hot-swappable S3Store behind an atomic pointer.
type DynamicStore struct {
	local *LocalStore
	state atomic.Pointer[dynamicState]
}

func NewDynamicStore(local *LocalStore) *DynamicStore {
	d := &DynamicStore{local: local}
	d.state.Store(&dynamicState{activeBackend: "local"})
	return d
}

// NewSafeS3Store constructs an S3Store whose HTTP transport enforces netguard SSRF socket validation.
func NewSafeS3Store(ctx context.Context, cfg S3Config, allowPrivate bool) (*S3Store, error) {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{
			Transport: &http.Transport{
				DialContext:           netguard.NewSafeDialContext(30*time.Second, allowPrivate),
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 60 * time.Second,
				IdleConnTimeout:       90 * time.Second,
				MaxIdleConns:          64,
			},
		}
	}
	return NewS3Store(ctx, cfg)
}

// ProbeS3Store verifies Put, Get, and Delete permissions on an S3Store using a short-lived healthcheck object.
func ProbeS3Store(ctx context.Context, st *S3Store) error {
	if st == nil {
		return fmt.Errorf("storage.ProbeS3Store: nil s3 store")
	}
	probeKey := ".bryfo-healthcheck-" + uuid.NewString()
	payload := []byte("bryfo-storage-probe")
	if err := st.PutKey(probeKey, payload); err != nil {
		return fmt.Errorf("put probe object failed: %w", err)
	}
	defer func() { _ = st.Delete(probeKey) }()

	rc, err := st.Open(probeKey)
	if err != nil {
		return fmt.Errorf("read probe object failed: %w", err)
	}
	got, readErr := io.ReadAll(io.LimitReader(rc, 64))
	_ = rc.Close()
	if readErr != nil {
		return fmt.Errorf("stream probe object failed: %w", readErr)
	}
	if !bytes.Equal(got, payload) {
		return fmt.Errorf("probe object content mismatch")
	}
	if err := st.Delete(probeKey); err != nil {
		return fmt.Errorf("delete probe object failed: %w", err)
	}
	return nil
}

// CountActiveBlobsByBackend returns how many deduplicated blob_objects rows (including ref_count = 0
// tombstones awaiting two-phase GC physical deletion) still reference a given storage backend.
func CountActiveBlobsByBackend(ctx context.Context, pool *pgxpool.Pool, backend string) (int64, error) {
	if pool == nil {
		return 0, nil
	}
	var cnt int64
	err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM blob_objects
		WHERE storage_backend = $1
	`, strings.ToLower(strings.TrimSpace(backend))).Scan(&cnt)
	return cnt, err
}

// SetLocal switches new writes to LocalStore while optionally retaining any previously configured S3Store
// so existing S3-backed blobs continue to open cleanly.
func (d *DynamicStore) SetLocal(clearS3 bool) {
	if d == nil {
		return
	}
	cur := d.state.Load()
	next := &dynamicState{activeBackend: "local"}
	if !clearS3 && cur != nil {
		next.s3 = cur.s3
		next.s3Cfg = cur.s3Cfg
	}
	d.state.Store(next)
}

// SetS3 hot-swaps the S3Store configuration and optionally activates "s3" for new writes.
func (d *DynamicStore) SetS3(s3Store *S3Store, cfg S3Config, activate bool) {
	if d == nil {
		return
	}
	mode := "local"
	if activate && s3Store != nil {
		mode = "s3"
	}
	d.state.Store(&dynamicState{
		activeBackend: mode,
		s3:            s3Store,
		s3Cfg:         cfg,
	})
}

func (d *DynamicStore) ActiveS3Config() (S3Config, bool) {
	if d == nil {
		return S3Config{}, false
	}
	st := d.state.Load()
	if st == nil || st.s3 == nil {
		return S3Config{}, false
	}
	return st.s3Cfg, true
}

func (d *DynamicStore) BackendName() string {
	if d == nil {
		return "local"
	}
	st := d.state.Load()
	if st != nil && st.activeBackend == "s3" && st.s3 != nil {
		return "s3"
	}
	return "local"
}

func (d *DynamicStore) Put(userID, category string, data []byte) (string, error) {
	st := d.state.Load()
	if st != nil && st.activeBackend == "s3" && st.s3 != nil {
		return st.s3.Put(userID, category, data)
	}
	if d.local == nil {
		return "", fmt.Errorf("storage.DynamicStore: local store unavailable")
	}
	return d.local.Put(userID, category, data)
}

func (d *DynamicStore) PutKey(key string, data []byte) error {
	st := d.state.Load()
	if st != nil && st.activeBackend == "s3" && st.s3 != nil {
		return st.s3.PutKey(key, data)
	}
	if d.local == nil {
		return fmt.Errorf("storage.DynamicStore: local store unavailable")
	}
	return d.local.PutKey(key, data)
}

func (d *DynamicStore) Open(key string) (io.ReadCloser, error) {
	st := d.state.Load()
	if st != nil && st.activeBackend == "s3" && st.s3 != nil {
		rc, err := st.s3.Open(key)
		if err == nil || d.local == nil {
			return rc, err
		}
		if lrc, lErr := d.local.Open(key); lErr == nil {
			return lrc, nil
		}
		return nil, err
	}
	if d.local != nil {
		rc, err := d.local.Open(key)
		if err == nil || st == nil || st.s3 == nil {
			return rc, err
		}
		if src, sErr := st.s3.Open(key); sErr == nil {
			return src, nil
		}
		return nil, err
	}
	return nil, fmt.Errorf("storage.DynamicStore.Open: no backend available")
}

func (d *DynamicStore) OpenFromBackend(backend, key string) (io.ReadCloser, error) {
	st := d.state.Load()
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case "s3":
		if st != nil && st.s3 != nil {
			return st.s3.Open(key)
		}
		return nil, fmt.Errorf("storage.DynamicStore: s3 backend not configured for key %q", key)
	case "local":
		if d.local != nil {
			return d.local.Open(key)
		}
		return nil, fmt.Errorf("storage.DynamicStore: local backend unavailable for key %q", key)
	default:
		return d.Open(key)
	}
}

func (d *DynamicStore) Delete(key string) error {
	st := d.state.Load()
	if st != nil && st.activeBackend == "s3" && st.s3 != nil {
		err := st.s3.Delete(key)
		if d.local != nil {
			_ = d.local.Delete(key)
		}
		return err
	}
	if d.local != nil {
		return d.local.Delete(key)
	}
	return nil
}

func (d *DynamicStore) DeleteFromBackend(backend, key string) error {
	st := d.state.Load()
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case "s3":
		if st != nil && st.s3 != nil {
			return st.s3.Delete(key)
		}
		return fmt.Errorf("storage.DynamicStore: s3 backend not configured for delete %q", key)
	case "local":
		if d.local != nil {
			return d.local.Delete(key)
		}
		return nil
	default:
		return d.Delete(key)
	}
}

func (d *DynamicStore) Walk(fn func(key string, modTime time.Time, size int64) error) error {
	st := d.state.Load()
	if st != nil && st.activeBackend == "s3" && st.s3 != nil {
		return st.s3.Walk(fn)
	}
	if d.local != nil {
		return d.local.Walk(fn)
	}
	return nil
}

func (d *DynamicStore) WalkContext(ctx context.Context, fn func(key string, modTime time.Time, size int64) error) error {
	st := d.state.Load()
	if st != nil && st.activeBackend == "s3" && st.s3 != nil {
		return st.s3.WalkContext(ctx, fn)
	}
	if d.local != nil {
		return d.local.Walk(fn)
	}
	return nil
}

func (d *DynamicStore) PresignGetURL(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return d.PresignGetURLWithHeaders(ctx, key, ttl, "", "", true)
}

func (d *DynamicStore) PresignGetURLWithHeaders(ctx context.Context, key string, ttl time.Duration, filename, contentType string, forceAttachment bool) (string, error) {
	st := d.state.Load()
	if st != nil && st.activeBackend == "s3" && st.s3 != nil {
		return st.s3.PresignGetURLWithHeaders(ctx, key, ttl, filename, contentType, forceAttachment)
	}
	return "", nil
}

func (d *DynamicStore) PresignFromBackend(ctx context.Context, backend, key string, ttl time.Duration, filename, contentType string, forceAttachment bool) (string, error) {
	if strings.ToLower(strings.TrimSpace(backend)) != "s3" {
		return "", nil
	}
	st := d.state.Load()
	if st != nil && st.s3 != nil {
		return st.s3.PresignGetURLWithHeaders(ctx, key, ttl, filename, contentType, forceAttachment)
	}
	return "", nil
}
