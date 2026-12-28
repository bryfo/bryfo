//go:build !local_lite

package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"bryfo/internal/extras"
	"bryfo/internal/mail"
	"bryfo/internal/storage"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func TestTaskConstantsUniquenessAndValues(t *testing.T) {
	expected := map[string]string{
		"TaskSyncIncremental":    TaskSyncIncremental,
		"TaskSyncBackfill":       TaskSyncBackfill,
		"TaskSendEmail":          TaskSendEmail,
		"TaskSendScheduled":      TaskSendScheduled,
		"TaskSendUndo":           TaskSendUndo,
		"TaskSnoozeWakeup":       TaskSnoozeWakeup,
		"TaskFollowupWakeup":     TaskFollowupWakeup,
		"TaskIMAPWriteback":      TaskIMAPWriteback,
		"TaskAppendSent":         TaskAppendSent,
		"TaskFetchBIMI":          TaskFetchBIMI,
		"TaskWebPush":            TaskWebPush,
		"TaskAIClassify":         TaskAIClassify,
		"TaskAIClassifyBackfill": TaskAIClassifyBackfill,
		"TaskAIEmbedSingle":      TaskAIEmbedSingle,
		"TaskAIReindexAll":       TaskAIReindexAll,
		"TaskAIAutoPreDraft":     TaskAIAutoPreDraft,
		"TaskAIDigestSweep":      TaskAIDigestSweep,
		"TaskMaintenanceGC":      TaskMaintenanceGC,
	}

	wantValues := map[string]string{
		"TaskSyncIncremental":    "mail:sync_incremental",
		"TaskSyncBackfill":       "mail:sync_backfill",
		"TaskSendEmail":          "mail:send",
		"TaskSendScheduled":      "mail:send_scheduled",
		"TaskSendUndo":           "mail:send_undo",
		"TaskSnoozeWakeup":       "mail:snooze_wakeup",
		"TaskFollowupWakeup":     "mail:followup_wakeup",
		"TaskIMAPWriteback":      "mail:imap_writeback",
		"TaskAppendSent":         "mail:append_sent",
		"TaskFetchBIMI":          "bimi:fetch",
		"TaskWebPush":            "push:web",
		"TaskAIClassify":         "ai:classify",
		"TaskAIClassifyBackfill": "ai:classify_backfill",
		"TaskAIEmbedSingle":      "ai:embed_single",
		"TaskAIReindexAll":       "ai:reindex_embeddings",
		"TaskAIAutoPreDraft":     "ai:auto_predraft",
		"TaskAIDigestSweep":      "ai:digest_sweep",
		"TaskMaintenanceGC":      "maintenance:gc",
	}

	seen := make(map[string]string, len(expected))
	for name, val := range expected {
		if strings.TrimSpace(val) == "" {
			t.Errorf("%s must not be empty", name)
		}
		if val != wantValues[name] {
			t.Errorf("%s = %q, want %q", name, val, wantValues[name])
		}
		if prev, dup := seen[val]; dup {
			t.Errorf("duplicate task constant value %q shared by %s and %s", val, prev, name)
		}
		seen[val] = name
	}
}

func TestPayloadJSONRoundTrip(t *testing.T) {
	uid := uuid.New()
	aid := uuid.New()
	mid := uuid.New()
	tid := uuid.New()

	t.Run("SyncPayload", func(t *testing.T) {
		in := SyncPayload{UserID: uid, AccountID: aid, FolderRole: "archive"}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out SyncPayload
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !reflect.DeepEqual(in, out) {
			t.Fatalf("got %+v, want %+v", out, in)
		}

		// omitempty check for empty FolderRole
		rawEmpty, _ := json.Marshal(SyncPayload{UserID: uid, AccountID: aid})
		if strings.Contains(string(rawEmpty), "folder_role") {
			t.Errorf("empty FolderRole should be omitted, got %s", rawEmpty)
		}
	})

	t.Run("SendPayload", func(t *testing.T) {
		in := SendPayload{
			UserID: uid,
			Request: mail.SendRequest{
				AccountID: aid,
				To:        []string{"alice@example.com"},
				Cc:        []string{"bob@example.com"},
				Subject:   "Quarterly Update",
				BodyHTML:  "<p>Hello</p>",
				BodyText:  "Hello",
			},
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out SendPayload
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !reflect.DeepEqual(in, out) {
			t.Fatalf("got %+v, want %+v", out, in)
		}
	})

	t.Run("ScheduledSendPayload", func(t *testing.T) {
		in := ScheduledSendPayload{UserID: uid, MessageID: mid, ScheduleToken: "sched_tok_99"}
		raw, _ := json.Marshal(in)
		var out ScheduledSendPayload
		if err := json.Unmarshal(raw, &out); err != nil || out != in {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("UndoSendPayload", func(t *testing.T) {
		in := UndoSendPayload{UserID: uid, MessageID: mid, UndoToken: "tok_undo_12345"}
		raw, _ := json.Marshal(in)
		var out UndoSendPayload
		if err := json.Unmarshal(raw, &out); err != nil || out != in {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("SnoozePayload", func(t *testing.T) {
		in := SnoozePayload{UserID: uid, ThreadID: tid}
		raw, _ := json.Marshal(in)
		var out SnoozePayload
		if err := json.Unmarshal(raw, &out); err != nil || out != in {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("FollowupPayload", func(t *testing.T) {
		in := FollowupPayload{UserID: uid, ThreadID: tid}
		raw, _ := json.Marshal(in)
		var out FollowupPayload
		if err := json.Unmarshal(raw, &out); err != nil || out != in {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("BIMIPayload", func(t *testing.T) {
		in := BIMIPayload{Domain: "example.com"}
		raw, _ := json.Marshal(in)
		var out BIMIPayload
		if err := json.Unmarshal(raw, &out); err != nil || out != in {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("PushTaskPayload", func(t *testing.T) {
		in := PushTaskPayload{
			UserID: uid,
			Payload: extras.PushPayload{
				Title: "New Mail",
				Body:  "Check your inbox",
				Tag:   "thread-1",
				URL:   "/?thread=" + tid.String(),
			},
		}
		raw, _ := json.Marshal(in)
		var out PushTaskPayload
		if err := json.Unmarshal(raw, &out); err != nil || !reflect.DeepEqual(in, out) {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("ClassifyPayload", func(t *testing.T) {
		in := ClassifyPayload{
			UserID:    uid,
			ThreadID:  tid,
			Subject:   "Your receipt",
			FromEmail: "billing@example.com",
			Snippet:   "Thanks for your purchase",
		}
		raw, _ := json.Marshal(in)
		var out ClassifyPayload
		if err := json.Unmarshal(raw, &out); err != nil || out != in {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("ClassifyBackfillPayload", func(t *testing.T) {
		// With user_id
		in := ClassifyBackfillPayload{UserID: &uid, Force: true}
		raw, _ := json.Marshal(in)
		var out ClassifyBackfillPayload
		if err := json.Unmarshal(raw, &out); err != nil || out.UserID == nil || *out.UserID != uid || !out.Force {
			t.Fatalf("roundtrip with UserID failed: out=%+v err=%v", out, err)
		}
		// Without user_id (global backfill)
		rawAll, _ := json.Marshal(ClassifyBackfillPayload{Force: false})
		if strings.Contains(string(rawAll), "user_id") {
			t.Errorf("nil UserID should be omitted, got %s", rawAll)
		}
		var outAll ClassifyBackfillPayload
		if err := json.Unmarshal(rawAll, &outAll); err != nil || outAll.UserID != nil || outAll.Force {
			t.Fatalf("roundtrip without UserID failed: out=%+v err=%v", outAll, err)
		}
	})

	t.Run("EmbedSinglePayload", func(t *testing.T) {
		in := EmbedSinglePayload{MessageID: mid}
		raw, _ := json.Marshal(in)
		var out EmbedSinglePayload
		if err := json.Unmarshal(raw, &out); err != nil || out != in {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("ReindexPayload", func(t *testing.T) {
		in := ReindexPayload{ModelID: 42}
		raw, _ := json.Marshal(in)
		var out ReindexPayload
		if err := json.Unmarshal(raw, &out); err != nil || out != in {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("AutoPreDraftPayload", func(t *testing.T) {
		in := AutoPreDraftPayload{UserID: uid, ThreadID: tid}
		raw, _ := json.Marshal(in)
		var out AutoPreDraftPayload
		if err := json.Unmarshal(raw, &out); err != nil || out != in {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("IMAPWritebackPayload", func(t *testing.T) {
		in := IMAPWritebackPayload{
			UserID: uid,
			Action: "move_folder",
			Targets: []mail.IMAPSyncTarget{
				{AccountID: aid, RemotePath: "INBOX", FolderRole: "inbox", UID: 42, MessageID: mid},
			},
			DestRemotePath: "Projects/Q4",
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out IMAPWritebackPayload
		if err := json.Unmarshal(raw, &out); err != nil || !reflect.DeepEqual(in, out) {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})

	t.Run("AppendSentPayload", func(t *testing.T) {
		in := AppendSentPayload{
			UserID:    uid,
			AccountID: aid,
			SentPath:  "Sent",
			RawMIME:   []byte("From: a@example.com\r\nSubject: Hi\r\n\r\nBody"),
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var out AppendSentPayload
		if err := json.Unmarshal(raw, &out); err != nil || !reflect.DeepEqual(in, out) {
			t.Fatalf("roundtrip mismatch: out=%+v err=%v", out, err)
		}
	})
}

func TestWorkerMuxRegistersAllTaskHandlersAndHandlesBounds(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := NewWorker("127.0.0.1:1", "", 0, nil, nil, nil, nil, logger)
	if w == nil || w.mux == nil || w.srv == nil {
		t.Fatal("NewWorker returned incomplete worker")
	}

	// 1. All JSON-backed task handlers must be registered on w.mux and reject malformed JSON
	// (distinct from asynq's "handler not found" error).
	jsonTasks := []string{
		TaskSyncIncremental,
		TaskSyncBackfill,
		TaskSendEmail,
		TaskSendScheduled,
		TaskSendUndo,
		TaskSnoozeWakeup,
		TaskFollowupWakeup,
		TaskIMAPWriteback,
		TaskAppendSent,
		TaskFetchBIMI,
		TaskWebPush,
		TaskAIClassify,
		TaskAIClassifyBackfill,
		TaskAIEmbedSingle,
		TaskAIReindexAll,
		TaskAIAutoPreDraft,
	}
	for _, taskType := range jsonTasks {
		err := w.mux.ProcessTask(context.Background(), asynq.NewTask(taskType, []byte("{malformed")))
		if err == nil {
			t.Errorf("task %q: expected JSON decode error for malformed payload, got nil", taskType)
			continue
		}
		if strings.Contains(strings.ToLower(err.Error()), "handler not found") {
			t.Errorf("task %q is NOT registered in Worker mux: %v", taskType, err)
		}
		var syntaxErr *json.SyntaxError
		if !errors.As(err, &syntaxErr) {
			t.Errorf("task %q: expected *json.SyntaxError, got %T (%v)", taskType, err, err)
		}
	}

	// 2. Maintenance GC and AI digest sweep handlers must be registered and no-op safely when deps are nil.
	if err := w.mux.ProcessTask(context.Background(), asynq.NewTask(TaskMaintenanceGC, nil)); err != nil {
		t.Errorf("TaskMaintenanceGC with nil deps should no-op without error, got %v", err)
	}
	if err := w.mux.ProcessTask(context.Background(), asynq.NewTask(TaskAIDigestSweep, nil)); err != nil {
		t.Errorf("TaskAIDigestSweep with nil deps should no-op without error, got %v", err)
	}

	// 3. Optional-service handlers must safely no-op (return nil) when their service dependency is nil.
	nilSafeTasks := []struct {
		taskType string
		payload  any
	}{
		{TaskSyncIncremental, SyncPayload{UserID: uuid.New(), AccountID: uuid.New()}},
		{TaskFollowupWakeup, FollowupPayload{UserID: uuid.New(), ThreadID: uuid.New()}},
		{TaskIMAPWriteback, IMAPWritebackPayload{UserID: uuid.New(), Action: "archive"}},
		{TaskAppendSent, AppendSentPayload{UserID: uuid.New(), AccountID: uuid.New()}},
		{TaskFetchBIMI, BIMIPayload{Domain: "example.com"}},
		{TaskWebPush, PushTaskPayload{UserID: uuid.New(), Payload: extras.PushPayload{Title: "Hi"}}},
		{TaskAIClassify, ClassifyPayload{UserID: uuid.New(), ThreadID: uuid.New(), Subject: "Hi"}},
		{TaskAIClassifyBackfill, ClassifyBackfillPayload{Force: false}},
		{TaskAIEmbedSingle, EmbedSinglePayload{MessageID: uuid.New()}},
		{TaskAIReindexAll, ReindexPayload{ModelID: 7}},
		{TaskAIAutoPreDraft, AutoPreDraftPayload{UserID: uuid.New(), ThreadID: uuid.New()}},
	}
	for _, tc := range nilSafeTasks {
		raw, _ := json.Marshal(tc.payload)
		if err := w.mux.ProcessTask(context.Background(), asynq.NewTask(tc.taskType, raw)); err != nil {
			t.Errorf("nil-safe task %q with nil service returned unexpected error: %v", tc.taskType, err)
		}
	}

	// 4. Unregistered task type must be rejected as handler not found.
	err := w.mux.ProcessTask(context.Background(), asynq.NewTask("unregistered:task", []byte("{}")))
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "handler not found") {
		t.Fatalf("expected handler-not-found error for unknown task, got %v", err)
	}
}

func TestIgnoreDupHelper(t *testing.T) {
	if err := ignoreDup(nil); err != nil {
		t.Errorf("ignoreDup(nil) = %v, want nil", err)
	}
	if err := ignoreDup(asynq.ErrDuplicateTask); err != nil {
		t.Errorf("ignoreDup(ErrDuplicateTask) = %v, want nil", err)
	}
	if err := ignoreDup(asynq.ErrTaskIDConflict); err != nil {
		t.Errorf("ignoreDup(ErrTaskIDConflict) = %v, want nil", err)
	}
	wrappedDup := fmt.Errorf("enqueue failed: %w", asynq.ErrDuplicateTask)
	if err := ignoreDup(wrappedDup); err != nil {
		t.Errorf("ignoreDup(wrapped ErrDuplicateTask) = %v, want nil", err)
	}
	otherErr := errors.New("redis down")
	if !errors.Is(ignoreDup(otherErr), otherErr) {
		t.Errorf("ignoreDup(otherErr) = %v, want %v", ignoreDup(otherErr), otherErr)
	}
}

func TestClientBoundaryChecksAndNoSideEffects(t *testing.T) {
	// Bind and immediately close an ephemeral TCP port so Redis dials fail fast locally
	// without touching any real Redis instance or external network.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral port: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	cli := NewClient(closedAddr, "", 0)
	if cli == nil || cli.ac == nil || cli.inspector == nil {
		t.Fatal("NewClient returned nil internal fields")
	}
	defer func() {
		if err := cli.Close(); err != nil {
			t.Errorf("Client.Close() error: %v", err)
		}
	}()

	// CancelUndoSendTask with empty token or nil inspector is a safe no-op.
	if err := cli.CancelUndoSendTask(context.Background(), ""); err != nil {
		t.Errorf("CancelUndoSendTask with empty token expected nil, got %v", err)
	}
	nilInspectorCli := &Client{}
	if err := nilInspectorCli.CancelUndoSendTask(context.Background(), "some-token"); err != nil {
		t.Errorf("CancelUndoSendTask with nil inspector expected nil, got %v", err)
	}
	if err := nilInspectorCli.CancelScheduledSendTask(context.Background(), "sched-token", uuid.New()); err != nil {
		t.Errorf("CancelScheduledSendTask with nil inspector expected nil, got %v", err)
	}
	if err := cli.CancelScheduledSendTask(context.Background(), "", uuid.Nil); err != nil {
		t.Errorf("CancelScheduledSendTask with empty token and nil uuid expected nil, got %v", err)
	}

	// Enqueue methods with cancelled context fail cleanly without panicking across boundary inputs.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	uid := uuid.New()
	aid := uuid.New()
	mid := uuid.New()
	tid := uuid.New()

	enqueueCalls := []struct {
		name string
		fn   func() error
	}{
		{"EnqueueSync", func() error { return cli.EnqueueSync(ctx, uid, aid) }},
		{"EnqueueBackfill", func() error { return cli.EnqueueBackfill(ctx, uid, aid) }},
		{"EnqueueBackfillRole", func() error { return cli.EnqueueBackfillRole(ctx, uid, aid, "sent") }},
		{"EnqueueUndoSend_zero_delay", func() error { return cli.EnqueueUndoSend(ctx, uid, mid, "tok-0", 0) }},
		{"EnqueueUndoSend_positive_delay", func() error { return cli.EnqueueUndoSend(ctx, uid, mid, "tok-8s", 8*time.Second) }},
		{"EnqueueMaintenanceGC", func() error { return cli.EnqueueMaintenanceGC(ctx) }},
		{"EnqueueSend", func() error {
			return cli.EnqueueSend(ctx, uid, mail.SendRequest{AccountID: aid, To: []string{"a@b.com"}})
		}},
		{"EnqueueScheduledSend_past", func() error { return cli.EnqueueScheduledSend(ctx, uid, mid, time.Now().Add(-time.Minute)) }},
		{"EnqueueScheduledSend_future", func() error { return cli.EnqueueScheduledSend(ctx, uid, mid, time.Now().Add(time.Hour)) }},
		{"EnqueueScheduledSendWithToken_future", func() error {
			return cli.EnqueueScheduledSendWithToken(ctx, uid, mid, "tok-1", time.Now().Add(time.Hour))
		}},
		{"EnqueueSnoozeWakeup_past", func() error { return cli.EnqueueSnoozeWakeup(ctx, uid, tid, time.Now().Add(-time.Minute)) }},
		{"EnqueueSnoozeWakeup_future", func() error { return cli.EnqueueSnoozeWakeup(ctx, uid, tid, time.Now().Add(time.Hour)) }},
		{"EnqueueFollowupWakeup_past", func() error { return cli.EnqueueFollowupWakeup(ctx, uid, tid, time.Now().Add(-time.Minute)) }},
		{"EnqueueFollowupWakeup_future", func() error { return cli.EnqueueFollowupWakeup(ctx, uid, tid, time.Now().Add(time.Hour)) }},
		{"EnqueueBIMI", func() error { return cli.EnqueueBIMI(ctx, "example.com") }},
		{"EnqueueWebPush", func() error { return cli.EnqueueWebPush(ctx, uid, extras.PushPayload{Title: "Hi"}) }},
		{"EnqueueClassify", func() error { return cli.EnqueueClassify(ctx, ClassifyPayload{UserID: uid, ThreadID: tid}) }},
		{"EnqueueClassifyBackfill_global", func() error { return cli.EnqueueClassifyBackfill(ctx, nil, false) }},
		{"EnqueueClassifyBackfill_user", func() error { return cli.EnqueueClassifyBackfill(ctx, &uid, true) }},
		{"EnqueueEmbedSingle", func() error { return cli.EnqueueEmbedSingle(ctx, mid) }},
		{"EnqueueReindexEmbeddings", func() error { return cli.EnqueueReindexEmbeddings(ctx, 3) }},
		{"EnqueueAutoPreDraft", func() error { return cli.EnqueueAutoPreDraft(ctx, uid, tid) }},
		{"EnqueueDigestSweep", func() error { return cli.EnqueueDigestSweep(ctx) }},
	}

	for _, tc := range enqueueCalls {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.fn(); err == nil {
				t.Fatalf("%s with cancelled context & closed redis should return error", tc.name)
			}
		})
	}
}

func TestMaintenanceGCNilDepsAndBlobDeletionDedup(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// RunMaintenanceGC with nil pool and nil blobs must safely return zero stats without error.
	stats, err := RunMaintenanceGC(context.Background(), nil, nil, logger)
	if err != nil {
		t.Fatalf("RunMaintenanceGC(nil, nil): %v", err)
	}
	if stats == nil || *stats != (GCStats{}) {
		t.Fatalf("expected zero GCStats, got %+v", stats)
	}

	// deleteBlobsBestEffort handles nil store, blank entries, and duplicate keys safely.
	if n := deleteBlobsBestEffort(nil, []string{"a/b"}, logger); n != 0 {
		t.Fatalf("nil store deleted = %d, want 0", n)
	}

	st, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	key, err := st.Put("u1", "att", []byte("sample"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	deleted := deleteBlobsBestEffort(st, []string{"", "   ", key, key, " " + key + " "}, logger)
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1 (duplicates and blanks must be ignored)", deleted)
	}
}

type recordingDeleteStore struct {
	deleted []string
}

func (s *recordingDeleteStore) Put(_, _ string, _ []byte) (string, error) { return "", nil }
func (s *recordingDeleteStore) Open(_ string) (io.ReadCloser, error)      { return nil, nil }
func (s *recordingDeleteStore) Delete(key string) error {
	s.deleted = append(s.deleted, key)
	return nil
}

func TestDeleteBlobsBestEffortPreservesDedupRefCounts(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	rec := &recordingDeleteStore{}
	shaKey := "sha256/ab/abcdef0123456789"
	legacyKey := "u1/att/legacy-blob"

	got := deleteBlobsBestEffort(rec, []string{shaKey, shaKey, legacyKey, legacyKey}, logger)
	if got != 3 {
		t.Fatalf("deleted count = %d, want 3 (2 sha256 decrements + 1 legacy deduped)", got)
	}
	if len(rec.deleted) != 3 {
		t.Fatalf("Delete calls = %v, want 3 calls", rec.deleted)
	}
}

func TestWorkerOptionsRetentionAndErrorHandler(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var capturedErr error
	w := NewWorkerWithOptions("127.0.0.1:1", "", 0, nil, nil, nil, nil, logger, WorkerOptions{
		Concurrency: 8,
	})
	if w.concurrency != 8 {
		t.Fatalf("expected concurrency 8, got %d", w.concurrency)
	}
	w.SetConcurrency(12)
	if w.concurrency != 12 {
		t.Fatalf("expected concurrency 12, got %d", w.concurrency)
	}
	w.SetErrorHandler(func(_ context.Context, _ *asynq.Task, err error) {
		capturedErr = err
	})
	wantErr := errors.New("boom")
	w.handleTaskError(context.Background(), asynq.NewTask(TaskIMAPWriteback, nil), wantErr)
	if !errors.Is(capturedErr, wantErr) {
		t.Fatalf("expected custom error handler called with %v, got %v", wantErr, capturedErr)
	}

	cli := NewClientWithRetention("127.0.0.1:1", "", 0, 24*time.Hour)
	defer func() { _ = cli.Close() }()
	if cli.getTaskRetention() != 24*time.Hour {
		t.Fatalf("expected retention 24h, got %v", cli.getTaskRetention())
	}
	cli.SetTaskRetention(12 * time.Hour)
	if cli.getTaskRetention() != 12*time.Hour {
		t.Fatalf("expected updated retention 12h, got %v", cli.getTaskRetention())
	}
}

func TestIsDeletedMailResourceHelper(t *testing.T) {
	if isDeletedMailResource(nil) {
		t.Fatal("nil error should return false")
	}
	if isDeletedMailResource(errors.New("imap timeout")) {
		t.Fatal("non-not-found error should return false")
	}
	if !isDeletedMailResource(fmt.Errorf("sync account: %w", mail.ErrNotFound)) {
		t.Fatal("wrapped mail.ErrNotFound should return true")
	}
}

type fakeProactiveAIRunner struct {
	gotUserID     uuid.UUID
	gotThreadID   uuid.UUID
	sweepCalls    int
	preDraftErr   error
	digestSweepEr error
}

func (f *fakeProactiveAIRunner) ProcessAutoPreDraft(_ context.Context, userID, threadID uuid.UUID) error {
	f.gotUserID = userID
	f.gotThreadID = threadID
	return f.preDraftErr
}

func (f *fakeProactiveAIRunner) RunScheduledDigestSweep(_ context.Context) error {
	f.sweepCalls++
	return f.digestSweepEr
}

func TestProactiveAIRunnerDispatchAndSchedulerRegistration(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := NewWorker("127.0.0.1:1", "", 0, nil, nil, nil, nil, logger)

	fake := &fakeProactiveAIRunner{}
	w.proactiveRunner = fake

	uid := uuid.New()
	tid := uuid.New()
	raw, _ := json.Marshal(AutoPreDraftPayload{UserID: uid, ThreadID: tid})
	if err := w.mux.ProcessTask(context.Background(), asynq.NewTask(TaskAIAutoPreDraft, raw)); err != nil {
		t.Fatalf("ProcessTask(TaskAIAutoPreDraft): %v", err)
	}
	if fake.gotUserID != uid || fake.gotThreadID != tid {
		t.Fatalf("got (%s, %s), want (%s, %s)", fake.gotUserID, fake.gotThreadID, uid, tid)
	}

	if err := w.mux.ProcessTask(context.Background(), asynq.NewTask(TaskAIDigestSweep, nil)); err != nil {
		t.Fatalf("ProcessTask(TaskAIDigestSweep): %v", err)
	}
	if fake.sweepCalls != 1 {
		t.Fatalf("sweepCalls = %d, want 1", fake.sweepCalls)
	}

	wantErr := errors.New("upstream quota")
	fake.preDraftErr = wantErr
	if err := w.mux.ProcessTask(context.Background(), asynq.NewTask(TaskAIAutoPreDraft, raw)); !errors.Is(err, wantErr) {
		t.Fatalf("expected error %v propagated from ProcessAutoPreDraft, got %v", wantErr, err)
	}

	sched := asynq.NewScheduler(asynq.RedisClientOpt{Addr: "127.0.0.1:1"}, &asynq.SchedulerOpts{Location: time.UTC})
	if err := registerPeriodicSchedulerTasks(sched); err != nil {
		t.Fatalf("registerPeriodicSchedulerTasks: %v", err)
	}
}
