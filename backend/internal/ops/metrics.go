//go:build !local_lite

package ops

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bryfo/internal/i18n"
	"bryfo/internal/storage"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const (
	// PrometheusContentType 符合 Prometheus Text Exposition Format 0.0.4 规范。
	PrometheusContentType = "text/plain; version=0.0.4; charset=utf-8"

	defaultBlobCacheTTL     = 30 * time.Second
	maxHTTPSeries           = 2000
	maxFailedTasksShown     = 20
	maxErrorTextLen         = 300
	idleActiveCountRedisKey = "ops:idle:active_count"
	idleHeartbeatTTL        = 90 * time.Second
)

var defaultHTTPBuckets = []float64{
	0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10,
}

var (
	// ErrQueueActionInvalid 表示管理员队列任务操作入参不合法。
	ErrQueueActionInvalid = errors.New("invalid queue task action request")
	// ErrQueueManagerUnavailable 表示未配置基于 Valkey/Redis 的 asynq 队列管理器。
	ErrQueueManagerUnavailable = errors.New("asynq queue manager not configured")
)

var knownAsynqQueues = []string{"critical", "default", "low"}

// SystemStatus 供管理后台「系统状态」健康看板展示的结构化快照。
type SystemStatus struct {
	Status            string                  `json:"status"` // "healthy" | "degraded"
	CollectedAt       time.Time               `json:"collected_at"`
	Runtime           RuntimeStatus           `json:"runtime"`
	Database          DatabaseStatus          `json:"database"`
	Valkey            ValkeyStatus            `json:"valkey"`
	Queues            QueuesStatus            `json:"queues"`
	IMAPIdle          IMAPIdleStatus          `json:"imap_idle"`
	BlobStorage       BlobDiskStatus          `json:"blob_storage"`
	MailserverCleanup MailserverCleanupStatus `json:"mailserver_cleanup"`
	Warnings          []string                `json:"warnings"`
}

type MailserverCleanupStatus struct {
	Configured bool   `json:"configured"`
	Pending    int64  `json:"pending"`
	Retrying   int64  `json:"retrying"`
	Failed     int64  `json:"failed"`
	Error      string `json:"error,omitempty"`
}

// DependencyHealth 描述单个核心依赖的就绪检查状态与延迟。
type DependencyHealth struct {
	Healthy   bool   `json:"healthy"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ReadinessReport 供 /readyz 就绪探针返回的精细化健康明细。
type ReadinessReport struct {
	Ready        bool                        `json:"ready"`
	Status       string                      `json:"status"` // "ready" | "not_ready" | "shutting_down"
	ShuttingDown bool                        `json:"shutting_down"`
	CheckedAt    time.Time                   `json:"checked_at"`
	Checks       map[string]DependencyHealth `json:"checks"`
}

type RuntimeStatus struct {
	GoVersion      string    `json:"go_version"`
	StartedAt      time.Time `json:"started_at"`
	UptimeSeconds  float64   `json:"uptime_seconds"`
	Goroutines     int       `json:"goroutines"`
	NumCPU         int       `json:"num_cpu"`
	AllocBytes     uint64    `json:"alloc_bytes"`
	HeapAllocBytes uint64    `json:"heap_alloc_bytes"`
	HeapInuseBytes uint64    `json:"heap_inuse_bytes"`
	HeapIdleBytes  uint64    `json:"heap_idle_bytes"`
	HeapObjects    uint64    `json:"heap_objects"`
	SysBytes       uint64    `json:"sys_bytes"`
	GCCycles       uint32    `json:"gc_cycles"`
	GCPauseTotalMs float64   `json:"gc_pause_total_ms"`
}

type TableSize struct {
	Name          string `json:"name"`
	TotalBytes    int64  `json:"total_bytes"`
	TableBytes    int64  `json:"table_bytes"`
	IndexBytes    int64  `json:"index_bytes"`
	EstimatedRows int64  `json:"estimated_rows"`
}

type DatabaseStatus struct {
	Healthy            bool             `json:"healthy"`
	Error              string           `json:"error,omitempty"`
	TotalSizeBytes     int64            `json:"total_size_bytes"`
	PoolTotalConns     int32            `json:"pool_total_conns"`
	PoolAcquiredConns  int32            `json:"pool_acquired_conns"`
	PoolIdleConns      int32            `json:"pool_idle_conns"`
	PoolMaxConns       int32            `json:"pool_max_conns"`
	ActiveConnections  int64            `json:"active_connections"`
	ConnectionsByState map[string]int64 `json:"connections_by_state"`
	Tables             []TableSize      `json:"tables"`
}

type ValkeyStatus struct {
	Healthy             bool    `json:"healthy"`
	Error               string  `json:"error,omitempty"`
	UsedMemoryBytes     int64   `json:"used_memory_bytes"`
	UsedMemoryRSSBytes  int64   `json:"used_memory_rss_bytes"`
	UsedMemoryPeakBytes int64   `json:"used_memory_peak_bytes"`
	MaxMemoryBytes      int64   `json:"maxmemory_bytes"`
	MemoryUsageRatio    float64 `json:"memory_usage_ratio"`
	MaxMemoryPolicy     string  `json:"maxmemory_policy"`
	ConnectedClients    int64   `json:"connected_clients"`
	DBKeys              int64   `json:"db_keys"`
	AOFEnabled          bool    `json:"aof_enabled"`
	UptimeSeconds       int64   `json:"uptime_seconds"`
}

type QueueStats struct {
	Name             string  `json:"name"`
	Pending          int     `json:"pending"`
	Active           int     `json:"active"`
	Scheduled        int     `json:"scheduled"`
	Retry            int     `json:"retry"`
	Archived         int     `json:"archived"`
	Completed        int     `json:"completed"`
	Aggregating      int     `json:"aggregating"`
	ProcessedToday   int     `json:"processed_today"`
	FailedToday      int     `json:"failed_today"`
	ProcessedTotal   int     `json:"processed_total"`
	FailedTotal      int     `json:"failed_total"`
	MemoryUsageBytes int64   `json:"memory_usage_bytes"`
	LatencySeconds   float64 `json:"latency_seconds"`
	Paused           bool    `json:"paused"`
}

type FailedTaskSummary struct {
	ID            string     `json:"id"`
	Queue         string     `json:"queue"`
	Type          string     `json:"type"`
	State         string     `json:"state"`
	Retried       int        `json:"retried"`
	MaxRetry      int        `json:"max_retry"`
	LastErr       string     `json:"last_err"`
	LastFailedAt  *time.Time `json:"last_failed_at,omitempty"`
	NextProcessAt *time.Time `json:"next_process_at,omitempty"`
}

type QueuesStatus struct {
	Healthy           bool                `json:"healthy"`
	Error             string              `json:"error,omitempty"`
	Queues            []QueueStats        `json:"queues"`
	RecentFailedTasks []FailedTaskSummary `json:"recent_failed_tasks"`
}

type AccountSyncError struct {
	AccountID      uuid.UUID  `json:"account_id"`
	Email          string     `json:"email"`
	ProviderPreset string     `json:"provider_preset"`
	SyncStatus     string     `json:"sync_status"`
	LastError      string     `json:"last_error"`
	LastSyncAt     *time.Time `json:"last_sync_at,omitempty"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type IMAPIdleStatus struct {
	WorkerRunning     bool               `json:"worker_running"`
	OnlineConnections int                `json:"online_connections"`
	TotalAccounts     int                `json:"total_accounts"`
	ActiveAccounts    int                `json:"active_accounts"`
	ErrorAccounts     int                `json:"error_accounts"`
	AccountsByStatus  map[string]int     `json:"accounts_by_status"`
	RecentSyncErrors  []AccountSyncError `json:"recent_sync_errors"`
}

type BlobDiskStatus struct {
	Backend          string    `json:"backend,omitempty"`
	Dir              string    `json:"dir"`
	TotalBytes       int64     `json:"total_bytes"`
	FileCount        int64     `json:"file_count"`
	FSTotalBytes     uint64    `json:"fs_total_bytes"`
	FSAvailableBytes uint64    `json:"fs_available_bytes"`
	FSUsedRatio      float64   `json:"fs_used_ratio"`
	ScannedAt        time.Time `json:"scanned_at"`
	Error            string    `json:"error,omitempty"`
}

// 内部采集接口，便于单测注入 mock，不强依赖线上 PostgreSQL/Valkey 实例。
type blobObjectStats struct {
	Count      int64
	TotalBytes int64
	Err        string
}

type dbSnapshot struct {
	Database    DatabaseStatus
	Accounts    accountSummary
	BlobObjects blobObjectStats
}

type accountSummary struct {
	Total      int
	Active     int
	ErrorCount int
	ByStatus   map[string]int
	SyncErrors []AccountSyncError
}

type dbCollector interface {
	CollectDB(ctx context.Context) dbSnapshot
}

type valkeyCollector interface {
	CollectValkey(ctx context.Context) ValkeyStatus
}

type queueCollector interface {
	CollectQueues(ctx context.Context) QueuesStatus
}

type queueManager interface {
	RetryArchivedTasks(ctx context.Context, queue string) (int, error)
	ClearArchivedTasks(ctx context.Context, queue string) (int, error)
	ActOnQueueTask(ctx context.Context, queue, taskID, action string) error
}

type idleHeartbeatReader interface {
	ReadIDLEActiveCount(ctx context.Context) (int, bool)
}

type httpReqKey struct {
	Method string
	Route  string
	Status string
}

// Service 提供官方 prometheus/client_golang 指标导出、HTTP 指标采集与管理后台系统健康看板。
type Service struct {
	startedAt time.Time
	blobDir   string
	logger    *slog.Logger
	rdb       *redis.Client

	metricsTokenMu sync.RWMutex
	metricsToken   string

	mailserverStatsMu sync.RWMutex
	mailserverStatsFn func(ctx context.Context) (pending, retrying, failed int64, err error)

	dbCol      dbCollector
	valkeyCol  valkeyCollector
	queueCol   queueCollector
	queueMgr   queueManager
	idleReader idleHeartbeatReader

	prom *promMetrics

	// HTTP 指标基数保护状态
	httpMu       sync.RWMutex
	httpInFlight atomic.Int64
	httpReqSeen  map[httpReqKey]struct{}

	// IMAP IDLE 观察状态（不侵入 internal/mail，由 main.go 钩子更新）
	idleMu           sync.RWMutex
	workerRunning    bool
	idleWatched      map[uuid.UUID]struct{}
	reportedIDLE     int
	hasReportedCount bool
	idleCountFn      func() int

	// Blob 存储模式与本地目录扫描缓存，避免频繁抓取 /metrics 反复全盘扫描
	blobMu         sync.Mutex
	storageBackend string // "local" | "s3"
	blobCacheTTL   time.Duration
	blobCached     BlobDiskStatus
	blobCachedAt   time.Time
}

// NewService 创建运维可观测性服务；允许在单测中传入 nil pool/rdb。
func NewService(pool *pgxpool.Pool, rdb *redis.Client, blobDir, metricsToken string, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	svc := &Service{
		startedAt:      time.Now().UTC(),
		blobDir:        strings.TrimSpace(blobDir),
		metricsToken:   strings.TrimSpace(metricsToken),
		logger:         logger,
		rdb:            rdb,
		prom:           newPromMetrics(),
		httpReqSeen:    make(map[httpReqKey]struct{}),
		idleWatched:    make(map[uuid.UUID]struct{}),
		storageBackend: "local",
		blobCacheTTL:   defaultBlobCacheTTL,
	}
	if pool != nil {
		svc.dbCol = &pgDBCollector{pool: pool}
	}
	if rdb != nil {
		vc := &redisValkeyCollector{rdb: rdb}
		svc.valkeyCol = vc
		svc.idleReader = vc
		qc := &asynqQueueCollector{inspector: asynq.NewInspectorFromRedisClient(rdb)}
		svc.queueCol = qc
		svc.queueMgr = qc
	}
	return svc
}

// SetBlobStorageMode 配置当前存储后端模式（"local" | "s3"）；
// 在 "s3" 模式下统计 blob_objects 表真实占用与对象数量，跳过本地 WalkDir。
func (s *Service) SetBlobStorageMode(backend string) {
	if s == nil {
		return
	}
	b := strings.ToLower(strings.TrimSpace(backend))
	if b != "s3" {
		b = "local"
	}
	s.blobMu.Lock()
	s.storageBackend = b
	s.blobCachedAt = time.Time{}
	s.blobMu.Unlock()
}

// SetWorkerRunning 标记当前进程是否托管了 Worker / IMAP IDLE 管理器。
func (s *Service) SetWorkerRunning(running bool) {
	s.idleMu.Lock()
	s.workerRunning = running
	s.idleMu.Unlock()
}

// SeedIDLEWatched 在 Worker 启动时初始化当前受托管的活跃账号集合。
func (s *Service) SeedIDLEWatched(accountIDs []uuid.UUID) {
	s.idleMu.Lock()
	clear(s.idleWatched)
	for _, id := range accountIDs {
		s.idleWatched[id] = struct{}{}
	}
	s.hasReportedCount = false
	s.idleMu.Unlock()
}

// MarkIDLEWatched 记录一个账号进入 IMAP IDLE 监听。
func (s *Service) MarkIDLEWatched(accountID uuid.UUID) {
	s.idleMu.Lock()
	s.idleWatched[accountID] = struct{}{}
	s.hasReportedCount = false
	s.idleMu.Unlock()
}

// MarkIDLEStopped 记录一个账号退出 IMAP IDLE 监听。
func (s *Service) MarkIDLEStopped(accountID uuid.UUID) {
	s.idleMu.Lock()
	delete(s.idleWatched, accountID)
	s.hasReportedCount = false
	s.idleMu.Unlock()
}

// SetIDLEActiveCount 设置当前进程真实建立的活跃 IMAP IDLE 连接数（不触发 Redis I/O，优先于 SeedIDLEWatched 估算值）。
func (s *Service) SetIDLEActiveCount(count int) {
	if s == nil {
		return
	}
	if count < 0 {
		count = 0
	}
	s.idleMu.Lock()
	s.reportedIDLE = count
	s.hasReportedCount = true
	s.idleMu.Unlock()
}

// SetIDLEActiveCountFunc 注册实时读取真实活跃 IMAP IDLE 连接数的提供函数（如 idleMgr.ActiveCount），
// 在采集 /metrics、系统健康面板及发送 Worker Redis 心跳时实时求值，彻底消除分级休眠下的连接数虚高。
func (s *Service) SetIDLEActiveCountFunc(fn func() int) {
	if s == nil {
		return
	}
	s.idleMu.Lock()
	s.idleCountFn = fn
	s.idleMu.Unlock()
}

// ReportIDLEActiveCount 由 Worker 直接上报当前真实活跃 IMAP IDLE 连接数并同步写入 Redis 心跳键。
func (s *Service) ReportIDLEActiveCount(ctx context.Context, count int) error {
	if s == nil {
		return nil
	}
	s.SetIDLEActiveCount(count)
	return s.PublishIDLEHeartbeat(ctx)
}

func (s *Service) currentLocalIDLECountLocked() int {
	if s.idleCountFn != nil {
		if n := s.idleCountFn(); n >= 0 {
			return n
		}
		return 0
	}
	if s.hasReportedCount {
		return s.reportedIDLE
	}
	return len(s.idleWatched)
}

// PublishIDLEHeartbeat 将当前 Worker 的活跃 IMAP IDLE 连接数写入 Redis 心跳（ops:idle:active_count），
// 供独立 APP_MODE=api 进程准确观测远程 Worker 的实时连接数。
func (s *Service) PublishIDLEHeartbeat(ctx context.Context) error {
	if s == nil || s.rdb == nil {
		return nil
	}
	s.idleMu.RLock()
	running := s.workerRunning
	count := s.currentLocalIDLECountLocked()
	s.idleMu.RUnlock()

	if !running {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return s.rdb.Set(ctx, idleActiveCountRedisKey, strconv.Itoa(count), idleHeartbeatTTL).Err()
}

// CheckReadiness 检查 PostgreSQL、Valkey 与停机状态，返回供 /readyz 使用的精细化健康报告。
func CheckReadiness(ctx context.Context, dbPool *pgxpool.Pool, rdb *redis.Client, shuttingDown bool) ReadinessReport {
	now := time.Now().UTC()
	rep := ReadinessReport{
		CheckedAt:    now,
		ShuttingDown: shuttingDown,
		Checks:       make(map[string]DependencyHealth, 2),
	}

	if shuttingDown {
		rep.Ready = false
		rep.Status = "shutting_down"
		rep.Checks["process"] = DependencyHealth{
			Healthy: false,
			Error:   "server is shutting down",
		}
		return rep
	}

	if ctx == nil {
		ctx = context.Background()
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	// PostgreSQL readiness
	if dbPool == nil {
		rep.Checks["postgres"] = DependencyHealth{
			Healthy: false,
			Error:   "database pool not configured",
		}
	} else {
		start := time.Now()
		err := dbPool.Ping(checkCtx)
		latMs := time.Since(start).Milliseconds()
		if err != nil {
			rep.Checks["postgres"] = DependencyHealth{
				Healthy:   false,
				LatencyMs: latMs,
				Error:     truncateText(err.Error(), maxErrorTextLen),
			}
		} else {
			rep.Checks["postgres"] = DependencyHealth{
				Healthy:   true,
				LatencyMs: latMs,
			}
		}
	}

	// Valkey readiness
	if rdb == nil {
		rep.Checks["valkey"] = DependencyHealth{
			Healthy: false,
			Error:   "valkey client not configured",
		}
	} else {
		start := time.Now()
		err := rdb.Ping(checkCtx).Err()
		latMs := time.Since(start).Milliseconds()
		if err != nil {
			rep.Checks["valkey"] = DependencyHealth{
				Healthy:   false,
				LatencyMs: latMs,
				Error:     truncateText(err.Error(), maxErrorTextLen),
			}
		} else {
			rep.Checks["valkey"] = DependencyHealth{
				Healthy:   true,
				LatencyMs: latMs,
			}
		}
	}

	rep.Ready = rep.Checks["postgres"].Healthy && rep.Checks["valkey"].Healthy
	if rep.Ready {
		rep.Status = "ready"
	} else {
		rep.Status = "not_ready"
	}
	return rep
}

// ReadinessHandler 返回标准的 /readyz HTTP Handler（就绪返回 200，异常或停机中返回 503）。
func ReadinessHandler(dbPool *pgxpool.Pool, rdb *redis.Client, isShuttingDown func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		shuttingDown := false
		if isShuttingDown != nil {
			shuttingDown = isShuttingDown()
		}
		rep := CheckReadiness(r.Context(), dbPool, rdb, shuttingDown)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if rep.Ready {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(rep)
	}
}

// SetMetricsToken 线程安全地热更新 Prometheus /metrics Bearer 鉴权令牌。
func (s *Service) SetMetricsToken(token string) {
	if s == nil {
		return
	}
	s.metricsTokenMu.Lock()
	s.metricsToken = strings.TrimSpace(token)
	s.metricsTokenMu.Unlock()
}

// SetMailserverQueueStatsFunc 注册托管邮局异步清理队列状态采集钩子。
func (s *Service) SetMailserverQueueStatsFunc(fn func(ctx context.Context) (pending, retrying, failed int64, err error)) {
	if s == nil {
		return
	}
	s.mailserverStatsMu.Lock()
	s.mailserverStatsFn = fn
	s.mailserverStatsMu.Unlock()
}

// ValidateMetricsToken 使用常量时间比对校验 Authorization: Bearer <METRICS_TOKEN>。
func (s *Service) ValidateMetricsToken(authHeader string) bool {
	if s == nil {
		return false
	}
	s.metricsTokenMu.RLock()
	tok := s.metricsToken
	s.metricsTokenMu.RUnlock()
	if tok == "" {
		return false
	}
	const prefix = "Bearer "
	if len(authHeader) <= len(prefix) || !strings.EqualFold(authHeader[:len(prefix)], prefix) {
		return false
	}
	provided := strings.TrimSpace(authHeader[len(prefix):])
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(tok)) == 1
}

// HasMetricsToken 返回是否已配置独立的 METRICS_TOKEN。
func (s *Service) HasMetricsToken() bool {
	if s == nil {
		return false
	}
	s.metricsTokenMu.RLock()
	tok := s.metricsToken
	s.metricsTokenMu.RUnlock()
	return tok != ""
}

// HTTPMiddleware 记录 HTTP 请求计数、耗时直方图与并发在途数，并完整透传 http.Flusher 以兼容 SSE。
func (s *Service) HTTPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		s.httpInFlight.Add(1)
		if s.prom != nil {
			s.prom.httpInFlight.Inc()
		}
		rw := &metricsResponseWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			s.httpInFlight.Add(-1)
			if s.prom != nil {
				s.prom.httpInFlight.Dec()
			}
			route := extractRoutePattern(r)
			s.recordHTTP(r.Method, route, rw.status, time.Since(start).Seconds())
		}()
		next.ServeHTTP(rw, r)
	})
}

func extractRoutePattern(r *http.Request) string {
	if rctx := chi.RouteContext(r.Context()); rctx != nil {
		if pat := rctx.RoutePattern(); pat != "" {
			return pat
		}
	}
	switch r.URL.Path {
	case "/healthz", "/readyz", "/metrics", "/mcp":
		return r.URL.Path
	default:
		return "/unmatched"
	}
}

func (s *Service) recordHTTP(method, route string, status int, durationSec float64) {
	if durationSec < 0 {
		durationSec = 0
	}
	statusStr := strconv.Itoa(status)

	reqKey := httpReqKey{Method: method, Route: route, Status: statusStr}
	s.httpMu.Lock()
	if _, exists := s.httpReqSeen[reqKey]; !exists {
		if len(s.httpReqSeen) >= maxHTTPSeries {
			reqKey.Route = "/_overflow"
		} else {
			s.httpReqSeen[reqKey] = struct{}{}
		}
	}
	s.httpMu.Unlock()

	if s.prom != nil {
		s.prom.httpRequests.WithLabelValues(reqKey.Method, reqKey.Route, reqKey.Status).Inc()
		s.prom.httpDuration.WithLabelValues(reqKey.Method, reqKey.Route).Observe(durationSec)
	}
}

type metricsResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *metricsResponseWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.status = code
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *metricsResponseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.status = http.StatusOK
		w.wroteHeader = true
	}
	return w.ResponseWriter.Write(b)
}

func (w *metricsResponseWriter) Flush() {
	if fl, ok := w.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (w *metricsResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// CollectSystemStatus 聚合运行态、数据库、Valkey、asynq 队列、IMAP IDLE 与 Blob 存储占用。
func (s *Service) CollectSystemStatus(ctx context.Context) SystemStatus {
	now := time.Now().UTC()
	st := SystemStatus{
		Status:      "healthy",
		CollectedAt: now,
		Runtime:     s.collectRuntime(now),
		Warnings:    make([]string, 0),
	}

	subCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var dbSnap dbSnapshot
	if s.dbCol != nil {
		dbSnap = s.dbCol.CollectDB(subCtx)
		st.Database = dbSnap.Database
	} else {
		st.Database = DatabaseStatus{
			Healthy:            false,
			Error:              "database pool not configured",
			ConnectionsByState: map[string]int64{},
			Tables:             []TableSize{},
		}
	}

	if s.valkeyCol != nil {
		st.Valkey = s.valkeyCol.CollectValkey(subCtx)
	} else {
		st.Valkey = ValkeyStatus{Healthy: false, Error: "valkey client not configured"}
	}

	if s.queueCol != nil {
		st.Queues = s.queueCol.CollectQueues(subCtx)
	} else {
		st.Queues = QueuesStatus{
			Healthy:           false,
			Error:             "asynq inspector not configured",
			Queues:            []QueueStats{},
			RecentFailedTasks: []FailedTaskSummary{},
		}
	}

	st.IMAPIdle = s.collectIMAPIdle(subCtx, dbSnap.Accounts)
	st.BlobStorage = s.collectBlobStorage(now, dbSnap.BlobObjects)

	s.mailserverStatsMu.RLock()
	msFn := s.mailserverStatsFn
	s.mailserverStatsMu.RUnlock()
	if msFn != nil {
		pending, retrying, failed, msErr := msFn(subCtx)
		st.MailserverCleanup = MailserverCleanupStatus{
			Configured: true,
			Pending:    pending,
			Retrying:   retrying,
			Failed:     failed,
		}
		if msErr != nil {
			st.MailserverCleanup.Error = truncateText(msErr.Error(), maxErrorTextLen)
		}
	}

	// Aggregate health status and actionable operational warnings
	useZH := i18n.FromContext(ctx) == i18n.LocaleZH
	if !st.Database.Healthy {
		st.Status = "degraded"
		if useZH {
			st.Warnings = append(st.Warnings, "PostgreSQL 连接或状态采集异常")
		} else {
			st.Warnings = append(st.Warnings, "PostgreSQL connection or health check failed")
		}
	}
	if !st.Valkey.Healthy {
		st.Status = "degraded"
		if useZH {
			st.Warnings = append(st.Warnings, "Valkey 连接或状态采集异常")
		} else {
			st.Warnings = append(st.Warnings, "Valkey connection or health check failed")
		}
	}
	if !st.Queues.Healthy {
		st.Status = "degraded"
		if useZH {
			st.Warnings = append(st.Warnings, "asynq 任务队列状态采集异常")
		} else {
			st.Warnings = append(st.Warnings, "Asynq task queue status collection failed")
		}
	}
	if st.Valkey.Healthy && st.Valkey.MaxMemoryBytes > 0 && st.Valkey.MemoryUsageRatio >= 0.80 {
		if useZH {
			st.Warnings = append(st.Warnings, fmt.Sprintf("Valkey 内存使用率已达 %.1f%%，请注意排查队列或缓存堆积", st.Valkey.MemoryUsageRatio*100))
		} else {
			st.Warnings = append(st.Warnings, fmt.Sprintf("Valkey memory usage reached %.1f%%; check for queue or cache backlog", st.Valkey.MemoryUsageRatio*100))
		}
	}
	var archivedTotal int
	for _, q := range st.Queues.Queues {
		archivedTotal += q.Archived
	}
	if archivedTotal > 0 {
		if useZH {
			st.Warnings = append(st.Warnings, fmt.Sprintf("asynq 队列存在 %d 个已归档失败任务（archived）", archivedTotal))
		} else {
			st.Warnings = append(st.Warnings, fmt.Sprintf("Asynq queues contain %d archived failed task(s)", archivedTotal))
		}
	}
	if len(st.IMAPIdle.RecentSyncErrors) > 0 {
		if useZH {
			st.Warnings = append(st.Warnings, fmt.Sprintf("存在 %d 个邮箱账号最近同步报错", len(st.IMAPIdle.RecentSyncErrors)))
		} else {
			st.Warnings = append(st.Warnings, fmt.Sprintf("%d mail account(s) reported recent sync errors", len(st.IMAPIdle.RecentSyncErrors)))
		}
	}
	if st.BlobStorage.Error != "" {
		st.Status = "degraded"
		if strings.Contains(strings.ToLower(st.BlobStorage.Error), "permission denied") {
			if useZH {
				st.Warnings = append(st.Warnings, fmt.Sprintf("本地存储目录不可写（%s）：请改用命名卷 mail-blobs 或执行 docker compose exec -u 0 app chown -R bryfo:bryfo %s（%s）", st.BlobStorage.Dir, st.BlobStorage.Dir, st.BlobStorage.Error))
			} else {
				st.Warnings = append(st.Warnings, fmt.Sprintf("Local blob directory is not writable (%s): use named volume mail-blobs or run `docker compose exec -u 0 app chown -R bryfo:bryfo %s` (%s)", st.BlobStorage.Dir, st.BlobStorage.Dir, st.BlobStorage.Error))
			}
		} else if useZH {
			st.Warnings = append(st.Warnings, "Blob 存储统计异常: "+st.BlobStorage.Error)
		} else {
			st.Warnings = append(st.Warnings, "Blob storage stats error: "+st.BlobStorage.Error)
		}
	} else if st.BlobStorage.FSTotalBytes > 0 && st.BlobStorage.FSUsedRatio >= 0.85 {
		if useZH {
			st.Warnings = append(st.Warnings, fmt.Sprintf("Blob 所在文件系统使用率已达 %.1f%%", st.BlobStorage.FSUsedRatio*100))
		} else {
			st.Warnings = append(st.Warnings, fmt.Sprintf("Blob filesystem usage reached %.1f%%", st.BlobStorage.FSUsedRatio*100))
		}
	}
	if st.MailserverCleanup.Failed > 0 {
		if useZH {
			st.Warnings = append(st.Warnings, fmt.Sprintf("托管邮局存在 %d 个清理失败死信任务", st.MailserverCleanup.Failed))
		} else {
			st.Warnings = append(st.Warnings, fmt.Sprintf("Managed mailserver has %d failed cleanup task(s)", st.MailserverCleanup.Failed))
		}
	}

	return st
}

func (s *Service) collectRuntime(now time.Time) RuntimeStatus {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	uptime := now.Sub(s.startedAt).Seconds()
	if uptime < 0 {
		uptime = 0
	}
	return RuntimeStatus{
		GoVersion:      runtime.Version(),
		StartedAt:      s.startedAt,
		UptimeSeconds:  roundFloat(uptime, 3),
		Goroutines:     runtime.NumGoroutine(),
		NumCPU:         runtime.NumCPU(),
		AllocBytes:     ms.Alloc,
		HeapAllocBytes: ms.HeapAlloc,
		HeapInuseBytes: ms.HeapInuse,
		HeapIdleBytes:  ms.HeapIdle,
		HeapObjects:    ms.HeapObjects,
		SysBytes:       ms.Sys,
		GCCycles:       ms.NumGC,
		GCPauseTotalMs: roundFloat(float64(ms.PauseTotalNs)/1e6, 3),
	}
}

func (s *Service) collectIMAPIdle(ctx context.Context, acc accountSummary) IMAPIdleStatus {
	s.idleMu.RLock()
	workerRunning := s.workerRunning
	online := s.currentLocalIDLECountLocked()
	s.idleMu.RUnlock()

	byStatus := make(map[string]int, len(acc.ByStatus))
	for k, v := range acc.ByStatus {
		byStatus[k] = v
	}
	errs := acc.SyncErrors
	if errs == nil {
		errs = []AccountSyncError{}
	}

	// 拆分为 APP_MODE=api 独立进程时，优先读取 Worker 上报到 Redis 的实时心跳；
	// 若心跳不存在则回退使用数据库活跃账号数。
	if !workerRunning && online == 0 {
		if s.idleReader != nil {
			if remoteCount, ok := s.idleReader.ReadIDLEActiveCount(ctx); ok {
				online = remoteCount
				workerRunning = true
			}
		}
		if !workerRunning && online == 0 {
			online = byStatus["idle"] + byStatus["syncing"]
		}
	}

	errCount := acc.ErrorCount
	if errCount < len(errs) {
		errCount = len(errs)
	}

	return IMAPIdleStatus{
		WorkerRunning:     workerRunning,
		OnlineConnections: online,
		TotalAccounts:     acc.Total,
		ActiveAccounts:    acc.Active,
		ErrorAccounts:     errCount,
		AccountsByStatus:  byStatus,
		RecentSyncErrors:  errs,
	}
}

func (s *Service) collectBlobStorage(now time.Time, dbStats blobObjectStats) BlobDiskStatus {
	s.blobMu.Lock()
	backend := s.storageBackend
	if backend == "" {
		backend = "local"
	}
	s.blobMu.Unlock()

	if backend == "s3" {
		return BlobDiskStatus{
			Backend:    "s3",
			Dir:        "s3",
			TotalBytes: dbStats.TotalBytes,
			FileCount:  dbStats.Count,
			ScannedAt:  now,
			Error:      dbStats.Err,
		}
	}

	if s.blobDir == "" {
		return BlobDiskStatus{
			Backend:   "local",
			ScannedAt: now,
		}
	}

	s.blobMu.Lock()
	if !s.blobCachedAt.IsZero() && now.Sub(s.blobCachedAt) < s.blobCacheTTL {
		cached := s.blobCached
		s.blobMu.Unlock()
		return cached
	}
	s.blobMu.Unlock()

	res := BlobDiskStatus{
		Backend:   "local",
		Dir:       s.blobDir,
		ScannedAt: now,
	}

	info, err := os.Stat(s.blobDir)
	if err != nil {
		if !os.IsNotExist(err) {
			res.Error = err.Error()
		}
	} else if !info.IsDir() {
		res.Error = "blob_dir is not a directory"
	} else {
		var totalBytes, fileCount int64
		walkErr := filepath.WalkDir(s.blobDir, func(_ string, d fs.DirEntry, werr error) error {
			if werr != nil {
				if os.IsNotExist(werr) {
					return nil
				}
				return werr
			}
			if d.IsDir() {
				return nil
			}
			fi, ierr := d.Info()
			if ierr != nil {
				if os.IsNotExist(ierr) {
					return nil
				}
				return nil
			}
			fileCount++
			totalBytes += fi.Size()
			return nil
		})
		res.TotalBytes = totalBytes
		res.FileCount = fileCount
		if walkErr != nil {
			res.Error = walkErr.Error()
		} else if wErr := storage.ProbeDirWritable(s.blobDir); wErr != nil {
			res.Error = wErr.Error()
		}

		if fsTotal, fsAvail, fsErr := statFilesystem(s.blobDir); fsErr == nil && fsTotal > 0 {
			res.FSTotalBytes = fsTotal
			res.FSAvailableBytes = fsAvail
			if fsAvail <= fsTotal {
				res.FSUsedRatio = roundFloat(float64(fsTotal-fsAvail)/float64(fsTotal), 4)
			}
		}
	}

	s.blobMu.Lock()
	s.blobCached = res
	s.blobCachedAt = now
	s.blobMu.Unlock()

	return res
}

func roundFloat(v float64, decimals int) float64 {
	pow := math.Pow(10, float64(decimals))
	return math.Round(v*pow) / pow
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || len(s) <= max {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}

// ============================================================
// Concrete Collectors (PostgreSQL / Valkey / asynq)
// ============================================================

type pgDBCollector struct {
	pool *pgxpool.Pool
}

func (c *pgDBCollector) CollectDB(ctx context.Context) dbSnapshot {
	snap := dbSnapshot{
		Database: DatabaseStatus{
			Healthy:            true,
			ConnectionsByState: make(map[string]int64),
			Tables:             make([]TableSize, 0),
		},
		Accounts: accountSummary{
			ByStatus:   make(map[string]int),
			SyncErrors: make([]AccountSyncError, 0),
		},
	}

	ps := c.pool.Stat()
	snap.Database.PoolTotalConns = ps.TotalConns()
	snap.Database.PoolAcquiredConns = ps.AcquiredConns()
	snap.Database.PoolIdleConns = ps.IdleConns()
	snap.Database.PoolMaxConns = ps.MaxConns()

	if err := c.pool.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&snap.Database.TotalSizeBytes); err != nil {
		snap.Database.Healthy = false
		snap.Database.Error = err.Error()
		return snap
	}

	// pg_stat_activity 连接分布
	if rows, err := c.pool.Query(ctx, `
		SELECT COALESCE(state, 'unknown'), COUNT(*)
		FROM pg_stat_activity
		WHERE datname = current_database()
		GROUP BY 1
	`); err == nil {
		for rows.Next() {
			var state string
			var cnt int64
			if err := rows.Scan(&state, &cnt); err == nil {
				snap.Database.ConnectionsByState[state] = cnt
				if state == "active" {
					snap.Database.ActiveConnections = cnt
				}
			}
		}
		rows.Close()
	}

	// 各用户表体积 Top 20
	if rows, err := c.pool.Query(ctx, `
		SELECT relname,
		       pg_total_relation_size(relid),
		       pg_relation_size(relid),
		       pg_indexes_size(relid),
		       n_live_tup
		FROM pg_stat_user_tables
		ORDER BY pg_total_relation_size(relid) DESC
		LIMIT 20
	`); err == nil {
		for rows.Next() {
			var ts TableSize
			if err := rows.Scan(&ts.Name, &ts.TotalBytes, &ts.TableBytes, &ts.IndexBytes, &ts.EstimatedRows); err == nil {
				snap.Database.Tables = append(snap.Database.Tables, ts)
			}
		}
		rows.Close()
	}

	// 邮箱账号状态统计与最近同步报错
	if rows, err := c.pool.Query(ctx, `SELECT sync_status, COUNT(*) FROM mail_accounts GROUP BY sync_status`); err == nil {
		for rows.Next() {
			var status string
			var cnt int
			if err := rows.Scan(&status, &cnt); err == nil {
				snap.Accounts.ByStatus[status] = cnt
				snap.Accounts.Total += cnt
				if status != "paused" {
					snap.Accounts.Active += cnt
				}
			}
		}
		rows.Close()
	}

	_ = c.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM mail_accounts
		WHERE btrim(COALESCE(last_error, '')) <> '' OR sync_status IN ('error', 'auth_required')
	`).Scan(&snap.Accounts.ErrorCount)

	if rows, err := c.pool.Query(ctx, `
		SELECT id, email, provider_preset, sync_status, COALESCE(last_error, ''), last_sync_at, updated_at
		FROM mail_accounts
		WHERE btrim(COALESCE(last_error, '')) <> '' OR sync_status IN ('error', 'auth_required')
		ORDER BY updated_at DESC
		LIMIT 20
	`); err == nil {
		for rows.Next() {
			var ae AccountSyncError
			if err := rows.Scan(&ae.AccountID, &ae.Email, &ae.ProviderPreset, &ae.SyncStatus, &ae.LastError, &ae.LastSyncAt, &ae.UpdatedAt); err == nil {
				ae.LastError = truncateText(ae.LastError, maxErrorTextLen)
				snap.Accounts.SyncErrors = append(snap.Accounts.SyncErrors, ae)
			}
		}
		rows.Close()
	}

	// S3 / 去重对象存储统计（blob_objects，仅统计仍被有效引用的对象 ref_count > 0）
	var objCount, objBytes int64
	if err := c.pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(size_bytes), 0)
		FROM blob_objects
		WHERE storage_backend = 's3' AND ref_count > 0
	`).Scan(&objCount, &objBytes); err == nil {
		snap.BlobObjects.Count = objCount
		snap.BlobObjects.TotalBytes = objBytes
	} else {
		snap.BlobObjects.Err = truncateText(err.Error(), maxErrorTextLen)
	}

	return snap
}

type redisValkeyCollector struct {
	rdb *redis.Client
}

func (c *redisValkeyCollector) ReadIDLEActiveCount(ctx context.Context) (int, bool) {
	if c == nil || c.rdb == nil {
		return 0, false
	}
	raw, err := c.rdb.Get(ctx, idleActiveCountRedisKey).Result()
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func (c *redisValkeyCollector) CollectValkey(ctx context.Context) ValkeyStatus {
	raw, err := c.rdb.Info(ctx, "memory", "clients", "server", "persistence").Result()
	if err != nil {
		return ValkeyStatus{Healthy: false, Error: err.Error()}
	}
	st := parseRedisInfo(raw)
	st.Healthy = true
	if keys, err := c.rdb.DBSize(ctx).Result(); err == nil {
		st.DBKeys = keys
	}
	return st
}

// parseRedisInfo 解析 Redis / Valkey INFO 文本响应中的关键内存与运行指标。
func parseRedisInfo(raw string) ValkeyStatus {
	kv := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}

	st := ValkeyStatus{
		UsedMemoryBytes:     parseInt64(kv["used_memory"]),
		UsedMemoryRSSBytes:  parseInt64(kv["used_memory_rss"]),
		UsedMemoryPeakBytes: parseInt64(kv["used_memory_peak"]),
		MaxMemoryBytes:      parseInt64(kv["maxmemory"]),
		MaxMemoryPolicy:     kv["maxmemory_policy"],
		ConnectedClients:    parseInt64(kv["connected_clients"]),
		AOFEnabled:          kv["aof_enabled"] == "1",
		UptimeSeconds:       parseInt64(kv["uptime_in_seconds"]),
	}
	if st.MaxMemoryBytes > 0 {
		st.MemoryUsageRatio = roundFloat(float64(st.UsedMemoryBytes)/float64(st.MaxMemoryBytes), 4)
	}
	return st
}

func parseInt64(s string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

type asynqQueueCollector struct {
	inspector *asynq.Inspector
}

func (c *asynqQueueCollector) CollectQueues(_ context.Context) QueuesStatus {
	res := QueuesStatus{
		Healthy:           true,
		Queues:            make([]QueueStats, 0, len(knownAsynqQueues)),
		RecentFailedTasks: make([]FailedTaskSummary, 0),
	}

	discovered, err := c.inspector.Queues()
	if err != nil {
		res.Healthy = false
		res.Error = err.Error()
		return res
	}

	nameSet := make(map[string]struct{}, len(knownAsynqQueues)+len(discovered))
	for _, q := range knownAsynqQueues {
		nameSet[q] = struct{}{}
	}
	for _, q := range discovered {
		if q != "" {
			nameSet[q] = struct{}{}
		}
	}
	names := make([]string, 0, len(nameSet))
	for q := range nameSet {
		names = append(names, q)
	}
	sort.Strings(names)

	for _, q := range names {
		qi, err := c.inspector.GetQueueInfo(q)
		if err != nil {
			if errors.Is(err, asynq.ErrQueueNotFound) {
				res.Queues = append(res.Queues, QueueStats{Name: q})
				continue
			}
			res.Healthy = false
			res.Error = err.Error()
			continue
		}
		res.Queues = append(res.Queues, QueueStats{
			Name:             qi.Queue,
			Pending:          qi.Pending,
			Active:           qi.Active,
			Scheduled:        qi.Scheduled,
			Retry:            qi.Retry,
			Archived:         qi.Archived,
			Completed:        qi.Completed,
			Aggregating:      qi.Aggregating,
			ProcessedToday:   qi.Processed,
			FailedToday:      qi.Failed,
			ProcessedTotal:   qi.ProcessedTotal,
			FailedTotal:      qi.FailedTotal,
			MemoryUsageBytes: qi.MemoryUsage,
			LatencySeconds:   roundFloat(qi.Latency.Seconds(), 3),
			Paused:           qi.Paused,
		})

		// 仅提取失败任务元数据，绝不回传 task.Payload 避免泄露邮件正文或凭据。
		if archived, err := c.inspector.ListArchivedTasks(q, asynq.PageSize(10)); err == nil {
			for _, t := range archived {
				res.RecentFailedTasks = append(res.RecentFailedTasks, toFailedSummary(t, "archived"))
			}
		}
		if retries, err := c.inspector.ListRetryTasks(q, asynq.PageSize(10)); err == nil {
			for _, t := range retries {
				res.RecentFailedTasks = append(res.RecentFailedTasks, toFailedSummary(t, "retry"))
			}
		}
	}

	sort.Slice(res.RecentFailedTasks, func(i, j int) bool {
		ti := res.RecentFailedTasks[i].LastFailedAt
		tj := res.RecentFailedTasks[j].LastFailedAt
		if ti == nil && tj == nil {
			return res.RecentFailedTasks[i].ID < res.RecentFailedTasks[j].ID
		}
		if ti == nil {
			return false
		}
		if tj == nil {
			return true
		}
		return ti.After(*tj)
	})
	if len(res.RecentFailedTasks) > maxFailedTasksShown {
		res.RecentFailedTasks = res.RecentFailedTasks[:maxFailedTasksShown]
	}

	return res
}

func toFailedSummary(t *asynq.TaskInfo, state string) FailedTaskSummary {
	item := FailedTaskSummary{
		ID:       t.ID,
		Queue:    t.Queue,
		Type:     t.Type,
		State:    state,
		Retried:  t.Retried,
		MaxRetry: t.MaxRetry,
		LastErr:  truncateText(t.LastErr, maxErrorTextLen),
	}
	if !t.LastFailedAt.IsZero() {
		ts := t.LastFailedAt.UTC()
		item.LastFailedAt = &ts
	}
	if !t.NextProcessAt.IsZero() {
		ts := t.NextProcessAt.UTC()
		item.NextProcessAt = &ts
	}
	return item
}

// RetryArchivedTasks 将指定队列（为空则遍历所有已知队列）的已归档失败任务重新入队执行。
func (s *Service) RetryArchivedTasks(ctx context.Context, queue string) (int, error) {
	if s == nil || s.queueMgr == nil {
		return 0, ErrQueueManagerUnavailable
	}
	return s.queueMgr.RetryArchivedTasks(ctx, queue)
}

// ClearArchivedTasks 清空指定队列（为空则遍历所有已知队列）的已归档失败任务（死信）。
func (s *Service) ClearArchivedTasks(ctx context.Context, queue string) (int, error) {
	if s == nil || s.queueMgr == nil {
		return 0, ErrQueueManagerUnavailable
	}
	return s.queueMgr.ClearArchivedTasks(ctx, queue)
}

// ActOnQueueTask 对单条失败/重试任务执行重试（retry）或移除（delete）操作。
func (s *Service) ActOnQueueTask(ctx context.Context, queue, taskID, action string) error {
	q := strings.TrimSpace(queue)
	id := strings.TrimSpace(taskID)
	act := strings.ToLower(strings.TrimSpace(action))
	if q == "" || id == "" {
		return fmt.Errorf("%w: queue and id are required", ErrQueueActionInvalid)
	}
	if act != "retry" && act != "delete" {
		return fmt.Errorf("%w: unsupported queue task action %q", ErrQueueActionInvalid, action)
	}
	if s == nil || s.queueMgr == nil {
		return ErrQueueManagerUnavailable
	}
	return s.queueMgr.ActOnQueueTask(ctx, q, id, act)
}

func (c *asynqQueueCollector) resolveQueueNames(queue string) ([]string, error) {
	if q := strings.TrimSpace(queue); q != "" {
		return []string{q}, nil
	}
	discovered, err := c.inspector.Queues()
	if err != nil {
		return nil, err
	}
	nameSet := make(map[string]struct{}, len(knownAsynqQueues)+len(discovered))
	for _, q := range knownAsynqQueues {
		nameSet[q] = struct{}{}
	}
	for _, q := range discovered {
		if q != "" {
			nameSet[q] = struct{}{}
		}
	}
	names := make([]string, 0, len(nameSet))
	for q := range nameSet {
		names = append(names, q)
	}
	sort.Strings(names)
	return names, nil
}

func (c *asynqQueueCollector) RetryArchivedTasks(_ context.Context, queue string) (int, error) {
	names, err := c.resolveQueueNames(queue)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, q := range names {
		n, err := c.inspector.RunAllArchivedTasks(q)
		if err != nil {
			if errors.Is(err, asynq.ErrQueueNotFound) {
				continue
			}
			return total, err
		}
		total += n
	}
	return total, nil
}

func (c *asynqQueueCollector) ClearArchivedTasks(_ context.Context, queue string) (int, error) {
	names, err := c.resolveQueueNames(queue)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, q := range names {
		n, err := c.inspector.DeleteAllArchivedTasks(q)
		if err != nil {
			if errors.Is(err, asynq.ErrQueueNotFound) {
				continue
			}
			return total, err
		}
		total += n
	}
	return total, nil
}

func (c *asynqQueueCollector) ActOnQueueTask(_ context.Context, queue, taskID, action string) error {
	q := strings.TrimSpace(queue)
	id := strings.TrimSpace(taskID)
	act := strings.ToLower(strings.TrimSpace(action))
	if q == "" || id == "" {
		return fmt.Errorf("%w: queue and id are required", ErrQueueActionInvalid)
	}
	switch act {
	case "retry":
		if err := c.inspector.RunTask(q, id); err != nil {
			if errors.Is(err, asynq.ErrTaskNotFound) || errors.Is(err, asynq.ErrQueueNotFound) {
				return fmt.Errorf("queue task %s/%s not found: %w", q, id, err)
			}
			return err
		}
		return nil
	case "delete":
		if err := c.inspector.DeleteTask(q, id); err != nil {
			if errors.Is(err, asynq.ErrTaskNotFound) || errors.Is(err, asynq.ErrQueueNotFound) {
				return nil
			}
			return err
		}
		return nil
	default:
		return fmt.Errorf("%w: unsupported queue task action %q", ErrQueueActionInvalid, action)
	}
}
