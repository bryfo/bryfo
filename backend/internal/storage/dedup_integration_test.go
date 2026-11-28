package storage_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"bryfo/internal/db"
	"bryfo/internal/queue"
	"bryfo/internal/storage"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func openStorageIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("BRYFO_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("BRYFO_TEST_DATABASE_URL not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("db.Connect: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := db.Migrate(ctx, pool, nil); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}
	return pool
}

func TestDedupLocalStoreUnitRefcountAndHelpers(t *testing.T) {
	local, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}

	// Interface compliance checks for DedupStore / LocalStore / GC integration.
	var _ storage.FixedKeyStore = local
	var _ storage.WalkableStore = local

	payload := []byte("deterministic-local-dedup-unit-payload")
	sha := storage.SHA256Hex(payload)
	if len(sha) != 64 {
		t.Fatalf("SHA256Hex len = %d, want 64", len(sha))
	}
	wantKey := fmt.Sprintf("sha256/%s/%s/%s", sha[:2], sha[2:4], sha)
	if gotKey := storage.ContentAddressedKey(sha); gotKey != wantKey {
		t.Fatalf("ContentAddressedKey = %q, want %q", gotKey, wantKey)
	}
	if shortKey := storage.ContentAddressedKey("abc"); shortKey != "sha256/abc" {
		t.Fatalf("short ContentAddressedKey = %q, want sha256/abc", shortKey)
	}

	// PutKey must be idempotent for identical content-addressed keys.
	if err := local.PutKey(wantKey, payload); err != nil {
		t.Fatalf("PutKey #1: %v", err)
	}
	if err := local.PutKey(wantKey, payload); err != nil {
		t.Fatalf("PutKey #2: %v", err)
	}

	ds := storage.NewDedupStore(local, nil, nil)
	var _ storage.DirectDeleteStore = ds
	if ds.BackendName() != "local" {
		t.Fatalf("BackendName = %q, want local", ds.BackendName())
	}

	// Without a DB pool, DedupStore cleanly falls back to LocalStore semantics.
	k1, err := ds.Put("user-local", "att", payload)
	if err != nil {
		t.Fatalf("DedupStore(nil DB).Put: %v", err)
	}
	k2, err := ds.PutEphemeral("user-local", "att_cache", payload)
	if err != nil {
		t.Fatalf("DedupStore(nil DB).PutEphemeral: %v", err)
	}
	if k1 == "" || k2 == "" || k1 == k2 {
		t.Fatalf("expected distinct fallback LocalStore keys when db==nil, got %q and %q", k1, k2)
	}

	rc, err := ds.Open(k1)
	if err != nil {
		t.Fatalf("Open k1: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("Open k1 content mismatch: got=%q err=%v", got, err)
	}

	walked := 0
	if err := ds.Walk(func(_ string, _ time.Time, _ int64) error {
		walked++
		return nil
	}); err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if walked != 3 {
		t.Fatalf("walked %d blobs, want 3 (wantKey + k1 + k2)", walked)
	}

	stats, err := ds.Stats(context.Background())
	if err != nil {
		t.Fatalf("Stats(nil DB): %v", err)
	}
	if stats.Backend != "local" || stats.UniqueObjects != 0 || stats.TotalReferences != 0 {
		t.Fatalf("unexpected stats with nil DB: %+v", stats)
	}

	if err := ds.Delete(k1); err != nil {
		t.Fatalf("Delete k1: %v", err)
	}
	if _, err := ds.Open(k1); err == nil {
		t.Fatal("expected deleted fallback key k1 to fail Open")
	}
	if err := ds.DeleteDirect(k2); err != nil {
		t.Fatalf("DeleteDirect k2: %v", err)
	}
	if _, err := ds.Open(k2); err == nil {
		t.Fatal("expected deleted key k2 to fail Open")
	}
	if err := ds.DeleteDirect(wantKey); err != nil {
		t.Fatalf("DeleteDirect wantKey: %v", err)
	}
}

func TestDedupTwoPhaseTombstoneGCAndRefCountIntegration(t *testing.T) {
	pool := openStorageIntegrationPool(t)
	ctx := context.Background()

	local, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}

	var dedupHits int
	ds := storage.NewDedupStore(local, pool, func() {
		dedupHits++
	})

	uid := uuid.New()
	userEmail := fmt.Sprintf("dedup-integ-%s@example.com", uid.String())
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, display_name, role)
		VALUES ($1, $2, 'Dedup Test User', 'member')
	`, uid, userEmail); err != nil {
		t.Fatalf("insert test user: %v", err)
	}

	payload := []byte("bryfo-dedup-two-phase-gc-" + uuid.NewString())
	payloadSHA := storage.SHA256Hex(payload)

	reconcilePayload := []byte("bryfo-dedup-reconcile-" + uuid.NewString())
	reconcileSHA := storage.SHA256Hex(reconcilePayload)

	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanCtx, `DELETE FROM users WHERE id = $1`, uid)
		_, _ = pool.Exec(cleanCtx, `DELETE FROM blob_objects WHERE sha256 = ANY($1)`, []string{payloadSHA, reconcileSHA})
	})

	// 1. Deduplicated puts increment ref_count and avoid redundant disk writes.
	key1, err := ds.Put(uid.String(), "att", payload)
	if err != nil {
		t.Fatalf("Put #1: %v", err)
	}
	if key1 != storage.ContentAddressedKey(payloadSHA) || dedupHits != 0 {
		t.Fatalf("unexpected Put #1 result: key=%q hits=%d", key1, dedupHits)
	}

	key2, err := ds.Put(uid.String(), "att", payload)
	if err != nil {
		t.Fatalf("Put #2: %v", err)
	}
	if key2 != key1 || dedupHits != 1 {
		t.Fatalf("unexpected Put #2 result: key=%q hits=%d", key2, dedupHits)
	}

	// PutEphemeral on a permanent object increments ref_count without downgrading is_ephemeral_cache.
	key3, err := ds.PutEphemeral(uid.String(), "att_cache", payload)
	if err != nil {
		t.Fatalf("PutEphemeral: %v", err)
	}
	if key3 != key1 || dedupHits != 2 {
		t.Fatalf("unexpected PutEphemeral result: key=%q hits=%d", key3, dedupHits)
	}

	var refCount int
	var zeroedAt *time.Time
	var isEphemeral bool
	if err := pool.QueryRow(ctx, `
		SELECT ref_count, zeroed_at, is_ephemeral_cache
		FROM blob_objects WHERE sha256 = $1
	`, payloadSHA).Scan(&refCount, &zeroedAt, &isEphemeral); err != nil {
		t.Fatalf("query blob_objects after puts: %v", err)
	}
	if refCount != 3 || zeroedAt != nil || isEphemeral {
		t.Fatalf("blob_objects = (ref=%d, zeroed=%v, ephem=%v), want (3, nil, false)", refCount, zeroedAt, isEphemeral)
	}

	// 2. Decrementing down to 1 keeps zeroed_at NULL and physical blob readable.
	for i := 0; i < 2; i++ {
		if err := ds.Delete(key1); err != nil {
			t.Fatalf("Delete #%d: %v", i+1, err)
		}
	}
	if err := pool.QueryRow(ctx, `
		SELECT ref_count, zeroed_at FROM blob_objects WHERE sha256 = $1
	`, payloadSHA).Scan(&refCount, &zeroedAt); err != nil {
		t.Fatalf("query blob_objects after 2 deletes: %v", err)
	}
	if refCount != 1 || zeroedAt != nil {
		t.Fatalf("after 2 deletes: ref_count=%d zeroed_at=%v, want 1 and nil", refCount, zeroedAt)
	}

	// 3. Final delete enters Phase 1 Tombstone (ref_count=0, zeroed_at set) while preserving disk blob during grace period.
	if err := ds.Delete(key1); err != nil {
		t.Fatalf("Delete #3 (tombstone): %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT ref_count, zeroed_at FROM blob_objects WHERE sha256 = $1
	`, payloadSHA).Scan(&refCount, &zeroedAt); err != nil {
		t.Fatalf("query blob_objects tombstone: %v", err)
	}
	if refCount != 0 || zeroedAt == nil {
		t.Fatalf("tombstone state: ref_count=%d zeroed_at=%v, want 0 and non-nil", refCount, zeroedAt)
	}

	rc, err := ds.Open(key1)
	if err != nil {
		t.Fatalf("expected physical blob to remain readable during grace period: %v", err)
	}
	_ = rc.Close()

	// Grace period guard: SweepZeroedBlobs must NOT delete freshly zeroed tombstones.
	sweptFresh, err := queue.SweepZeroedBlobs(ctx, pool, ds, nil)
	if err != nil {
		t.Fatalf("SweepZeroedBlobs (fresh): %v", err)
	}
	if sweptFresh != 0 {
		t.Fatalf("SweepZeroedBlobs deleted %d fresh tombstones inside grace period", sweptFresh)
	}

	// Resurrection from tombstone before grace period expires.
	revivedKey, err := ds.Put(uid.String(), "att", payload)
	if err != nil || revivedKey != key1 {
		t.Fatalf("Put resurrection: key=%q err=%v", revivedKey, err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT ref_count, zeroed_at FROM blob_objects WHERE sha256 = $1
	`, payloadSHA).Scan(&refCount, &zeroedAt); err != nil {
		t.Fatalf("query resurrected blob_objects: %v", err)
	}
	if refCount != 1 || zeroedAt != nil {
		t.Fatalf("resurrected state: ref_count=%d zeroed_at=%v, want 1 and nil", refCount, zeroedAt)
	}
	if err := ds.Delete(key1); err != nil {
		t.Fatalf("Delete to re-tombstone: %v", err)
	}

	// 4. Prepare a referenced blob in upload_blobs with drifted ref_count=0 to test DB row refcount reconciliation.
	recKey, err := ds.Put(uid.String(), "upload", reconcilePayload)
	if err != nil {
		t.Fatalf("Put reconcilePayload: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO upload_blobs (user_id, filename, content_type, size_bytes, blob_key)
		VALUES ($1, 'referenced.bin', 'application/octet-stream', $2, $3)
	`, uid, int64(len(reconcilePayload)), recKey); err != nil {
		t.Fatalf("insert upload_blobs reference: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE blob_objects
		SET ref_count = 0,
		    zeroed_at = now() - interval '5 minutes',
		    created_at = now() - interval '20 minutes',
		    last_accessed_at = now() - interval '20 minutes'
		WHERE sha256 = $1
	`, reconcileSHA); err != nil {
		t.Fatalf("simulate drifted blob_objects row: %v", err)
	}

	// Age the unreferenced tombstone past the 1-hour grace period.
	if _, err := pool.Exec(ctx, `
		UPDATE blob_objects
		SET zeroed_at = now() - interval '2 hours'
		WHERE sha256 = $1
	`, payloadSHA); err != nil {
		t.Fatalf("age tombstone zeroed_at: %v", err)
	}

	// 5. RunMaintenanceGC executes Phase 2 tombstone reclamation AND DB reference count reconciliation.
	gcStats, err := queue.RunMaintenanceGC(ctx, pool, ds, nil)
	if err != nil {
		t.Fatalf("RunMaintenanceGC: %v", err)
	}
	if gcStats.SweptZeroedBlobs < 1 {
		t.Fatalf("expected SweptZeroedBlobs >= 1, got %+v", gcStats)
	}
	if gcStats.ReconciledBlobRefs < 1 {
		t.Fatalf("expected ReconciledBlobRefs >= 1, got %+v", gcStats)
	}

	// Reclaimed tombstone row and physical file must both be gone.
	var dummy int
	err = pool.QueryRow(ctx, `SELECT 1 FROM blob_objects WHERE sha256 = $1`, payloadSHA).Scan(&dummy)
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected reclaimed blob_objects row deleted, got err=%v", err)
	}
	if _, err := ds.Open(key1); err == nil {
		t.Fatal("expected physical file for reclaimed tombstone to be removed from LocalStore")
	}

	// Referenced upload_blob row must be reconciled back to ref_count=1, zeroed_at=NULL, and remain readable.
	if err := pool.QueryRow(ctx, `
		SELECT ref_count, zeroed_at FROM blob_objects WHERE sha256 = $1
	`, reconcileSHA).Scan(&refCount, &zeroedAt); err != nil {
		t.Fatalf("query reconciled blob_objects: %v", err)
	}
	if refCount != 1 || zeroedAt != nil {
		t.Fatalf("reconciled blob_objects = (ref=%d, zeroed=%v), want (1, nil)", refCount, zeroedAt)
	}
	recReader, err := ds.Open(recKey)
	if err != nil {
		t.Fatalf("expected referenced blob to remain readable after GC: %v", err)
	}
	recBytes, err := io.ReadAll(recReader)
	_ = recReader.Close()
	if err != nil || !bytes.Equal(recBytes, reconcilePayload) {
		t.Fatalf("reconciled blob read mismatch: got=%q err=%v", recBytes, err)
	}
}
