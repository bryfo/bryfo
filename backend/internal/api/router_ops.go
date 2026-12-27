package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"bryfo/internal/dbx"
	"bryfo/internal/ops"
	"bryfo/internal/storage"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// RouterOption 允许以向后兼容的方式向 NewRouter 注入可选服务依赖。
type RouterOption func(*Server)

// WithOpsService 启用 HTTP 指标采集中间件、/metrics 与管理台系统状态接口。
func WithOpsService(opsSvc *ops.Service) RouterOption {
	return func(s *Server) {
		s.opsSvc = opsSvc
	}
}

// WithBlobStore 注入通用对象存储句柄（供自助注销时回收附件/原文引用）。
func WithBlobStore(b storage.Store) RouterOption {
	return func(s *Server) {
		s.blobs = b
	}
}

// WithReadinessDependencies 注入 /readyz 就绪检查所需的 Postgres、Valkey 与停机状态回调。
func WithReadinessDependencies(pool *pgxpool.Pool, rdb *redis.Client, isShuttingDown func() bool) RouterOption {
	return func(s *Server) {
		s.dbPool = pool
		s.rdb = rdb
		s.isShuttingDown = isShuttingDown
	}
}

// WithDBReadiness 注入 /readyz 就绪检查所需的双库 dbx.DB（SQLite 本地模式零 Redis 使用）与停机状态回调。
func WithDBReadiness(database dbx.DB, isShuttingDown func() bool) RouterOption {
	return func(s *Server) {
		s.dbxDB = database
		s.isShuttingDown = isShuttingDown
	}
}

// registerOpsRoutes 在根路由器挂载 /metrics（受 METRICS_TOKEN Bearer 或管理员 Session 保护）与 /readyz。
func (s *Server) registerOpsRoutes(r chi.Router) {
	r.Get("/readyz", s.handleReadyz)
	r.With(s.requireMetricsAuth).Get("/metrics", s.handleMetrics)
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if s.dbPool == nil && s.rdb == nil {
		shutting := s.isShuttingDown != nil && s.isShuttingDown()
		if shutting {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ready": false, "status": "shutting_down"})
			return
		}
		if s.dbxDB != nil {
			if err := s.dbxDB.Ping(r.Context()); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ready": false, "status": "db_unavailable", "db": string(s.dbxDB.Dialect().Name())})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ready": true, "status": "ready", "db": string(s.dbxDB.Dialect().Name())})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ready": true, "status": "ready"})
		return
	}
	ops.ReadinessHandler(s.dbPool, s.rdb, s.isShuttingDown)(w, r)
}

// registerOpsAdminRoutes 在 /api/v1/admin 下挂载管理员可观测性端点。
func (s *Server) registerOpsAdminRoutes(r chi.Router) {
	r.Get("/system/status", s.handleAdminSystemStatus)
	r.With(s.withAdminStepUp).Post("/system/queues/archived/retry", s.handleAdminRetryArchivedTasks)
	r.With(s.withAdminStepUp).Post("/system/queues/archived/clear", s.handleAdminClearArchivedTasks)
	r.With(s.withAdminStepUp).Post("/system/queues/tasks/action", s.handleAdminQueueTaskAction)
	r.Get("/metrics", s.handleMetrics)
}

func (s *Server) requireMetricsAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); authHeader != "" {
			if s.opsSvc != nil && s.opsSvc.ValidateMetricsToken(authHeader) {
				next.ServeHTTP(w, r)
				return
			}
			writeErr(w, http.StatusUnauthorized, "invalid metrics token")
			return
		}
		if s.authSvc == nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		s.authSvc.RequireAuth(s.authSvc.RequireAdmin(next)).ServeHTTP(w, r)
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if s.opsSvc == nil {
		writeErr(w, http.StatusServiceUnavailable, "metrics service unavailable")
		return
	}
	body := s.opsSvc.RenderPrometheus(r.Context())
	w.Header().Set("Content-Type", ops.PrometheusContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

func (s *Server) handleAdminSystemStatus(w http.ResponseWriter, r *http.Request) {
	if s.opsSvc == nil {
		writeErr(w, http.StatusServiceUnavailable, "ops service unavailable")
		return
	}
	st := s.opsSvc.CollectSystemStatus(r.Context())
	writeJSON(w, http.StatusOK, st)
}

func decodeOptionalQueueBody(r *http.Request) (string, error) {
	if r.Body == nil {
		return "", nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		return "", err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", nil
	}
	var req struct {
		Queue string `json:"queue"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", err
	}
	return strings.TrimSpace(req.Queue), nil
}

func writeQueueActionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ops.ErrQueueActionInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ops.ErrQueueManagerUnavailable):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) handleAdminRetryArchivedTasks(w http.ResponseWriter, r *http.Request) {
	queueName, err := decodeOptionalQueueBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if s.opsSvc == nil {
		writeErr(w, http.StatusServiceUnavailable, "ops service unavailable")
		return
	}
	retried, err := s.opsSvc.RetryArchivedTasks(r.Context(), queueName)
	if err != nil {
		s.recordAudit(r, "admin.queues.archived_retry", "queue", queueName, "failure", map[string]any{"reason": err.Error()})
		writeQueueActionError(w, err)
		return
	}
	s.recordAudit(r, "admin.queues.archived_retry", "queue", queueName, "success", map[string]any{"retried_count": retried})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "retried_count": retried})
}

func (s *Server) handleAdminClearArchivedTasks(w http.ResponseWriter, r *http.Request) {
	queueName, err := decodeOptionalQueueBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if s.opsSvc == nil {
		writeErr(w, http.StatusServiceUnavailable, "ops service unavailable")
		return
	}
	deleted, err := s.opsSvc.ClearArchivedTasks(r.Context(), queueName)
	if err != nil {
		s.recordAudit(r, "admin.queues.archived_clear", "queue", queueName, "failure", map[string]any{"reason": err.Error()})
		writeQueueActionError(w, err)
		return
	}
	s.recordAudit(r, "admin.queues.archived_clear", "queue", queueName, "success", map[string]any{"deleted_count": deleted})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_count": deleted})
}

func (s *Server) handleAdminQueueTaskAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Queue  string `json:"queue"`
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if s.opsSvc == nil {
		writeErr(w, http.StatusServiceUnavailable, "ops service unavailable")
		return
	}
	if err := s.opsSvc.ActOnQueueTask(r.Context(), req.Queue, req.ID, req.Action); err != nil {
		s.recordAudit(r, "admin.queues.task_action", "queue_task", strings.TrimSpace(req.ID), "failure", map[string]any{
			"queue":  strings.TrimSpace(req.Queue),
			"action": strings.TrimSpace(req.Action),
			"reason": err.Error(),
		})
		writeQueueActionError(w, err)
		return
	}
	s.recordAudit(r, "admin.queues.task_action", "queue_task", strings.TrimSpace(req.ID), "success", map[string]any{
		"queue":  strings.TrimSpace(req.Queue),
		"action": strings.TrimSpace(req.Action),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
