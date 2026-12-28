//go:build !local_lite

package billing

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"bryfo/internal/auth"
	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/settings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func openIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("BRYFO_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("BRYFO_TEST_DATABASE_URL not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("db.Connect: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := db.Migrate(ctx, pool, nil); err != nil {
		t.Fatalf("db.Migrate: %v", err)
	}
	return pool
}

func newIntegrationKeyRing(t *testing.T) *crypto.KeyRing {
	t.Helper()
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i + 11)
	}
	kr, err := crypto.NewKeyRing("1:" + base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatalf("crypto.NewKeyRing: %v", err)
	}
	return kr
}

func newIntegrationBillingService(t *testing.T, pool *pgxpool.Pool) *Service {
	t.Helper()
	cfg := &config.Config{
		DeploymentMode: "cloud",
		BillingEnabled: true,
		AppPublicURL:   "https://mail.example.com",
	}
	kr := newIntegrationKeyRing(t)
	st := settings.NewMemoryStore(cfg, kr)
	return NewService(pool, nil, kr, cfg, st, nil, nil, nil)
}

func createIntegrationUser(t *testing.T, pool *pgxpool.Pool, role string) (uuid.UUID, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	email := fmt.Sprintf("billing-integ-%s@example.com", uuid.NewString())
	passHash, err := crypto.HashPassword("IntegrationPass123!")
	if err != nil {
		t.Fatalf("crypto.HashPassword: %v", err)
	}

	var uid uuid.UUID
	err = pool.QueryRow(ctx, `
		INSERT INTO users (email, display_name, password_hash, role, email_verified_at)
		VALUES ($1, $2, $3, $4, now())
		RETURNING id
	`, email, "Integration Test User", passHash, role).Scan(&uid)
	if err != nil {
		t.Fatalf("insert test user: %v", err)
	}

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_, _ = pool.Exec(cleanCtx, `DELETE FROM users WHERE id = $1`, uid)
	})
	return uid, email
}

func TestBillingIntegrationConcurrentSingleUseRedeemCode(t *testing.T) {
	pool := openIntegrationPool(t)
	svc := newIntegrationBillingService(t, pool)
	ctx := context.Background()

	adminID, _ := createIntegrationUser(t, pool, "admin")
	user1ID, _ := createIntegrationUser(t, pool, "member")
	user2ID, _ := createIntegrationUser(t, pool, "member")

	if err := svc.EnsureUserBilling(ctx, user1ID); err != nil {
		t.Fatalf("EnsureUserBilling user1: %v", err)
	}
	if err := svc.EnsureUserBilling(ctx, user2ID); err != nil {
		t.Fatalf("EnsureUserBilling user2: %v", err)
	}

	items, err := svc.GenerateRedeemCodes(ctx, adminID, GenerateRedeemRequest{
		Count:          1,
		RewardType:     "credits",
		CreditsAmount:  250,
		MaxUses:        10,
		ExpiresInHours: 24,
	})
	if err != nil || len(items) != 1 {
		t.Fatalf("GenerateRedeemCodes: items=%+v err=%v", items, err)
	}
	codeItem := items[0]
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanCtx, `DELETE FROM redeem_codes WHERE id = $1`, codeItem.ID)
	})

	const workers = 8
	start := make(chan struct{})
	type attemptResult struct {
		res *RedeemResult
		err error
	}
	results := make([]attemptResult, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			res, rerr := svc.RedeemCode(ctx, user1ID, codeItem.Code)
			results[idx] = attemptResult{res: res, err: rerr}
		}(i)
	}
	close(start)
	wg.Wait()

	successCount := 0
	alreadyUsedCount := 0
	for i, r := range results {
		if r.err == nil {
			successCount++
			if r.res == nil || r.res.CreditsAmount != 250 || r.res.BalanceAfter != 250 {
				t.Fatalf("worker %d unexpected redeem result: %+v", i, r.res)
			}
		} else if errors.Is(r.err, ErrRedeemAlreadyUsed) {
			alreadyUsedCount++
		} else {
			t.Fatalf("worker %d unexpected error: %v", i, r.err)
		}
	}
	if successCount != 1 || alreadyUsedCount != workers-1 {
		t.Fatalf("concurrent redeem counts: success=%d alreadyUsed=%d (want 1 and %d)", successCount, alreadyUsedCount, workers-1)
	}

	w1, err := svc.GetCreditWallet(ctx, user1ID)
	if err != nil {
		t.Fatalf("GetCreditWallet user1: %v", err)
	}
	if w1.PaidCredits != 250 || w1.TotalCredits != 250 {
		t.Fatalf("user1 wallet after single redeem = %+v, want paid=250 total=250", w1)
	}

	// Second user should redeem the multi-use (max_uses=10) code once, then fail on reuse.
	res2, err := svc.RedeemCode(ctx, user2ID, codeItem.Code)
	if err != nil {
		t.Fatalf("user2 first redeem failed: %v", err)
	}
	if res2.CreditsAmount != 250 || res2.BalanceAfter != 250 {
		t.Fatalf("user2 redeem result = %+v, want credits=250 balance=250", res2)
	}
	if _, err := svc.RedeemCode(ctx, user2ID, codeItem.Code); !errors.Is(err, ErrRedeemAlreadyUsed) {
		t.Fatalf("user2 second redeem expected ErrRedeemAlreadyUsed, got %v", err)
	}

	var usedCount, usageRows int
	if err := pool.QueryRow(ctx, `SELECT used_count FROM redeem_codes WHERE id = $1`, codeItem.ID).Scan(&usedCount); err != nil {
		t.Fatalf("query redeem_codes.used_count: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM redeem_code_usages WHERE code_id = $1`, codeItem.ID).Scan(&usageRows); err != nil {
		t.Fatalf("query redeem_code_usages count: %v", err)
	}
	if usedCount != 2 || usageRows != 2 {
		t.Fatalf("redeem tracking mismatch: used_count=%d usage_rows=%d, want 2 and 2", usedCount, usageRows)
	}
}

func TestBillingIntegrationReserveAndFinalizeAIUsageIdempotentDelta(t *testing.T) {
	pool := openIntegrationPool(t)
	svc := newIntegrationBillingService(t, pool)
	ctx := context.Background()

	uid, _ := createIntegrationUser(t, pool, "member")
	if err := svc.EnsureUserBilling(ctx, uid); err != nil {
		t.Fatalf("EnsureUserBilling: %v", err)
	}

	expSoon := time.Now().UTC().Add(48 * time.Hour)
	if _, err := svc.GrantCredits(ctx, uid, 30, "bonus", "promo", "b1", "integ-bonus:"+uid.String(), &expSoon, nil); err != nil {
		t.Fatalf("GrantCredits bonus: %v", err)
	}
	if _, err := svc.GrantCredits(ctx, uid, 100, "paid", "topup", "p1", "integ-paid:"+uid.String(), nil, nil); err != nil {
		t.Fatalf("GrantCredits paid: %v", err)
	}

	// Case 1: Reserve 20 (deducted from expiring bonus bucket 30 -> 10), actual = 1 -> refund 19 back to original bonus bucket (no laundering into paid pool).
	reqRefund := "req-refund-" + uuid.NewString()
	reserved1, release1, err := svc.ReserveAIUsage(ctx, uid, reqRefund, "chat", "*", 20)
	if err != nil {
		t.Fatalf("ReserveAIUsage #1: %v", err)
	}
	if reserved1 != 20 {
		release1()
		t.Fatalf("reserved1 = %d, want 20", reserved1)
	}

	wMid, err := svc.GetCreditWallet(ctx, uid)
	if err != nil {
		release1()
		t.Fatalf("GetCreditWallet mid: %v", err)
	}
	if wMid.BonusCredits != 10 || wMid.PaidCredits != 100 || wMid.TotalCredits != 110 {
		release1()
		t.Fatalf("wallet after reserve #1 = %+v, want bonus=10 paid=100 total=110", wMid)
	}

	actual1, err := svc.FinalizeAIUsage(ctx, uid, reqRefund, "chat", "*", reserved1, 1000, 1000)
	release1()
	if err != nil {
		t.Fatalf("FinalizeAIUsage #1: %v", err)
	}
	if actual1 != 1 {
		t.Fatalf("actual1 = %d, want 1", actual1)
	}

	// Replaying FinalizeAIUsage with the same requestID must be strictly idempotent.
	actual1Replay, err := svc.FinalizeAIUsage(ctx, uid, reqRefund, "chat", "*", reserved1, 1000, 1000)
	if err != nil {
		t.Fatalf("FinalizeAIUsage #1 replay: %v", err)
	}
	if actual1Replay != 1 {
		t.Fatalf("actual1Replay = %d, want 1", actual1Replay)
	}

	wAfterRefund, err := svc.GetCreditWallet(ctx, uid)
	if err != nil {
		t.Fatalf("GetCreditWallet after refund: %v", err)
	}
	if wAfterRefund.BonusCredits != 29 || wAfterRefund.PaidCredits != 100 || wAfterRefund.TotalCredits != 129 {
		t.Fatalf("wallet after refund finalize = %+v, want bonus=29 paid=100 total=129", wAfterRefund)
	}

	// Case 2: Reserve 5 (bonus 29 -> 24), actual = 33 (extra = 28 -> drains remaining bonus 24 + paid 4).
	reqExtra := "req-extra-" + uuid.NewString()
	reserved2, release2, err := svc.ReserveAIUsage(ctx, uid, reqExtra, "chat", "*", 5)
	if err != nil {
		t.Fatalf("ReserveAIUsage #2: %v", err)
	}
	if reserved2 != 5 {
		release2()
		t.Fatalf("reserved2 = %d, want 5", reserved2)
	}

	actual2, err := svc.FinalizeAIUsage(ctx, uid, reqExtra, "chat", "*", reserved2, 60_000, 40_000)
	release2()
	if err != nil {
		t.Fatalf("FinalizeAIUsage #2: %v", err)
	}
	if actual2 != 33 {
		t.Fatalf("actual2 = %d, want 33", actual2)
	}
	if _, err := svc.FinalizeAIUsage(ctx, uid, reqExtra, "chat", "*", reserved2, 60_000, 40_000); err != nil {
		t.Fatalf("FinalizeAIUsage #2 replay: %v", err)
	}

	wFinal, err := svc.GetCreditWallet(ctx, uid)
	if err != nil {
		t.Fatalf("GetCreditWallet final: %v", err)
	}
	if wFinal.BonusCredits != 0 || wFinal.PaidCredits != 96 || wFinal.TotalCredits != 96 {
		t.Fatalf("wallet final = %+v, want bonus=0 paid=96 total=96", wFinal)
	}

	// Verify immutable ledger idempotency and credit_buckets state in PostgreSQL.
	var finalizeRows int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM credit_ledger
		WHERE user_id = $1 AND idempotency_key IN ($2, $3)
	`, uid, "ai_finalize:"+reqRefund, "ai_finalize:"+reqExtra).Scan(&finalizeRows); err != nil {
		t.Fatalf("query credit_ledger: %v", err)
	}
	if finalizeRows != 2 {
		t.Fatalf("finalize ledger rows = %d, want 2", finalizeRows)
	}

	var bucketRem int64
	if err := pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(remaining_credits), 0) FROM credit_buckets WHERE user_id = $1
	`, uid).Scan(&bucketRem); err != nil {
		t.Fatalf("query credit_buckets: %v", err)
	}
	if bucketRem != 0 {
		t.Fatalf("remaining bonus bucket credits = %d, want 0", bucketRem)
	}
}

func TestBillingIntegrationPlanProrationDowngradeAndRefund(t *testing.T) {
	pool := openIntegrationPool(t)
	svc := newIntegrationBillingService(t, pool)
	ctx := context.Background()

	uid, _ := createIntegrationUser(t, pool, "member")
	if err := svc.EnsureUserBilling(ctx, uid); err != nil {
		t.Fatalf("EnsureUserBilling: %v", err)
	}

	if _, err := svc.SavePaymentGatewayConfig(ctx, PaymentGatewayConfig{
		EPay: EPayConfig{
			Enabled:    true,
			GatewayURL: "https://pay.example.com",
			PID:        "1001",
			Key:        "test-epay-signing-key",
		},
	}); err != nil {
		t.Fatalf("SavePaymentGatewayConfig: %v", err)
	}

	// 1. Free -> Pro monthly preview (Route B: Pro monthly = 500 CNY cents)
	previewNew, err := svc.PreviewPlanChange(ctx, uid, "pro", "monthly")
	if err != nil {
		t.Fatalf("PreviewPlanChange free->pro: %v", err)
	}
	if previewNew.ChangeType != "new" || previewNew.PayableCents != 500 || previewNew.ProrationCreditCents != 0 || !previewNew.EffectiveImmediate {
		t.Fatalf("unexpected free->pro preview: %+v", previewNew)
	}

	// 2. Create & fulfill Pro monthly order
	order, err := svc.CreatePaymentOrder(ctx, uid, CreateOrderRequest{
		Provider:    "epay",
		Channel:     "alipay",
		ProductType: "plan_monthly",
		ProductID:   "pro",
	})
	if err != nil {
		t.Fatalf("CreatePaymentOrder pro: %v", err)
	}
	if err := svc.FulfillOrderForProvider(ctx, "epay", order.OrderNo, "MOCK_TRADE_PRO_1", int64(order.AmountCents), "integration_test"); err != nil {
		t.Fatalf("FulfillOrderForProvider: %v", err)
	}

	// 3. Pro -> Ultra monthly proration preview
	previewUp, err := svc.PreviewPlanChange(ctx, uid, "ultra", "monthly")
	if err != nil {
		t.Fatalf("PreviewPlanChange pro->ultra: %v", err)
	}
	if previewUp.ChangeType != "upgrade" || !previewUp.EffectiveImmediate || previewUp.ProrationCreditCents <= 0 {
		t.Fatalf("unexpected pro->ultra upgrade preview: %+v", previewUp)
	}
	if previewUp.PayableCents != previewUp.BasePriceCents-int(previewUp.ProrationCreditCents) {
		t.Fatalf("payable mismatch: base=%d proration=%d payable=%d", previewUp.BasePriceCents, previewUp.ProrationCreditCents, previewUp.PayableCents)
	}

	// 4. ScheduleDowngrade & CancelScheduledDowngrade
	subSched, err := svc.ScheduleDowngrade(ctx, uid, "free")
	if err != nil {
		t.Fatalf("ScheduleDowngrade: %v", err)
	}
	if subSched.PlanID != "pro" || subSched.ScheduledPlanID != "free" {
		t.Fatalf("unexpected scheduled downgrade sub: %+v", subSched)
	}

	subCanceled, err := svc.CancelScheduledDowngrade(ctx, uid)
	if err != nil {
		t.Fatalf("CancelScheduledDowngrade: %v", err)
	}
	if subCanceled.PlanID != "pro" || subCanceled.ScheduledPlanID != "" {
		t.Fatalf("unexpected canceled downgrade sub: %+v", subCanceled)
	}

	// 5. AdminRefundOrder claws back plan period and bonus credits
	refunded, err := svc.AdminRefundOrder(ctx, order.OrderNo, "integration refund test")
	if err != nil {
		t.Fatalf("AdminRefundOrder: %v", err)
	}
	if refunded.Status != "refunded" || refunded.RefundedAt == nil || refunded.RefundReason != "integration refund test" {
		t.Fatalf("unexpected refunded order: %+v", refunded)
	}

	entAfter, err := svc.GetEntitlements(ctx, uid)
	if err != nil {
		t.Fatalf("GetEntitlements after refund: %v", err)
	}
	if entAfter.Subscription.PlanID != "free" || entAfter.Subscription.CurrentPeriodEnd != nil {
		t.Fatalf("expected reverted free plan after refund, got %+v", entAfter.Subscription)
	}
	if entAfter.Wallet.BonusCredits != 0 || entAfter.Wallet.TotalCredits != 0 {
		t.Fatalf("expected bonus credits clawed back after refund, got %+v", entAfter.Wallet)
	}

	if _, err := svc.AdminRefundOrder(ctx, order.OrderNo, "duplicate refund"); !errors.Is(err, ErrOrderNotRefundable) {
		t.Fatalf("expected ErrOrderNotRefundable on second refund, got %v", err)
	}
}

func TestBillingIntegrationDeleteUserCascade(t *testing.T) {
	pool := openIntegrationPool(t)
	billingSvc := newIntegrationBillingService(t, pool)
	kr := newIntegrationKeyRing(t)
	authSvc := auth.NewService(pool, nil, kr, &config.Config{}, nil)
	ctx := context.Background()

	uid, email := createIntegrationUser(t, pool, "member")
	if err := billingSvc.EnsureUserBilling(ctx, uid); err != nil {
		t.Fatalf("EnsureUserBilling: %v", err)
	}
	if _, err := billingSvc.GrantCredits(ctx, uid, 50, "paid", "topup", "cascade", "cascade-grant:"+uid.String(), nil, nil); err != nil {
		t.Fatalf("GrantCredits: %v", err)
	}
	if _, err := billingSvc.SavePaymentGatewayConfig(ctx, PaymentGatewayConfig{
		EPay: EPayConfig{
			Enabled:    true,
			GatewayURL: "https://pay.example.com",
			PID:        "1001",
			Key:        "test-epay-signing-key",
		},
	}); err != nil {
		t.Fatalf("SavePaymentGatewayConfig: %v", err)
	}
	if _, err := billingSvc.CreatePaymentOrder(ctx, uid, CreateOrderRequest{
		Provider:    "epay",
		Channel:     "alipay",
		ProductType: "credits_pack",
		ProductID:   "pack_starter",
	}); err != nil {
		t.Fatalf("CreatePaymentOrder: %v", err)
	}
	if _, _, err := authSvc.CreateAPIToken(ctx, uid, "cascade-token", "read_only", nil, 7); err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}

	// Seed mail_accounts -> folders -> threads -> messages -> attachments + upload_blobs + audit log.
	var accID, folderID, threadID, msgID, auditID uuid.UUID
	_, secEnc, err := kr.Encrypt([]byte(`{"password":"mock-password"}`))
	if err != nil {
		t.Fatalf("keyring encrypt: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO mail_accounts (
			user_id, email, display_name, imap_host, imap_port, imap_security,
			smtp_host, smtp_port, smtp_security, username, secret_key_version, secret_enc
		) VALUES ($1, $2, 'Cascade Mail', 'imap.example.com', 993, 'tls', 'smtp.example.com', 465, 'tls', $2, 1, $3)
		RETURNING id
	`, uid, email, secEnc).Scan(&accID); err != nil {
		t.Fatalf("insert mail_accounts: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO folders (user_id, account_id, remote_path, display_name, role)
		VALUES ($1, $2, 'INBOX', 'Inbox', 'inbox')
		RETURNING id
	`, uid, accID).Scan(&folderID); err != nil {
		t.Fatalf("insert folders: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (user_id, account_id, thread_key, subject, last_message_at)
		VALUES ($1, $2, $3, 'Cascade Subject', now())
		RETURNING id
	`, uid, accID, "msg:"+uuid.NewString()).Scan(&threadID); err != nil {
		t.Fatalf("insert threads: %v", err)
	}

	sharedDedupKey := "sha256/ab/cd/abcdef0123456789"
	rawMsgKey := "sha256/11/22/1122334455667788"
	uploadKey := uid.String() + "/upload/draft.bin"

	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (
			user_id, account_id, thread_id, folder_id, imap_uid,
			from_email, subject, raw_blob_key, sent_at
		) VALUES ($1, $2, $3, $4, 1, 'sender@example.com', 'Cascade Subject', $5, now())
		RETURNING id
	`, uid, accID, threadID, folderID, rawMsgKey).Scan(&msgID); err != nil {
		t.Fatalf("insert messages: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, `
			INSERT INTO attachments (user_id, message_id, filename, content_type, size_bytes, blob_key)
			VALUES ($1, $2, $3, 'application/pdf', 128, $4)
		`, uid, msgID, fmt.Sprintf("doc-%d.pdf", i), sharedDedupKey); err != nil {
			t.Fatalf("insert attachments #%d: %v", i, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO upload_blobs (user_id, filename, content_type, size_bytes, blob_key)
		VALUES ($1, 'draft.bin', 'application/octet-stream', 64, $2)
	`, uid, uploadKey); err != nil {
		t.Fatalf("insert upload_blobs: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO security_audit_logs (actor_user_id, actor_email, action, target_type, target_id)
		VALUES ($1, $2, 'test.cascade', 'user', $3)
		RETURNING id
	`, uid, email, uid.String()).Scan(&auditID); err != nil {
		t.Fatalf("insert security_audit_logs: %v", err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanCtx, `DELETE FROM security_audit_logs WHERE id = $1`, auditID)
	})

	blobKeys, err := authSvc.DeleteUserCascade(ctx, uid)
	if err != nil {
		t.Fatalf("DeleteUserCascade: %v", err)
	}

	// Verify duplicate sha256/ keys are NOT collapsed (2 attachments + 1 raw msg + 1 upload_blob = 4 keys).
	dedupKeyHits := 0
	hasRawKey := false
	hasUploadKey := false
	for _, k := range blobKeys {
		switch k {
		case sharedDedupKey:
			dedupKeyHits++
		case rawMsgKey:
			hasRawKey = true
		case uploadKey:
			hasUploadKey = true
		}
	}
	if dedupKeyHits != 2 || !hasRawKey || !hasUploadKey {
		t.Fatalf("DeleteUserCascade blobKeys = %v, want 2x %q + %q + %q", blobKeys, sharedDedupKey, rawMsgKey, uploadKey)
	}

	// Verify PostgreSQL ON DELETE CASCADE removed all user-owned rows.
	tables := []string{
		"users",
		"user_subscriptions",
		"credit_wallets",
		"credit_buckets",
		"credit_ledger",
		"payment_orders",
		"api_tokens",
		"mail_accounts",
		"folders",
		"threads",
		"messages",
		"attachments",
		"upload_blobs",
	}
	for _, tbl := range tables {
		col := "user_id"
		if tbl == "users" {
			col = "id"
		}
		var cnt int
		q := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s = $1", tbl, col)
		if err := pool.QueryRow(ctx, q, uid).Scan(&cnt); err != nil {
			t.Fatalf("count %s: %v", tbl, err)
		}
		if cnt != 0 {
			t.Fatalf("table %s still has %d rows after DeleteUserCascade", tbl, cnt)
		}
	}

	// Verify security_audit_logs preserved row with actor_user_id set NULL.
	var actorID *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT actor_user_id FROM security_audit_logs WHERE id = $1`, auditID).Scan(&actorID); err != nil {
		t.Fatalf("query preserved audit log: %v", err)
	}
	if actorID != nil {
		t.Fatalf("expected actor_user_id=NULL after ON DELETE SET NULL, got %v", *actorID)
	}
}
