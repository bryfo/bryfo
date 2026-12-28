//go:build local_lite

package ops

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const PrometheusContentType = "text/plain; version=0.0.4; charset=utf-8"

var (
	ErrQueueActionInvalid      = errors.New("invalid queue task action request")
	ErrQueueManagerUnavailable = errors.New("asynq queue manager not configured")
)

type SystemStatus struct {
	Status      string    `json:"status"`
	CollectedAt time.Time `json:"collected_at"`
	Warnings    []string  `json:"warnings"`
}

type ReadinessReport struct {
	Ready        bool      `json:"ready"`
	Status       string    `json:"status"`
	ShuttingDown bool      `json:"shutting_down"`
	CheckedAt    time.Time `json:"checked_at"`
}

// Service is a lightweight no-op observability stub for local_lite builds (no prometheus/asynq).
type Service struct{}

func NewService(_ *pgxpool.Pool, _ *redis.Client, _, _ string, _ *slog.Logger) *Service {
	return &Service{}
}

func (*Service) SetBlobStorageMode(string)                                                      {}
func (*Service) SetWorkerRunning(bool)                                                          {}
func (*Service) SeedIDLEWatched([]uuid.UUID)                                                    {}
func (*Service) MarkIDLEWatched(uuid.UUID)                                                      {}
func (*Service) MarkIDLEStopped(uuid.UUID)                                                      {}
func (*Service) SetIDLEActiveCount(int)                                                         {}
func (*Service) SetIDLEActiveCountFunc(func() int)                                              {}
func (*Service) ReportIDLEActiveCount(context.Context, int) error                               { return nil }
func (*Service) PublishIDLEHeartbeat(context.Context) error                                     { return nil }
func (*Service) SetMetricsToken(string)                                                         {}
func (*Service) SetMailserverQueueStatsFunc(func(context.Context) (int64, int64, int64, error)) {}
func (*Service) ValidateMetricsToken(string) bool                                               { return false }
func (*Service) HasMetricsToken() bool                                                          { return false }
func (*Service) HTTPMiddleware(next http.Handler) http.Handler                                  { return next }
func (*Service) CollectSystemStatus(context.Context) SystemStatus {
	return SystemStatus{Status: "healthy", CollectedAt: time.Now().UTC(), Warnings: []string{}}
}
func (*Service) RenderPrometheus(context.Context) string { return "" }
func (*Service) RetryArchivedTasks(context.Context, string) (int, error) {
	return 0, ErrQueueManagerUnavailable
}
func (*Service) ClearArchivedTasks(context.Context, string) (int, error) {
	return 0, ErrQueueManagerUnavailable
}
func (*Service) ActOnQueueTask(context.Context, string, string, string) error {
	return ErrQueueManagerUnavailable
}
func (*Service) RecordAIRequest(_, _, _ string)                            {}
func (*Service) RecordAILatency(_, _ string, _ float64)                    {}
func (*Service) RecordAICreditsCharged(_ string, _ int64)                  {}
func (*Service) RecordPaymentCallback(_, _ string, _ int64)                {}
func (*Service) RecordPaymentCallbackWithCurrency(_, _, _ string, _ int64) {}
func (*Service) RecordStorageOnDemandFetch(_ string)                       {}
func (*Service) RecordStorageDedupHit()                                    {}

func CheckReadiness(_ context.Context, _ *pgxpool.Pool, _ *redis.Client, shuttingDown bool) ReadinessReport {
	status := "ready"
	if shuttingDown {
		status = "shutting_down"
	}
	return ReadinessReport{
		Ready:        !shuttingDown,
		Status:       status,
		ShuttingDown: shuttingDown,
		CheckedAt:    time.Now().UTC(),
	}
}

func ReadinessHandler(_ *pgxpool.Pool, _ *redis.Client, isShuttingDown func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		shutting := isShuttingDown != nil && isShuttingDown()
		w.Header().Set("Content-Type", "application/json")
		if shutting {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"ready":false,"status":"shutting_down"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ready":true,"status":"ready"}`))
	}
}
