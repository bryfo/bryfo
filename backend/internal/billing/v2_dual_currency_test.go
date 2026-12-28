//go:build !local_lite

package billing

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDualCurrencyProrationAndRedeemZeroPaidGuards(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	proPlan := Plan{
		ID:                "pro",
		Name:              "Pro",
		MonthlyPriceCents: 1900,
		YearlyPriceCents:  19900,
		MonthlyUSDCents:   500,
		YearlyUSDCents:    4900,
		SortOrder:         10,
		IsActive:          true,
	}
	ultraPlan := Plan{
		ID:                "ultra",
		Name:              "Ultra",
		MonthlyPriceCents: 9900,
		YearlyPriceCents:  99900,
		MonthlyUSDCents:   2500,
		YearlyUSDCents:    24900,
		SortOrder:         20,
		IsActive:          true,
	}

	// 1) Cross-currency (CNY paid -> USD target): proration credit MUST be 0
	periodStart := now.AddDate(0, 0, -15)
	periodEnd := now.AddDate(0, 0, 15)
	cnySub := UserSubscription{
		UserID:             uuid.New(),
		PlanID:             "pro",
		Status:             "active",
		CurrentPeriodStart: periodStart,
		CurrentPeriodEnd:   &periodEnd,
		PaidAmountCents:    1900,
		PaidCurrency:       "CNY",
	}
	usdPreview := CalculatePlanChangePreviewWithCurrency(proPlan, cnySub, ultraPlan, "monthly", "USD", now)
	if usdPreview.Currency != "USD" || usdPreview.BasePriceCents != 2500 {
		t.Fatalf("expected USD base 2500, got currency=%s base=%d", usdPreview.Currency, usdPreview.BasePriceCents)
	}
	if usdPreview.ProrationCreditCents != 0 || usdPreview.PayableCents != 2500 {
		t.Fatalf("cross-currency proration must be 0, got credit=%d payable=%d", usdPreview.ProrationCreditCents, usdPreview.PayableCents)
	}

	// 2) Same-currency CNY upgrade: proration credit > 0
	cnyPreview := CalculatePlanChangePreviewWithCurrency(proPlan, cnySub, ultraPlan, "monthly", "CNY", now)
	if cnyPreview.ProrationCreditCents <= 0 || cnyPreview.PayableCents >= 9900 {
		t.Fatalf("expected positive same-currency proration credit, got credit=%d payable=%d", cnyPreview.ProrationCreditCents, cnyPreview.PayableCents)
	}

	// 3) Redeem-code / admin-granted 0-yuan subscription: proration credit MUST be 0
	redeemSub := UserSubscription{
		UserID:             uuid.New(),
		PlanID:             "pro",
		Status:             "active",
		CurrentPeriodStart: periodStart,
		CurrentPeriodEnd:   &periodEnd,
		PaidAmountCents:    0,
		PaidCurrency:       "CNY",
	}
	redeemPreview := CalculatePlanChangePreviewWithCurrency(proPlan, redeemSub, ultraPlan, "monthly", "CNY", now)
	if redeemPreview.ProrationCreditCents != 0 || redeemPreview.PayableCents != 9900 {
		t.Fatalf("0-yuan redeem subscription must have 0 cash proration, got credit=%d payable=%d", redeemPreview.ProrationCreditCents, redeemPreview.PayableCents)
	}

	// 4) Yearly -> Monthly upgrade with surplus credit: clamps to minimum payable AND extends TargetPlanDays > 30
	yrStart := now.AddDate(0, 0, -30)
	yrEnd := now.AddDate(0, 0, 335)
	yearlySub := UserSubscription{
		UserID:             uuid.New(),
		PlanID:             "pro",
		Status:             "active",
		CurrentPeriodStart: yrStart,
		CurrentPeriodEnd:   &yrEnd,
		PaidAmountCents:    19900,
		PaidCurrency:       "CNY",
	}
	surplusPreview := CalculatePlanChangePreviewWithCurrency(proPlan, yearlySub, ultraPlan, "monthly", "CNY", now)
	if surplusPreview.PayableCents < 1 {
		t.Fatalf("expected minimum payable >= 1 cent, got %d", surplusPreview.PayableCents)
	}
	if surplusPreview.TargetPlanDays <= 30 {
		t.Fatalf("expected surplus proration value to extend TargetPlanDays > 30, got %d", surplusPreview.TargetPlanDays)
	}
}

func TestRenderOrderReceiptMultiCurrencyFormatting(t *testing.T) {
	now := time.Now().UTC()
	usdOrder := &PaymentOrder{
		OrderNo:     "STR-TEST-USD",
		InvoiceNo:   "INV-USD-1",
		Provider:    "stripe",
		ProductType: "plan_monthly",
		ProductID:   "pro",
		Currency:    "USD",
		AmountCents: 500,
		Status:      "paid",
		PaidAt:      &now,
		CreatedAt:   now,
	}
	htmlUSD := RenderOrderReceiptHTML(usdOrder, "buyer@example.com")
	if !strings.Contains(htmlUSD, "$5.00") {
		t.Fatalf("expected $5.00 in USD receipt, got snippet: %s", htmlUSD[:min(len(htmlUSD), 500)])
	}

	jpyOrder := &PaymentOrder{
		OrderNo:     "STR-TEST-JPY",
		InvoiceNo:   "INV-JPY-1",
		Provider:    "stripe",
		ProductType: "credits_pack",
		ProductID:   "pack_s",
		Currency:    "JPY",
		AmountCents: 1500,
		Status:      "paid",
		PaidAt:      &now,
		CreatedAt:   now,
	}
	htmlJPY := RenderOrderReceiptHTML(jpyOrder, "buyer@example.com")
	if strings.Contains(htmlJPY, "15.00") {
		t.Fatalf("zero-decimal JPY must not divide by 100")
	}
}
