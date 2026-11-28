package storage

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocalStorePutOpenDeleteAndPathTraversalGuard(t *testing.T) {
	dir := t.TempDir()
	st, err := NewLocalStore(dir)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}

	key, err := st.Put("user-1", "att", []byte("hello-attachment"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	rc, err := st.Open(key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "hello-attachment" {
		t.Fatalf("unexpected content: %q", string(got))
	}

	if err := st.Delete(key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.Open(key); err == nil {
		t.Fatal("expected error opening deleted blob")
	}

	// Verify empty intermediate directories were pruned while baseDir remains intact.
	if _, err := os.Stat(filepath.Join(dir, "user-1")); !os.IsNotExist(err) {
		t.Fatalf("expected empty parent directory pruned, stat err=%v", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("baseDir must remain intact: %v", err)
	}

	if _, err := st.Open("../../etc/passwd"); err == nil {
		t.Fatal("expected path traversal rejection")
	}
}

func TestLocalStoreWalk(t *testing.T) {
	dir := t.TempDir()
	st, err := NewLocalStore(dir)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	k1, err := st.Put("u1", "raw", []byte("eml-data"))
	if err != nil {
		t.Fatalf("Put k1: %v", err)
	}
	k2, err := st.Put("u1", "att", []byte("att-data-123"))
	if err != nil {
		t.Fatalf("Put k2: %v", err)
	}

	seen := make(map[string]int64)
	err = st.Walk(func(key string, modTime time.Time, size int64) error {
		if modTime.IsZero() {
			t.Errorf("expected non-zero modTime for %s", key)
		}
		seen[key] = size
		return nil
	})
	if err != nil {
		t.Fatalf("Walk: %v", err)
	}
	if len(seen) != 2 || seen[k1] != 8 || seen[k2] != 12 {
		t.Fatalf("unexpected Walk result: %+v", seen)
	}
}
