package storage

import (
	"context"
	"io"
	"testing"

	"bryfo/internal/db"
	"bryfo/internal/dbx"
)

func TestDedupStoreSQLiteLifecycle(t *testing.T) {
	ctx := context.Background()
	database := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(ctx, database, nil); err != nil {
		t.Fatalf("MigrateDB(sqlite): %v", err)
	}
	local, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}

	hits := 0
	ds := NewDedupStoreWithDB(local, database, func() { hits++ })

	payload := []byte("bryfo deduplicated sqlite payload")
	k1, err := ds.Put("u1", "att", payload)
	if err != nil {
		t.Fatalf("first Put: %v", err)
	}
	k2, err := ds.Put("u1", "att", payload)
	if err != nil {
		t.Fatalf("second Put: %v", err)
	}
	if k1 != k2 || hits != 1 {
		t.Fatalf("expected dedup hit: k1=%q k2=%q hits=%d", k1, k2, hits)
	}

	st, err := ds.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.UniqueObjects != 1 || st.TotalReferences != 2 || st.SavedBytes != int64(len(payload)) {
		t.Fatalf("unexpected stats: %+v", st)
	}

	rc, err := ds.Open(k1)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != string(payload) {
		t.Fatalf("read mismatch: %q", string(got))
	}

	// Decrement twice -> tombstone zeroed_at set.
	if err := ds.Delete(k1); err != nil {
		t.Fatalf("Delete 1: %v", err)
	}
	if err := ds.Delete(k1); err != nil {
		t.Fatalf("Delete 2: %v", err)
	}
	st2, err := ds.Stats(ctx)
	if err != nil || st2.UniqueObjects != 0 {
		t.Fatalf("expected 0 active objects after refcount zeroed: %+v err=%v", st2, err)
	}
}
