package ai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"bryfo/internal/billing"
	"bryfo/internal/config"
	"bryfo/internal/i18n"
	"bryfo/internal/settings"

	"github.com/google/uuid"
)

func TestProbeUserBYOKModelsBlocksPrivateEvenWhenSiteAllowsPrivate(t *testing.T) {
	svc := NewService(nil, nil, nil, nil)
	// 即便管理员给自托管站点开启了 AI_ALLOW_PRIVATE_ENDPOINTS=true，普通用户 BYOK 也必须强制拦截内网地址
	svc.SetAllowPrivateEndpoints(true)

	blockedURLs := []string{
		"http://127.0.0.1:11434/v1",
		"http://localhost:11434/v1",
		"http://10.0.0.1:8080/v1",
		"http://169.254.169.254/latest",
		"http://[::1]:11434/v1",
		"http://[64:ff9b::10.0.0.1]:8080/v1",
		"http://[64:ff9b::169.254.169.254]/latest",
	}
	for _, u := range blockedURLs {
		_, err := svc.ProbeUserBYOKModels(context.Background(), u, "sk-test", "")
		if err == nil {
			t.Fatalf("expected BYOK SSRF block for %q", u)
		}
		if !errors.Is(err, billing.ErrBYOKSSRFBlocked) {
			t.Fatalf("expected ErrBYOKSSRFBlocked for %q, got %v", u, err)
		}
	}
}

func TestBillingSSEErrorCodeMapping(t *testing.T) {
	if got := BillingSSEErrorCode(billing.ErrInsufficientCredits); got != "INSUFFICIENT_CREDITS" {
		t.Fatalf("expected INSUFFICIENT_CREDITS, got %q", got)
	}
	if got := BillingSSEErrorCode(billing.ErrModelNotAllowed); got != "MODEL_NOT_ALLOWED" {
		t.Fatalf("expected MODEL_NOT_ALLOWED, got %q", got)
	}
	if got := BillingSSEErrorCode(billing.ErrPlanUpgradeRequired); got != "PLAN_UPGRADE_REQUIRED" {
		t.Fatalf("expected PLAN_UPGRADE_REQUIRED, got %q", got)
	}
}

func TestResponseLanguageDirective(t *testing.T) {
	enCtx := i18n.WithLocale(context.Background(), i18n.LocaleEN)
	if d := responseLanguageDirective(enCtx); !strings.Contains(d, "English") {
		t.Fatalf("expected English directive, got %q", d)
	}
	zhCtx := i18n.WithLocale(context.Background(), i18n.LocaleZH)
	if d := responseLanguageDirective(zhCtx); !strings.Contains(d, "简体中文") {
		t.Fatalf("expected Chinese directive, got %q", d)
	}
}

func TestEstimateFallbackTokens(t *testing.T) {
	inTok, outTok := estimateFallbackTokens("", "")
	if inTok < 1 || outTok < 1 {
		t.Fatalf("expected minimum 1 token each, got %d, %d", inTok, outTok)
	}
	inTok, outTok = estimateFallbackTokens(strings.Repeat("测", 100), strings.Repeat("a", 50))
	if inTok != 50 || outTok != 25 {
		t.Fatalf("unexpected fallback estimate: in=%d out=%d", inTok, outTok)
	}
}

func TestAIDisabledAndUserActiveCheckersEnforcedAtServiceBoundary(t *testing.T) {
	ctx := context.Background()
	svc := NewService(nil, nil, nil, nil)

	disabled := true
	svc.SetAIDisabledChecker(func(context.Context) bool { return disabled })
	if !svc.IsAIDisabled(ctx) {
		t.Fatal("expected IsAIDisabled=true")
	}
	if _, err := svc.ComposeAssist(ctx, "polish", "hello", ""); !errors.Is(err, ErrAIDisabled) {
		t.Fatalf("expected ErrAIDisabled on ComposeAssist, got %v", err)
	}
	if err := svc.RunReindexJob(ctx, 1); !errors.Is(err, ErrAIDisabled) {
		t.Fatalf("expected ErrAIDisabled on RunReindexJob, got %v", err)
	}

	disabled = false
	svc.SetUserActiveChecker(func(context.Context, uuid.UUID) bool { return false })
	if _, err := svc.HybridSearch(ctx, uuid.New(), "invoice", nil, 5); !errors.Is(err, ErrUserDisabled) {
		t.Fatalf("expected ErrUserDisabled for disabled user on HybridSearch, got %v", err)
	}
	// HybridSearch 在全局熔断时不应报错，仅降级空本地结果
	svc.SetAIDisabledChecker(func(context.Context) bool { return true })
	hits, err := svc.HybridSearch(ctx, uuid.Nil, "invoice", nil, 5)
	if err != nil || len(hits) != 0 {
		t.Fatalf("expected graceful empty keyword fallback for nil user when AI disabled, got hits=%v err=%v", hits, err)
	}
}

func TestIsApprovedEmbeddingSidecarURL(t *testing.T) {
	for _, okURL := range []string{
		"http://embedding:11434/v1",
		"http://ollama:11434/v1",
		"http://embedding:8080/v1",
	} {
		if !isApprovedEmbeddingSidecarURL(okURL) {
			t.Fatalf("expected %q to be approved embedding sidecar URL", okURL)
		}
	}
	for _, badURL := range []string{
		"http://postgres:5432/v1",
		"http://valkey:6379/v1",
		"http://169.254.169.254/latest",
		"http://127.0.0.1:11434/v1",
		"http://embedding:5432/v1",
		"http://user:pass@embedding:11434/v1",
	} {
		if isApprovedEmbeddingSidecarURL(badURL) {
			t.Fatalf("expected %q to be rejected as embedding sidecar URL", badURL)
		}
	}
}

func TestResolveAIRouteEnforcesConcurrencySlotsInSelfHostedMode(t *testing.T) {
	cfg := &config.Config{
		DeploymentMode: "self_hosted",
		AIBaseURL:      "https://api.openai.com/v1",
		AIAPIKey:       "sk-site-key",
		AIChatModel:    "gpt-4.1-mini",
	}
	st := settings.NewMemoryStore(cfg, nil)
	billSvc := billing.NewService(nil, nil, nil, cfg, st, nil, nil, nil)
	svc := NewService(nil, st, nil, nil)
	svc.SetBillingService(billSvc)

	ctx := context.Background()
	uid := uuid.New()

	r1, err := svc.resolveAIRoute(ctx, uid, "chat")
	if err != nil {
		t.Fatalf("slot 1 resolveAIRoute failed: %v", err)
	}
	defer r1.release()

	r2, err := svc.resolveAIRoute(ctx, uid, "chat")
	if err != nil {
		t.Fatalf("slot 2 resolveAIRoute failed: %v", err)
	}
	defer r2.release()

	if _, err := svc.resolveAIRoute(ctx, uid, "chat"); !errors.Is(err, billing.ErrConcurrencyLimited) {
		t.Fatalf("expected 3rd concurrent AI stream to return ErrConcurrencyLimited, got %v", err)
	}

	r1.release()
	r3, err := svc.resolveAIRoute(ctx, uid, "chat")
	if err != nil {
		t.Fatalf("expected resolveAIRoute to succeed after releasing slot 1, got %v", err)
	}
	r3.release()
}
