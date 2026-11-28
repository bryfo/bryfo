package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const defaultGracePeriodDays = 3

var (
	defaultMaintMu          sync.RWMutex
	defaultMaintNotice      func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int)
	defaultMaintPlanChanged func(ctx context.Context, userID uuid.UUID, newPlanID string)
	defaultMaintEnable      *bool
)

func registerDefaultMaintenanceHooks(billingEnabled bool, noticeFn func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int)) {
	defaultMaintMu.Lock()
	enabledCopy := billingEnabled
	defaultMaintEnable = &enabledCopy
	defaultMaintNotice = noticeFn
	defaultMaintMu.Unlock()
}

func registerDefaultPlanChangedHook(fn func(ctx context.Context, userID uuid.UUID, newPlanID string)) {
	defaultMaintMu.Lock()
	defaultMaintPlanChanged = fn
	defaultMaintMu.Unlock()
}

// SetDefaultExpiryNoticeCallback 注册全局默认的订阅到期提醒回调（供无参 RunBillingMaintenance 入口使用）。
func SetDefaultExpiryNoticeCallback(fn func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int)) {
	defaultMaintMu.Lock()
	defaultMaintNotice = fn
	defaultMaintMu.Unlock()
}

func resolveMaintenanceBillingEnabled(ctx context.Context, db *pgxpool.Pool, explicit *bool) bool {
	if explicit != nil {
		return *explicit
	}
	if db != nil {
		var raw string
		if err := db.QueryRow(ctx, `SELECT value_text FROM system_settings WHERE key = 'site_policy_config'`).Scan(&raw); err == nil && strings.TrimSpace(raw) != "" {
			var doc struct {
				BillingEnabled *bool `json:"billing_enabled"`
			}
			if json.Unmarshal([]byte(raw), &doc) == nil && doc.BillingEnabled != nil {
				return *doc.BillingEnabled
			}
		}
	}
	defaultMaintMu.RLock()
	def := defaultMaintEnable
	defaultMaintMu.RUnlock()
	if def != nil {
		return *def
	}
	return false
}

func resolveMaintenanceNoticeCallback(explicit func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int)) func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int) {
	if explicit != nil {
		return explicit
	}
	defaultMaintMu.RLock()
	fn := defaultMaintNotice
	defaultMaintMu.RUnlock()
	return fn
}

func resolveMaintenancePlanChangedCallback(explicit func(ctx context.Context, userID uuid.UUID, newPlanID string)) func(ctx context.Context, userID uuid.UUID, newPlanID string) {
	if explicit != nil {
		return explicit
	}
	defaultMaintMu.RLock()
	fn := defaultMaintPlanChanged
	defaultMaintMu.RUnlock()
	return fn
}

// MaintenanceStats 记录单次账务周期维护任务的执行统计。
type MaintenanceStats struct {
	ExpiredOrders         int64 `json:"expired_orders"`
	ExpiryNoticesSent     int64 `json:"expiry_notices_sent"`
	EnteredGracePeriod    int64 `json:"entered_grace_period"`
	DowngradedSubs        int64 `json:"downgraded_subs"`
	ScheduledSwitches     int64 `json:"scheduled_switches"`
	ZeroedCreditBuckets   int64 `json:"zeroed_credit_buckets"`
	ReconciledWallets     int64 `json:"reconciled_wallets"`
	ResetClassifyWindows  int64 `json:"reset_classify_windows"`
	MonthlyBonusesGranted int64 `json:"monthly_bonuses_granted"`
}

// MaintenanceOptions 配置周期维护任务的可选回调与宽限期参数。
type MaintenanceOptions struct {
	// SendExpiryNotice 在订阅到期前 7/3/1 天触发（每个阶段每周期至多一次）。
	SendExpiryNotice func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int)
	// OnPlanChanged 在宽限期结束自动降级套餐（如降级到 free）成功提交后触发，以同步下游邮局权限。
	OnPlanChanged func(ctx context.Context, userID uuid.UUID, newPlanID string)
	// GracePeriodDays 为订阅到期后的只读宽限天数，默认 3 天。
	GracePeriodDays int
	// BillingEnabled 显式指定商业计费是否开启；为 false 时跳过月度赠送账本空跑。
	BillingEnabled *bool
}

// MonthlyBonusIdempotencyKey 生成指定 UTC 自然月的月度赠送点数幂等键。
func MonthlyBonusIdempotencyKey(userID uuid.UUID, now time.Time) string {
	return fmt.Sprintf("monthly_bonus:%s:%s", userID.String(), now.UTC().Format("2006-01"))
}

// SetExpiryNoticeCallback 为 Service 注册订阅到期前提醒通知回调（站内信/邮件/SSE）。
func (s *Service) SetExpiryNoticeCallback(fn func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int)) {
	if s == nil {
		return
	}
	s.expiryNoticeMu.Lock()
	s.expiryNoticeFn = fn
	s.expiryNoticeMu.Unlock()
	registerDefaultMaintenanceHooks(s.IsEnabled(), s.getExpiryNoticeCallback())
}

func (s *Service) getExpiryNoticeCallback() func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int) {
	if s == nil {
		return nil
	}
	s.expiryNoticeMu.RLock()
	fn := s.expiryNoticeFn
	s.expiryNoticeMu.RUnlock()
	if fn == nil && s.hub == nil {
		return nil
	}
	return func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int) {
		if s.hub != nil && userID != uuid.Nil {
			_ = s.hub.Publish(ctx, userID, "billing.expiry_notice", map[string]any{
				"user_id":   userID.String(),
				"plan_id":   planID,
				"days_left": daysLeft,
			})
		}
		if fn != nil {
			fn(ctx, userID, planID, daysLeft)
		}
	}
}

// RunBillingMaintenance 执行周期性账务维护（向后兼容 3 参数签名）：
// 1) 关闭超时未支付订单；2) 发送到期前 7/3/1 天提醒（含 SSE 推送）；
// 3) 到期先进入 3 天只读宽限期，宽限期结束后无续款一律降级为 free；
// 4) 归零过期赠送桶并校准钱包 bonus_credits；
// 5) 重置到期分类额度周期，开启商业计费时按月幂等发放活跃套餐月度赠送点数。
func RunBillingMaintenance(ctx context.Context, db *pgxpool.Pool, logger *slog.Logger) (*MaintenanceStats, error) {
	return RunBillingMaintenanceWithOptions(ctx, db, logger, MaintenanceOptions{})
}

// RunBillingMaintenanceWithHook executes periodic billing maintenance and invokes onPlanChanged
// whenever an expired subscription finishes its grace period and downgrades to free.
func RunBillingMaintenanceWithHook(ctx context.Context, db *pgxpool.Pool, logger *slog.Logger, onPlanChanged func(ctx context.Context, userID uuid.UUID, newPlanID string)) error {
	_, err := RunBillingMaintenanceWithOptions(ctx, db, logger, MaintenanceOptions{
		OnPlanChanged: onPlanChanged,
	})
	return err
}

// RunBillingMaintenanceWithOptions 支持传入到期提醒回调与宽限天数的周期账务维护入口。
func RunBillingMaintenanceWithOptions(ctx context.Context, db *pgxpool.Pool, logger *slog.Logger, opts MaintenanceOptions) (*MaintenanceStats, error) {
	stats := &MaintenanceStats{}
	if db == nil {
		return stats, nil
	}

	now := time.Now().UTC()
	graceDays := opts.GracePeriodDays
	if graceDays <= 0 {
		graceDays = defaultGracePeriodDays
	}
	graceSeconds := int64(graceDays) * 86400
	billingEnabled := resolveMaintenanceBillingEnabled(ctx, db, opts.BillingEnabled)
	noticeFn := resolveMaintenanceNoticeCallback(opts.SendExpiryNotice)
	planChangedFn := resolveMaintenancePlanChangedCallback(opts.OnPlanChanged)

	// 1. 清理超时未支付订单
	if tag, err := db.Exec(ctx, `
		UPDATE payment_orders
		SET status = 'expired'
		WHERE status = 'pending' AND expires_at < $1
	`, now); err != nil {
		return stats, fmt.Errorf("billing.maintenance(expire_orders): %w", err)
	} else {
		stats.ExpiredOrders = tag.RowsAffected()
	}

	// 2. 到期前 7 / 3 / 1 天提醒标记追踪
	noticeCutoff := now.Add(7 * 24 * time.Hour)
	type noticeCandidate struct {
		userID uuid.UUID
		planID string
		endAt  time.Time
		stage  int
	}
	nRows, err := db.Query(ctx, `
		SELECT user_id, plan_id, current_period_end, expiry_reminded_stage
		FROM user_subscriptions
		WHERE plan_id <> 'free'
		  AND status = 'active'
		  AND current_period_end IS NOT NULL
		  AND current_period_end > $1
		  AND current_period_end <= $2
		  AND expiry_reminded_stage < 3
	`, now, noticeCutoff)
	if err != nil {
		return stats, fmt.Errorf("billing.maintenance(list_expiry_notices): %w", err)
	}
	var noticeCandidates []noticeCandidate
	for nRows.Next() {
		var c noticeCandidate
		if scanErr := nRows.Scan(&c.userID, &c.planID, &c.endAt, &c.stage); scanErr == nil {
			noticeCandidates = append(noticeCandidates, c)
		}
	}
	if err := nRows.Err(); err != nil {
		nRows.Close()
		return stats, fmt.Errorf("billing.maintenance(scan_expiry_notices): %w", err)
	}
	nRows.Close()

	for _, c := range noticeCandidates {
		rem := c.endAt.Sub(now)
		targetStage, daysLeft := expiryStageForRemaining(rem)
		if targetStage <= c.stage || targetStage == 0 {
			continue
		}
		tag, uerr := db.Exec(ctx, `
			UPDATE user_subscriptions
			SET expiry_reminded_stage = $2, updated_at = $1
			WHERE user_id = $3 AND expiry_reminded_stage < $2
		`, now, targetStage, c.userID)
		if uerr != nil {
			if logger != nil {
				logger.Warn("billing expiry notice update failed", "user_id", c.userID, "err", uerr)
			}
			continue
		}
		if tag.RowsAffected() > 0 {
			stats.ExpiryNoticesSent++
			if noticeFn != nil {
				noticeFn(ctx, c.userID, c.planID, daysLeft)
			}
		}
	}

	// 3. 到期后先进入 3 天只读宽限期（grace_period_end），不立即硬降级
	if tag, err := db.Exec(ctx, `
		UPDATE user_subscriptions
		SET status = 'expired',
		    grace_period_end = current_period_end + ($2 * INTERVAL '1 second'),
		    updated_at = $1
		WHERE plan_id <> 'free'
		  AND status = 'active'
		  AND current_period_end IS NOT NULL
		  AND current_period_end < $1
		  AND grace_period_end IS NULL
	`, now, graceSeconds); err != nil {
		return stats, fmt.Errorf("billing.maintenance(enter_grace_period): %w", err)
	} else {
		stats.EnteredGracePeriod = tag.RowsAffected()
	}

	// 4. 宽限期结束：若无真实收款续期，一律安全降级为 free（严禁无付款激活低档付费套餐并发赠点）
	type expiredCandidate struct {
		userID uuid.UUID
	}
	eRows, err := db.Query(ctx, `
		SELECT user_id
		FROM user_subscriptions
		WHERE plan_id <> 'free'
		  AND current_period_end IS NOT NULL
		  AND (
		    (grace_period_end IS NOT NULL AND grace_period_end <= $1)
		    OR (grace_period_end IS NULL AND current_period_end + ($2 * INTERVAL '1 second') <= $1)
		  )
	`, now, graceSeconds)
	if err != nil {
		return stats, fmt.Errorf("billing.maintenance(list_expired_subs): %w", err)
	}
	var expiredList []expiredCandidate
	for eRows.Next() {
		var c expiredCandidate
		if scanErr := eRows.Scan(&c.userID); scanErr == nil {
			expiredList = append(expiredList, c)
		}
	}
	if err := eRows.Err(); err != nil {
		eRows.Close()
		return stats, fmt.Errorf("billing.maintenance(scan_expired_subs): %w", err)
	}
	eRows.Close()

	for _, c := range expiredList {
		switched, downgraded, serr := finalizeExpiredSubTx(ctx, db, c.userID, now, graceSeconds)
		if serr != nil {
			if logger != nil {
				logger.Warn("billing finalize expired subscription failed", "user_id", c.userID, "err", serr)
			}
			continue
		}
		if switched {
			stats.ScheduledSwitches++
		} else if downgraded {
			stats.DowngradedSubs++
			if planChangedFn != nil {
				planChangedFn(ctx, c.userID, "free")
			}
		}
	}

	// 5. 归零已过期赠送点数桶并逐异常用户持锁（FOR UPDATE）校准钱包 bonus_credits，杜绝全表 UPDATE...FROM 覆盖新入账赠点
	if tag, err := db.Exec(ctx, `
		UPDATE credit_buckets
		SET remaining_credits = 0
		WHERE remaining_credits > 0 AND expires_at <= $1
	`, now); err != nil {
		return stats, fmt.Errorf("billing.maintenance(zero_buckets): %w", err)
	} else {
		stats.ZeroedCreditBuckets = tag.RowsAffected()
	}

	wRows, err := db.Query(ctx, `
		SELECT w.user_id
		FROM credit_wallets w
		LEFT JOIN credit_buckets b ON b.user_id = w.user_id AND b.remaining_credits > 0 AND b.expires_at > $1
		GROUP BY w.user_id, w.bonus_credits
		HAVING w.bonus_credits IS DISTINCT FROM COALESCE(SUM(b.remaining_credits), 0)
	`, now)
	if err != nil {
		return stats, fmt.Errorf("billing.maintenance(list_reconcile_wallets): %w", err)
	}
	var walletCandidates []uuid.UUID
	for wRows.Next() {
		var uid uuid.UUID
		if scanErr := wRows.Scan(&uid); scanErr == nil && uid != uuid.Nil {
			walletCandidates = append(walletCandidates, uid)
		}
	}
	if err := wRows.Err(); err != nil {
		wRows.Close()
		return stats, fmt.Errorf("billing.maintenance(scan_reconcile_wallets): %w", err)
	}
	wRows.Close()

	for _, uid := range walletCandidates {
		reconciled, rerr := reconcileUserBonusWalletTx(ctx, db, uid, now)
		if rerr != nil {
			if logger != nil {
				logger.Warn("billing reconcile wallet failed", "user_id", uid, "err", rerr)
			}
			continue
		}
		if reconciled {
			stats.ReconciledWallets++
		}
	}

	// 6. 重置到期月度免费分类额度周期
	nextClassifyReset := now.Add(30 * 24 * time.Hour)
	if tag, err := db.Exec(ctx, `
		UPDATE user_subscriptions
		SET monthly_classify_used = 0,
		    monthly_classify_reset_at = $2,
		    updated_at = $1
		WHERE monthly_classify_reset_at <= $1
	`, now, nextClassifyReset); err != nil {
		return stats, fmt.Errorf("billing.maintenance(reset_classify): %w", err)
	} else {
		stats.ResetClassifyWindows = tag.RowsAffected()
	}

	// BILLING_ENABLED=false 时跳过月度赠送账本发放，避免自托管免计费模式空跑写入无意义流水
	if !billingEnabled {
		return stats, nil
	}

	// 7. 为新自然月、距上次赠送 >= 25 天、套餐活跃且剩余有效期 > 5 天的活跃订阅用户幂等发放月度赠送点数
	monthKey := now.Format("2006-01")
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	minSpacingCutoff := now.Add(-25 * 24 * time.Hour)
	minPeriodEndCutoff := now.Add(5 * 24 * time.Hour)

	type grantCandidate struct {
		userID uuid.UUID
		planID string
		bonus  int64
	}
	rows, err := db.Query(ctx, `
		SELECT s.user_id, s.plan_id, p.monthly_bonus_credits
		FROM user_subscriptions s
		JOIN plans p ON p.id = s.plan_id AND p.is_active = TRUE
		JOIN users u ON u.id = s.user_id
		WHERE s.status = 'active'
		  AND p.monthly_bonus_credits > 0
		  AND s.current_period_start < $1
		  AND ((s.plan_id = 'free' AND s.current_period_end IS NULL) OR (s.current_period_end IS NOT NULL AND s.current_period_end > $4))
		  AND (u.welcome_credits_claimed = TRUE OR s.plan_id <> 'free')
		  AND NOT EXISTS (
			SELECT 1 FROM credit_ledger l
			WHERE l.idempotency_key = ('monthly_bonus:' || s.user_id::text || ':' || $2)
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM credit_ledger l2
			WHERE l2.user_id = s.user_id
			  AND l2.reason = 'plan_grant'
			  AND l2.created_at > $3
		  )
	`, monthStart, monthKey, minSpacingCutoff, minPeriodEndCutoff)
	if err != nil {
		return stats, fmt.Errorf("billing.maintenance(list_bonus_candidates): %w", err)
	}

	var candidates []grantCandidate
	for rows.Next() {
		var c grantCandidate
		if scanErr := rows.Scan(&c.userID, &c.planID, &c.bonus); scanErr == nil && c.bonus > 0 {
			candidates = append(candidates, c)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return stats, fmt.Errorf("billing.maintenance(scan_bonus_candidates): %w", err)
	}
	rows.Close()

	for _, c := range candidates {
		granted, gerr := grantMonthlyBonusTx(ctx, db, c.userID, c.planID, c.bonus, now)
		if gerr != nil {
			if logger != nil {
				logger.Warn("billing monthly bonus grant failed", "user_id", c.userID, "plan_id", c.planID, "err", gerr)
			}
			continue
		}
		if granted {
			stats.MonthlyBonusesGranted++
		}
	}

	return stats, nil
}

func expiryStageForRemaining(rem time.Duration) (stage int, daysLeft int) {
	if rem <= 0 {
		return 0, 0
	}
	switch {
	case rem <= 24*time.Hour:
		return 3, 1
	case rem <= 3*24*time.Hour:
		d := int(math.Ceil(rem.Hours() / 24.0))
		if d < 2 {
			d = 2
		}
		if d > 3 {
			d = 3
		}
		return 2, d
	case rem <= 7*24*time.Hour:
		d := int(math.Ceil(rem.Hours() / 24.0))
		if d < 4 {
			d = 4
		}
		if d > 7 {
			d = 7
		}
		return 1, d
	default:
		return 0, 0
	}
}

// finalizeExpiredSubTx 在宽限期结束后无真实收款续期时，一律将订阅降级为 free，
// 绝不无付款直接激活任何付费 scheduled_plan_id 或发放付费套餐赠点。
func finalizeExpiredSubTx(ctx context.Context, db *pgxpool.Pool, userID uuid.UUID, now time.Time, graceSeconds int64) (switched bool, downgraded bool, err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		curPlan  string
		curEnd   *time.Time
		graceEnd *time.Time
	)
	err = tx.QueryRow(ctx, `
		SELECT plan_id, current_period_end, grace_period_end
		FROM user_subscriptions
		WHERE user_id = $1
		FOR UPDATE
	`, userID).Scan(&curPlan, &curEnd, &graceEnd)
	if errors.Is(err, pgx.ErrNoRows) || curPlan == "free" || curEnd == nil {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}

	effectiveGraceEnd := curEnd.Add(time.Duration(graceSeconds) * time.Second)
	if graceEnd != nil {
		effectiveGraceEnd = *graceEnd
	}
	if now.Before(effectiveGraceEnd) {
		return false, false, nil
	}

	if _, err := tx.Exec(ctx, `
		UPDATE user_subscriptions
		SET plan_id = 'free',
		    status = 'active',
		    current_period_end = NULL,
		    paid_amount_cents = 0,
		    paid_currency = 'CNY',
		    grace_period_end = NULL,
		    scheduled_plan_id = NULL,
		    stripe_subscription_id = NULL,
		    expiry_reminded_stage = 0,
		    updated_at = $2
		WHERE user_id = $1
	`, userID, now); err != nil {
		return false, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, false, err
	}
	return false, true, nil
}

func reconcileUserBonusWalletTx(ctx context.Context, db *pgxpool.Pool, userID uuid.UUID, now time.Time) (bool, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var curBonus int64
	err = tx.QueryRow(ctx, `
		SELECT bonus_credits
		FROM credit_wallets
		WHERE user_id = $1
		FOR UPDATE
	`, userID).Scan(&curBonus)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	var actualBonus int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(remaining_credits), 0)
		FROM credit_buckets
		WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > $2
	`, userID, now).Scan(&actualBonus); err != nil {
		return false, err
	}
	if curBonus == actualBonus {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE credit_wallets
		SET bonus_credits = $1, updated_at = $2
		WHERE user_id = $3
	`, actualBonus, now, userID); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func grantMonthlyBonusTx(ctx context.Context, db *pgxpool.Pool, userID uuid.UUID, planID string, bonus int64, now time.Time) (bool, error) {
	if bonus <= 0 {
		return false, nil
	}
	idempKey := MonthlyBonusIdempotencyKey(userID, now)

	tx, err := db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existing int64
	if err := tx.QueryRow(ctx, `SELECT balance_after FROM credit_ledger WHERE idempotency_key = $1`, idempKey).Scan(&existing); err == nil {
		return false, nil
	}

	var paid int64
	if err := tx.QueryRow(ctx, `SELECT paid_credits FROM credit_wallets WHERE user_id = $1 FOR UPDATE`, userID).Scan(&paid); err != nil {
		return false, err
	}

	var activeBonus int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(remaining_credits), 0)
		FROM credit_buckets
		WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > $2
	`, userID, now).Scan(&activeBonus); err != nil {
		return false, err
	}

	expiresAt := now.Add(30 * 24 * time.Hour)
	if _, err := tx.Exec(ctx, `
		INSERT INTO credit_buckets (user_id, remaining_credits, expires_at, source)
		VALUES ($1, $2, $3, 'plan_grant')
	`, userID, bonus, expiresAt); err != nil {
		return false, err
	}
	newBonus := activeBonus + bonus
	balanceAfter := paid + newBonus

	if _, err := tx.Exec(ctx, `
		UPDATE credit_wallets
		SET bonus_credits = $1, updated_at = $2
		WHERE user_id = $3
	`, newBonus, now, userID); err != nil {
		return false, err
	}

	metaBytes, _ := json.Marshal(map[string]any{
		"plan_id": planID,
		"cycle":   now.UTC().Format("2006-01"),
	})
	if _, err := tx.Exec(ctx, `
		INSERT INTO credit_ledger (user_id, delta_credits, balance_after, pool, reason, ref_id, idempotency_key, meta_json)
		VALUES ($1, $2, $3, 'bonus', 'plan_grant', $4, $5, $6)
	`, userID, bonus, balanceAfter, planID, idempKey, metaBytes); err != nil {
		return false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// RunBillingMaintenance 为 Service 实例提供账务维护入口。
func (s *Service) RunBillingMaintenance(ctx context.Context) (*MaintenanceStats, error) {
	if s == nil {
		return &MaintenanceStats{}, nil
	}
	enabled := s.IsEnabled()
	return RunBillingMaintenanceWithOptions(ctx, s.db, s.logger, MaintenanceOptions{
		SendExpiryNotice: s.getExpiryNoticeCallback(),
		GracePeriodDays:  defaultGracePeriodDays,
		BillingEnabled:   &enabled,
	})
}
