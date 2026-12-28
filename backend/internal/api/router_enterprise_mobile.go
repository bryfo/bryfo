//go:build mobile || local_lite

package api

import (
	"context"
	"net/http"

	"bryfo/internal/billing"
	mcpserver "bryfo/internal/mcp"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type mobileBillingStub struct{}

func (*mobileBillingStub) IsEnabled() bool                                    { return false }
func (*mobileBillingStub) EnsureUserBilling(context.Context, uuid.UUID) error { return nil }
func (*mobileBillingStub) CheckAccountQuota(context.Context, uuid.UUID) error { return nil }
func (*mobileBillingStub) CheckMCPAllowed(context.Context, uuid.UUID) error   { return nil }
func (*mobileBillingStub) CheckBackfillAllowed(context.Context, uuid.UUID, uuid.UUID) error {
	return nil
}
func (*mobileBillingStub) CheckSendAllowed(context.Context, uuid.UUID, int) error       { return nil }
func (*mobileBillingStub) CheckPersonalPrivacyAllowed(context.Context, uuid.UUID) error { return nil }
func (*mobileBillingStub) RecordEmailSent(context.Context, uuid.UUID) error             { return nil }

type mobileMailServerStub struct{}

func (*mobileMailServerStub) HandleUserDeleting(context.Context, uuid.UUID, uuid.UUID) (any, error) {
	return nil, nil
}

func (*mobileMailServerStub) HandleUserStatusChanged(context.Context, uuid.UUID, uuid.UUID, bool) (int, error) {
	return 0, nil
}

type mobileOpsStub struct{}

type (
	opsServicePtr        = *mobileOpsStub
	billingServicePtr    = *mobileBillingStub
	mailserverServicePtr = *mobileMailServerStub
)

func (s *Server) wireBillingMailHooks()                        {}
func (s *Server) useEnterpriseMiddlewares(chi.Router)          {}
func (s *Server) mcpAccessChecker() mcpserver.MCPAccessChecker { return nil }
func (s *Server) ensureUserBilling(context.Context, uuid.UUID) {}

func (s *Server) getMyAIConfigBilling(context.Context, uuid.UUID) (*billing.UserAIConfig, []billing.AIModelPricing, bool, error) {
	return nil, nil, false, nil
}

func (s *Server) saveMyAIConfigBilling(context.Context, uuid.UUID, billing.UserAIConfigUpdate) (*billing.UserAIConfig, bool, error) {
	return nil, false, nil
}

func (s *Server) billingSummaryBilling(context.Context, uuid.UUID) (map[string]any, bool, error) {
	return nil, false, nil
}

func (s *Server) privacyBillingAllowed(context.Context, uuid.UUID) (bool, bool, error) {
	return false, true, nil
}

func (s *Server) mailserverNoStoreHeaderMiddleware(next http.Handler) http.Handler {
	return next
}

func writeBillingDomainError(http.ResponseWriter, error) bool {
	return false
}

func (s *Server) registerOpsRoutes(r chi.Router) {
	r.Get("/readyz", s.handleReadyz)
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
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
}

func (s *Server) registerOpsAdminRoutes(chi.Router) {}

func (s *Server) registerPublicCloudAuthRoutes(interface {
	Post(pattern string, h http.HandlerFunc)
}) {
}

func (s *Server) registerPublicPaymentRoutes(chi.Router) {}

func (s *Server) registerCommercialUserRoutes(r chi.Router) {
	r.Post("/auth/step-up", s.handleStepUpVerify)

	// Personal AI BYOK, writing style, natural-language mail rules, and digests.
	r.Get("/ai/my-config", s.handleGetMyAIConfig)
	r.Put("/ai/my-config", s.handleSaveMyAIConfig)
	r.Post("/ai/my-config/probe", s.handleProbeMyBYOKModels)
	r.Post("/ai/my-style/learn", s.handleLearnMyWritingStyle)
	r.Post("/ai/rules/generate", s.handleGenerateMailRule)
	r.Get("/ai/digests", s.handleListAIDigests)
	r.Post("/ai/digests/generate", s.handleGenerateAIDigest)
	r.Post("/ai/digests/{id}/archive-low-priority", s.handleArchiveDigestLowPriority)

	// Local mode summary endpoint (billing disabled, returns local account/storage usage).
	r.Get("/billing/summary", s.handleBillingSummary)
}

func (s *Server) registerCommercialAdminRoutes(chi.Router) {}
func (s *Server) registerMailServerUserRoutes(chi.Router)  {}
func (s *Server) registerMailServerAdminRoutes(chi.Router) {}
func (s *Server) registerAdminBlueTeamRoutes(chi.Router)   {}

func (s *Server) handlePublicCatalogPlans(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, http.StatusOK, map[string]any{"plans": []billing.Plan{}})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, _ *http.Request) {
	writeAPIError(w, http.StatusForbidden, "LOCAL_SINGLE_USER", "user creation is disabled in local mobile mode", nil)
}
