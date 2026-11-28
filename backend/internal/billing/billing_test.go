package billing

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCalculateTokenCreditsExactDecimal(t *testing.T) {
	pricing := AIModelPricing{
		InputCreditsPer1M:  150,
		OutputCreditsPer1M: 600,
		MinChargeCredits:   2,
	}

	// 1. 极小消耗触发最低扣点下限
	if got := CalculateTokenCredits(100, 50, pricing); got != 2 {
		t.Fatalf("expected min charge 2, got %d", got)
	}

	// 2. 精确计算：1,000,000 input (150) + 500,000 output (300) = 450
	if got := CalculateTokenCredits(1_000_000, 500_000, pricing); got != 450 {
		t.Fatalf("expected 450 credits, got %d", got)
	}

	// 3. 非整除向上取整：10,000 input (1.5) + 5,000 output (3.0) = 4.5 -> ceil = 5
	if got := CalculateTokenCredits(10_000, 5_000, pricing); got != 5 {
		t.Fatalf("expected ceil 5 credits, got %d", got)
	}

	// 4. 负 token 安全归零至最低扣点
	if got := CalculateTokenCredits(-10, -20, pricing); got != 2 {
		t.Fatalf("expected min charge 2 for negative input, got %d", got)
	}
}

func TestValidatePublicURLStrictSSRF(t *testing.T) {
	blocked := []string{
		"",
		"ftp://example.com/v1",
		"file:///etc/passwd",
		"http://localhost:11434/v1",
		"https://sub.localhost/v1",
		"http://127.0.0.1:8080/v1",
		"http://[::1]:11434/v1",
		"http://10.0.0.5/v1",
		"http://172.16.0.10/v1",
		"http://192.168.1.10/v1",
		"http://100.64.0.1/v1",
		"http://169.254.169.254/latest/meta-data",
		"http://metadata.google.internal/computeMetadata/v1",
		"https://service.internal/v1",
		"https://ollama.local/v1",
		"http://[fc00::1]/v1",
		"http://[fe80::1]/v1",
		"http://[64:ff9b::10.0.0.1]/v1",
		"http://[64:ff9b::169.254.169.254]/v1",
	}
	for _, raw := range blocked {
		if err := ValidatePublicURL(raw); err == nil {
			t.Errorf("expected SSRF block for %q, got nil", raw)
		} else if !errors.Is(err, ErrBYOKSSRFBlocked) {
			t.Errorf("expected ErrBYOKSSRFBlocked for %q, got %v", raw, err)
		}
	}

	allowed := []string{
		"https://api.openai.com/v1",
		"https://openrouter.ai/api/v1",
		"https://api.deepseek.com/v1",
		"http://1.1.1.1/v1",
	}
	for _, raw := range allowed {
		if err := ValidatePublicURL(raw); err != nil {
			t.Errorf("expected public URL %q to pass, got %v", raw, err)
		}
	}
}

func TestSameEndpointOriginAndCustomPlanRank(t *testing.T) {
	if !SameEndpointOrigin("https://api.openai.com/v1", "https://API.OPENAI.COM:443/v1/chat") {
		t.Fatal("expected normalized default-port HTTPS origins to match")
	}
	if SameEndpointOrigin("https://api.openai.com/v1", "https://api.deepseek.com/v1") {
		t.Fatal("expected different hosts not to match")
	}
	if SameEndpointOrigin("https://api.openai.com/v1", "http://api.openai.com/v1") {
		t.Fatal("expected different schemes not to match")
	}

	RegisterPlanSortOrder("team_plus", 5)
	if got := PlanRank("team_plus"); got != 5 {
		t.Fatalf("expected custom registered PlanRank=5, got %d", got)
	}
	if PlanRank("team_plus") <= PlanRank("ultra") {
		t.Fatalf("expected custom sort_order 5 > ultra(3)")
	}
}

func TestAcquireAISlotConcurrencyLimit(t *testing.T) {
	svc := NewService(nil, nil, nil, nil, nil, nil, nil, nil)
	uid := uuid.New()
	ctx := context.Background()

	rel1, err := svc.AcquireAISlot(ctx, uid)
	if err != nil {
		t.Fatalf("slot 1 failed: %v", err)
	}
	rel2, err := svc.AcquireAISlot(ctx, uid)
	if err != nil {
		t.Fatalf("slot 2 failed: %v", err)
	}
	// 第 3 路并发必须被拦截
	if _, err := svc.AcquireAISlot(ctx, uid); !errors.Is(err, ErrConcurrencyLimited) {
		t.Fatalf("expected ErrConcurrencyLimited on 3rd concurrent slot, got %v", err)
	}

	// 并发释放后应恢复可用，且重复调用 release 幂等安全
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel1()
		}()
	}
	wg.Wait()

	rel3, err := svc.AcquireAISlot(ctx, uid)
	if err != nil {
		t.Fatalf("expected slot available after release, got %v", err)
	}
	rel2()
	rel3()
}

func TestRedeemCodeFormatAndHash(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 20; i++ {
		c, err := randomRedeemCode()
		if err != nil {
			t.Fatalf("randomRedeemCode failed: %v", err)
		}
		if len(c) != len("BRYFO-XXXX-XXXX-XXXX") {
			t.Fatalf("unexpected code length %q", c)
		}
		if seen[c] {
			t.Fatalf("duplicate random code %q", c)
		}
		seen[c] = true
		h1 := hashRedeemCode(normalizeRedeemCode(c))
		h2 := hashRedeemCode(normalizeRedeemCode(" " + c + " "))
		if h1 != h2 || len(h1) != 64 {
			t.Fatalf("inconsistent redeem code hash: %q vs %q", h1, h2)
		}
	}
}

func TestPlanFeatureGatesDisabledAndBackfillBounds(t *testing.T) {
	svc := NewService(nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := context.Background()
	uid := uuid.New()
	aid := uuid.New()

	// self_hosted 或未注入 DB 时，套餐门禁不应误拦个人能力
	if err := svc.CheckMCPAllowed(ctx, uid); err != nil {
		t.Fatalf("expected nil CheckMCPAllowed when billing disabled, got %v", err)
	}
	if err := svc.CheckPersonalPrivacyAllowed(ctx, uid); err != nil {
		t.Fatalf("expected nil CheckPersonalPrivacyAllowed when billing disabled, got %v", err)
	}
	if err := svc.CheckBackfillAllowed(ctx, uid, aid); err != nil {
		t.Fatalf("expected nil CheckBackfillAllowed when billing disabled, got %v", err)
	}

	if !IsBackfillWithinLimit(0, 10_000) {
		t.Fatalf("expected limit 0 to mean unlimited")
	}
	if !IsBackfillWithinLimit(500, 499) {
		t.Fatalf("expected 499 < 500 to be allowed")
	}
	if IsBackfillWithinLimit(500, 500) {
		t.Fatalf("expected 500 >= 500 to be blocked")
	}
}

func TestMonthlyBonusIdempotencyKeyAndNilMaintenance(t *testing.T) {
	uid := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	// UTC+8 次月 1 日凌晨 01:00 在 UTC 仍为上月底，必须以 UTC 自然月为准确保幂等一致
	loc := time.FixedZone("UTC+8", 8*3600)
	ts := time.Date(2026, 12, 1, 1, 0, 0, 0, loc)
	if got := MonthlyBonusIdempotencyKey(uid, ts); got != "monthly_bonus:11111111-2222-3333-4444-555555555555:2026-11" {
		t.Fatalf("unexpected idempotency key: %q", got)
	}

	stats, err := RunBillingMaintenance(context.Background(), nil, nil)
	if err != nil {
		t.Fatalf("RunBillingMaintenance(nil): %v", err)
	}
	if stats == nil || *stats != (MaintenanceStats{}) {
		t.Fatalf("expected zero MaintenanceStats, got %+v", stats)
	}
}

func TestCalculatePlanChangePreviewProrationAndDowngrade(t *testing.T) {
	now := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	proPlan := Plan{
		ID:                "pro",
		Name:              "Pro",
		MonthlyPriceCents: 1900,
		YearlyPriceCents:  19000,
		MonthlyUSDCents:   500,
		YearlyUSDCents:    5000,
		IsActive:          true,
	}
	ultraPlan := Plan{
		ID:                "ultra",
		Name:              "Ultra",
		MonthlyPriceCents: 4900,
		YearlyPriceCents:  49000,
		MonthlyUSDCents:   1200,
		YearlyUSDCents:    12000,
		IsActive:          true,
	}
	freePlan := Plan{
		ID:       "free",
		Name:     "Free",
		IsActive: true,
	}

	// 1. Free -> Pro Monthly：新购无折算
	freeSub := UserSubscription{UserID: uuid.New(), PlanID: "free", Status: "active"}
	prevNew := CalculatePlanChangePreview(freePlan, freeSub, proPlan, "monthly", now)
	if prevNew.ChangeType != "new" || prevNew.ProrationCreditCents != 0 || prevNew.PayableCents != 1900 || !prevNew.EffectiveImmediate {
		t.Fatalf("unexpected free->pro preview: %+v", prevNew)
	}

	// 2. Pro Monthly 实付 1900 CNY 剩余整 15 天升级 Ultra Monthly：折算 950 分，实付 3950 分
	proSub := UserSubscription{
		UserID:             uuid.New(),
		PlanID:             "pro",
		Status:             "active",
		CurrentPeriodStart: now.Add(-15 * 24 * time.Hour),
		CurrentPeriodEnd:   ptrTime(now.Add(15 * 24 * time.Hour)),
		PaidAmountCents:    1900,
		PaidCurrency:       "CNY",
	}
	prevUpgrade := CalculatePlanChangePreview(proPlan, proSub, ultraPlan, "monthly", now)
	if prevUpgrade.ChangeType != "upgrade" || prevUpgrade.ProrationCreditCents != 950 || prevUpgrade.PayableCents != 3950 || !prevUpgrade.EffectiveImmediate {
		t.Fatalf("unexpected pro->ultra upgrade preview: %+v", prevUpgrade)
	}

	// 3. Pro 年付（实付 19000 CNY）剩余 350 天升级 Ultra 月付：实付锁在最低 1 分，溢出残值按 Ultra 日单价顺延至 TargetPlanDays > 30
	proYearlySub := UserSubscription{
		UserID:             uuid.New(),
		PlanID:             "pro",
		Status:             "active",
		CurrentPeriodStart: now.Add(-15 * 24 * time.Hour),
		CurrentPeriodEnd:   ptrTime(now.Add(350 * 24 * time.Hour)),
		PaidAmountCents:    19000,
		PaidCurrency:       "CNY",
	}
	prevCapped := CalculatePlanChangePreview(proPlan, proYearlySub, ultraPlan, "monthly", now)
	if prevCapped.ChangeType != "upgrade" || prevCapped.PayableCents != 1 || prevCapped.ProrationCreditCents != 4899 || prevCapped.TargetPlanDays <= 30 {
		t.Fatalf("unexpected capped upgrade preview with overflow days: %+v", prevCapped)
	}

	// 3b. 免费兑换码激活（PaidAmountCents == 0）升级 Ultra：抵扣必须恒为 0，绝不凭空套现
	redeemSub := UserSubscription{
		UserID:             uuid.New(),
		PlanID:             "pro",
		Status:             "active",
		CurrentPeriodStart: now.Add(-5 * 24 * time.Hour),
		CurrentPeriodEnd:   ptrTime(now.Add(25 * 24 * time.Hour)),
		PaidAmountCents:    0,
		PaidCurrency:       "CNY",
	}
	prevRedeemUp := CalculatePlanChangePreview(proPlan, redeemSub, ultraPlan, "monthly", now)
	if prevRedeemUp.ProrationCreditCents != 0 || prevRedeemUp.PayableCents != 4900 {
		t.Fatalf("expected 0 proration for free redeem sub, got %+v", prevRedeemUp)
	}

	// 3c. 跨币种（CNY 实付订阅 -> Stripe USD 结算）升级 Ultra：禁止跨币种现金相减，抵扣恒为 0，取 USD 标价 1200 cents
	prevCrossCurrency := CalculatePlanChangePreviewWithCurrency(proPlan, proYearlySub, ultraPlan, "monthly", "USD", now)
	if prevCrossCurrency.ProrationCreditCents != 0 || prevCrossCurrency.PayableCents != 1200 || prevCrossCurrency.BasePriceCents != 1200 {
		t.Fatalf("expected 0 cross-currency proration and USD price 1200, got %+v", prevCrossCurrency)
	}

	// 3d. 同 USD 币种年付升月付：最低应付锁定在 Stripe 最低起付额 50 cents，溢出价值折算顺延天数
	proYearlyUSDSub := UserSubscription{
		UserID:             uuid.New(),
		PlanID:             "pro",
		Status:             "active",
		CurrentPeriodStart: now.Add(-15 * 24 * time.Hour),
		CurrentPeriodEnd:   ptrTime(now.Add(350 * 24 * time.Hour)),
		PaidAmountCents:    5000,
		PaidCurrency:       "USD",
	}
	prevUSDCapped := CalculatePlanChangePreviewWithCurrency(proPlan, proYearlyUSDSub, ultraPlan, "monthly", "USD", now)
	if prevUSDCapped.PayableCents != 50 || prevUSDCapped.ProrationCreditCents != 1150 || prevUSDCapped.TargetPlanDays <= 30 {
		t.Fatalf("unexpected USD capped upgrade preview: %+v", prevUSDCapped)
	}

	// 4. Ultra 降级 Pro 或 Free：周期末生效，不立即覆盖剩余权益
	ultraSub := UserSubscription{
		UserID:             uuid.New(),
		PlanID:             "ultra",
		Status:             "active",
		CurrentPeriodStart: now.Add(-10 * 24 * time.Hour),
		CurrentPeriodEnd:   ptrTime(now.Add(20 * 24 * time.Hour)),
	}
	prevDown := CalculatePlanChangePreview(ultraPlan, ultraSub, proPlan, "monthly", now)
	if prevDown.ChangeType != "downgrade" || prevDown.EffectiveImmediate || prevDown.EffectiveAt == nil || !prevDown.EffectiveAt.Equal(*ultraSub.CurrentPeriodEnd) {
		t.Fatalf("unexpected downgrade preview: %+v", prevDown)
	}
	prevFree := CalculatePlanChangePreview(ultraPlan, ultraSub, freePlan, "monthly", now)
	if prevFree.ChangeType != "downgrade" || prevFree.EffectiveImmediate || prevFree.PayableCents != 0 {
		t.Fatalf("unexpected ultra->free preview: %+v", prevFree)
	}

	// 5. 同档续费
	prevRenew := CalculatePlanChangePreview(proPlan, proSub, proPlan, "monthly", now)
	if prevRenew.ChangeType != "renew" || prevRenew.PayableCents != 1900 || !prevRenew.EffectiveImmediate {
		t.Fatalf("unexpected renew preview: %+v", prevRenew)
	}
}

func TestAIReserveBaselineHoldAndSettlementDelta(t *testing.T) {
	defaultPricing := AIModelPricing{
		ModelID:            "*",
		InputCreditsPer1M:  150,
		OutputCreditsPer1M: 600,
		MinChargeCredits:   1,
	}
	if got := minAIReserveCredits(defaultPricing); got != 5 {
		t.Fatalf("expected anti-arbitrage baseline reserve >= 5, got %d", got)
	}
	expensivePricing := AIModelPricing{
		ModelID:            "expensive",
		InputCreditsPer1M:  3000,
		OutputCreditsPer1M: 15000,
		MinChargeCredits:   2,
	}
	if got := minAIReserveCredits(expensivePricing); got <= 5 {
		t.Fatalf("expected expensive model reserve > 5, got %d", got)
	}

	// 并发占额防透支：用户仅 5 点时第 1 路占 5 点成功，第 2 路必须被拦截，释放后恢复
	svc := NewService(nil, nil, nil, nil, nil, nil, nil, nil)
	uid := uuid.New()
	ctx := context.Background()

	rel1, err := svc.acquireAICreditHold(ctx, uid, 5, 5)
	if err != nil {
		t.Fatalf("hold 1 failed: %v", err)
	}
	if _, err := svc.acquireAICreditHold(ctx, uid, 5, 5); !errors.Is(err, ErrInsufficientCredits) {
		t.Fatalf("expected ErrInsufficientCredits on concurrent 2nd hold, got %v", err)
	}
	rel1()
	rel1() // 幂等重复释放安全
	rel2, err := svc.acquireAICreditHold(ctx, uid, 5, 5)
	if err != nil {
		t.Fatalf("hold after release failed: %v", err)
	}
	rel2()

	// 多退少补差额计算
	if ref, extra := ComputeAISettlementDelta(10, 4); ref != 6 || extra != 0 {
		t.Fatalf("expected refund=6 extra=0, got %d %d", ref, extra)
	}
	if ref, extra := ComputeAISettlementDelta(5, 12); ref != 0 || extra != 7 {
		t.Fatalf("expected refund=0 extra=7, got %d %d", ref, extra)
	}
	if ref, extra := ComputeAISettlementDelta(5, 5); ref != 0 || extra != 0 {
		t.Fatalf("expected refund=0 extra=0, got %d %d", ref, extra)
	}
}

func TestExpiryStageForRemaining(t *testing.T) {
	if st, _ := expiryStageForRemaining(10 * 24 * time.Hour); st != 0 {
		t.Fatalf("expected stage 0 for 10d, got %d", st)
	}
	if st, d := expiryStageForRemaining(6 * 24 * time.Hour); st != 1 || d != 6 {
		t.Fatalf("expected stage 1, days 6, got %d, %d", st, d)
	}
	if st, d := expiryStageForRemaining(48 * time.Hour); st != 2 || d != 2 {
		t.Fatalf("expected stage 2, days 2, got %d, %d", st, d)
	}
	if st, d := expiryStageForRemaining(12 * time.Hour); st != 3 || d != 1 {
		t.Fatalf("expected stage 3, days 1, got %d, %d", st, d)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
