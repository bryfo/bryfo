//go:build !local_lite

package ops

import (
	"bytes"
	"context"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
)

// promMetrics 封装基于官方 prometheus/client_golang 的常驻 Counter / Gauge / Histogram 指标集合。
type promMetrics struct {
	registry *prometheus.Registry

	httpInFlight       prometheus.Gauge
	httpRequests       *prometheus.CounterVec
	httpDuration       *prometheus.HistogramVec
	aiRequests         *prometheus.CounterVec
	aiLatency          *prometheus.HistogramVec
	aiCredits          *prometheus.CounterVec
	payCallbacks       *prometheus.CounterVec
	payRevenue         *prometheus.CounterVec
	payRevenueCurrency *prometheus.CounterVec
	ondemandFetch      *prometheus.CounterVec
	dedupHits          prometheus.Counter
}

var defaultAIBuckets = []float64{
	0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60,
}

func newPromMetrics() *promMetrics {
	reg := prometheus.NewRegistry()

	pm := &promMetrics{
		registry: reg,
		httpInFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "bryfo_http_requests_in_flight",
			Help: "Current number of HTTP requests being served.",
		}),
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bryfo_http_requests_total",
			Help: "Total HTTP requests processed by method, route, and status code.",
		}, []string{"method", "route", "status"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "bryfo_http_request_duration_seconds",
			Help:    "HTTP request latency distribution in seconds.",
			Buckets: defaultHTTPBuckets,
		}, []string{"method", "route"}),
		aiRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bryfo_ai_requests_total",
			Help: "Total AI requests processed by billing mode (site|byok), kind (chat|summarize|compose|classify|embedding), and status (ok|error|rate_limited|insufficient_credits).",
		}, []string{"mode", "kind", "status"}),
		aiLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "bryfo_ai_request_duration_seconds",
			Help:    "Upstream AI request latency distribution in seconds by mode and kind.",
			Buckets: defaultAIBuckets,
		}, []string{"mode", "kind"}),
		aiCredits: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bryfo_ai_credits_charged_total",
			Help: "Total AI credits charged by operation kind.",
		}, []string{"kind"}),
		payCallbacks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bryfo_payment_callbacks_total",
			Help: "Total payment gateway callbacks processed by provider and status.",
		}, []string{"provider", "status"}),
		payRevenue: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bryfo_payment_revenue_cents_total",
			Help: "Total confirmed payment revenue in cents by provider.",
		}, []string{"provider"}),
		payRevenueCurrency: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bryfo_payment_revenue_currency_cents_total",
			Help: "Total confirmed payment revenue in cents by provider and currency.",
		}, []string{"provider", "currency"}),
		ondemandFetch: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "bryfo_storage_ondemand_fetches_total",
			Help: "Total on-demand IMAP attachment/raw fetches by status (hit_cache|fetched|error).",
		}, []string{"status"}),
		dedupHits: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "bryfo_storage_dedup_hits_total",
			Help: "Total SHA-256 blob deduplication hits avoiding duplicate storage writes.",
		}),
	}

	reg.MustRegister(
		pm.httpInFlight,
		pm.httpRequests,
		pm.httpDuration,
		pm.aiRequests,
		pm.aiLatency,
		pm.aiCredits,
		pm.payCallbacks,
		pm.payRevenue,
		pm.payRevenueCurrency,
		pm.ondemandFetch,
		pm.dedupHits,
	)

	return pm
}

// RecordAIRequest 记录一次 AI 调用请求指标。
func (s *Service) RecordAIRequest(mode, kind, status string) {
	if s == nil || s.prom == nil {
		return
	}
	s.prom.aiRequests.WithLabelValues(cleanLabel(mode), cleanLabel(kind), cleanLabel(status)).Inc()
}

// RecordAILatency 记录一次上游 AI 调用耗时（秒）。
func (s *Service) RecordAILatency(mode, kind string, sec float64) {
	if s == nil || s.prom == nil || sec < 0 {
		return
	}
	s.prom.aiLatency.WithLabelValues(cleanLabel(mode), cleanLabel(kind)).Observe(sec)
}

// RecordAICreditsCharged 记录一次站点 AI 实扣点数。
func (s *Service) RecordAICreditsCharged(kind string, credits int64) {
	if s == nil || s.prom == nil || credits <= 0 {
		return
	}
	s.prom.aiCredits.WithLabelValues(cleanLabel(kind)).Add(float64(credits))
}

// RecordPaymentCallback 记录一次支付回调处理及实付金额（分）。
func (s *Service) RecordPaymentCallback(provider, status string, paidCents int64) {
	if s == nil || s.prom == nil {
		return
	}
	p := cleanLabel(provider)
	s.prom.payCallbacks.WithLabelValues(p, cleanLabel(status)).Inc()
	if paidCents > 0 {
		s.prom.payRevenue.WithLabelValues(p).Add(float64(paidCents))
	}
}

// RecordPaymentCallbackWithCurrency 记录一次带币种标签的支付回调及实付金额（分）。
func (s *Service) RecordPaymentCallbackWithCurrency(provider, status, currency string, paidCents int64) {
	if s == nil || s.prom == nil {
		return
	}
	s.RecordPaymentCallback(provider, status, paidCents)
	if paidCents > 0 {
		cur := strings.ToUpper(strings.TrimSpace(currency))
		if cur == "" {
			cur = "CNY"
		}
		s.prom.payRevenueCurrency.WithLabelValues(cleanLabel(provider), cur).Add(float64(paidCents))
	}
}

// RecordStorageOnDemandFetch 记录一次大附件/原文按需拉取结果。
func (s *Service) RecordStorageOnDemandFetch(status string) {
	if s == nil || s.prom == nil {
		return
	}
	s.prom.ondemandFetch.WithLabelValues(cleanLabel(status)).Inc()
}

// RecordStorageDedupHit 记录一次 SHA-256 Blob 去重命中。
func (s *Service) RecordStorageDedupHit() {
	if s == nil || s.prom == nil {
		return
	}
	s.prom.dedupHits.Inc()
}

func cleanLabel(v string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "" {
		return "unknown"
	}
	return v
}

// snapshotCollector 将一次 CollectSystemStatus 快照通过官方 prometheus.Collector 接口导出。
type snapshotCollector struct {
	st SystemStatus
}

var (
	descInfo                = prometheus.NewDesc("bryfo_info", "Static build and runtime information about Bryfo.", []string{"go_version"}, nil)
	descUptime              = prometheus.NewDesc("bryfo_uptime_seconds", "Seconds since the Bryfo process started.", nil, nil)
	descGoGoroutines        = prometheus.NewDesc("go_goroutines", "Number of goroutines that currently exist.", nil, nil)
	descGoMemAlloc          = prometheus.NewDesc("go_memstats_alloc_bytes", "Number of bytes allocated and still in use.", nil, nil)
	descGoHeapAlloc         = prometheus.NewDesc("go_memstats_heap_alloc_bytes", "Number of heap bytes allocated and still in use.", nil, nil)
	descGoHeapInuse         = prometheus.NewDesc("go_memstats_heap_inuse_bytes", "Number of heap bytes that are in use.", nil, nil)
	descGoHeapIdle          = prometheus.NewDesc("go_memstats_heap_idle_bytes", "Number of heap bytes waiting to be used.", nil, nil)
	descGoHeapObjects       = prometheus.NewDesc("go_memstats_heap_objects", "Number of allocated heap objects.", nil, nil)
	descGoSysBytes          = prometheus.NewDesc("go_memstats_sys_bytes", "Number of bytes obtained from system.", nil, nil)
	descGoGCCycles          = prometheus.NewDesc("go_gc_cycles_total", "Total number of completed Go GC cycles.", nil, nil)
	descGoGCPauseSeconds    = prometheus.NewDesc("go_gc_pause_seconds_total", "Cumulative Go GC stop-the-world pause time in seconds.", nil, nil)
	descWorkerRunning       = prometheus.NewDesc("bryfo_worker_running", "Whether an IMAP/Asynq worker is actively running (1 = running, 0 = stopped).", nil, nil)
	descIMAPIdleConns       = prometheus.NewDesc("bryfo_imap_idle_connections", "Number of active IMAP IDLE connections.", nil, nil)
	descIdleActiveAccounts  = prometheus.NewDesc("bryfo_idle_active_accounts", "Number of non-paused mail accounts eligible for IMAP sync/IDLE.", nil, nil)
	descMailAccountsTotal   = prometheus.NewDesc("bryfo_mail_accounts_total", "Mail accounts grouped by sync_status.", []string{"status"}, nil)
	descMailAccountsErrors  = prometheus.NewDesc("bryfo_mail_accounts_with_errors", "Number of mail accounts currently reporting sync errors.", nil, nil)
	descAsynqQueueTasks     = prometheus.NewDesc("bryfo_asynq_queue_tasks", "Current number of asynq tasks per queue and state.", []string{"queue", "state"}, nil)
	descAsynqQueueFailed    = prometheus.NewDesc("bryfo_asynq_queue_failed_total", "Cumulative failed asynq tasks per queue.", []string{"queue"}, nil)
	descAsynqQueueProcessed = prometheus.NewDesc("bryfo_asynq_queue_processed_total", "Cumulative processed asynq tasks per queue.", []string{"queue"}, nil)
	descAsynqQueueLatency   = prometheus.NewDesc("bryfo_asynq_queue_latency_seconds", "Oldest pending task latency per queue in seconds.", []string{"queue"}, nil)
	descAsynqQueueMemory    = prometheus.NewDesc("bryfo_asynq_queue_memory_bytes", "Approximate Valkey memory used by each asynq queue in bytes.", []string{"queue"}, nil)
	descValkeyUp            = prometheus.NewDesc("bryfo_valkey_up", "Whether Valkey is reachable (1 = up, 0 = down).", nil, nil)
	descValkeyMemUsed       = prometheus.NewDesc("bryfo_valkey_memory_used_bytes", "Valkey used memory in bytes.", nil, nil)
	descValkeyMemRSS        = prometheus.NewDesc("bryfo_valkey_memory_rss_bytes", "Valkey resident set size in bytes.", nil, nil)
	descValkeyMemPeak       = prometheus.NewDesc("bryfo_valkey_memory_peak_bytes", "Valkey peak memory consumed in bytes.", nil, nil)
	descValkeyMemMax        = prometheus.NewDesc("bryfo_valkey_memory_max_bytes", "Configured Valkey maxmemory limit in bytes (0 means unlimited).", nil, nil)
	descValkeyMemRatio      = prometheus.NewDesc("bryfo_valkey_memory_usage_ratio", "Ratio of Valkey used_memory to maxmemory (0 if unlimited).", nil, nil)
	descValkeyClients       = prometheus.NewDesc("bryfo_valkey_connected_clients", "Number of client connections to Valkey.", nil, nil)
	descValkeyDBKeys        = prometheus.NewDesc("bryfo_valkey_db_keys", "Total number of keys in the active Valkey DB.", nil, nil)
	descDBUp                = prometheus.NewDesc("bryfo_db_up", "Whether PostgreSQL is reachable (1 = up, 0 = down).", nil, nil)
	descDBSize              = prometheus.NewDesc("bryfo_db_size_bytes", "Current PostgreSQL database size in bytes.", nil, nil)
	descDBPoolConns         = prometheus.NewDesc("bryfo_db_pool_connections", "pgxpool connection counts by state.", []string{"state"}, nil)
	descDBActiveConns       = prometheus.NewDesc("bryfo_db_active_connections", "Active backend connections reported by pg_stat_activity.", nil, nil)
	descBlobStorageBackend  = prometheus.NewDesc("bryfo_blob_storage_backend_info", "Active blob storage backend indicator (1 for active backend).", []string{"backend"}, nil)
	descBlobDiskUsage       = prometheus.NewDesc("bryfo_blob_disk_usage_bytes", "Total usage of Blob storage in bytes (local disk or S3 blob_objects).", nil, nil)
	descBlobFilesTotal      = prometheus.NewDesc("bryfo_blob_files_total", "Total number of objects/files in Blob storage.", nil, nil)
	descBlobFSAvail         = prometheus.NewDesc("bryfo_blob_fs_available_bytes", "Available filesystem bytes on the local Blob storage mount.", nil, nil)
	descBlobFSTotal         = prometheus.NewDesc("bryfo_blob_fs_total_bytes", "Total filesystem bytes on the local Blob storage mount.", nil, nil)
	descMailserverCleanup   = prometheus.NewDesc("bryfo_mailserver_cleanup_tasks", "Current number of managed mailserver cleanup tasks by status.", []string{"status"}, nil)
)

func (c snapshotCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{
		descInfo, descUptime, descGoGoroutines, descGoMemAlloc, descGoHeapAlloc,
		descGoHeapInuse, descGoHeapIdle, descGoHeapObjects, descGoSysBytes,
		descGoGCCycles, descGoGCPauseSeconds, descWorkerRunning, descIMAPIdleConns,
		descIdleActiveAccounts, descMailAccountsTotal,
		descMailAccountsErrors, descAsynqQueueTasks, descAsynqQueueFailed,
		descAsynqQueueProcessed, descAsynqQueueLatency, descAsynqQueueMemory,
		descValkeyUp, descValkeyMemUsed, descValkeyMemRSS, descValkeyMemPeak,
		descValkeyMemMax, descValkeyMemRatio, descValkeyClients, descValkeyDBKeys,
		descDBUp, descDBSize, descDBPoolConns, descDBActiveConns,
		descBlobStorageBackend, descBlobDiskUsage, descBlobFilesTotal, descBlobFSAvail, descBlobFSTotal,
		descMailserverCleanup,
	} {
		ch <- d
	}
}

func (c snapshotCollector) Collect(ch chan<- prometheus.Metric) {
	st := c.st
	ch <- prometheus.MustNewConstMetric(descInfo, prometheus.GaugeValue, 1, st.Runtime.GoVersion)
	ch <- prometheus.MustNewConstMetric(descUptime, prometheus.GaugeValue, st.Runtime.UptimeSeconds)
	ch <- prometheus.MustNewConstMetric(descGoGoroutines, prometheus.GaugeValue, float64(st.Runtime.Goroutines))
	ch <- prometheus.MustNewConstMetric(descGoMemAlloc, prometheus.GaugeValue, float64(st.Runtime.AllocBytes))
	ch <- prometheus.MustNewConstMetric(descGoHeapAlloc, prometheus.GaugeValue, float64(st.Runtime.HeapAllocBytes))
	ch <- prometheus.MustNewConstMetric(descGoHeapInuse, prometheus.GaugeValue, float64(st.Runtime.HeapInuseBytes))
	ch <- prometheus.MustNewConstMetric(descGoHeapIdle, prometheus.GaugeValue, float64(st.Runtime.HeapIdleBytes))
	ch <- prometheus.MustNewConstMetric(descGoHeapObjects, prometheus.GaugeValue, float64(st.Runtime.HeapObjects))
	ch <- prometheus.MustNewConstMetric(descGoSysBytes, prometheus.GaugeValue, float64(st.Runtime.SysBytes))
	ch <- prometheus.MustNewConstMetric(descGoGCCycles, prometheus.CounterValue, float64(st.Runtime.GCCycles))
	ch <- prometheus.MustNewConstMetric(descGoGCPauseSeconds, prometheus.CounterValue, st.Runtime.GCPauseTotalMs/1000.0)

	ch <- prometheus.MustNewConstMetric(descWorkerRunning, prometheus.GaugeValue, float64(boolToInt(st.IMAPIdle.WorkerRunning)))
	ch <- prometheus.MustNewConstMetric(descIMAPIdleConns, prometheus.GaugeValue, float64(st.IMAPIdle.OnlineConnections))
	ch <- prometheus.MustNewConstMetric(descIdleActiveAccounts, prometheus.GaugeValue, float64(st.IMAPIdle.ActiveAccounts))
	for _, statusName := range []string{"idle", "syncing", "error", "auth_required", "paused"} {
		ch <- prometheus.MustNewConstMetric(descMailAccountsTotal, prometheus.GaugeValue, float64(st.IMAPIdle.AccountsByStatus[statusName]), statusName)
	}
	errAccounts := st.IMAPIdle.ErrorAccounts
	if errAccounts < len(st.IMAPIdle.RecentSyncErrors) {
		errAccounts = len(st.IMAPIdle.RecentSyncErrors)
	}
	ch <- prometheus.MustNewConstMetric(descMailAccountsErrors, prometheus.GaugeValue, float64(errAccounts))

	for _, q := range st.Queues.Queues {
		ch <- prometheus.MustNewConstMetric(descAsynqQueueTasks, prometheus.GaugeValue, float64(q.Pending), q.Name, "pending")
		ch <- prometheus.MustNewConstMetric(descAsynqQueueTasks, prometheus.GaugeValue, float64(q.Active), q.Name, "active")
		ch <- prometheus.MustNewConstMetric(descAsynqQueueTasks, prometheus.GaugeValue, float64(q.Scheduled), q.Name, "scheduled")
		ch <- prometheus.MustNewConstMetric(descAsynqQueueTasks, prometheus.GaugeValue, float64(q.Retry), q.Name, "retry")
		ch <- prometheus.MustNewConstMetric(descAsynqQueueTasks, prometheus.GaugeValue, float64(q.Archived), q.Name, "archived")
		ch <- prometheus.MustNewConstMetric(descAsynqQueueTasks, prometheus.GaugeValue, float64(q.Completed), q.Name, "completed")
		ch <- prometheus.MustNewConstMetric(descAsynqQueueTasks, prometheus.GaugeValue, float64(q.Aggregating), q.Name, "aggregating")
		ch <- prometheus.MustNewConstMetric(descAsynqQueueFailed, prometheus.CounterValue, float64(q.FailedTotal), q.Name)
		ch <- prometheus.MustNewConstMetric(descAsynqQueueProcessed, prometheus.CounterValue, float64(q.ProcessedTotal), q.Name)
		ch <- prometheus.MustNewConstMetric(descAsynqQueueLatency, prometheus.GaugeValue, q.LatencySeconds, q.Name)
		ch <- prometheus.MustNewConstMetric(descAsynqQueueMemory, prometheus.GaugeValue, float64(q.MemoryUsageBytes), q.Name)
	}

	ch <- prometheus.MustNewConstMetric(descValkeyUp, prometheus.GaugeValue, float64(boolToInt(st.Valkey.Healthy)))
	ch <- prometheus.MustNewConstMetric(descValkeyMemUsed, prometheus.GaugeValue, float64(st.Valkey.UsedMemoryBytes))
	ch <- prometheus.MustNewConstMetric(descValkeyMemRSS, prometheus.GaugeValue, float64(st.Valkey.UsedMemoryRSSBytes))
	ch <- prometheus.MustNewConstMetric(descValkeyMemPeak, prometheus.GaugeValue, float64(st.Valkey.UsedMemoryPeakBytes))
	ch <- prometheus.MustNewConstMetric(descValkeyMemMax, prometheus.GaugeValue, float64(st.Valkey.MaxMemoryBytes))
	ch <- prometheus.MustNewConstMetric(descValkeyMemRatio, prometheus.GaugeValue, st.Valkey.MemoryUsageRatio)
	ch <- prometheus.MustNewConstMetric(descValkeyClients, prometheus.GaugeValue, float64(st.Valkey.ConnectedClients))
	ch <- prometheus.MustNewConstMetric(descValkeyDBKeys, prometheus.GaugeValue, float64(st.Valkey.DBKeys))

	ch <- prometheus.MustNewConstMetric(descDBUp, prometheus.GaugeValue, float64(boolToInt(st.Database.Healthy)))
	ch <- prometheus.MustNewConstMetric(descDBSize, prometheus.GaugeValue, float64(st.Database.TotalSizeBytes))
	ch <- prometheus.MustNewConstMetric(descDBPoolConns, prometheus.GaugeValue, float64(st.Database.PoolAcquiredConns), "acquired")
	ch <- prometheus.MustNewConstMetric(descDBPoolConns, prometheus.GaugeValue, float64(st.Database.PoolIdleConns), "idle")
	ch <- prometheus.MustNewConstMetric(descDBPoolConns, prometheus.GaugeValue, float64(st.Database.PoolTotalConns), "total")
	ch <- prometheus.MustNewConstMetric(descDBPoolConns, prometheus.GaugeValue, float64(st.Database.PoolMaxConns), "max")
	ch <- prometheus.MustNewConstMetric(descDBActiveConns, prometheus.GaugeValue, float64(st.Database.ActiveConnections))

	backend := st.BlobStorage.Backend
	if backend == "" {
		backend = "local"
	}
	ch <- prometheus.MustNewConstMetric(descBlobStorageBackend, prometheus.GaugeValue, 1, backend)
	ch <- prometheus.MustNewConstMetric(descBlobDiskUsage, prometheus.GaugeValue, float64(st.BlobStorage.TotalBytes))
	ch <- prometheus.MustNewConstMetric(descBlobFilesTotal, prometheus.GaugeValue, float64(st.BlobStorage.FileCount))
	ch <- prometheus.MustNewConstMetric(descBlobFSAvail, prometheus.GaugeValue, float64(st.BlobStorage.FSAvailableBytes))
	ch <- prometheus.MustNewConstMetric(descBlobFSTotal, prometheus.GaugeValue, float64(st.BlobStorage.FSTotalBytes))

	ch <- prometheus.MustNewConstMetric(descMailserverCleanup, prometheus.GaugeValue, float64(st.MailserverCleanup.Pending), "pending")
	ch <- prometheus.MustNewConstMetric(descMailserverCleanup, prometheus.GaugeValue, float64(st.MailserverCleanup.Retrying), "retrying")
	ch <- prometheus.MustNewConstMetric(descMailserverCleanup, prometheus.GaugeValue, float64(st.MailserverCleanup.Failed), "failed")
}

// RenderPrometheus 使用官方 prometheus/client_golang Registry + expfmt 渲染标准 Prometheus 0.0.4 文本指标。
func (s *Service) RenderPrometheus(ctx context.Context) string {
	st := s.CollectSystemStatus(ctx)

	snapReg := prometheus.NewRegistry()
	snapReg.MustRegister(snapshotCollector{st: st})

	gatherers := prometheus.Gatherers{snapReg}
	if s.prom != nil && s.prom.registry != nil {
		gatherers = append(gatherers, s.prom.registry)
	}

	mfs, err := gatherers.Gather()
	if err != nil && s.logger != nil {
		s.logger.Warn("prometheus gather returned partial errors", "err", err)
	}

	var buf bytes.Buffer
	enc := expfmt.NewEncoder(&buf, expfmt.NewFormat(expfmt.TypeTextPlain))
	for _, mf := range mfs {
		_ = enc.Encode(mf)
	}
	return buf.String()
}
