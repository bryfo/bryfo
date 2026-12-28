//go:build !mobile && !local_lite

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bryfo/internal/ops"

	"github.com/go-chi/chi/v5"
)

func TestOpsMetricsEndpointAuth(t *testing.T) {
	opsSvc := ops.NewService(nil, nil, t.TempDir(), "secret-metrics-token", nil)
	s := &Server{opsSvc: opsSvc}

	r := chi.NewRouter()
	r.Use(opsSvc.HTTPMiddleware)
	s.registerOpsRoutes(r)

	// 1. 无凭证匿名请求必须拒绝（防止公网裸奔泄漏指标）
	reqAnon := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	recAnon := httptest.NewRecorder()
	r.ServeHTTP(recAnon, reqAnon)
	if recAnon.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for anonymous /metrics, got %d", recAnon.Code)
	}

	// 2. 错误 Bearer Token 必须拒绝
	reqBad := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqBad.Header.Set("Authorization", "Bearer wrong-token")
	recBad := httptest.NewRecorder()
	r.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad bearer token, got %d", recBad.Code)
	}

	// 3. 正确 Bearer Token 放行并返回 Prometheus 文本格式
	reqOK := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqOK.Header.Set("Authorization", "Bearer secret-metrics-token")
	recOK := httptest.NewRecorder()
	r.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid bearer token, got %d", recOK.Code)
	}
	if ct := recOK.Header().Get("Content-Type"); ct != ops.PrometheusContentType {
		t.Fatalf("unexpected Content-Type %q", ct)
	}
	if !strings.Contains(recOK.Body.String(), "go_goroutines ") {
		t.Fatalf("expected prometheus output containing go_goroutines, got:\n%s", recOK.Body.String())
	}
}

func TestAdminOpsRoutesReturnStatusAndMetrics(t *testing.T) {
	opsSvc := ops.NewService(nil, nil, t.TempDir(), "", nil)
	s := &Server{opsSvc: opsSvc}

	r := chi.NewRouter()
	r.Route("/api/v1/admin", func(r chi.Router) {
		s.registerOpsAdminRoutes(r)
	})

	reqStatus := httptest.NewRequest(http.MethodGet, "/api/v1/admin/system/status", nil)
	recStatus := httptest.NewRecorder()
	r.ServeHTTP(recStatus, reqStatus)
	if recStatus.Code != http.StatusOK {
		t.Fatalf("expected 200 for system status, got %d", recStatus.Code)
	}
	var payload ops.SystemStatus
	if err := json.Unmarshal(recStatus.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode system status json: %v", err)
	}
	if payload.Runtime.GoVersion == "" {
		t.Fatal("expected non-empty GoVersion in runtime status")
	}

	reqMetrics := httptest.NewRequest(http.MethodGet, "/api/v1/admin/metrics", nil)
	recMetrics := httptest.NewRecorder()
	r.ServeHTTP(recMetrics, reqMetrics)
	if recMetrics.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin metrics, got %d", recMetrics.Code)
	}
	if !strings.Contains(recMetrics.Body.String(), "bryfo_uptime_seconds ") {
		t.Fatalf("expected prometheus metrics in admin endpoint, got:\n%s", recMetrics.Body.String())
	}

	// Validation: empty/invalid action payload returns 400 before checking queueMgr
	reqBad := httptest.NewRequest(http.MethodPost, "/api/v1/admin/system/queues/tasks/action", strings.NewReader(`{"queue":"","id":"","action":"retry"}`))
	recBad := httptest.NewRecorder()
	r.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid task action payload, got %d body=%s", recBad.Code, recBad.Body.String())
	}

	// Valid payload without Valkey/Redis queueMgr returns 503
	reqUnavail := httptest.NewRequest(http.MethodPost, "/api/v1/admin/system/queues/tasks/action", strings.NewReader(`{"queue":"default","id":"t1","action":"retry"}`))
	recUnavail := httptest.NewRecorder()
	r.ServeHTTP(recUnavail, reqUnavail)
	if recUnavail.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when queue manager unavailable, got %d body=%s", recUnavail.Code, recUnavail.Body.String())
	}

	reqRetryUnavail := httptest.NewRequest(http.MethodPost, "/api/v1/admin/system/queues/archived/retry", nil)
	recRetryUnavail := httptest.NewRecorder()
	r.ServeHTTP(recRetryUnavail, reqRetryUnavail)
	if recRetryUnavail.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on archived/retry without Redis, got %d body=%s", recRetryUnavail.Code, recRetryUnavail.Body.String())
	}
}
