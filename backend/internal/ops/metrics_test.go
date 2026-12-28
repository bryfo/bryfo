//go:build !local_lite

package ops

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type mockDBCollector struct {
	snap dbSnapshot
}

func (m *mockDBCollector) CollectDB(_ context.Context) dbSnapshot {
	return m.snap
}

type mockValkeyCollector struct {
	st ValkeyStatus
}

func (m *mockValkeyCollector) CollectValkey(_ context.Context) ValkeyStatus {
	return m.st
}

type mockQueueCollector struct {
	st QueuesStatus
}

func (m *mockQueueCollector) CollectQueues(_ context.Context) QueuesStatus {
	return m.st
}

type mockIDLEHeartbeatReader struct {
	count int
	ok    bool
}

func (m *mockIDLEHeartbeatReader) ReadIDLEActiveCount(_ context.Context) (int, bool) {
	return m.count, m.ok
}

func TestValidateMetricsToken(t *testing.T) {
	svc := NewService(nil, nil, "", "super-secret-token-123", nil)
	if !svc.HasMetricsToken() {
		t.Fatal("expected HasMetricsToken to be true")
	}
	if !svc.ValidateMetricsToken("Bearer super-secret-token-123") {
		t.Fatal("expected valid bearer token to succeed")
	}
	if !svc.ValidateMetricsToken("bearer super-secret-token-123") {
		t.Fatal("expected case-insensitive bearer scheme to succeed")
	}
	if svc.ValidateMetricsToken("Bearer wrong-token") {
		t.Fatal("expected wrong token to fail")
	}
	if svc.ValidateMetricsToken("Basic super-secret-token-123") {
		t.Fatal("expected non-bearer scheme to fail")
	}
	if svc.ValidateMetricsToken("") {
		t.Fatal("expected empty header to fail")
	}

	noTokSvc := NewService(nil, nil, "", "", nil)
	if noTokSvc.HasMetricsToken() {
		t.Fatal("expected HasMetricsToken to be false when empty")
	}
	if noTokSvc.ValidateMetricsToken("Bearer anything") {
		t.Fatal("expected empty configured token to reject any bearer header")
	}
}

func TestParseRedisInfo(t *testing.T) {
	raw := strings.Join([]string{
		"# Server",
		"uptime_in_seconds:86400",
		"# Clients",
		"connected_clients:12",
		"# Memory",
		"used_memory:322122547",
		"used_memory_rss:350000000",
		"used_memory_peak:360000000",
		"maxmemory:402653184",
		"maxmemory_policy:noeviction",
		"# Persistence",
		"aof_enabled:1",
	}, "\r\n")

	st := parseRedisInfo(raw)
	if st.UsedMemoryBytes != 322122547 {
		t.Fatalf("unexpected used_memory: %d", st.UsedMemoryBytes)
	}
	if st.MaxMemoryBytes != 402653184 {
		t.Fatalf("unexpected maxmemory: %d", st.MaxMemoryBytes)
	}
	if st.MemoryUsageRatio != 0.8 {
		t.Fatalf("expected ratio 0.8, got %v", st.MemoryUsageRatio)
	}
	if st.MaxMemoryPolicy != "noeviction" {
		t.Fatalf("unexpected policy: %q", st.MaxMemoryPolicy)
	}
	if !st.AOFEnabled {
		t.Fatal("expected AOFEnabled=true")
	}
	if st.ConnectedClients != 12 || st.UptimeSeconds != 86400 {
		t.Fatalf("unexpected clients/uptime: %+v", st)
	}

	unlimited := parseRedisInfo("used_memory:1024\nmaxmemory:0\n")
	if unlimited.MemoryUsageRatio != 0 {
		t.Fatalf("expected ratio 0 for unlimited maxmemory, got %v", unlimited.MemoryUsageRatio)
	}
}

func TestHTTPMiddlewareRecordsMetricsAndPreservesFlusher(t *testing.T) {
	svc := NewService(nil, nil, "", "", nil)
	r := chi.NewRouter()
	r.Use(svc.HTTPMiddleware)

	flushed := false
	r.Get("/api/v1/threads/{id}", func(w http.ResponseWriter, _ *http.Request) {
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
			flushed = true
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	r.Post("/api/v1/fail", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	r.Get("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// 两个不同 UUID 应收敛到同一个 chi 路由模板，防止高基数标签爆炸
	for _, id := range []string{"11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/threads/"+id, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("unexpected status %d", rec.Code)
		}
	}
	if !flushed {
		t.Fatal("expected HTTPMiddleware ResponseWriter to preserve http.Flusher for SSE")
	}

	reqErr := httptest.NewRequest(http.MethodPost, "/api/v1/fail", nil)
	recErr := httptest.NewRecorder()
	r.ServeHTTP(recErr, reqErr)
	if recErr.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected status %d", recErr.Code)
	}

	reqReady := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	recReady := httptest.NewRecorder()
	r.ServeHTTP(recReady, reqReady)
	if recReady.Code != http.StatusOK {
		t.Fatalf("unexpected readyz status %d", recReady.Code)
	}

	if inFlight := svc.httpInFlight.Load(); inFlight != 0 {
		t.Fatalf("expected 0 in-flight requests after completion, got %d", inFlight)
	}

	out := svc.RenderPrometheus(context.Background())
	if !strings.Contains(out, `bryfo_http_requests_total{method="GET",route="/api/v1/threads/{id}",status="200"} 2`) {
		t.Fatalf("missing expected GET counter in output:\n%s", out)
	}
	if !strings.Contains(out, `bryfo_http_requests_total{method="POST",route="/api/v1/fail",status="500"} 1`) {
		t.Fatalf("missing expected POST counter in output:\n%s", out)
	}
	if !strings.Contains(out, `bryfo_http_requests_total{method="GET",route="/readyz",status="200"} 1`) {
		t.Fatalf("missing expected /readyz counter in output:\n%s", out)
	}
	if !strings.Contains(out, `bryfo_http_request_duration_seconds_bucket{method="GET",route="/api/v1/threads/{id}",le="+Inf"} 2`) {
		t.Fatalf("missing +Inf histogram bucket in output:\n%s", out)
	}
	if !strings.Contains(out, `bryfo_http_request_duration_seconds_count{method="GET",route="/api/v1/threads/{id}"} 2`) {
		t.Fatalf("missing histogram count in output:\n%s", out)
	}
}

func TestHistogramCumulativeBuckets(t *testing.T) {
	svc := NewService(nil, nil, "", "", nil)
	svc.recordHTTP("GET", "/healthz", 200, 0.002) // <= 0.005
	svc.recordHTTP("GET", "/healthz", 200, 0.04)  // <= 0.05
	svc.recordHTTP("GET", "/healthz", 200, 15.0)  // > 10 (+Inf only)

	out := svc.RenderPrometheus(context.Background())
	expectedLines := []string{
		`bryfo_http_request_duration_seconds_bucket{method="GET",route="/healthz",le="0.005"} 1`,
		`bryfo_http_request_duration_seconds_bucket{method="GET",route="/healthz",le="0.01"} 1`,
		`bryfo_http_request_duration_seconds_bucket{method="GET",route="/healthz",le="0.05"} 2`,
		`bryfo_http_request_duration_seconds_bucket{method="GET",route="/healthz",le="10"} 2`,
		`bryfo_http_request_duration_seconds_bucket{method="GET",route="/healthz",le="+Inf"} 3`,
		`bryfo_http_request_duration_seconds_count{method="GET",route="/healthz"} 3`,
	}
	for _, line := range expectedLines {
		if !strings.Contains(out, line) {
			t.Errorf("expected cumulative bucket line %q not found in:\n%s", line, out)
		}
	}
}

func TestCollectSystemStatusAndRenderPrometheusFullSnapshot(t *testing.T) {
	blobDir := t.TempDir()
	nested := filepath.Join(blobDir, "u1", "eml", "2026", "11")
	if err := os.MkdirAll(nested, 0o750); err != nil {
		t.Fatalf("mkdir blob dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nested, "a.eml"), []byte("1234567890"), 0o640); err != nil {
		t.Fatalf("write blob a: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nested, "b.bin"), []byte("12345"), 0o640); err != nil {
		t.Fatalf("write blob b: %v", err)
	}

	accID1 := uuid.New()
	accID2 := uuid.New()
	now := time.Now().UTC()

	svc := NewService(nil, nil, blobDir, "tok", nil)
	svc.SetWorkerRunning(true)
	svc.SeedIDLEWatched([]uuid.UUID{accID1, accID2})
	svc.MarkIDLEStopped(accID2) // 剩余 1 个在线 IDLE

	svc.dbCol = &mockDBCollector{
		snap: dbSnapshot{
			Database: DatabaseStatus{
				Healthy:           true,
				TotalSizeBytes:    52428800,
				PoolTotalConns:    6,
				PoolAcquiredConns: 2,
				PoolIdleConns:     4,
				PoolMaxConns:      16,
				ActiveConnections: 3,
				ConnectionsByState: map[string]int64{
					"active": 3,
					"idle":   4,
				},
				Tables: []TableSize{
					{Name: "messages", TotalBytes: 30000000, TableBytes: 22000000, IndexBytes: 8000000, EstimatedRows: 12000},
					{Name: "message_embeddings", TotalBytes: 15000000, TableBytes: 10000000, IndexBytes: 5000000, EstimatedRows: 12000},
				},
			},
			Accounts: accountSummary{
				Total:  3,
				Active: 2,
				ByStatus: map[string]int{
					"idle":   1,
					"error":  1,
					"paused": 1,
				},
				SyncErrors: []AccountSyncError{
					{
						AccountID:      accID2,
						Email:          "broken@example.com",
						ProviderPreset: "gmail",
						SyncStatus:     "error",
						LastError:      "imap login failed",
						UpdatedAt:      now,
					},
				},
			},
		},
	}

	svc.valkeyCol = &mockValkeyCollector{
		st: ValkeyStatus{
			Healthy:             true,
			UsedMemoryBytes:     340000000,
			UsedMemoryRSSBytes:  360000000,
			UsedMemoryPeakBytes: 370000000,
			MaxMemoryBytes:      402653184,
			MemoryUsageRatio:    0.8444,
			MaxMemoryPolicy:     "noeviction",
			ConnectedClients:    8,
			DBKeys:              420,
			AOFEnabled:          true,
			UptimeSeconds:       3600,
		},
	}

	svc.queueCol = &mockQueueCollector{
		st: QueuesStatus{
			Healthy: true,
			Queues: []QueueStats{
				{Name: "critical", Pending: 2, Active: 1, Retry: 1, Archived: 1, ProcessedTotal: 100, FailedTotal: 3, MemoryUsageBytes: 8192, LatencySeconds: 0.45},
				{Name: "default", Pending: 5, Active: 0, Retry: 0, Archived: 0, ProcessedTotal: 500, FailedTotal: 0, MemoryUsageBytes: 16384, LatencySeconds: 1.2},
				{Name: "low", Pending: 0, Active: 0, Retry: 0, Archived: 0, ProcessedTotal: 50, FailedTotal: 0, MemoryUsageBytes: 1024, LatencySeconds: 0},
			},
			RecentFailedTasks: []FailedTaskSummary{
				{
					ID:           "task-1",
					Queue:        "critical",
					Type:         "mail:sync_incremental",
					State:        "archived",
					Retried:      3,
					MaxRetry:     3,
					LastErr:      "i/o timeout",
					LastFailedAt: &now,
				},
			},
		},
	}

	st := svc.CollectSystemStatus(context.Background())

	if st.Status != "healthy" {
		t.Fatalf("expected healthy status when all backends up, got %q", st.Status)
	}
	if st.IMAPIdle.OnlineConnections != 1 || !st.IMAPIdle.WorkerRunning {
		t.Fatalf("unexpected IMAPIdle status: %+v", st.IMAPIdle)
	}
	if st.BlobStorage.TotalBytes != 15 || st.BlobStorage.FileCount != 2 {
		t.Fatalf("unexpected blob disk stats: %+v", st.BlobStorage)
	}
	// Valkey >80%、archived >0、账号同步报错，均应产出告警
	if len(st.Warnings) < 3 {
		t.Fatalf("expected at least 3 warnings (valkey, archived, sync error), got %v", st.Warnings)
	}

	// 验证 JSON 可正常序列化且核心字段完整
	rawJSON, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal system status: %v", err)
	}
	jsonStr := string(rawJSON)
	for _, field := range []string{`"runtime"`, `"database"`, `"valkey"`, `"queues"`, `"imap_idle"`, `"blob_storage"`, `"recent_failed_tasks"`, `"recent_sync_errors"`} {
		if !strings.Contains(jsonStr, field) {
			t.Errorf("expected JSON field %s in %s", field, jsonStr)
		}
	}

	// 验证 Prometheus 文本输出包含所有核心指标家族
	prom := svc.RenderPrometheus(context.Background())
	requiredMetrics := []string{
		"# TYPE go_goroutines gauge",
		"# TYPE go_memstats_heap_alloc_bytes gauge",
		"# TYPE go_gc_cycles_total counter",
		"bryfo_worker_running 1",
		"bryfo_imap_idle_connections 1",
		"bryfo_idle_active_accounts 2",
		`bryfo_mail_accounts_total{status="error"} 1`,
		"bryfo_mail_accounts_with_errors 1",
		`bryfo_asynq_queue_tasks{queue="critical",state="pending"} 2`,
		`bryfo_asynq_queue_tasks{queue="critical",state="active"} 1`,
		`bryfo_asynq_queue_tasks{queue="critical",state="retry"} 1`,
		`bryfo_asynq_queue_tasks{queue="critical",state="archived"} 1`,
		`bryfo_asynq_queue_failed_total{queue="critical"} 3`,
		"bryfo_valkey_up 1",
		"bryfo_valkey_memory_used_bytes 3.4e+08",
		"bryfo_valkey_memory_max_bytes 4.02653184e+08",
		"bryfo_valkey_memory_usage_ratio 0.8444",
		"bryfo_db_up 1",
		"bryfo_db_size_bytes 5.24288e+07",
		`bryfo_db_pool_connections{state="acquired"} 2`,
		"bryfo_db_active_connections 3",
		`bryfo_blob_storage_backend_info{backend="local"} 1`,
		"bryfo_blob_disk_usage_bytes 15",
		"bryfo_blob_files_total 2",
	}
	for _, want := range requiredMetrics {
		if !strings.Contains(prom, want) {
			t.Errorf("missing expected prometheus metric line %q in:\n%s", want, prom)
		}
	}
}

func TestS3BlobStatsAndRemoteWorkerHeartbeat(t *testing.T) {
	// Put a decoy file on local disk to verify S3 mode does NOT scan local BlobDir.
	blobDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(blobDir, "decoy.eml"), []byte("local-decoy"), 0o640); err != nil {
		t.Fatalf("write decoy: %v", err)
	}

	svc := NewService(nil, nil, blobDir, "", nil)
	svc.SetBlobStorageMode("s3")
	svc.dbCol = &mockDBCollector{
		snap: dbSnapshot{
			Database: DatabaseStatus{Healthy: true},
			Accounts: accountSummary{
				Total:    8,
				Active:   6,
				ByStatus: map[string]int{"idle": 4, "syncing": 2, "paused": 2},
			},
			BlobObjects: blobObjectStats{
				Count:      42,
				TotalBytes: 9876543,
			},
		},
	}
	svc.valkeyCol = &mockValkeyCollector{st: ValkeyStatus{Healthy: true}}
	svc.queueCol = &mockQueueCollector{st: QueuesStatus{Healthy: true}}
	svc.idleReader = &mockIDLEHeartbeatReader{count: 5, ok: true}

	st := svc.CollectSystemStatus(context.Background())
	if st.BlobStorage.Backend != "s3" {
		t.Fatalf("BlobStorage.Backend = %q, want s3", st.BlobStorage.Backend)
	}
	if st.BlobStorage.FileCount != 42 || st.BlobStorage.TotalBytes != 9876543 {
		t.Fatalf("S3 BlobStorage stats = %+v, want count=42 bytes=9876543", st.BlobStorage)
	}
	if st.BlobStorage.FSTotalBytes != 0 {
		t.Fatalf("S3 mode should not report local filesystem bytes, got %d", st.BlobStorage.FSTotalBytes)
	}
	if !st.IMAPIdle.WorkerRunning || st.IMAPIdle.OnlineConnections != 5 || st.IMAPIdle.ActiveAccounts != 6 {
		t.Fatalf("remote IDLE heartbeat mismatch: %+v", st.IMAPIdle)
	}

	prom := svc.RenderPrometheus(context.Background())
	for _, want := range []string{
		`bryfo_blob_storage_backend_info{backend="s3"} 1`,
		`bryfo_blob_files_total 42`,
		`bryfo_blob_disk_usage_bytes 9.876543e+06`,
		`bryfo_imap_idle_connections 5`,
		`bryfo_idle_active_accounts 6`,
		`bryfo_worker_running 1`,
	} {
		if !strings.Contains(prom, want) {
			t.Errorf("missing expected S3/remote metric %q in:\n%s", want, prom)
		}
	}
}

func TestCheckReadinessAndHandler(t *testing.T) {
	shutRep := CheckReadiness(context.Background(), nil, nil, true)
	if shutRep.Ready || shutRep.Status != "shutting_down" || !shutRep.ShuttingDown {
		t.Fatalf("unexpected shutting down readiness report: %+v", shutRep)
	}

	nilDepsRep := CheckReadiness(context.Background(), nil, nil, false)
	if nilDepsRep.Ready || nilDepsRep.Status != "not_ready" {
		t.Fatalf("expected not_ready when pool and rdb nil, got %+v", nilDepsRep)
	}
	if nilDepsRep.Checks["postgres"].Healthy || nilDepsRep.Checks["valkey"].Healthy {
		t.Fatalf("expected both postgres and valkey unhealthy when nil: %+v", nilDepsRep.Checks)
	}

	handler := ReadinessHandler(nil, nil, func() bool { return true })
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ReadinessHandler status = %d, want 503", rec.Code)
	}
	var decoded ReadinessReport
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal ReadinessReport: %v", err)
	}
	if decoded.Status != "shutting_down" {
		t.Fatalf("decoded.Status = %q, want shutting_down", decoded.Status)
	}
}

func TestCommercialPrometheusMetrics(t *testing.T) {
	svc := NewService(nil, nil, "", "", nil)
	svc.RecordAIRequest("site", "chat", "ok")
	svc.RecordAIRequest("byok", "summarize", "ok")
	svc.RecordAIRequest("site", "embedding", "ok")
	svc.RecordAILatency("site", "chat", 0.42)
	svc.RecordAICreditsCharged("chat", 12)
	svc.RecordPaymentCallback("epay", "paid", 1000)
	svc.RecordPaymentCallbackWithCurrency("stripe", "paid", "usd", 1900)
	svc.RecordStorageOnDemandFetch("fetched")
	svc.RecordStorageDedupHit()

	prom := svc.RenderPrometheus(context.Background())
	for _, want := range []string{
		`bryfo_ai_requests_total{kind="chat",mode="site",status="ok"} 1`,
		`bryfo_ai_requests_total{kind="summarize",mode="byok",status="ok"} 1`,
		`bryfo_ai_requests_total{kind="embedding",mode="site",status="ok"} 1`,
		`bryfo_ai_request_duration_seconds_count{kind="chat",mode="site"} 1`,
		`bryfo_ai_credits_charged_total{kind="chat"} 12`,
		`bryfo_payment_callbacks_total{provider="epay",status="paid"} 1`,
		`bryfo_payment_revenue_cents_total{provider="epay"} 1000`,
		`bryfo_payment_callbacks_total{provider="stripe",status="paid"} 1`,
		`bryfo_payment_revenue_currency_cents_total{currency="USD",provider="stripe"} 1900`,
		`bryfo_storage_ondemand_fetches_total{status="fetched"} 1`,
		`bryfo_storage_dedup_hits_total 1`,
	} {
		if !strings.Contains(prom, want) {
			t.Errorf("missing commercial metric %q in:\n%s", want, prom)
		}
	}
}

func TestCollectSystemStatusDegradedWhenDepsUnavailable(t *testing.T) {
	svc := NewService(nil, nil, filepath.Join(t.TempDir(), "non-existent"), "", nil)
	st := svc.CollectSystemStatus(context.Background())
	if st.Status != "degraded" {
		t.Fatalf("expected degraded when pool/rdb nil, got %q", st.Status)
	}
	if st.BlobStorage.TotalBytes != 0 || st.BlobStorage.FileCount != 0 || st.BlobStorage.Error != "" {
		t.Fatalf("missing blob dir should degrade cleanly to 0 bytes without error, got %+v", st.BlobStorage)
	}
	prom := svc.RenderPrometheus(context.Background())
	if !strings.Contains(prom, "bryfo_db_up 0") || !strings.Contains(prom, "bryfo_valkey_up 0") {
		t.Fatalf("expected db_up=0 and valkey_up=0 in degraded output:\n%s", prom)
	}
}

type mockQueueManager struct {
	retriedCount int
	clearedCount int
	lastQueue    string
	lastTaskID   string
	lastAction   string
}

func (m *mockQueueManager) RetryArchivedTasks(_ context.Context, queue string) (int, error) {
	m.lastQueue = queue
	return m.retriedCount, nil
}

func (m *mockQueueManager) ClearArchivedTasks(_ context.Context, queue string) (int, error) {
	m.lastQueue = queue
	return m.clearedCount, nil
}

func (m *mockQueueManager) ActOnQueueTask(_ context.Context, queue, taskID, action string) error {
	m.lastQueue = queue
	m.lastTaskID = taskID
	m.lastAction = action
	return nil
}

func TestQueueArchiveRetryClearAndTaskAction(t *testing.T) {
	ctx := context.Background()
	svc := NewService(nil, nil, "", "", nil)

	// Nil queueMgr returns ErrQueueManagerUnavailable; invalid input fails validation first.
	if _, err := svc.RetryArchivedTasks(ctx, ""); !errors.Is(err, ErrQueueManagerUnavailable) {
		t.Fatalf("expected ErrQueueManagerUnavailable on RetryArchivedTasks, got %v", err)
	}
	if _, err := svc.ClearArchivedTasks(ctx, "default"); !errors.Is(err, ErrQueueManagerUnavailable) {
		t.Fatalf("expected ErrQueueManagerUnavailable on ClearArchivedTasks, got %v", err)
	}
	if err := svc.ActOnQueueTask(ctx, "", "t1", "retry"); !errors.Is(err, ErrQueueActionInvalid) {
		t.Fatalf("expected ErrQueueActionInvalid on empty queue, got %v", err)
	}
	if err := svc.ActOnQueueTask(ctx, "default", "t1", "purge"); !errors.Is(err, ErrQueueActionInvalid) {
		t.Fatalf("expected ErrQueueActionInvalid on unsupported action, got %v", err)
	}
	if err := svc.ActOnQueueTask(ctx, "default", "t1", "retry"); !errors.Is(err, ErrQueueManagerUnavailable) {
		t.Fatalf("expected ErrQueueManagerUnavailable on valid action without manager, got %v", err)
	}

	mgr := &mockQueueManager{retriedCount: 11, clearedCount: 4}
	svc.queueMgr = mgr
	if n, err := svc.RetryArchivedTasks(ctx, "default"); err != nil || n != 11 || mgr.lastQueue != "default" {
		t.Fatalf("RetryArchivedTasks unexpected result: n=%d err=%v queue=%q", n, err, mgr.lastQueue)
	}
	if n, err := svc.ClearArchivedTasks(ctx, "critical"); err != nil || n != 4 || mgr.lastQueue != "critical" {
		t.Fatalf("ClearArchivedTasks unexpected result: n=%d err=%v queue=%q", n, err, mgr.lastQueue)
	}
	if err := svc.ActOnQueueTask(ctx, "critical", "task-9", "DELETE"); err != nil || mgr.lastQueue != "critical" || mgr.lastTaskID != "task-9" || mgr.lastAction != "delete" {
		t.Fatalf("ActOnQueueTask unexpected state: err=%v q=%q id=%q act=%q", err, mgr.lastQueue, mgr.lastTaskID, mgr.lastAction)
	}
}

func TestSetIDLEActiveCountAndProviderOverrideWatchedEstimate(t *testing.T) {
	svc := NewService(nil, nil, "", "", nil)
	svc.SetWorkerRunning(true)
	svc.SeedIDLEWatched([]uuid.UUID{uuid.New(), uuid.New(), uuid.New(), uuid.New()})
	svc.dbCol = &mockDBCollector{snap: dbSnapshot{Database: DatabaseStatus{Healthy: true}}}
	svc.valkeyCol = &mockValkeyCollector{st: ValkeyStatus{Healthy: true}}
	svc.queueCol = &mockQueueCollector{st: QueuesStatus{Healthy: true}}

	svc.SetIDLEActiveCount(2)
	if st := svc.CollectSystemStatus(context.Background()); st.IMAPIdle.OnlineConnections != 2 {
		t.Fatalf("expected OnlineConnections=2 from SetIDLEActiveCount, got %d", st.IMAPIdle.OnlineConnections)
	}

	liveCount := 1
	svc.SetIDLEActiveCountFunc(func() int { return liveCount })
	if st := svc.CollectSystemStatus(context.Background()); st.IMAPIdle.OnlineConnections != 1 {
		t.Fatalf("expected OnlineConnections=1 from SetIDLEActiveCountFunc, got %d", st.IMAPIdle.OnlineConnections)
	}
	liveCount = 0
	prom := svc.RenderPrometheus(context.Background())
	if !strings.Contains(prom, "bryfo_imap_idle_connections 0") {
		t.Fatalf("expected live IDLE count 0 in prometheus output:\n%s", prom)
	}
}

func TestHotReloadMetricsTokenAndMailserverCleanupGauge(t *testing.T) {
	svc := NewService(nil, nil, "", "", nil)
	if svc.HasMetricsToken() {
		t.Fatal("expected initial HasMetricsToken=false")
	}
	svc.SetMetricsToken("rotated-token-xyz")
	if !svc.HasMetricsToken() || !svc.ValidateMetricsToken("Bearer rotated-token-xyz") {
		t.Fatal("expected hot-updated metrics token to validate immediately")
	}
	svc.SetMetricsToken("")
	if svc.HasMetricsToken() || svc.ValidateMetricsToken("Bearer rotated-token-xyz") {
		t.Fatal("expected cleared metrics token to reject requests")
	}

	svc.SetMailserverQueueStatsFunc(func(_ context.Context) (int64, int64, int64, error) {
		return 3, 1, 2, nil
	})
	st := svc.CollectSystemStatus(context.Background())
	if !st.MailserverCleanup.Configured || st.MailserverCleanup.Pending != 3 || st.MailserverCleanup.Retrying != 1 || st.MailserverCleanup.Failed != 2 {
		t.Fatalf("unexpected MailserverCleanup status: %+v", st.MailserverCleanup)
	}
	prom := svc.RenderPrometheus(context.Background())
	for _, want := range []string{
		`bryfo_mailserver_cleanup_tasks{status="pending"} 3`,
		`bryfo_mailserver_cleanup_tasks{status="retrying"} 1`,
		`bryfo_mailserver_cleanup_tasks{status="failed"} 2`,
	} {
		if !strings.Contains(prom, want) {
			t.Errorf("missing mailserver cleanup metric %q in:\n%s", want, prom)
		}
	}
}

func TestMailAccountsWithErrorsPrometheusUsesUncappedErrorCount(t *testing.T) {
	svc := NewService(nil, nil, "", "", nil)
	cappedList := make([]AccountSyncError, 20)
	for i := range cappedList {
		cappedList[i] = AccountSyncError{Email: "err@example.com", SyncStatus: "error", LastError: "imap timeout"}
	}
	svc.dbCol = &mockDBCollector{
		snap: dbSnapshot{
			Database: DatabaseStatus{Healthy: true},
			Accounts: accountSummary{
				Total:      50,
				Active:     5,
				ErrorCount: 45,
				ByStatus:   map[string]int{"idle": 5, "error": 45},
				SyncErrors: cappedList,
			},
		},
	}
	svc.valkeyCol = &mockValkeyCollector{st: ValkeyStatus{Healthy: true}}
	svc.queueCol = &mockQueueCollector{st: QueuesStatus{Healthy: true}}

	st := svc.CollectSystemStatus(context.Background())
	if st.IMAPIdle.ErrorAccounts != 45 || len(st.IMAPIdle.RecentSyncErrors) != 20 {
		t.Fatalf("expected ErrorAccounts=45 with 20 capped detail rows, got ErrorAccounts=%d len=%d", st.IMAPIdle.ErrorAccounts, len(st.IMAPIdle.RecentSyncErrors))
	}
	prom := svc.RenderPrometheus(context.Background())
	if !strings.Contains(prom, "bryfo_mail_accounts_with_errors 45") {
		t.Fatalf("expected uncapped bryfo_mail_accounts_with_errors 45 in:\n%s", prom)
	}
}
