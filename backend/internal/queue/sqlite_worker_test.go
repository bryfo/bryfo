package queue

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/storage"

	"github.com/google/uuid"
)

func openTestSQLiteForQueue(t *testing.T) dbx.DB {
	t.Helper()
	d := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(context.Background(), d, nil); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}
	return d
}

func TestSQLiteWorkerImmediateDedupCancelRetryAndRestartRecovery(t *testing.T) {
	ctx := context.Background()
	d := openTestSQLiteForQueue(t)

	w := NewSQLiteWorker(d, nil, nil, nil, nil, nil, nil, SQLiteWorkerOptions{
		Concurrency:  2,
		PollInterval: 30 * time.Millisecond,
		RetryBase:    40 * time.Millisecond,
	})

	// 1. Immediate execution + dedup
	var bimiCalls atomic.Int32
	doneBIMI := make(chan string, 4)
	w.RegisterHandler(TaskFetchBIMI, func(_ context.Context, payload []byte) error {
		var p BIMIPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			return err
		}
		bimiCalls.Add(1)
		doneBIMI <- p.Domain
		return nil
	})

	// 2. Retry on transient failure -> succeed on 2nd attempt
	var syncAttempts atomic.Int32
	doneSync := make(chan struct{}, 2)
	w.RegisterHandler(TaskSyncIncremental, func(_ context.Context, _ []byte) error {
		if syncAttempts.Add(1) == 1 {
			return errors.New("temporary imap timeout")
		}
		doneSync <- struct{}{}
		return nil
	})

	// 3. Delayed undo send cancelled before due
	var undoExecuted atomic.Int32
	w.RegisterHandler(TaskSendUndo, func(_ context.Context, _ []byte) error {
		undoExecuted.Add(1)
		return nil
	})

	// Enqueue duplicate BIMI tasks before Start() to verify dedup index holds atomically
	if err := w.EnqueueBIMI(ctx, "example.com"); err != nil {
		t.Fatalf("EnqueueBIMI #1: %v", err)
	}
	if err := w.EnqueueBIMI(ctx, "example.com"); err != nil {
		t.Fatalf("EnqueueBIMI #2 (dup): %v", err)
	}

	// Enqueue delayed undo task and cancel it immediately
	uid := uuid.New()
	mid := uuid.New()
	if err := w.EnqueueUndoSend(ctx, uid, mid, "undo-tok-1", 150*time.Millisecond); err != nil {
		t.Fatalf("EnqueueUndoSend: %v", err)
	}
	if err := w.CancelUndoSendTask(ctx, "undo-tok-1"); err != nil {
		t.Fatalf("CancelUndoSendTask: %v", err)
	}

	// Plant a simulated crashed 'running' job before Start() to verify restart recovery
	recoveredCh := make(chan struct{}, 1)
	w.RegisterHandler(TaskAIDigestSweep, func(_ context.Context, _ []byte) error {
		recoveredCh <- struct{}{}
		return nil
	})
	now := dbx.NowUTC()
	if _, err := d.Exec(ctx, `
		INSERT INTO local_jobs (id, queue, task_type, payload_json, dedup_key, run_at, status, attempts, max_retries, created_at, updated_at)
		VALUES ($1, 'low', $2, '{}', 'crash-test', $3, 'running', 1, 2, $3, $3)
	`, uuid.New(), TaskAIDigestSweep, now); err != nil {
		t.Fatalf("insert simulated crashed job: %v", err)
	}

	if err := w.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer w.Shutdown()

	select {
	case dom := <-doneBIMI:
		if dom != "example.com" {
			t.Fatalf("unexpected BIMI domain: %q", dom)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for BIMI task")
	}

	select {
	case <-recoveredCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for crash-recovered job")
	}

	// Enqueue retrying sync task
	if err := w.EnqueueSync(ctx, uid, uuid.New()); err != nil {
		t.Fatalf("EnqueueSync: %v", err)
	}
	select {
	case <-doneSync:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for retried sync task")
	}

	// Wait past the cancelled undo send delay to confirm it never executes
	time.Sleep(220 * time.Millisecond)
	if got := undoExecuted.Load(); got != 0 {
		t.Fatalf("cancelled undo task must not execute, got %d calls", got)
	}
	if got := bimiCalls.Load(); got != 1 {
		t.Fatalf("deduplicated BIMI task expected 1 call, got %d", got)
	}
	if got := syncAttempts.Load(); got != 2 {
		t.Fatalf("expected 2 sync attempts (1 fail + 1 success), got %d", got)
	}
}

func TestRunMaintenanceGCWithSQLiteDB(t *testing.T) {
	ctx := context.Background()
	d := openTestSQLiteForQueue(t)
	blobs, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	dedup := storage.NewDedupStoreWithDB(blobs, d, nil)

	uid := uuid.New()
	now := dbx.NowUTC()
	oldTime := now.Add(-40 * 24 * time.Hour)

	if _, err := d.Exec(ctx, `
		INSERT INTO users (id, email, display_name, role, is_active, created_at, updated_at)
		VALUES ($1, 'local@bryfo.example', 'Local User', 'admin', 1, $2, $2)
	`, uid, now); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	// Put an unreferenced expired upload_blob
	uKey, err := dedup.Put(uid.String(), "uploads", []byte("stale-upload-data"))
	if err != nil {
		t.Fatalf("put upload blob: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO upload_blobs (id, user_id, filename, content_type, size_bytes, blob_key, created_at)
		VALUES ($1, $2, 'old.txt', 'text/plain', 17, $3, $4)
	`, uuid.New(), uid, uKey, now.Add(-48*time.Hour)); err != nil {
		t.Fatalf("insert upload_blob: %v", err)
	}

	// Insert an expired bimi_cache entry
	if _, err := d.Exec(ctx, `
		INSERT INTO bimi_cache (domain, status, expires_at, updated_at)
		VALUES ('stale.example', 'none', $1, $1)
	`, oldTime); err != nil {
		t.Fatalf("insert bimi_cache: %v", err)
	}

	// Insert an expired pending mcp_pending_action
	if _, err := d.Exec(ctx, `
		INSERT INTO mcp_pending_actions (id, user_id, tool_name, payload_json, status, expires_at, created_at)
		VALUES ($1, $2, 'send_email', '{}', 'pending', $3, $3)
	`, uuid.New(), uid, oldTime); err != nil {
		t.Fatalf("insert mcp_pending_actions: %v", err)
	}

	// Run GC on SQLite
	stats, err := RunMaintenanceGCWithDB(ctx, d, dedup, nil, nil)
	if err != nil {
		t.Fatalf("RunMaintenanceGCWithDB: %v", err)
	}
	if stats.DeletedUploadBlobs != 1 {
		t.Fatalf("expected DeletedUploadBlobs=1, got %d", stats.DeletedUploadBlobs)
	}
	if stats.ExpiredBIMICache != 1 {
		t.Fatalf("expected ExpiredBIMICache=1, got %d", stats.ExpiredBIMICache)
	}
	if stats.ExpiredMCPActions != 1 {
		t.Fatalf("expected ExpiredMCPActions=1, got %d", stats.ExpiredMCPActions)
	}
}
