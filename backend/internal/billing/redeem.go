package billing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const redeemAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

type GenerateRedeemRequest struct {
	Count          int    `json:"count"`
	BatchLabel     string `json:"batch_label"`
	RewardType     string `json:"reward_type"` // "credits" | "plan_days"
	CreditsAmount  int64  `json:"credits_amount"`
	PlanID         string `json:"plan_id"`
	PlanDays       int    `json:"plan_days"`
	MaxUses        int    `json:"max_uses"`
	ExpiresInHours int    `json:"expires_in_hours"`
}

type GeneratedRedeemItem struct {
	ID         uuid.UUID `json:"id"`
	Code       string    `json:"code"`
	CodeHint   string    `json:"code_hint"`
	BatchLabel string    `json:"batch_label,omitempty"`
}

func normalizeRedeemCode(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, " ", "")
	return s
}

func hashRedeemCode(normalized string) string {
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

func randomRedeemCode() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	chars := make([]byte, 12)
	for i, b := range buf {
		chars[i] = redeemAlphabet[int(b)%len(redeemAlphabet)]
	}
	return fmt.Sprintf("BRYFO-%s-%s-%s", string(chars[0:4]), string(chars[4:8]), string(chars[8:12])), nil
}

// GenerateRedeemCodes 批量生成加密随机卡密（支持 batch_label 批次归档；明文仅返回一次，库内仅存 SHA-256 哈希与掩码）。
func (s *Service) GenerateRedeemCodes(ctx context.Context, adminID uuid.UUID, req GenerateRedeemRequest) ([]GeneratedRedeemItem, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.GenerateRedeemCodes: database unavailable")
	}
	if req.Count <= 0 {
		req.Count = 1
	}
	if req.Count > 200 {
		return nil, fmt.Errorf("count must be between 1 and 200")
	}
	if req.MaxUses <= 0 {
		req.MaxUses = 1
	}
	batchLabel := strings.TrimSpace(req.BatchLabel)
	if len([]rune(batchLabel)) > 120 {
		batchLabel = string([]rune(batchLabel)[:120])
	}
	switch req.RewardType {
	case "credits":
		if req.CreditsAmount <= 0 {
			return nil, fmt.Errorf("credits_amount must be positive")
		}
		req.PlanID = ""
		req.PlanDays = 0
	case "plan_days":
		if strings.TrimSpace(req.PlanID) == "" || req.PlanDays <= 0 {
			return nil, fmt.Errorf("plan_id and positive plan_days are required")
		}
		plan, err := s.GetPlan(ctx, req.PlanID)
		if err != nil {
			return nil, err
		}
		if !plan.IsActive || plan.ID == "free" {
			return nil, fmt.Errorf("%w: plan %q is inactive or not redeemable", ErrInvalidPlanChange, plan.ID)
		}
		req.PlanID = plan.ID
		req.CreditsAmount = 0
	default:
		return nil, fmt.Errorf("invalid reward_type %q", req.RewardType)
	}

	var expiresAt *time.Time
	if req.ExpiresInHours > 0 {
		t := time.Now().UTC().Add(time.Duration(req.ExpiresInHours) * time.Hour)
		expiresAt = &t
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	items := make([]GeneratedRedeemItem, 0, req.Count)
	for i := 0; i < req.Count; i++ {
		plain, err := randomRedeemCode()
		if err != nil {
			return nil, err
		}
		norm := normalizeRedeemCode(plain)
		hash := hashRedeemCode(norm)
		hint := plain[:10] + "****" + plain[len(plain)-4:]

		var id uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO redeem_codes (
				code_hash, code_hint, batch_label, reward_type, credits_amount, plan_id, plan_days,
				max_uses, used_count, expires_at, created_by
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,0,$9,$10)
			RETURNING id
		`, hash, hint, batchLabel, req.RewardType, req.CreditsAmount, req.PlanID, req.PlanDays, req.MaxUses, expiresAt, adminID).Scan(&id); err != nil {
			return nil, fmt.Errorf("billing.GenerateRedeemCodes: insert: %w", err)
		}
		items = append(items, GeneratedRedeemItem{
			ID:         id,
			Code:       plain,
			CodeHint:   hint,
			BatchLabel: batchLabel,
		})
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Service) ListRedeemCodes(ctx context.Context, limit int) ([]RedeemCodeRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	codes, _, err := s.ListRedeemCodesPaginated(ctx, RedeemCodeFilter{Limit: limit, Offset: 0})
	return codes, err
}

func escapeSQLLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ListRedeemCodesPaginated 支持按关键字（掩码/批次/套餐）、批次标签、奖励类型与状态（active/expired/revoked/exhausted）真分页检索兑换码。
func (s *Service) ListRedeemCodesPaginated(ctx context.Context, filter RedeemCodeFilter) ([]RedeemCodeRecord, int, error) {
	if s.db == nil {
		return []RedeemCodeRecord{}, 0, nil
	}
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	var conds []string
	var args []any
	argPos := 1

	if q := strings.TrimSpace(filter.Query); q != "" {
		pat := "%" + escapeSQLLike(q) + "%"
		conds = append(conds, fmt.Sprintf(`(code_hint ILIKE $%d ESCAPE '\' OR batch_label ILIKE $%d ESCAPE '\' OR plan_id ILIKE $%d ESCAPE '\')`, argPos, argPos, argPos))
		args = append(args, pat)
		argPos++
	}
	if bl := strings.TrimSpace(filter.BatchLabel); bl != "" {
		conds = append(conds, fmt.Sprintf(`batch_label = $%d`, argPos))
		args = append(args, bl)
		argPos++
	}
	if rt := strings.TrimSpace(filter.RewardType); rt != "" && rt != "all" {
		conds = append(conds, fmt.Sprintf(`reward_type = $%d`, argPos))
		args = append(args, rt)
		argPos++
	}
	switch strings.ToLower(strings.TrimSpace(filter.Status)) {
	case "active":
		conds = append(conds, `revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now()) AND used_count < max_uses`)
	case "revoked":
		conds = append(conds, `revoked_at IS NOT NULL`)
	case "expired":
		conds = append(conds, `revoked_at IS NULL AND expires_at IS NOT NULL AND expires_at <= now()`)
	case "exhausted":
		conds = append(conds, `revoked_at IS NULL AND used_count >= max_uses`)
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = " WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	if err := s.db.QueryRow(ctx, `SELECT COUNT(*) FROM redeem_codes`+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("billing.ListRedeemCodesPaginated(count): %w", err)
	}

	queryArgs := append([]any{}, args...)
	queryArgs = append(queryArgs, limit, offset)
	rows, err := s.db.Query(ctx, fmt.Sprintf(`
		SELECT id, code_hint, COALESCE(batch_label, ''), reward_type, credits_amount, plan_id, plan_days,
		       max_uses, used_count, expires_at, revoked_at, created_at
		FROM redeem_codes
		%s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argPos, argPos+1), queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("billing.ListRedeemCodesPaginated(query): %w", err)
	}
	defer rows.Close()

	out := make([]RedeemCodeRecord, 0)
	for rows.Next() {
		var r RedeemCodeRecord
		if err := rows.Scan(&r.ID, &r.CodeHint, &r.BatchLabel, &r.RewardType, &r.CreditsAmount, &r.PlanID, &r.PlanDays,
			&r.MaxUses, &r.UsedCount, &r.ExpiresAt, &r.RevokedAt, &r.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// ListRedeemCodeUsages 联表查询单枚兑换码的核销用户明细（含用户邮箱、昵称与核销时间）。
func (s *Service) ListRedeemCodeUsages(ctx context.Context, codeID uuid.UUID) ([]RedeemCodeUsageRecord, error) {
	if s.db == nil || codeID == uuid.Nil {
		return []RedeemCodeUsageRecord{}, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT u.code_id, u.user_id, COALESCE(usr.email, ''), COALESCE(usr.display_name, ''), u.redeemed_at
		FROM redeem_code_usages u
		JOIN users usr ON usr.id = u.user_id
		WHERE u.code_id = $1
		ORDER BY u.redeemed_at DESC
	`, codeID)
	if err != nil {
		return nil, fmt.Errorf("billing.ListRedeemCodeUsages: %w", err)
	}
	defer rows.Close()

	out := make([]RedeemCodeUsageRecord, 0)
	for rows.Next() {
		var r RedeemCodeUsageRecord
		if err := rows.Scan(&r.CodeID, &r.UserID, &r.UserEmail, &r.DisplayName, &r.RedeemedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) RevokeRedeemCode(ctx context.Context, id uuid.UUID) error {
	if s.db == nil {
		return nil
	}
	_, err := s.db.Exec(ctx, `UPDATE redeem_codes SET revoked_at = now() WHERE id = $1`, id)
	return err
}

// RedeemCode 在单事务中加行锁原子核销兑换码，并发核销绝对防双花。
func (s *Service) RedeemCode(ctx context.Context, userID uuid.UUID, rawCode string) (*RedeemResult, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.RedeemCode: database unavailable")
	}
	norm := normalizeRedeemCode(rawCode)
	if len(norm) < 6 {
		return nil, ErrRedeemInvalid
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return nil, err
	}

	hash := hashRedeemCode(norm)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		codeID        uuid.UUID
		rewardType    string
		creditsAmount int64
		planID        string
		planDays      int
		maxUses       int
		usedCount     int
		expiresAt     *time.Time
		revokedAt     *time.Time
	)
	err = tx.QueryRow(ctx, `
		SELECT id, reward_type, credits_amount, plan_id, plan_days, max_uses, used_count, expires_at, revoked_at
		FROM redeem_codes
		WHERE code_hash = $1
		FOR UPDATE
	`, hash).Scan(&codeID, &rewardType, &creditsAmount, &planID, &planDays, &maxUses, &usedCount, &expiresAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRedeemInvalid
	}
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if revokedAt != nil || (expiresAt != nil && now.After(*expiresAt)) || usedCount >= maxUses {
		return nil, ErrRedeemInvalid
	}

	// 强制在 redeem_code_usages 表原子防重，彻底拦截 monthly_bonus_credits == 0 的多用卡密无限续期漏洞
	usageTag, err := tx.Exec(ctx, `
		INSERT INTO redeem_code_usages (code_id, user_id)
		VALUES ($1, $2)
		ON CONFLICT (code_id, user_id) DO NOTHING
	`, codeID, userID)
	if err != nil {
		return nil, fmt.Errorf("billing.RedeemCode: insert usage: %w", err)
	}
	if usageTag.RowsAffected() == 0 {
		return nil, fmt.Errorf("%w (%w)", ErrRedeemAlreadyUsed, ErrRedeemInvalid)
	}

	idempKey := fmt.Sprintf("redeem:%s:%s", codeID.String(), userID.String())
	var alreadyUsed int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM credit_ledger WHERE idempotency_key = $1`, idempKey).Scan(&alreadyUsed); err == nil {
		return nil, fmt.Errorf("%w (%w)", ErrRedeemAlreadyUsed, ErrRedeemInvalid)
	}

	if _, err := tx.Exec(ctx, `UPDATE redeem_codes SET used_count = used_count + 1 WHERE id = $1`, codeID); err != nil {
		return nil, err
	}

	res := &RedeemResult{
		RewardType: rewardType,
	}
	switch rewardType {
	case "credits":
		if err := s.grantCreditsTx(ctx, tx, userID, creditsAmount, "paid", "redeem", codeID.String(), idempKey, nil, map[string]any{
			"code_id": codeID.String(),
		}); err != nil {
			return nil, err
		}
		res.CreditsAmount = creditsAmount
	case "plan_days":
		plan, err := s.GetPlan(ctx, planID)
		if err != nil {
			return nil, err
		}
		if !plan.IsActive {
			return nil, fmt.Errorf("%w: plan %q is inactive", ErrInvalidPlanChange, plan.ID)
		}
		var curPlan string
		var curEnd *time.Time
		if err := tx.QueryRow(ctx, `
			SELECT plan_id, current_period_end
			FROM user_subscriptions
			WHERE user_id = $1
			FOR UPDATE
		`, userID).Scan(&curPlan, &curEnd); err != nil {
			return nil, err
		}
		if curPlan != "" && curPlan != "free" && curEnd != nil && curEnd.After(now) {
			if s.ResolvePlanRank(ctx, curPlan) > s.ResolvePlanRank(ctx, plan.ID) {
				return nil, fmt.Errorf("%w: cannot redeem lower-tier plan %q while higher-tier plan %q is active", ErrInvalidPlanChange, plan.ID, curPlan)
			}
		}
		if err := s.setUserPlanWithPaymentTx(ctx, tx, userID, plan, planDays, idempKey, 0, "CNY"); err != nil {
			return nil, err
		}
		res.PlanID = plan.ID
		res.PlanDays = planDays
	default:
		return nil, ErrRedeemInvalid
	}

	var paid, bonus int64
	_ = tx.QueryRow(ctx, `SELECT paid_credits, bonus_credits FROM credit_wallets WHERE user_id = $1`, userID).Scan(&paid, &bonus)
	res.BalanceAfter = paid + bonus

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.emitBillingUpdated(ctx, userID)
	return res, nil
}
