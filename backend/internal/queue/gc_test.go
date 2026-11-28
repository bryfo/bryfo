package queue

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bryfo/internal/storage"
)

func TestSweepOrphanBlobs(t *testing.T) {
	dir := t.TempDir()
	st, err := storage.NewLocalStore(dir)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}

	refKey, err := st.Put("u1", "raw", []byte("referenced-old"))
	if err != nil {
		t.Fatalf("Put refKey: %v", err)
	}
	orphanOldKey, err := st.Put("u1", "raw", []byte("orphan-old"))
	if err != nil {
		t.Fatalf("Put orphanOldKey: %v", err)
	}
	orphanFreshKey, err := st.Put("u1", "raw", []byte("orphan-fresh"))
	if err != nil {
		t.Fatalf("Put orphanFreshKey: %v", err)
	}

	// Age refKey and orphanOldKey by 48 hours; keep orphanFreshKey recent (now).
	oldTime := time.Now().Add(-48 * time.Hour)
	for _, k := range []string{refKey, orphanOldKey} {
		full := filepath.Join(dir, filepath.FromSlash(k))
		if err := os.Chtimes(full, oldTime, oldTime); err != nil {
			t.Fatalf("Chtimes(%s): %v", k, err)
		}
	}

	// Also plant a stale temp file > 2 hours old.
	staleTmp := filepath.Join(dir, "u1", "raw", ".tmp-abandoned")
	if err := os.MkdirAll(filepath.Dir(staleTmp), 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(staleTmp, []byte("partial"), 0o640); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	tmpOld := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(staleTmp, tmpOld, tmpOld); err != nil {
		t.Fatalf("Chtimes tmp: %v", err)
	}

	referenced := map[string]struct{}{refKey: {}}
	deleted, err := SweepOrphanBlobs(st, referenced, time.Now(), 24*time.Hour, 1*time.Hour, nil)
	if err != nil {
		t.Fatalf("SweepOrphanBlobs: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("expected 2 deleted files (orphanOldKey + staleTmp), got %d", deleted)
	}

	if _, err := st.Open(refKey); err != nil {
		t.Fatalf("referenced blob must be kept: %v", err)
	}
	if _, err := st.Open(orphanFreshKey); err != nil {
		t.Fatalf("fresh unreferenced blob (<24h) must be kept: %v", err)
	}
	if _, err := st.Open(orphanOldKey); err == nil {
		t.Fatal("old orphan blob should have been deleted")
	}
	if _, err := os.Stat(staleTmp); !os.IsNotExist(err) {
		t.Fatalf("stale temp file should have been deleted, err=%v", err)
	}
}

func TestSweepZeroedBlobsAndReconcileNilSafe(t *testing.T) {
	if n, err := SweepZeroedBlobs(context.Background(), nil, nil, nil); err != nil || n != 0 {
		t.Fatalf("SweepZeroedBlobs nil deps = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := ReconcileBlobRefCounts(context.Background(), nil, nil); err != nil || n != 0 {
		t.Fatalf("ReconcileBlobRefCounts nil pool = (%d, %v), want (0, nil)", n, err)
	}
}
