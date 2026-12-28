//go:build !mobile && !local_lite

package api

import (
	"context"
	"net/http"
	"strings"

	"bryfo/internal/billing"
	"bryfo/internal/mailserver"
	mcpserver "bryfo/internal/mcp"
	"bryfo/internal/ops"

	sentry "github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type (
	opsServicePtr        = *ops.Service
	billingServicePtr    = *billing.Service
	mailserverServicePtr = *mailserver.Service
)

func (s *Server) wireBillingMailHooks() {
	if s.mailSvc != nil && s.billingSvc != nil {
		s.mailSvc.SetOnEmailSent(func(ctx context.Context, userID uuid.UUID) {
			_ = s.billingSvc.RecordEmailSent(ctx, userID)
		})
	}
}

func (s *Server) useEnterpriseMiddlewares(r chi.Router) {
	sentryMiddleware := sentryhttp.New(sentryhttp.Options{Repanic: true}).Handle
	r.Use(func(next http.Handler) http.Handler {
		withSentry := sentryMiddleware(next)
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if sentry.CurrentHub().Client() != nil {
				withSentry.ServeHTTP(w, req)
				return
			}
			next.ServeHTTP(w, req)
		})
	})
	if s.opsSvc != nil {
		r.Use(s.opsSvc.HTTPMiddleware)
	}
}

func (s *Server) mcpAccessChecker() mcpserver.MCPAccessChecker {
	if s.billingSvc == nil {
		return nil
	}
	if s.toolSvc != nil {
		s.toolSvc.SetMCPAccessChecker(s.billingSvc.CheckMCPAllowed)
	}
	return s.billingSvc
}

func (s *Server) ensureUserBilling(ctx context.Context, userID uuid.UUID) {
	if s.billingSvc != nil {
		_ = s.billingSvc.EnsureUserBilling(ctx, userID)
	}
}

func (s *Server) getMyAIConfigBilling(ctx context.Context, userID uuid.UUID) (*billing.UserAIConfig, []billing.AIModelPricing, bool, error) {
	if s.billingSvc == nil {
		return nil, nil, false, nil
	}
	cfg, err := s.billingSvc.GetUserAIConfig(ctx, userID, false)
	if err != nil {
		return nil, nil, true, err
	}
	models, _ := s.billingSvc.ListModelPricing(ctx, true)
	return cfg, models, true, nil
}

func (s *Server) saveMyAIConfigBilling(ctx context.Context, userID uuid.UUID, upd billing.UserAIConfigUpdate) (*billing.UserAIConfig, bool, error) {
	if s.billingSvc == nil {
		return nil, false, nil
	}
	cfg, err := s.billingSvc.SaveUserAIConfig(ctx, userID, upd)
	return cfg, true, err
}

func (s *Server) billingSummaryBilling(ctx context.Context, userID uuid.UUID) (map[string]any, bool, error) {
	if s.billingSvc == nil {
		return nil, false, nil
	}
	ent, err := s.billingSvc.GetEntitlements(ctx, userID)
	if err != nil {
		return nil, true, err
	}
	gwCfg, _ := s.billingSvc.GetPaymentGatewayConfig(ctx)
	scfg, _ := s.billingSvc.GetStripeConfig(ctx)
	return map[string]any{
		"entitlements":           ent,
		"payment_providers":      gwCfg.EnabledProviders(),
		"stripe_enabled":         scfg.Enabled && strings.TrimSpace(scfg.SecretKey) != "",
		"stripe_publishable_key": scfg.PublishableKey,
	}, true, nil
}

func (s *Server) privacyBillingAllowed(ctx context.Context, userID uuid.UUID) (bool, bool, error) {
	if s.billingSvc == nil {
		return false, true, nil
	}
	billingEnabled := s.billingSvc.IsEnabled()
	if err := s.billingSvc.CheckPersonalPrivacyAllowed(ctx, userID); err != nil {
		return billingEnabled, false, err
	}
	return billingEnabled, true, nil
}

func (s *Server) mailserverNoStoreHeaderMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/api/v1/mailserver") || strings.HasPrefix(req.URL.Path, "/api/v1/admin/mailserver") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, req)
	})
}
