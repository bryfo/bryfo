//go:build !local_lite

package billing

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"bryfo/internal/config"

	"github.com/google/uuid"
	"github.com/stripe/stripe-go/v82"
	"github.com/stripe/stripe-go/v82/webhook"
)

type fakeStripeWebhookStore struct {
	mu                   sync.Mutex
	paidOrders           map[string]bool
	refundedOrders       map[string]bool
	processedInvoices    map[string]bool
	fulfilledCount       int
	renewalCount         int
	refundCount          int
	partialRefundCount   int
	lastPartialRefundAmt int64
	lastRenewalPI        string
	linkedCustomers      map[uuid.UUID]string
	linkedSubs           map[uuid.UUID]string
	lastSubStatus        stripe.SubscriptionStatus
	lastCancelAtEnd      bool
	deletedSubCount      int
}

func newFakeStripeWebhookStore() *fakeStripeWebhookStore {
	return &fakeStripeWebhookStore{
		paidOrders:        make(map[string]bool),
		refundedOrders:    make(map[string]bool),
		processedInvoices: make(map[string]bool),
		linkedCustomers:   make(map[uuid.UUID]string),
		linkedSubs:        make(map[uuid.UUID]string),
	}
}

func (f *fakeStripeWebhookStore) LinkCustomerAndSubscription(_ context.Context, userID uuid.UUID, customerID, subscriptionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if customerID != "" {
		f.linkedCustomers[userID] = customerID
	}
	if subscriptionID != "" {
		f.linkedSubs[userID] = subscriptionID
	}
	return nil
}

func (f *fakeStripeWebhookStore) FulfillCheckoutOrder(_ context.Context, orderNo, _, currency string, _ int64, _ string) error {
	if currency != "usd" && currency != "USD" {
		return fmt.Errorf("%w: unexpected currency %q", ErrInvalidCallback, currency)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.paidOrders[orderNo] {
		return nil // 幂等重放
	}
	f.paidOrders[orderNo] = true
	f.fulfilledCount++
	return nil
}

func (f *fakeStripeWebhookStore) ProcessRenewalInvoice(_ context.Context, invoiceID, _, _, _, paymentIntentID, currency string, reason stripe.InvoiceBillingReason, amountPaid int64, _ int64) error {
	if amountPaid <= 0 || reason != stripe.InvoiceBillingReasonSubscriptionCycle {
		return nil
	}
	if currency != "usd" && currency != "USD" {
		return fmt.Errorf("%w: unexpected renewal currency %q", ErrInvalidCallback, currency)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if paymentIntentID != "" {
		f.lastRenewalPI = paymentIntentID
	}
	if f.processedInvoices[invoiceID] {
		return nil // 幂等重放
	}
	f.processedInvoices[invoiceID] = true
	f.renewalCount++
	return nil
}

func (f *fakeStripeWebhookStore) SyncSubscription(_ context.Context, _, _ string, _ uuid.UUID, _ string, status stripe.SubscriptionStatus, cancelAtPeriodEnd bool, _ int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastSubStatus = status
	f.lastCancelAtEnd = cancelAtPeriodEnd
	return nil
}

func (f *fakeStripeWebhookStore) DeleteSubscription(_ context.Context, _, _ string, _ uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedSubCount++
	return nil
}

func (f *fakeStripeWebhookStore) RefundByCharge(_ context.Context, _, _, metadataOrderNo, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refundedOrders[metadataOrderNo] {
		return nil // 幂等重放
	}
	f.refundedOrders[metadataOrderNo] = true
	f.refundCount++
	return nil
}

func (f *fakeStripeWebhookStore) PartialRefundByCharge(_ context.Context, _, _, _ string, _, refundedAmountCents int64, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.partialRefundCount++
	f.lastPartialRefundAmt = refundedAmountCents
	return nil
}

func signStripePayload(ts time.Time, payload []byte, secret string) string {
	mac := webhook.ComputeSignature(ts, payload, secret)
	return fmt.Sprintf("t=%d,v1=%s", ts.Unix(), hex.EncodeToString(mac))
}

func TestHandleStripeWebhookSignatureValidation(t *testing.T) {
	const whSecret = "whsec_unit_test_secret_123"
	svc := NewService(nil, nil, nil, &config.Config{
		StripeSecretKey:     "sk_test_dummy",
		StripeWebhookSecret: whSecret,
	}, nil, nil, nil, nil)
	store := newFakeStripeWebhookStore()
	svc.stripeTestStore = store

	uid := uuid.New()
	payload := []byte(fmt.Sprintf(`{
		"id": "evt_sig_1",
		"object": "event",
		"api_version": "%s",
		"type": "checkout.session.completed",
		"data": {
			"object": {
				"id": "cs_test_1",
				"object": "checkout.session",
				"payment_status": "paid",
				"currency": "usd",
				"amount_total": 1900,
				"customer": "cus_123",
				"subscription": "sub_123",
				"metadata": {
					"order_no": "INL_STR_001",
					"user_id": "%s"
				}
			}
		}
	}`, stripe.APIVersion, uid.String()))

	// 1. 缺失签名头必须返回 ErrInvalidCallback
	if err := svc.HandleStripeWebhook(context.Background(), payload, ""); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on empty signature, got %v", err)
	}

	// 2. 错误密钥签名必须返回 ErrInvalidCallback
	wrongSig := signStripePayload(time.Now(), payload, "whsec_wrong_secret")
	if err := svc.HandleStripeWebhook(context.Background(), payload, wrongSig); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on wrong secret, got %v", err)
	}

	// 3. 篡改 payload 必须返回 ErrInvalidCallback
	validSig := signStripePayload(time.Now(), payload, whSecret)
	tampered := append([]byte{}, payload...)
	tampered = append(tampered, ' ')
	if err := svc.HandleStripeWebhook(context.Background(), tampered, validSig); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on tampered payload, got %v", err)
	}

	// 4. 过期时间戳（>5 分钟）必须返回 ErrInvalidCallback
	expiredSig := signStripePayload(time.Now().Add(-15*time.Minute), payload, whSecret)
	if err := svc.HandleStripeWebhook(context.Background(), payload, expiredSig); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on expired timestamp, got %v", err)
	}

	// 5. 合法签名通过并完成订单与客户关联
	if err := svc.HandleStripeWebhook(context.Background(), payload, validSig); err != nil {
		t.Fatalf("expected valid webhook to succeed, got %v", err)
	}
	if store.fulfilledCount != 1 || store.linkedCustomers[uid] != "cus_123" || store.linkedSubs[uid] != "sub_123" {
		t.Fatalf("unexpected store state after checkout.session.completed: %+v", store)
	}
}

func TestHandleStripeWebhookAllEventsAndIdempotency(t *testing.T) {
	const whSecret = "whsec_unit_test_secret_456"
	svc := NewService(nil, nil, nil, &config.Config{
		StripeSecretKey:     "sk_test_dummy",
		StripeWebhookSecret: whSecret,
	}, nil, nil, nil, nil)
	store := newFakeStripeWebhookStore()
	svc.stripeTestStore = store
	ctx := context.Background()

	send := func(body string) error {
		p := []byte(body)
		sig := signStripePayload(time.Now(), p, whSecret)
		return svc.HandleStripeWebhook(ctx, p, sig)
	}

	// 1. checkout.session.completed 重复投递保持幂等（仅履约 1 次）
	checkoutEv := fmt.Sprintf(`{
		"id": "evt_chk_1",
		"object": "event",
		"api_version": "%s",
		"type": "checkout.session.completed",
		"data": {"object": {
			"id": "cs_1",
			"payment_status": "paid",
			"currency": "usd",
			"amount_total": 1900,
			"customer": "cus_1",
			"subscription": "sub_1",
			"metadata": {"order_no": "INL_ORD_1"}
		}}
	}`, stripe.APIVersion)
	if err := send(checkoutEv); err != nil {
		t.Fatalf("checkout.session.completed #1: %v", err)
	}
	if err := send(checkoutEv); err != nil {
		t.Fatalf("checkout.session.completed #2: %v", err)
	}
	if store.fulfilledCount != 1 {
		t.Fatalf("expected idempotent fulfilledCount=1, got %d", store.fulfilledCount)
	}

	// 2. invoice.paid (subscription_create) 关联首购订单时不得重复计入续费周期
	firstInvoiceEv := `{
		"id": "evt_inv_init",
		"object": "event",
		"api_version": "2024-06-20",
		"type": "invoice.paid",
		"data": {"object": {
			"id": "in_init_1",
			"status": "paid",
			"currency": "usd",
			"billing_reason": "subscription_create",
			"amount_paid": 1900,
			"customer": "cus_1",
			"parent": {"subscription_details": {"subscription": "sub_1", "metadata": {"order_no": "INL_ORD_1", "plan_id": "pro"}}}
		}}
	}`
	if err := send(firstInvoiceEv); err != nil {
		t.Fatalf("invoice.paid subscription_create: %v", err)
	}
	if store.fulfilledCount != 1 || store.renewalCount != 0 {
		t.Fatalf("expected subscription_create invoice to remain idempotent with checkout order, got fulfilled=%d renewal=%d", store.fulfilledCount, store.renewalCount)
	}

	// 3. invoice.paid (subscription_cycle) 续期及重放幂等
	renewalEv := fmt.Sprintf(`{
		"id": "evt_inv_cyc",
		"object": "event",
		"api_version": "%s",
		"type": "invoice.paid",
		"data": {"object": {
			"id": "in_cyc_2",
			"status": "paid",
			"currency": "usd",
			"billing_reason": "subscription_cycle",
			"amount_paid": 1900,
			"customer": "cus_1",
			"period_end": %d,
			"parent": {"subscription_details": {"subscription": "sub_1", "metadata": {"plan_id": "pro"}}}
		}}
	}`, stripe.APIVersion, time.Now().Add(30*24*time.Hour).Unix())
	if err := send(renewalEv); err != nil {
		t.Fatalf("invoice.paid renewal #1: %v", err)
	}
	if err := send(renewalEv); err != nil {
		t.Fatalf("invoice.paid renewal #2: %v", err)
	}
	if store.renewalCount != 1 {
		t.Fatalf("expected idempotent renewalCount=1, got %d", store.renewalCount)
	}

	// 4. customer.subscription.updated (cancel_at_period_end + past_due)
	subUpdateEv := fmt.Sprintf(`{
		"id": "evt_sub_upd",
		"object": "event",
		"api_version": "%s",
		"type": "customer.subscription.updated",
		"data": {"object": {
			"id": "sub_1",
			"customer": "cus_1",
			"status": "past_due",
			"cancel_at_period_end": true,
			"items": {"data": [{"current_period_end": %d}]},
			"metadata": {"plan_id": "pro"}
		}}
	}`, stripe.APIVersion, time.Now().Add(5*24*time.Hour).Unix())
	if err := send(subUpdateEv); err != nil {
		t.Fatalf("customer.subscription.updated: %v", err)
	}
	if store.lastSubStatus != stripe.SubscriptionStatusPastDue || !store.lastCancelAtEnd {
		t.Fatalf("unexpected sub sync state: status=%s cancelAtEnd=%v", store.lastSubStatus, store.lastCancelAtEnd)
	}

	// 5. customer.subscription.deleted
	subDelEv := fmt.Sprintf(`{
		"id": "evt_sub_del",
		"object": "event",
		"api_version": "%s",
		"type": "customer.subscription.deleted",
		"data": {"object": {"id": "sub_1", "customer": "cus_1"}}
	}`, stripe.APIVersion)
	if err := send(subDelEv); err != nil {
		t.Fatalf("customer.subscription.deleted: %v", err)
	}
	if store.deletedSubCount != 1 {
		t.Fatalf("expected deletedSubCount=1, got %d", store.deletedSubCount)
	}

	// 6. charge.refunded 及重放幂等
	refundEv := fmt.Sprintf(`{
		"id": "evt_chg_ref",
		"object": "event",
		"api_version": "%s",
		"type": "charge.refunded",
		"data": {"object": {
			"id": "ch_1",
			"amount": 1900,
			"amount_refunded": 1900,
			"refunded": true,
			"payment_intent": "pi_1",
			"metadata": {"order_no": "INL_ORD_1"}
		}}
	}`, stripe.APIVersion)
	if err := send(refundEv); err != nil {
		t.Fatalf("charge.refunded #1: %v", err)
	}
	if err := send(refundEv); err != nil {
		t.Fatalf("charge.refunded #2: %v", err)
	}
	if store.refundCount != 1 {
		t.Fatalf("expected idempotent refundCount=1, got %d", store.refundCount)
	}

	// 7. pre-2025 invoice.paid (subscription_create 无 order_no) 绝不落入 ProcessRenewalInvoice 双倍发放
	pre2025InitEv := `{
		"id": "evt_inv_pre2025_init",
		"object": "event",
		"api_version": "2023-10-16",
		"type": "invoice.paid",
		"data": {"object": {
			"id": "in_pre2025_init",
			"status": "paid",
			"currency": "usd",
			"billing_reason": "subscription_create",
			"amount_paid": 1900,
			"customer": "cus_1",
			"subscription": "sub_1",
			"metadata": {"plan_id": "pro"}
		}}
	}`
	if err := send(pre2025InitEv); err != nil {
		t.Fatalf("pre-2025 subscription_create invoice.paid: %v", err)
	}
	if store.renewalCount != 1 {
		t.Fatalf("subscription_create without order_no must not trigger renewal (got renewalCount=%d)", store.renewalCount)
	}

	// 8. pre-2025 顶层 subscription / metadata 续费兼容
	pre2025CycleEv := fmt.Sprintf(`{
		"id": "evt_inv_pre2025_cyc",
		"object": "event",
		"api_version": "2023-10-16",
		"type": "invoice.paid",
		"data": {"object": {
			"id": "in_pre2025_cyc",
			"status": "paid",
			"currency": "usd",
			"billing_reason": "subscription_cycle",
			"amount_paid": 1900,
			"customer": "cus_1",
			"subscription": "sub_1",
			"period_end": %d,
			"metadata": {"plan_id": "pro"}
		}}
	}`, time.Now().Add(60*24*time.Hour).Unix())
	if err := send(pre2025CycleEv); err != nil {
		t.Fatalf("pre-2025 subscription_cycle invoice.paid: %v", err)
	}
	if store.renewalCount != 2 {
		t.Fatalf("expected pre-2025 subscription_cycle to increment renewalCount=2, got %d", store.renewalCount)
	}

	// 8b. $0 Customer Portal subscription_update invoice.paid must be ignored (zero synthetic orders or bonus credits)
	zeroPortalInvoiceEv := `{
		"id": "evt_inv_zero_portal",
		"object": "event",
		"api_version": "2024-06-20",
		"type": "invoice.paid",
		"data": {"object": {
			"id": "in_portal_zero",
			"status": "paid",
			"currency": "usd",
			"billing_reason": "subscription_update",
			"amount_paid": 0,
			"customer": "cus_1",
			"subscription": "sub_1",
			"metadata": {"plan_id": "pro"}
		}}
	}`
	if err := send(zeroPortalInvoiceEv); err != nil {
		t.Fatalf("$0 portal invoice.paid should return nil, got %v", err)
	}
	if store.renewalCount != 2 {
		t.Fatalf("$0 subscription_update invoice must not trigger renewal, got renewalCount=%d", store.renewalCount)
	}

	// 8c. Currency mismatch on checkout.session.completed must fail closed with ErrInvalidCallback
	wrongCurrencyCheckoutEv := fmt.Sprintf(`{
		"id": "evt_chk_eur",
		"object": "event",
		"api_version": "%s",
		"type": "checkout.session.completed",
		"data": {"object": {
			"id": "cs_eur",
			"payment_status": "paid",
			"currency": "eur",
			"amount_total": 1900,
			"customer": "cus_1",
			"metadata": {"order_no": "INL_ORD_EUR"}
		}}
	}`, stripe.APIVersion)
	if err := send(wrongCurrencyCheckoutEv); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on currency mismatch, got %v", err)
	}

	// 9. 部分退款（refunded=false）走按比例扣回分支，绝不误标整单全额退款
	partialRefundEv := fmt.Sprintf(`{
		"id": "evt_chg_partial",
		"object": "event",
		"api_version": "%s",
		"type": "charge.refunded",
		"data": {"object": {
			"id": "ch_2",
			"amount": 2000,
			"amount_refunded": 500,
			"refunded": false,
			"payment_intent": "pi_2",
			"metadata": {"order_no": "INL_PACK_2"}
		}}
	}`, stripe.APIVersion)
	if err := send(partialRefundEv); err != nil {
		t.Fatalf("partial charge.refunded: %v", err)
	}
	if store.partialRefundCount != 1 || store.lastPartialRefundAmt != 500 || store.refundCount != 1 {
		t.Fatalf("expected partial refund routed to PartialRefundByCharge only, got partial=%d amt=%d full=%d",
			store.partialRefundCount, store.lastPartialRefundAmt, store.refundCount)
	}
}

func TestResolveSameOriginAppURL(t *testing.T) {
	const appURL = "https://mail.example.com"
	if got, err := resolveSameOriginAppURL("/billing?stripe=success", appURL, "success_url"); err != nil || got != "https://mail.example.com/billing?stripe=success" {
		t.Fatalf("expected relative URL resolved, got %q err=%v", got, err)
	}
	if got, err := resolveSameOriginAppURL("https://mail.example.com:443/billing", appURL, "success_url"); err != nil || got == "" {
		t.Fatalf("expected same-origin URL accepted, got %q err=%v", got, err)
	}
	for _, bad := range []string{
		"https://evil.example.org/phish",
		"//evil.example.org/phish",
		"http://mail.example.com/downgrade-scheme",
		"javascript:alert(1)",
	} {
		if _, err := resolveSameOriginAppURL(bad, appURL, "success_url"); err == nil {
			t.Fatalf("expected cross-origin or unsafe URL %q to be rejected", bad)
		}
	}
}
