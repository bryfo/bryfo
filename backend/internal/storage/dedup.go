package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"bryfo/internal/dbx"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PutKey 使 LocalStore 满足 FixedKeyStore，支持内容寻址路径幂等写入。
func (s *LocalStore) PutKey(key string, data []byte) error {
	fullPath, err := s.resolve(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(fullPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("storage.PutKey: mkdir %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("storage.PutKey: create temp: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("storage.PutKey: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("storage.PutKey: close: %w", err)
	}
	if err := os.Rename(tmpName, fullPath); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("storage.PutKey: rename: %w", err)
	}
	return nil
}

func (s *LocalStore) BackendName() string {
	return "local"
}

// DedupStats 汇总全站 SHA-256 去重与冷热缓存统计（供 /admin/infra 展示）。
type DedupStats struct {
	Backend          string `json:"backend"`
	UniqueObjects    int64  `json:"unique_objects"`
	TotalReferences  int64  `json:"total_references"`
	StoredBytes      int64  `json:"stored_bytes"`
	LogicalBytes     int64  `json:"logical_bytes"`
	SavedBytes       int64  `json:"saved_bytes"`
	EphemeralObjects int64  `json:"ephemeral_objects"`
}

// DirectDeleteStore allows maintenance GC to remove physical blobs after deleting blob_objects tombstones.
type DirectDeleteStore interface {
	DeleteDirect(key string) error
}

// BackendDirectDeleteStore extends DirectDeleteStore so two-phase tombstone GC deletes physical
// objects from the exact backend ("local" or "s3") recorded on each blob_objects row.
type BackendDirectDeleteStore interface {
	DirectDeleteStore
	DeleteDirectFromBackend(backend, key string) error
}

// DedupStore 在任意底层 Store（LocalStore / S3Store）之上提供基于 blob_objects 的
// SHA-256 跨邮件内容去重与引用计数管理（兼容 PostgreSQL 与 SQLite）。
type DedupStore struct {
	inner      FixedKeyStore
	db         dbx.DB
	onDedupHit func()
}

func NewDedupStore(inner FixedKeyStore, db *pgxpool.Pool, onDedupHit func()) *DedupStore {
	return NewDedupStoreWithDB(inner, dbx.WrapPG(db), onDedupHit)
}

func NewDedupStoreWithDB(inner FixedKeyStore, db dbx.DB, onDedupHit func()) *DedupStore {
	return &DedupStore{
		inner:      inner,
		db:         db,
		onDedupHit: onDedupHit,
	}
}

func ContentAddressedKey(shaHex string) string {
	if len(shaHex) < 4 {
		return path.Join("sha256", shaHex)
	}
	return path.Join("sha256", shaHex[:2], shaHex[2:4], shaHex)
}

func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (d *DedupStore) BackendName() string {
	if d.inner == nil {
		return "local"
	}
	return d.inner.BackendName()
}

// DynamicInner returns the underlying *DynamicStore when configured, enabling admin endpoints to hot-swap storage.
func (d *DedupStore) DynamicInner() *DynamicStore {
	if d == nil {
		return nil
	}
	if dyn, ok := d.inner.(*DynamicStore); ok {
		return dyn
	}
	return nil
}

func (d *DedupStore) Put(userID, category string, data []byte) (string, error) {
	return d.putWithMode(userID, category, data, false)
}

// PutEphemeral 写入按需拉取产生的短期缓存对象；若已存在永久对象则只增引用计数而不降级为临时对象。
func (d *DedupStore) PutEphemeral(userID, category string, data []byte) (string, error) {
	return d.putWithMode(userID, category, data, true)
}

func (d *DedupStore) putWithMode(userID, category string, data []byte, ephemeral bool) (string, error) {
	if d.db == nil {
		return d.inner.Put(userID, category, data)
	}
	sha := SHA256Hex(data)
	key := ContentAddressedKey(sha)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	now := dbx.NowUTC()

	// 先尝试命中已存在且 ref_count > 0 的对象，命中即可直接跳过底层上传实现零冗余 I/O
	var existingKey string
	err := d.db.QueryRow(ctx, `
		UPDATE blob_objects
		SET ref_count = ref_count + 1,
		    zeroed_at = NULL,
		    is_ephemeral_cache = CASE WHEN $2 = FALSE THEN FALSE ELSE is_ephemeral_cache END,
		    last_accessed_at = $3
		WHERE sha256 = $1 AND ref_count > 0
		RETURNING storage_key
	`, sha, ephemeral, now).Scan(&existingKey)
	if err == nil && existingKey != "" {
		if d.onDedupHit != nil {
			d.onDedupHit()
		}
		return existingKey, nil
	}

	// 未命中（或已处于 ref_count = 0 墓碑状态）：在事务内先锁定/复活行，再确保底层对象落盘，避免与 GC 竞态
	tx, err := d.db.BeginWrite(ctx)
	if err != nil {
		return "", fmt.Errorf("storage.DedupStore.Put: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevBackend string
	var prevRefCount int
	hasPrev := false
	if err := tx.QueryRow(ctx, `
		SELECT storage_backend, ref_count
		FROM blob_objects
		WHERE sha256 = $1`+tx.Dialect().ForUpdate(), sha).Scan(&prevBackend, &prevRefCount); err == nil {
		hasPrev = true
	} else if !dbx.IsNoRows(err) {
		return "", fmt.Errorf("storage.DedupStore.Put: lock blob_objects: %w", err)
	}

	targetBackend := d.inner.BackendName()
	var storedKey string
	var refCount int
	inserted := !hasPrev
	err = tx.QueryRow(ctx, `
		INSERT INTO blob_objects (sha256, storage_backend, storage_key, size_bytes, ref_count, zeroed_at, is_ephemeral_cache, last_accessed_at, created_at)
		VALUES ($1, $2, $3, $4, 1, NULL, $5, $6, $6)
		ON CONFLICT (sha256) DO UPDATE SET
			storage_backend = CASE WHEN blob_objects.ref_count <= 0 THEN EXCLUDED.storage_backend ELSE blob_objects.storage_backend END,
			ref_count = blob_objects.ref_count + 1,
			zeroed_at = NULL,
			is_ephemeral_cache = CASE WHEN EXCLUDED.is_ephemeral_cache = FALSE THEN FALSE ELSE blob_objects.is_ephemeral_cache END,
			last_accessed_at = $6
		RETURNING storage_key, ref_count
	`, sha, targetBackend, key, int64(len(data)), ephemeral, now).Scan(&storedKey, &refCount)
	if err != nil {
		return "", fmt.Errorf("storage.DedupStore.Put: upsert blob_objects: %w", err)
	}
	if inserted || refCount <= 1 {
		if err := d.inner.PutKey(storedKey, data); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("storage.DedupStore.Put: commit: %w", err)
	}
	if hasPrev && prevRefCount <= 0 && prevBackend != "" && !strings.EqualFold(prevBackend, targetBackend) {
		if ba, ok := d.inner.(BackendAwareStore); ok {
			_ = ba.DeleteFromBackend(prevBackend, storedKey)
		}
	}
	if !inserted && refCount > 1 && d.onDedupHit != nil {
		d.onDedupHit()
	}
	return storedKey, nil
}

func (d *DedupStore) Open(key string) (io.ReadCloser, error) {
	if d.db != nil && strings.HasPrefix(key, "sha256/") {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var backend string
		err := d.db.QueryRow(ctx, `
			UPDATE blob_objects
			SET last_accessed_at = $2
			WHERE storage_key = $1
			RETURNING storage_backend
		`, key, dbx.NowUTC()).Scan(&backend)
		cancel()
		if err == nil && backend != "" {
			if ba, ok := d.inner.(BackendAwareStore); ok {
				return ba.OpenFromBackend(backend, key)
			}
		}
	}
	return d.inner.Open(key)
}

func (d *DedupStore) Delete(key string) error {
	if key == "" {
		return nil
	}
	if d.db == nil {
		return d.inner.Delete(key)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var remaining int
	now := dbx.NowUTC()
	err := d.db.QueryRow(ctx, `
		UPDATE blob_objects
		SET ref_count = CASE WHEN ref_count > 1 THEN ref_count - 1 ELSE 0 END,
		    zeroed_at = CASE WHEN ref_count <= 1 THEN COALESCE(zeroed_at, $2) ELSE NULL END
		WHERE storage_key = $1
		RETURNING ref_count
	`, key, now).Scan(&remaining)
	if dbx.IsNoRows(err) {
		// 兼容旧版非去重 key 直接删除
		return d.inner.Delete(key)
	}
	if err != nil {
		return fmt.Errorf("storage.DedupStore.Delete: decrement ref_count: %w", err)
	}
	// 两阶段墓碑：归零后不立即同步删除底层对象，交由 GC SweepZeroedBlobs 宽限期后物理清理
	return nil
}

// DeleteDirect 绕过引用计数表直接删除底层物理对象，专供两阶段墓碑 GC 清理调用。
func (d *DedupStore) DeleteDirect(key string) error {
	if key == "" || d.inner == nil {
		return nil
	}
	return d.inner.Delete(key)
}

// DeleteDirectFromBackend 绕过引用计数表直接按记录所属物理后端（local / s3）删除底层对象，避免切回 local 后遗漏 S3 墓碑。
func (d *DedupStore) DeleteDirectFromBackend(backend, key string) error {
	if key == "" || d.inner == nil {
		return nil
	}
	if ba, ok := d.inner.(BackendAwareStore); ok && strings.TrimSpace(backend) != "" {
		return ba.DeleteFromBackend(backend, key)
	}
	return d.inner.Delete(key)
}

// Walk 透传底层 WalkableStore（用于 LocalStore / S3Store 孤儿文件 GC）。
func (d *DedupStore) Walk(fn func(key string, modTime time.Time, size int64) error) error {
	if walkable, ok := d.inner.(WalkableStore); ok {
		return walkable.Walk(fn)
	}
	return nil
}

// WalkContext 透传支持上下文取消的 WalkContext 调用。
func (d *DedupStore) WalkContext(ctx context.Context, fn func(key string, modTime time.Time, size int64) error) error {
	if wc, ok := d.inner.(interface {
		WalkContext(ctx context.Context, fn func(key string, modTime time.Time, size int64) error) error
	}); ok {
		return wc.WalkContext(ctx, fn)
	}
	return d.Walk(fn)
}

// PresignGetURL 透传底层 S3Store 的预签名 URL 能力。
func (d *DedupStore) PresignGetURL(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if ps, ok := d.inner.(PresignableStore); ok {
		return ps.PresignGetURL(ctx, key, ttl)
	}
	return "", nil
}

// PresignGetURLWithHeaders 透传带安全 Content-Disposition/Content-Type 响应头覆盖的预签名 URL。
func (d *DedupStore) PresignGetURLWithHeaders(
	ctx context.Context,
	key string,
	ttl time.Duration,
	filename, contentType string,
	forceAttachment bool,
) (string, error) {
	if ba, ok := d.inner.(BackendAwareStore); ok && d.db != nil && strings.HasPrefix(key, "sha256/") {
		var backend string
		qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := d.db.QueryRow(qctx, `SELECT storage_backend FROM blob_objects WHERE storage_key = $1`, key).Scan(&backend)
		cancel()
		if err == nil && backend != "" {
			return ba.PresignFromBackend(ctx, backend, key, ttl, filename, contentType, forceAttachment)
		}
	}
	if ps, ok := d.inner.(PresignWithHeadersStore); ok {
		return ps.PresignGetURLWithHeaders(ctx, key, ttl, filename, contentType, forceAttachment)
	}
	if ps, ok := d.inner.(PresignableStore); ok {
		return ps.PresignGetURL(ctx, key, ttl)
	}
	return "", nil
}

func (d *DedupStore) Stats(ctx context.Context) (*DedupStats, error) {
	st := &DedupStats{Backend: d.BackendName()}
	if d.db == nil {
		return st, nil
	}
	err := d.db.QueryRow(ctx, `
		SELECT COUNT(*),
		       COALESCE(SUM(ref_count), 0),
		       COALESCE(SUM(size_bytes), 0),
		       COALESCE(SUM(size_bytes * ref_count), 0),
		       COALESCE(SUM(CASE WHEN is_ephemeral_cache = TRUE THEN 1 ELSE 0 END), 0)
		FROM blob_objects
		WHERE ref_count > 0
	`).Scan(&st.UniqueObjects, &st.TotalReferences, &st.StoredBytes, &st.LogicalBytes, &st.EphemeralObjects)
	if err != nil {
		return st, err
	}
	if st.LogicalBytes > st.StoredBytes {
		st.SavedBytes = st.LogicalBytes - st.StoredBytes
	}
	return st, nil
}
