package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/ops"
	"bryfo/internal/settings"
	"bryfo/internal/sse"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
)

const (
	maxConcurrentAIRequestsPerUser = 2
	aiSlotTTL                      = 5 * time.Minute
	planRankCacheTTL               = 60 * time.Second
)

var oneMillionDecimal = decimal.NewFromInt(1_000_000)

// 原子 Lua 脚本：基于唯一请求 token + ZSet 过期时间戳管理单用户 AI 并发槽位，消除 INCR + EXPIRE 非原子竞态与超时误释放。
var (
	acquireAISlotLua = redis.NewScript(`
local t = redis.call('TYPE', KEYS[1])['ok']
if t ~= 'none' and t ~= 'zset' then
    redis.call('DEL', KEYS[1])
end
local nowMs = tonumber(ARGV[1])
local expMs = tonumber(ARGV[2])
local maxSlots = tonumber(ARGV[3])
local token = ARGV[4]
local ttlMs = tonumber(ARGV[5])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', nowMs)
if redis.call('ZCARD', KEYS[1]) >= maxSlots then
    return 0
end
redis.call('ZADD', KEYS[1], expMs, token)
redis.call('PEXPIRE', KEYS[1], ttlMs)
return 1
`)

	releaseAISlotLua = redis.NewScript(`
local t = redis.call('TYPE', KEYS[1])['ok']
if t == 'zset' then
    redis.call('ZREM', KEYS[1], ARGV[1])
    if redis.call('ZCARD', KEYS[1]) == 0 then
        redis.call('DEL', KEYS[1])
    end
end
return 1
`)

	acquireAICreditHoldLua = redis.NewScript(`
local t = redis.call('TYPE', KEYS[1])['ok']
if t ~= 'none' and t ~= 'zset' then
    redis.call('DEL', KEYS[1])
end
local nowMs = tonumber(ARGV[1])
local expMs = tonumber(ARGV[2])
local reqAmt = tonumber(ARGV[3])
local avail = tonumber(ARGV[4])
local member = ARGV[5]
local ttlMs = tonumber(ARGV[6])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', nowMs)
local members = redis.call('ZRANGE', KEYS[1], 0, -1)
local held = 0
for i = 1, #members do
    local sep = string.find(members[i], ':', 1, true)
    if sep then
        local amt = tonumber(string.sub(members[i], sep + 1))
        if amt and amt > 0 then
            held = held + amt
        end
    end
end
if held + reqAmt > avail then
    return 0
end
redis.call('ZADD', KEYS[1], expMs, member)
redis.call('PEXPIRE', KEYS[1], ttlMs)
return 1
`)

	updateAICreditHoldLua = redis.NewScript(`
local t = redis.call('TYPE', KEYS[1])['ok']
if t ~= 'none' and t ~= 'zset' then
    redis.call('DEL', KEYS[1])
end
local nowMs = tonumber(ARGV[1])
local expMs = tonumber(ARGV[2])
local newAmt = tonumber(ARGV[3])
local avail = tonumber(ARGV[4])
local token = ARGV[5]
local ttlMs = tonumber(ARGV[6])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', nowMs)
local members = redis.call('ZRANGE', KEYS[1], 0, -1)
local otherHeld = 0
local oldMember = nil
local oldAmt = 0
local prefix = token .. ':'
for i = 1, #members do
    local m = members[i]
    if string.sub(m, 1, #prefix) == prefix then
        oldMember = m
        local parsed = tonumber(string.sub(m, #prefix + 1))
        if parsed and parsed > oldAmt then
            oldAmt = parsed
        end
    else
        local sep = string.find(m, ':', 1, true)
        if sep then
            local amt = tonumber(string.sub(m, sep + 1))
            if amt and amt > 0 then
                otherHeld = otherHeld + amt
            end
        end
    end
end
local effectiveAmt = newAmt
if oldAmt > effectiveAmt then
    effectiveAmt = oldAmt
end
if otherHeld + effectiveAmt > avail then
    return 0
end
if oldMember then
    redis.call('ZREM', KEYS[1], oldMember)
end
redis.call('ZADD', KEYS[1], expMs, prefix .. tostring(effectiveAmt))
redis.call('PEXPIRE', KEYS[1], ttlMs)
return 1
`)

	releaseAICreditHoldLua = redis.NewScript(`
local t = redis.call('TYPE', KEYS[1])['ok']
if t == 'zset' then
    local target = ARGV[1]
    redis.call('ZREM', KEYS[1], target)
    local prefix = target .. ':'
    local members = redis.call('ZRANGE', KEYS[1], 0, -1)
    for i = 1, #members do
        if string.sub(members[i], 1, #prefix) == prefix then
            redis.call('ZREM', KEYS[1], members[i])
        end
    end
    if redis.call('ZCARD', KEYS[1]) == 0 then
        redis.call('DEL', KEYS[1])
    end
end
return 1
`)

	incrDailySendCounterLua = redis.NewScript(`
local cnt = redis.call('INCR', KEYS[1])
if cnt == 1 then
    redis.call('EXPIRE', KEYS[1], tonumber(ARGV[1]))
end
return cnt
`)
)

var (
	planSortOrdersMu sync.RWMutex
	planSortOrders   = make(map[string]int)
)

// RegisterPlanSortOrder 将数据库中自定义或内置套餐的 sort_order 同步注册到内存等级表中。
func RegisterPlanSortOrder(planID string, sortOrder int) {
	id := strings.ToLower(strings.TrimSpace(planID))
	if id == "" || sortOrder <= 0 {
		return
	}
	planSortOrdersMu.Lock()
	planSortOrders[id] = sortOrder
	planSortOrdersMu.Unlock()
}

// Service 管理商业多租户套餐、双池点数钱包、不可篡改账本、模型定价、BYOK 配置与收款订单。
type Service struct {
	db       *pgxpool.Pool
	rdb      *redis.Client
	keyring  *crypto.KeyRing
	cfg      *config.Config
	settings *settings.Store
	opsSvc   *ops.Service
	hub      *sse.Hub
	logger   *slog.Logger

	memSlotMu     sync.Mutex
	memSlotTokens map[uuid.UUID]map[string]struct{}

	memHoldMu     sync.Mutex
	memHoldTokens map[uuid.UUID]map[string]int64

	planRankMu       sync.RWMutex
	planRankCache    map[string]int
	planRankCachedAt time.Time

	expiryNoticeMu sync.RWMutex
	expiryNoticeFn func(ctx context.Context, userID uuid.UUID, planID string, daysLeft int)

	planChangedMu sync.RWMutex
	planChangedFn func(ctx context.Context, userID uuid.UUID, newPlan Plan)

	stripeTestStore stripeWebhookStore
}

// SetPlanChangedCallback registers a hook invoked whenever a user's active plan changes
// (e.g. upgrade, admin plan override, or post-grace-period downgrade to free).
func (s *Service) SetPlanChangedCallback(fn func(ctx context.Context, userID uuid.UUID, newPlan Plan)) {
	s.planChangedMu.Lock()
	s.planChangedFn = fn
	s.planChangedMu.Unlock()
	if fn == nil {
		registerDefaultPlanChangedHook(nil)
		return
	}
	registerDefaultPlanChangedHook(func(ctx context.Context, userID uuid.UUID, newPlanID string) {
		if p, err := s.GetPlan(ctx, newPlanID); err == nil && p != nil {
			fn(ctx, userID, *p)
			return
		}
		for _, def := range DefaultRouteBPlans() {
			if def.ID == strings.ToLower(strings.TrimSpace(newPlanID)) {
				fn(ctx, userID, def)
				return
			}
		}
		fn(ctx, userID, DefaultFreePlan())
	})
}

// DefaultFreePlan returns the canonical Route B Free plan definition used as a safe fallback.
func DefaultFreePlan() Plan {
	return Plan{
		ID:                         "free",
		Name:                       "Free",
		Description:                "Personal starter tier: up to 5 mailboxes, 1 GiB storage, BYOK & monthly AI allowance",
		MonthlyPriceCents:          0,
		YearlyPriceCents:           0,
		MonthlyUSDCents:            0,
		YearlyUSDCents:             0,
		MaxMailAccounts:            5,
		StorageQuotaBytes:          1073741824, // 1 GiB
		MonthlyBonusCredits:        200,
		MonthlyFreeClassifications: 300,
		AllowBYOK:                  true,
		AllowMCP:                   false,
		AllowPersonalPrivacy:       true,
		HistoryBackfillLimit:       500,
		MaxRecipientsPerEmail:      50,
		DailySendLimit:             300,
		IsActive:                   true,
		SortOrder:                  1,
	}
}

// DefaultRouteBPlans returns the built-in Route B catalog (free, pro, ultra).
func DefaultRouteBPlans() []Plan {
	return []Plan{
		DefaultFreePlan(),
		{
			ID:                         "pro",
			Name:                       "Pro",
			Description:                "Power users: 15 mailboxes, 10 GiB storage, BYOK, MCP access & 600 monthly AI credits",
			MonthlyPriceCents:          500,
			YearlyPriceCents:           4800,
			MonthlyUSDCents:            200,
			YearlyUSDCents:             1500,
			MaxMailAccounts:            15,
			StorageQuotaBytes:          10737418240, // 10 GiB
			MonthlyBonusCredits:        600,
			MonthlyFreeClassifications: 2000,
			AllowBYOK:                  true,
			AllowMCP:                   true,
			AllowPersonalPrivacy:       true,
			HistoryBackfillLimit:       5000,
			MaxRecipientsPerEmail:      100,
			DailySendLimit:             1500,
			IsActive:                   true,
			SortOrder:                  2,
		},
		{
			ID:                         "ultra",
			Name:                       "Ultra",
			Description:                "Heavy workflows & teams: 50 mailboxes, 50 GiB storage, BYOK, MCP & 2,000 monthly AI credits",
			MonthlyPriceCents:          1500,
			YearlyPriceCents:           14800,
			MonthlyUSDCents:            400,
			YearlyUSDCents:             3900,
			MaxMailAccounts:            50,
			StorageQuotaBytes:          53687091200, // 50 GiB
			MonthlyBonusCredits:        2000,
			MonthlyFreeClassifications: 10000,
			AllowBYOK:                  true,
			AllowMCP:                   true,
			AllowPersonalPrivacy:       true,
			HistoryBackfillLimit:       50000,
			MaxRecipientsPerEmail:      250,
			DailySendLimit:             5000,
			IsActive:                   true,
			SortOrder:                  3,
		},
	}
}

func (s *Service) notifyPlanChanged(ctx context.Context, userID uuid.UUID, plan *Plan) {
	if s == nil || userID == uuid.Nil {
		return
	}
	s.planChangedMu.RLock()
	fn := s.planChangedFn
	s.planChangedMu.RUnlock()
	if fn == nil {
		return
	}
	var target Plan
	if plan != nil {
		target = *plan
	} else if s.db != nil {
		var planID string
		if err := s.db.QueryRow(ctx, `SELECT plan_id FROM user_subscriptions WHERE user_id = $1`, userID).Scan(&planID); err != nil {
			return
		}
		p, err := s.GetPlan(ctx, planID)
		if err != nil || p == nil {
			return
		}
		target = *p
	} else {
		return
	}
	fn(ctx, userID, target)
}

func NewService(
	db *pgxpool.Pool,
	rdb *redis.Client,
	keyring *crypto.KeyRing,
	cfg *config.Config,
	settingsStore *settings.Store,
	opsSvc *ops.Service,
	hub *sse.Hub,
	logger *slog.Logger,
) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	svc := &Service{
		db:            db,
		rdb:           rdb,
		keyring:       keyring,
		cfg:           cfg,
		settings:      settingsStore,
		opsSvc:        opsSvc,
		hub:           hub,
		logger:        logger,
		memSlotTokens: make(map[uuid.UUID]map[string]struct{}),
		memHoldTokens: make(map[uuid.UUID]map[string]int64),
		planRankCache: make(map[string]int),
	}
	registerDefaultMaintenanceHooks(svc.IsEnabled(), svc.getExpiryNoticeCallback())
	return svc
}

func (s *Service) IsEnabledContext(ctx context.Context) bool {
	if s == nil {
		return false
	}
	envDefault := s.cfg != nil && s.cfg.IsBillingEnabled()
	if s.settings != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		return s.settings.IsBillingEnabled(ctx, envDefault)
	}
	return envDefault
}

func (s *Service) IsEnabled() bool {
	return s.IsEnabledContext(context.Background())
}

func (s *Service) DeploymentMode() string {
	if s == nil || s.cfg == nil || s.cfg.DeploymentMode == "" {
		return "self_hosted"
	}
	return s.cfg.DeploymentMode
}

func (s *Service) OnDemandThresholdBytes() int64 {
	if s == nil {
		return 0
	}
	var envDef int64
	if s.cfg != nil {
		envDef = s.cfg.StorageOnDemandThresholdBytes
	}
	if s.settings != nil {
		return s.settings.ResolveOnDemandThresholdBytes(context.Background(), envDef)
	}
	return envDef
}

// CalculateTokenCredits 使用 shopspring/decimal 精确按 Token 折算点数（严禁 float64），
// 向上取整并应用 min_charge_credits 单次最低扣点下限。
func CalculateTokenCredits(promptTokens, completionTokens int64, pricing AIModelPricing) int64 {
	if promptTokens < 0 {
		promptTokens = 0
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	inCost := decimal.NewFromInt(promptTokens).
		Mul(decimal.NewFromInt(pricing.InputCreditsPer1M)).
		Div(oneMillionDecimal)
	outCost := decimal.NewFromInt(completionTokens).
		Mul(decimal.NewFromInt(pricing.OutputCreditsPer1M)).
		Div(oneMillionDecimal)
	total := inCost.Add(outCost).Ceil().IntPart()
	minCharge := pricing.MinChargeCredits
	if minCharge <= 0 {
		minCharge = 1
	}
	if total < minCharge {
		total = minCharge
	}
	return total
}

// PlanRank 返回套餐等级序号，优先读取已注册的数据库 sort_order，未注册时回退内置 free(1)/pro(2)/ultra(3)。
func PlanRank(planID string) int {
	id := strings.ToLower(strings.TrimSpace(planID))
	if id == "" {
		return 1
	}
	planSortOrdersMu.RLock()
	so, ok := planSortOrders[id]
	planSortOrdersMu.RUnlock()
	if ok && so > 0 {
		return so
	}
	switch id {
	case "ultra":
		return 3
	case "pro":
		return 2
	default:
		return 1
	}
}

func planRankFromStruct(p Plan) int {
	if p.SortOrder > 0 {
		return p.SortOrder
	}
	return PlanRank(p.ID)
}

func (s *Service) cachePlanSortOrder(planID string, sortOrder int) {
	id := strings.ToLower(strings.TrimSpace(planID))
	if id == "" || sortOrder <= 0 {
		return
	}
	RegisterPlanSortOrder(id, sortOrder)
	if s == nil {
		return
	}
	s.planRankMu.Lock()
	if s.planRankCache == nil {
		s.planRankCache = make(map[string]int)
	}
	s.planRankCache[id] = sortOrder
	s.planRankMu.Unlock()
}

// ResolvePlanRank 从缓存或数据库 plans.sort_order 解析套餐真实等级序号（全面兼容自定义套餐）。
func (s *Service) ResolvePlanRank(ctx context.Context, planID string) int {
	id := strings.ToLower(strings.TrimSpace(planID))
	if id == "" {
		return 1
	}
	if s == nil || s.db == nil {
		return PlanRank(id)
	}

	now := time.Now()
	s.planRankMu.RLock()
	cachedSO, ok := s.planRankCache[id]
	fresh := !s.planRankCachedAt.IsZero() && now.Sub(s.planRankCachedAt) < planRankCacheTTL
	s.planRankMu.RUnlock()
	if ok && fresh && cachedSO > 0 {
		return cachedSO
	}

	rows, err := s.db.Query(ctx, `SELECT id, sort_order FROM plans`)
	if err == nil {
		loaded := make(map[string]int)
		for rows.Next() {
			var pid string
			var so int
			if rows.Scan(&pid, &so) == nil {
				norm := strings.ToLower(strings.TrimSpace(pid))
				if norm != "" && so > 0 {
					loaded[norm] = so
					RegisterPlanSortOrder(norm, so)
				}
			}
		}
		rows.Close()
		s.planRankMu.Lock()
		s.planRankCache = loaded
		s.planRankCachedAt = now
		s.planRankMu.Unlock()
		if v, exists := loaded[id]; exists && v > 0 {
			return v
		}
	}
	return PlanRank(id)
}

// EnsureUserBilling 幂等初始化用户的默认订阅与双池点数钱包（Self-Hosted 模式直接赠送 Free 初始桶，Cloud 模式保留待绑定邮箱后领取）。
func (s *Service) EnsureUserBilling(ctx context.Context, userID uuid.UUID) error {
	if s.db == nil || userID == uuid.Nil {
		return nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("billing.EnsureUserBilling: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 确保 wallet 存在
	if _, err := tx.Exec(ctx, `
		INSERT INTO credit_wallets (user_id, paid_credits, bonus_credits)
		VALUES ($1, 0, 0)
		ON CONFLICT (user_id) DO NOTHING
	`, userID); err != nil {
		return fmt.Errorf("billing.EnsureUserBilling: wallet: %w", err)
	}

	// 确保 subscription 存在；免计费模式（!s.IsEnabled()）首次创建即发放免费赠送桶，商业计费开启时需绑定邮箱后调用 ClaimWelcomeCredits 领取
	tag, err := tx.Exec(ctx, `
		INSERT INTO user_subscriptions (user_id, plan_id, status, current_period_start, paid_amount_cents, paid_currency, monthly_classify_used, monthly_classify_reset_at)
		VALUES ($1, 'free', 'active', now(), 0, 'CNY', 0, now() + INTERVAL '30 days')
		ON CONFLICT (user_id) DO NOTHING
	`, userID)
	if err != nil {
		return fmt.Errorf("billing.EnsureUserBilling: subscription: %w", err)
	}

	if tag.RowsAffected() > 0 && !s.IsEnabled() {
		var bonus int64
		if err := tx.QueryRow(ctx, `SELECT monthly_bonus_credits FROM plans WHERE id = 'free'`).Scan(&bonus); err == nil && bonus > 0 {
			exp := time.Now().UTC().Add(30 * 24 * time.Hour)
			if err := s.grantCreditsTx(ctx, tx, userID, bonus, "bonus", "plan_grant", "free", "init_plan_grant:"+userID.String(), &exp, map[string]any{"plan_id": "free"}); err != nil {
				return err
			}
		}
		_, _ = tx.Exec(ctx, `UPDATE users SET welcome_credits_claimed = TRUE, updated_at = now() WHERE id = $1 AND welcome_credits_claimed = FALSE`, userID)
	}

	return tx.Commit(ctx)
}

// ClaimWelcomeCredits 在 Cloud 模式下用户首次绑定邮箱后幂等发放新手赠送点数（默认 200 点），并标记 welcome_credits_claimed = TRUE。
func (s *Service) ClaimWelcomeCredits(ctx context.Context, userID uuid.UUID) (int64, error) {
	if s.db == nil || userID == uuid.Nil {
		return 0, nil
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return 0, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("billing.ClaimWelcomeCredits: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var claimedID uuid.UUID
	err = tx.QueryRow(ctx, `
		UPDATE users
		SET welcome_credits_claimed = TRUE, updated_at = now()
		WHERE id = $1 AND welcome_credits_claimed = FALSE
		RETURNING id
	`, userID).Scan(&claimedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("billing.ClaimWelcomeCredits: update user: %w", err)
	}

	var bonus int64
	if err := tx.QueryRow(ctx, `SELECT monthly_bonus_credits FROM plans WHERE id = 'free'`).Scan(&bonus); err != nil {
		bonus = 200
	}
	if bonus <= 0 {
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return 0, nil
	}

	idempKey := "init_plan_grant:" + userID.String()
	var already int64
	if err := tx.QueryRow(ctx, `SELECT balance_after FROM credit_ledger WHERE idempotency_key = $1`, idempKey).Scan(&already); err == nil {
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return 0, nil
	}

	exp := time.Now().UTC().Add(30 * 24 * time.Hour)
	if err := s.grantCreditsTx(ctx, tx, userID, bonus, "bonus", "plan_grant", "free", idempKey, &exp, map[string]any{
		"plan_id": "free",
		"welcome": true,
	}); err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	s.emitBillingUpdated(ctx, userID)
	return bonus, nil
}

func normalizeOrderCurrency(raw string) string {
	c := strings.ToUpper(strings.TrimSpace(raw))
	if c == "" {
		return "CNY"
	}
	return c
}

func isDomesticCNYCurrency(raw string) bool {
	c := normalizeOrderCurrency(raw)
	return c == "CNY" || c == "RMB"
}

func minPayableCentsForCurrency(raw string) int {
	if isDomesticCNYCurrency(raw) {
		return 1
	}
	return 50
}

func applyDefaultPlanUSD(p *Plan) {
	if p == nil {
		return
	}
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if id == "free" {
		p.MonthlyUSDCents = 0
		p.YearlyUSDCents = 0
		return
	}
	if p.MonthlyUSDCents <= 0 && p.MonthlyPriceCents > 0 {
		switch {
		case id == "pro" && p.MonthlyPriceCents == 500:
			p.MonthlyUSDCents = 200
		case id == "ultra" && p.MonthlyPriceCents == 1500:
			p.MonthlyUSDCents = 400
		case id == "pro" && p.MonthlyPriceCents == 1900:
			p.MonthlyUSDCents = 500
		case id == "ultra" && p.MonthlyPriceCents == 4900:
			p.MonthlyUSDCents = 1200
		default:
			v := int(math.Round(float64(p.MonthlyPriceCents) / 7.0))
			if v < 100 {
				v = 100
			}
			p.MonthlyUSDCents = v
		}
	}
	if p.YearlyUSDCents <= 0 && p.YearlyPriceCents > 0 {
		switch {
		case id == "pro" && p.YearlyPriceCents == 4800:
			p.YearlyUSDCents = 1500
		case id == "ultra" && p.YearlyPriceCents == 14800:
			p.YearlyUSDCents = 3900
		case id == "pro" && p.YearlyPriceCents == 19000:
			p.YearlyUSDCents = 5000
		case id == "ultra" && p.YearlyPriceCents == 49000:
			p.YearlyUSDCents = 12000
		default:
			v := int(math.Round(float64(p.YearlyPriceCents) / 7.0))
			if v < 100 {
				v = 100
			}
			p.YearlyUSDCents = v
		}
	}
}

func planPriceForCurrency(p Plan, cycle, currency string) int {
	if strings.EqualFold(strings.TrimSpace(p.ID), "free") {
		return 0
	}
	normCycle := normalizeBillingCycle(cycle)
	if isDomesticCNYCurrency(currency) {
		if normCycle == "yearly" {
			return p.YearlyPriceCents
		}
		return p.MonthlyPriceCents
	}
	cp := p
	applyDefaultPlanUSD(&cp)
	if normCycle == "yearly" {
		return cp.YearlyUSDCents
	}
	return cp.MonthlyUSDCents
}

func (s *Service) ListPlans(ctx context.Context, includeInactive bool) ([]Plan, error) {
	if s.db == nil {
		return []Plan{}, nil
	}
	q := `
		SELECT p.id, p.name, p.description, p.monthly_price_cents, p.yearly_price_cents,
		       p.monthly_usd_cents, p.yearly_usd_cents,
		       p.max_mail_accounts, p.storage_quota_bytes, p.monthly_bonus_credits, p.monthly_free_classifications,
		       p.allow_byok, p.allow_mcp, p.allow_personal_privacy, p.history_backfill_limit,
		       p.max_recipients_per_email, p.daily_send_limit, p.is_active, p.sort_order, p.updated_at,
		       COALESCE(sub_cnt.cnt, 0) AS active_subscribers
		FROM plans p
		LEFT JOIN (
			SELECT plan_id, COUNT(*)::int AS cnt
			FROM user_subscriptions
			WHERE status = 'active'
			  AND (current_period_end IS NULL OR current_period_end > now())
			GROUP BY plan_id
		) sub_cnt ON sub_cnt.plan_id = p.id
	`
	if !includeInactive {
		q += ` WHERE p.is_active = TRUE`
	}
	q += ` ORDER BY p.sort_order ASC, p.id ASC`

	rows, err := s.db.Query(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("billing.ListPlans: %w", err)
	}
	defer rows.Close()

	out := make([]Plan, 0)
	for rows.Next() {
		var p Plan
		if err := rows.Scan(
			&p.ID, &p.Name, &p.Description, &p.MonthlyPriceCents, &p.YearlyPriceCents,
			&p.MonthlyUSDCents, &p.YearlyUSDCents,
			&p.MaxMailAccounts, &p.StorageQuotaBytes, &p.MonthlyBonusCredits, &p.MonthlyFreeClassifications,
			&p.AllowBYOK, &p.AllowMCP, &p.AllowPersonalPrivacy, &p.HistoryBackfillLimit,
			&p.MaxRecipientsPerEmail, &p.DailySendLimit, &p.IsActive, &p.SortOrder, &p.UpdatedAt,
			&p.ActiveSubscribers,
		); err != nil {
			return nil, err
		}
		s.cachePlanSortOrder(p.ID, p.SortOrder)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) GetPlan(ctx context.Context, planID string) (*Plan, error) {
	if s.db == nil {
		return nil, ErrPlanNotFound
	}
	var p Plan
	err := s.db.QueryRow(ctx, `
		SELECT id, name, description, monthly_price_cents, yearly_price_cents,
		       monthly_usd_cents, yearly_usd_cents,
		       max_mail_accounts, storage_quota_bytes, monthly_bonus_credits, monthly_free_classifications,
		       allow_byok, allow_mcp, allow_personal_privacy, history_backfill_limit,
		       max_recipients_per_email, daily_send_limit, is_active, sort_order, updated_at
		FROM plans WHERE id = $1
	`, strings.TrimSpace(planID)).Scan(
		&p.ID, &p.Name, &p.Description, &p.MonthlyPriceCents, &p.YearlyPriceCents,
		&p.MonthlyUSDCents, &p.YearlyUSDCents,
		&p.MaxMailAccounts, &p.StorageQuotaBytes, &p.MonthlyBonusCredits, &p.MonthlyFreeClassifications,
		&p.AllowBYOK, &p.AllowMCP, &p.AllowPersonalPrivacy, &p.HistoryBackfillLimit,
		&p.MaxRecipientsPerEmail, &p.DailySendLimit, &p.IsActive, &p.SortOrder, &p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrPlanNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("billing.GetPlan: %w", err)
	}
	s.cachePlanSortOrder(p.ID, p.SortOrder)
	return &p, nil
}

func (s *Service) UpsertPlan(ctx context.Context, p Plan) (*Plan, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.UpsertPlan: database unavailable")
	}
	p.ID = strings.ToLower(strings.TrimSpace(p.ID))
	p.Name = strings.TrimSpace(p.Name)
	if p.ID == "" || p.Name == "" {
		return nil, fmt.Errorf("plan id and name are required")
	}
	if p.ID == "free" && !p.IsActive {
		return nil, fmt.Errorf("%w: base 'free' plan cannot be set inactive", ErrInvalidPlanChange)
	}
	if p.MonthlyPriceCents < 0 || p.YearlyPriceCents < 0 || p.MonthlyUSDCents < 0 || p.YearlyUSDCents < 0 ||
		p.MaxMailAccounts < 1 || p.StorageQuotaBytes < 0 ||
		p.MonthlyBonusCredits < 0 || p.MonthlyFreeClassifications < 0 || p.MaxRecipientsPerEmail < 0 || p.DailySendLimit < 0 {
		return nil, fmt.Errorf("invalid negative plan quota or price")
	}
	applyDefaultPlanUSD(&p)
	err := s.db.QueryRow(ctx, `
		INSERT INTO plans (
			id, name, description, monthly_price_cents, yearly_price_cents,
			monthly_usd_cents, yearly_usd_cents,
			max_mail_accounts, storage_quota_bytes, monthly_bonus_credits, monthly_free_classifications,
			allow_byok, allow_mcp, allow_personal_privacy, history_backfill_limit,
			max_recipients_per_email, daily_send_limit, is_active, sort_order, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,now())
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			description = EXCLUDED.description,
			monthly_price_cents = EXCLUDED.monthly_price_cents,
			yearly_price_cents = EXCLUDED.yearly_price_cents,
			monthly_usd_cents = EXCLUDED.monthly_usd_cents,
			yearly_usd_cents = EXCLUDED.yearly_usd_cents,
			max_mail_accounts = EXCLUDED.max_mail_accounts,
			storage_quota_bytes = EXCLUDED.storage_quota_bytes,
			monthly_bonus_credits = EXCLUDED.monthly_bonus_credits,
			monthly_free_classifications = EXCLUDED.monthly_free_classifications,
			allow_byok = EXCLUDED.allow_byok,
			allow_mcp = EXCLUDED.allow_mcp,
			allow_personal_privacy = EXCLUDED.allow_personal_privacy,
			history_backfill_limit = EXCLUDED.history_backfill_limit,
			max_recipients_per_email = EXCLUDED.max_recipients_per_email,
			daily_send_limit = EXCLUDED.daily_send_limit,
			is_active = EXCLUDED.is_active,
			sort_order = EXCLUDED.sort_order,
			updated_at = now()
		RETURNING updated_at
	`, p.ID, p.Name, p.Description, p.MonthlyPriceCents, p.YearlyPriceCents,
		p.MonthlyUSDCents, p.YearlyUSDCents,
		p.MaxMailAccounts, p.StorageQuotaBytes, p.MonthlyBonusCredits, p.MonthlyFreeClassifications,
		p.AllowBYOK, p.AllowMCP, p.AllowPersonalPrivacy, p.HistoryBackfillLimit,
		p.MaxRecipientsPerEmail, p.DailySendLimit, p.IsActive, p.SortOrder).Scan(&p.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("billing.UpsertPlan: %w", err)
	}
	s.planRankMu.Lock()
	s.planRankCachedAt = time.Time{}
	s.planRankMu.Unlock()
	s.cachePlanSortOrder(p.ID, p.SortOrder)
	return &p, nil
}

// GetEntitlements 返回当前用户的完整商业权益快照（套餐、订阅、双池钱包、有效赠送桶、存储用量与账号计数）。
func (s *Service) GetEntitlements(ctx context.Context, userID uuid.UUID) (*UserEntitlements, error) {
	querySub := func() (UserSubscription, error) {
		var sub UserSubscription
		err := s.db.QueryRow(ctx, `
			SELECT user_id, plan_id, status, current_period_start, current_period_end,
			       paid_amount_cents, COALESCE(NULLIF(paid_currency, ''), 'CNY'),
			       COALESCE(scheduled_plan_id, ''), grace_period_end,
			       COALESCE(stripe_customer_id, ''), COALESCE(stripe_subscription_id, ''),
			       expiry_reminded_stage,
			       monthly_classify_used, monthly_classify_reset_at, updated_at
			FROM user_subscriptions WHERE user_id = $1
		`, userID).Scan(
			&sub.UserID, &sub.PlanID, &sub.Status, &sub.CurrentPeriodStart, &sub.CurrentPeriodEnd,
			&sub.PaidAmountCents, &sub.PaidCurrency,
			&sub.ScheduledPlanID, &sub.GracePeriodEnd,
			&sub.StripeCustomerID, &sub.StripeSubscriptionID,
			&sub.ExpiryRemindedStage,
			&sub.MonthlyClassifyUsed, &sub.MonthlyClassifyResetAt, &sub.UpdatedAt,
		)
		return sub, err
	}

	sub, err := querySub()
	if errors.Is(err, pgx.ErrNoRows) {
		if initErr := s.EnsureUserBilling(ctx, userID); initErr != nil {
			return nil, initErr
		}
		sub, err = querySub()
	}
	if err != nil {
		return nil, fmt.Errorf("billing.GetEntitlements(sub): %w", err)
	}

	// 检查付费套餐是否进入 3 天只读宽限期或已结束宽限期（无续款一律安全降级为 free）
	now := time.Now().UTC()
	inGracePeriod := false
	if sub.PlanID != "free" && sub.CurrentPeriodEnd != nil && now.After(*sub.CurrentPeriodEnd) {
		graceEnd := sub.CurrentPeriodEnd.Add(defaultGracePeriodDays * 24 * time.Hour)
		if sub.GracePeriodEnd != nil {
			graceEnd = *sub.GracePeriodEnd
		}
		if !now.After(graceEnd) {
			inGracePeriod = true
			if sub.GracePeriodEnd == nil || sub.Status != "expired" {
				_, _ = s.db.Exec(ctx, `
					UPDATE user_subscriptions
					SET status = 'expired', grace_period_end = $2, updated_at = now()
					WHERE user_id = $1 AND current_period_end IS NOT NULL AND current_period_end < now()
				`, userID, graceEnd)
				sub.GracePeriodEnd = &graceEnd
				sub.Status = "expired"
			}
		} else {
			prevPlanID := sub.PlanID
			_, _, _ = finalizeExpiredSubTx(ctx, s.db, userID, now, defaultGracePeriodDays*86400)
			_ = s.db.QueryRow(ctx, `
				SELECT plan_id, status, current_period_start, current_period_end,
				       paid_amount_cents, COALESCE(NULLIF(paid_currency, ''), 'CNY'),
				       COALESCE(scheduled_plan_id, ''), grace_period_end, expiry_reminded_stage, updated_at
				FROM user_subscriptions WHERE user_id = $1
			`, userID).Scan(
				&sub.PlanID, &sub.Status, &sub.CurrentPeriodStart, &sub.CurrentPeriodEnd,
				&sub.PaidAmountCents, &sub.PaidCurrency,
				&sub.ScheduledPlanID, &sub.GracePeriodEnd, &sub.ExpiryRemindedStage, &sub.UpdatedAt,
			)
			if sub.PlanID != prevPlanID {
				if downgradedPlan, pErr := s.GetPlan(ctx, sub.PlanID); pErr == nil && downgradedPlan != nil {
					s.notifyPlanChanged(ctx, userID, downgradedPlan)
				}
			}
		}
	}

	// 检查月度免费分类计数周期重置
	if now.After(sub.MonthlyClassifyResetAt) {
		nextReset := now.Add(30 * 24 * time.Hour)
		_, _ = s.db.Exec(ctx, `
			UPDATE user_subscriptions
			SET monthly_classify_used = 0, monthly_classify_reset_at = $2, updated_at = now()
			WHERE user_id = $1
		`, userID, nextReset)
		sub.MonthlyClassifyUsed = 0
		sub.MonthlyClassifyResetAt = nextReset
	}

	plan, err := s.GetPlan(ctx, sub.PlanID)
	if err != nil {
		plan, err = s.GetPlan(ctx, "free")
		if err != nil {
			fb := DefaultFreePlan()
			plan = &fb
		}
	}

	// 读取有效未过期赠送桶并汇总准确 bonus_credits
	buckets := make([]CreditBucket, 0)
	var activeBonus int64
	bRows, err := s.db.Query(ctx, `
		SELECT id, user_id, remaining_credits, expires_at, source, created_at
		FROM credit_buckets
		WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > now()
		ORDER BY expires_at ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("billing.GetEntitlements(buckets): %w", err)
	}
	for bRows.Next() {
		var b CreditBucket
		if err := bRows.Scan(&b.ID, &b.UserID, &b.RemainingCredits, &b.ExpiresAt, &b.Source, &b.CreatedAt); err != nil {
			bRows.Close()
			return nil, err
		}
		activeBonus += b.RemainingCredits
		buckets = append(buckets, b)
	}
	bRows.Close()

	var wallet CreditWallet
	err = s.db.QueryRow(ctx, `
		SELECT user_id, paid_credits, bonus_credits, updated_at
		FROM credit_wallets WHERE user_id = $1
	`, userID).Scan(&wallet.UserID, &wallet.PaidCredits, &wallet.BonusCredits, &wallet.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		if initErr := s.EnsureUserBilling(ctx, userID); initErr != nil {
			return nil, initErr
		}
		err = s.db.QueryRow(ctx, `
			SELECT user_id, paid_credits, bonus_credits, updated_at
			FROM credit_wallets WHERE user_id = $1
		`, userID).Scan(&wallet.UserID, &wallet.PaidCredits, &wallet.BonusCredits, &wallet.UpdatedAt)
	}
	if err != nil {
		return nil, fmt.Errorf("billing.GetEntitlements(wallet): %w", err)
	}
	// Compute authoritative bonus_credits from live credit_buckets without issuing an unlocked UPDATE
	// that could race with concurrent grantCreditsTx/deductCreditsTx transactions.
	wallet.BonusCredits = activeBonus
	wallet.TotalCredits = wallet.PaidCredits + wallet.BonusCredits

	var storageUsed int64
	_ = s.db.QueryRow(ctx, `SELECT COALESCE(storage_used_bytes, 0) FROM users WHERE id = $1`, userID).Scan(&storageUsed)

	var accountsCount int
	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM mail_accounts WHERE user_id = $1`, userID).Scan(&accountsCount)
	var pendingManaged int
	if err := s.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM managed_mailboxes
		WHERE user_id = $1 AND mail_account_id IS NULL AND status IN ('provisioning', 'failed')
	`, userID).Scan(&pendingManaged); err == nil {
		accountsCount += pendingManaged
	}

	return &UserEntitlements{
		DeploymentMode:         s.DeploymentMode(),
		BillingEnabled:         s.IsEnabled(),
		InGracePeriod:          inGracePeriod,
		Plan:                   *plan,
		Subscription:           sub,
		Wallet:                 wallet,
		Buckets:                buckets,
		StorageUsedBytes:       storageUsed,
		StorageQuotaBytes:      plan.StorageQuotaBytes,
		OnDemandThresholdBytes: s.OnDemandThresholdBytes(),
		ConnectedAccountsCount: accountsCount,
	}, nil
}

// GetAccountQuotaLimit returns grace-period status and effective max mail accounts outside any caller DB transaction.
func (s *Service) GetAccountQuotaLimit(ctx context.Context, userID uuid.UUID) (inGrace bool, maxAccounts int, err error) {
	if !s.IsEnabled() || s.db == nil {
		return false, 0, nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return false, 0, err
	}
	return ent.InGracePeriod, ent.Plan.MaxMailAccounts, nil
}

// CheckAccountQuota 在开启商业计费时校验邮箱连接数上限（宽限期只读禁止新增）。
func (s *Service) CheckAccountQuota(ctx context.Context, userID uuid.UUID) error {
	if !s.IsEnabled() || s.db == nil {
		return nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return err
	}
	if ent.InGracePeriod {
		return ErrGracePeriodReadOnly
	}
	if ent.Plan.MaxMailAccounts > 0 && ent.ConnectedAccountsCount >= ent.Plan.MaxMailAccounts {
		return ErrAccountQuotaExceeded
	}
	return nil
}

// CheckStorageQuota 在开启商业计费时校验只读宽限期与即将写入的字节数是否超出用户存储配额。
func (s *Service) CheckStorageQuota(ctx context.Context, userID uuid.UUID, addBytes int64) error {
	if !s.IsEnabled() || s.db == nil || addBytes <= 0 {
		return nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return err
	}
	if ent.InGracePeriod {
		return ErrGracePeriodReadOnly
	}
	if ent.Plan.StorageQuotaBytes > 0 && ent.StorageUsedBytes+addBytes > ent.Plan.StorageQuotaBytes {
		return ErrStorageQuotaExceeded
	}
	return nil
}

// CheckMCPAllowed 在开启商业计费时校验当前套餐是否允许使用 MCP 能力与 API Token。
func (s *Service) CheckMCPAllowed(ctx context.Context, userID uuid.UUID) error {
	if !s.IsEnabled() || s.db == nil {
		return nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return err
	}
	if ent.InGracePeriod {
		return ErrGracePeriodReadOnly
	}
	if !ent.Plan.AllowMCP {
		return ErrMCPNotAllowed
	}
	return nil
}

// CheckPersonalPrivacyAllowed 在开启商业计费时校验当前套餐是否允许保存个人隐私过滤配置。
func (s *Service) CheckPersonalPrivacyAllowed(ctx context.Context, userID uuid.UUID) error {
	if !s.IsEnabled() || s.db == nil {
		return nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return err
	}
	if !ent.Plan.AllowPersonalPrivacy {
		return ErrPersonalPrivacyNotAllowed
	}
	return nil
}

func dailySendRedisKey(userID uuid.UUID, now time.Time) string {
	return fmt.Sprintf("quota:send:daily:%s:%s", userID.String(), now.UTC().Format("2006-01-02"))
}

// CheckSendAllowed 在开启商业计费时统一校验：
// 1) 订阅未处于只读宽限期（InGracePeriod）；
// 2) 单封邮件收件人总数不超过套餐 MaxRecipientsPerEmail；
// 3) 当日累计已发/排队邮件数不超过套餐 DailySendLimit（综合 Redis 当日计数与 messages 表统计）。
func (s *Service) CheckSendAllowed(ctx context.Context, userID uuid.UUID, recipientCount int) error {
	if !s.IsEnabled() || s.db == nil || userID == uuid.Nil {
		return nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return err
	}
	if ent.InGracePeriod {
		return ErrGracePeriodReadOnly
	}
	if recipientCount > 0 && ent.Plan.MaxRecipientsPerEmail > 0 && recipientCount > ent.Plan.MaxRecipientsPerEmail {
		return ErrRecipientLimitExceeded
	}
	if ent.Plan.DailySendLimit > 0 {
		now := time.Now().UTC()
		dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

		var dbCount int
		_ = s.db.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM messages
			WHERE user_id = $1
			  AND send_status IN ('sent', 'queued', 'sending')
			  AND COALESCE(sent_at, received_at) >= $2
		`, userID, dayStart).Scan(&dbCount)

		var redisCount int
		if s.rdb != nil {
			if raw, rerr := s.rdb.Get(ctx, dailySendRedisKey(userID, now)).Result(); rerr == nil {
				if n, cerr := strconv.Atoi(strings.TrimSpace(raw)); cerr == nil && n > 0 {
					redisCount = n
				}
			}
		}
		sentToday := dbCount
		if redisCount > sentToday {
			sentToday = redisCount
		}
		if sentToday >= ent.Plan.DailySendLimit {
			return ErrDailySendLimitExceeded
		}
	}
	return nil
}

// RecordEmailSent 在邮件成功发出或进入发送队列后原子累加当日 Redis 发信计数（防删信洗白当日配额）。
func (s *Service) RecordEmailSent(ctx context.Context, userID uuid.UUID) error {
	if s == nil || s.rdb == nil || userID == uuid.Nil {
		return nil
	}
	key := dailySendRedisKey(userID, time.Now().UTC())
	return incrDailySendCounterLua.Run(ctx, s.rdb, []string{key}, 172800).Err()
}

// CheckRecipientLimit 兼容旧单收件人校验调用，委托 CheckSendAllowed 校验宽限期、单封收件人数与日发信配额。
func (s *Service) CheckRecipientLimit(ctx context.Context, userID uuid.UUID, recipientCount int) error {
	if !s.IsEnabled() || s.db == nil || userID == uuid.Nil {
		return nil
	}
	return s.CheckSendAllowed(ctx, userID, recipientCount)
}

// CheckBackfillAllowed 在开启商业计费时校验账号已同步邮件数量是否达到套餐历史回溯上限。
func (s *Service) CheckBackfillAllowed(ctx context.Context, userID uuid.UUID, accountID uuid.UUID) error {
	if !s.IsEnabled() || s.db == nil {
		return nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return err
	}
	if ent.InGracePeriod {
		return ErrGracePeriodReadOnly
	}
	if !IsBackfillWithinLimit(ent.Plan.HistoryBackfillLimit, 0) {
		return ErrBackfillQuotaExceeded
	}
	if ent.Plan.HistoryBackfillLimit <= 0 {
		return nil
	}
	var count int
	if accountID != uuid.Nil {
		if err := s.db.QueryRow(ctx, `
			SELECT COUNT(*) FROM messages WHERE user_id = $1 AND account_id = $2
		`, userID, accountID).Scan(&count); err != nil {
			return fmt.Errorf("billing.CheckBackfillAllowed(account): %w", err)
		}
	} else {
		if err := s.db.QueryRow(ctx, `
			SELECT COUNT(*) FROM messages WHERE user_id = $1
		`, userID).Scan(&count); err != nil {
			return fmt.Errorf("billing.CheckBackfillAllowed(user): %w", err)
		}
	}
	if !IsBackfillWithinLimit(ent.Plan.HistoryBackfillLimit, count) {
		return ErrBackfillQuotaExceeded
	}
	return nil
}

// GetCreditWallet 轻量查询用户双池钱包当前可用余额（不触发完整权益快照）。
func (s *Service) GetCreditWallet(ctx context.Context, userID uuid.UUID) (*CreditWallet, error) {
	if s.db == nil || userID == uuid.Nil {
		return &CreditWallet{UserID: userID}, nil
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return nil, err
	}
	var w CreditWallet
	if err := s.db.QueryRow(ctx, `
		SELECT user_id, paid_credits, updated_at
		FROM credit_wallets WHERE user_id = $1
	`, userID).Scan(&w.UserID, &w.PaidCredits, &w.UpdatedAt); err != nil {
		return nil, fmt.Errorf("billing.GetCreditWallet: %w", err)
	}
	if err := s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(remaining_credits), 0)
		FROM credit_buckets
		WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > now()
	`, userID).Scan(&w.BonusCredits); err != nil {
		return nil, fmt.Errorf("billing.GetCreditWallet(buckets): %w", err)
	}
	w.TotalCredits = w.PaidCredits + w.BonusCredits
	return &w, nil
}

// EstimateAICredits 根据模型定价估算已累计 Token 对应的点数消耗（供多步 Agent 循环实时复核余额）。
func (s *Service) EstimateAICredits(ctx context.Context, modelID string, promptTokens, completionTokens int64) int64 {
	if promptTokens <= 0 && completionTokens <= 0 {
		return 0
	}
	pricing := s.ResolveModelPricing(ctx, modelID)
	return CalculateTokenCredits(promptTokens, completionTokens, pricing)
}

// CheckAICreditsAvailable 在多轮 Agent 调用等场景下复核用户剩余点数是否仍满足累计估算门槛（不额外占用并发槽位）。
func (s *Service) CheckAICreditsAvailable(ctx context.Context, userID uuid.UUID, modelID string, minCredits int64) (int64, error) {
	if !s.IsEnabled() || s.db == nil || userID == uuid.Nil {
		return 0, nil
	}
	w, err := s.GetCreditWallet(ctx, userID)
	if err != nil {
		return 0, err
	}
	pricing := s.ResolveModelPricing(ctx, modelID)
	threshold := minCredits
	if pricing.MinChargeCredits > threshold {
		threshold = pricing.MinChargeCredits
	}
	if threshold < 1 {
		threshold = 1
	}
	if w.TotalCredits < threshold {
		return w.TotalCredits, ErrInsufficientCredits
	}
	return w.TotalCredits, nil
}

// IsBackfillWithinLimit 判断当前已同步邮件数是否仍允许继续回溯（limit <= 0 视为不限制）。
func IsBackfillWithinLimit(limit, currentCount int) bool {
	if limit <= 0 {
		return true
	}
	return currentCount < limit
}

// AcquireAISlot 使用带唯一 token 的原子 Lua 脚本为单个用户申请并发 AI 槽位（最多同时 2 路），
// 彻底杜绝非原子 INCR + EXPIRE 竞态与超时误释放他人槽位。
func (s *Service) AcquireAISlot(ctx context.Context, userID uuid.UUID) (func(), error) {
	if userID == uuid.Nil {
		return func() {}, nil
	}
	token := uuid.NewString()

	if s.rdb != nil {
		key := "lock:ai:slot:" + userID.String()
		nowMs := time.Now().UnixMilli()
		ttlMs := aiSlotTTL.Milliseconds()
		expMs := nowMs + ttlMs
		res, err := acquireAISlotLua.Run(ctx, s.rdb, []string{key}, nowMs, expMs, maxConcurrentAIRequestsPerUser, token, ttlMs).Int64()
		if err == nil {
			if res == 0 {
				return nil, ErrConcurrencyLimited
			}
			var once sync.Once
			return func() {
				once.Do(func() {
					rctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					_ = releaseAISlotLua.Run(rctx, s.rdb, []string{key}, token).Err()
				})
			}, nil
		}
	}

	// 无 Redis 时的进程内按唯一 token 回退（主要用于单测）
	s.memSlotMu.Lock()
	if s.memSlotTokens == nil {
		s.memSlotTokens = make(map[uuid.UUID]map[string]struct{})
	}
	userSlots := s.memSlotTokens[userID]
	if userSlots == nil {
		userSlots = make(map[string]struct{})
		s.memSlotTokens[userID] = userSlots
	}
	if len(userSlots) >= maxConcurrentAIRequestsPerUser {
		s.memSlotMu.Unlock()
		return nil, ErrConcurrencyLimited
	}
	userSlots[token] = struct{}{}
	s.memSlotMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.memSlotMu.Lock()
			if set := s.memSlotTokens[userID]; set != nil {
				delete(set, token)
				if len(set) == 0 {
					delete(s.memSlotTokens, userID)
				}
			}
			s.memSlotMu.Unlock()
		})
	}, nil
}

const defaultMinAIReserveCredits int64 = 5

func minAIReserveCredits(pricing AIModelPricing) int64 {
	est := CalculateTokenCredits(2000, 500, pricing)
	req := pricing.MinChargeCredits
	if req < defaultMinAIReserveCredits {
		req = defaultMinAIReserveCredits
	}
	if est > req {
		req = est
	}
	return req
}

// ComputeAISettlementDelta 计算预扣点数与实际消耗之间的「多退少补」差额。
func ComputeAISettlementDelta(reservedCredits, actualCredits int64) (refundCredits int64, extraChargeCredits int64) {
	if reservedCredits < 0 {
		reservedCredits = 0
	}
	if actualCredits < 0 {
		actualCredits = 0
	}
	if actualCredits < reservedCredits {
		return reservedCredits - actualCredits, 0
	}
	if actualCredits > reservedCredits {
		return 0, actualCredits - reservedCredits
	}
	return 0, 0
}

func (s *Service) acquireAICreditHold(ctx context.Context, userID uuid.UUID, availableCredits, holdAmount int64) (func(), error) {
	rel, _, err := s.acquireAICreditHoldWithUpdater(ctx, userID, availableCredits, holdAmount)
	return rel, err
}

func (s *Service) acquireAICreditHoldWithUpdater(
	ctx context.Context,
	userID uuid.UUID,
	availableCredits, holdAmount int64,
) (func(), func(ctx context.Context, avail, newHold int64) error, error) {
	if holdAmount <= 0 || userID == uuid.Nil {
		return func() {}, func(context.Context, int64, int64) error { return nil }, nil
	}
	token := uuid.NewString()
	member := fmt.Sprintf("%s:%d", token, holdAmount)

	if s.rdb != nil {
		key := "lock:ai:hold:" + userID.String()
		nowMs := time.Now().UnixMilli()
		ttlMs := aiSlotTTL.Milliseconds()
		expMs := nowMs + ttlMs
		res, err := acquireAICreditHoldLua.Run(ctx, s.rdb, []string{key}, nowMs, expMs, holdAmount, availableCredits, member, ttlMs).Int64()
		if err == nil {
			if res == 0 {
				return nil, nil, ErrInsufficientCredits
			}
			var released sync.Once
			var isReleased bool
			var mu sync.Mutex
			releaseFn := func() {
				released.Do(func() {
					mu.Lock()
					isReleased = true
					mu.Unlock()
					rctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					_ = releaseAICreditHoldLua.Run(rctx, s.rdb, []string{key}, token).Err()
				})
			}
			updateFn := func(uctx context.Context, avail, newHold int64) error {
				if newHold <= 0 {
					return nil
				}
				mu.Lock()
				done := isReleased
				mu.Unlock()
				if done {
					return nil
				}
				uNowMs := time.Now().UnixMilli()
				uExpMs := uNowMs + ttlMs
				ures, uerr := updateAICreditHoldLua.Run(uctx, s.rdb, []string{key}, uNowMs, uExpMs, newHold, avail, token, ttlMs).Int64()
				if uerr == nil && ures == 0 {
					return ErrInsufficientCredits
				}
				return uerr
			}
			return releaseFn, updateFn, nil
		}
	}

	s.memHoldMu.Lock()
	if s.memHoldTokens == nil {
		s.memHoldTokens = make(map[uuid.UUID]map[string]int64)
	}
	userHolds := s.memHoldTokens[userID]
	if userHolds == nil {
		userHolds = make(map[string]int64)
		s.memHoldTokens[userID] = userHolds
	}
	var currentHeld int64
	for _, v := range userHolds {
		currentHeld += v
	}
	if currentHeld+holdAmount > availableCredits {
		s.memHoldMu.Unlock()
		return nil, nil, ErrInsufficientCredits
	}
	userHolds[token] = holdAmount
	s.memHoldMu.Unlock()

	var once sync.Once
	releaseFn := func() {
		once.Do(func() {
			s.memHoldMu.Lock()
			if holds := s.memHoldTokens[userID]; holds != nil {
				delete(holds, token)
				if len(holds) == 0 {
					delete(s.memHoldTokens, userID)
				}
			}
			s.memHoldMu.Unlock()
		})
	}
	updateFn := func(_ context.Context, avail, newHold int64) error {
		if newHold <= 0 {
			return nil
		}
		s.memHoldMu.Lock()
		defer s.memHoldMu.Unlock()
		holds := s.memHoldTokens[userID]
		if holds == nil {
			return nil
		}
		oldVal, exists := holds[token]
		if !exists {
			return nil
		}
		var otherHeld int64
		for k, v := range holds {
			if k != token {
				otherHeld += v
			}
		}
		eff := newHold
		if oldVal > eff {
			eff = oldVal
		}
		if otherHeld+eff > avail {
			return ErrInsufficientCredits
		}
		holds[token] = eff
		return nil
	}
	return releaseFn, updateFn, nil
}

func (s *Service) siteDefaultModels(ctx context.Context) (chatModel, classifyModel, embeddingModel string) {
	if s != nil && s.cfg != nil {
		chatModel = strings.TrimSpace(s.cfg.AIChatModel)
		classifyModel = strings.TrimSpace(s.cfg.AIClassifyModel)
		embeddingModel = strings.TrimSpace(s.cfg.AIEmbeddingModel)
	}
	if s != nil && s.settings != nil {
		if aiCfg, err := s.settings.GetAIConfig(ctx); err == nil && aiCfg != nil {
			if v := strings.TrimSpace(aiCfg.ChatModel); v != "" {
				chatModel = v
			}
			if v := strings.TrimSpace(aiCfg.ClassifyModel); v != "" {
				classifyModel = v
			}
			if v := strings.TrimSpace(aiCfg.EmbeddingModel); v != "" {
				embeddingModel = v
			}
		}
	}
	return chatModel, classifyModel, embeddingModel
}

func (s *Service) isSiteDefaultModel(ctx context.Context, feature, modelID string) bool {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return false
	}
	defChat, defClassify, defEmb := s.siteDefaultModels(ctx)
	switch feature {
	case "classify":
		if (defClassify != "" && modelID == defClassify) || (defChat != "" && modelID == defChat) {
			return true
		}
		if s != nil && s.settings != nil {
			if aiCfg, err := s.settings.GetAIConfig(ctx); err == nil && aiCfg != nil && aiCfg.JevEnabled && aiCfg.HasJevAPIKey {
				if v := strings.TrimSpace(aiCfg.JevModel); v != "" && modelID == v {
					return true
				}
			}
		}
		return false
	case "embedding":
		return defEmb != "" && modelID == defEmb
	default:
		return defChat != "" && modelID == defChat
	}
}

// ValidateSiteModelForPlan 强制校验站点托管模型准入与套餐等级门槛：
// 1) 非默认模型必须在 ai_model_pricing 中显式存在（非 '*' 通配行）且 enabled == TRUE，严禁未录入昂贵模型回退 '*' 白嫖；
// 2) 站点管理员配置的默认模型允许命中其显式定价行或 '*' 保底行（需 enabled == TRUE）；
// 3) 校验用户当前套餐等级 >= pricing.MinPlanID，不满足返回 ErrPlanUpgradeRequired。
func (s *Service) ValidateSiteModelForPlan(ctx context.Context, userPlanID, feature, modelID string) (AIModelPricing, error) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return AIModelPricing{}, fmt.Errorf("%w: empty model id", ErrModelNotAllowed)
	}
	if feature == "user_config" && modelID == "*" {
		return AIModelPricing{}, fmt.Errorf("%w: wildcard '*' is not a selectable model", ErrModelNotAllowed)
	}

	userRank := s.ResolvePlanRank(ctx, userPlanID)
	if s.db == nil {
		fb := s.ResolveModelPricing(ctx, modelID)
		if userRank < s.ResolvePlanRank(ctx, fb.MinPlanID) {
			return AIModelPricing{}, fmt.Errorf("%w: model %s requires plan %s", ErrPlanUpgradeRequired, modelID, fb.MinPlanID)
		}
		return fb, nil
	}

	if modelID != "*" {
		var exact AIModelPricing
		err := s.db.QueryRow(ctx, `
			SELECT model_id, display_name, enabled, min_plan_id, input_credits_per_1m, output_credits_per_1m,
			       min_charge_credits, classify_fixed_credits, is_default_chat, is_default_classify, updated_at
			FROM ai_model_pricing
			WHERE model_id = $1
		`, modelID).Scan(
			&exact.ModelID, &exact.DisplayName, &exact.Enabled, &exact.MinPlanID,
			&exact.InputCreditsPer1M, &exact.OutputCreditsPer1M,
			&exact.MinChargeCredits, &exact.ClassifyFixedCredits,
			&exact.IsDefaultChat, &exact.IsDefaultClassify, &exact.UpdatedAt,
		)
		if err == nil {
			if !exact.Enabled {
				return AIModelPricing{}, fmt.Errorf("%w: model %s is disabled", ErrModelNotAllowed, modelID)
			}
			if userRank < s.ResolvePlanRank(ctx, exact.MinPlanID) {
				return AIModelPricing{}, fmt.Errorf("%w: model %s requires plan %s", ErrPlanUpgradeRequired, exact.ModelID, exact.MinPlanID)
			}
			return exact, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return AIModelPricing{}, err
		}
		// 库内未显式录入该模型：仅当它是站点管理员配置的默认模型时才允许命中 '*' 保底定价
		if !s.isSiteDefaultModel(ctx, feature, modelID) {
			return AIModelPricing{}, fmt.Errorf("%w: model %q is not registered in site model pricing", ErrModelNotAllowed, modelID)
		}
	}

	wildcard := AIModelPricing{
		ModelID:              "*",
		DisplayName:          "Default",
		Enabled:              true,
		MinPlanID:            "free",
		InputCreditsPer1M:    150,
		OutputCreditsPer1M:   600,
		MinChargeCredits:     1,
		ClassifyFixedCredits: 1,
	}
	var dbWild AIModelPricing
	wErr := s.db.QueryRow(ctx, `
		SELECT model_id, display_name, enabled, min_plan_id, input_credits_per_1m, output_credits_per_1m,
		       min_charge_credits, classify_fixed_credits, is_default_chat, is_default_classify, updated_at
		FROM ai_model_pricing
		WHERE model_id = '*'
	`).Scan(
		&dbWild.ModelID, &dbWild.DisplayName, &dbWild.Enabled, &dbWild.MinPlanID,
		&dbWild.InputCreditsPer1M, &dbWild.OutputCreditsPer1M,
		&dbWild.MinChargeCredits, &dbWild.ClassifyFixedCredits,
		&dbWild.IsDefaultChat, &dbWild.IsDefaultClassify, &dbWild.UpdatedAt,
	)
	if wErr == nil {
		if !dbWild.Enabled {
			return AIModelPricing{}, fmt.Errorf("%w: default site AI model is disabled", ErrModelNotAllowed)
		}
		wildcard = dbWild
	}
	if userRank < s.ResolvePlanRank(ctx, wildcard.MinPlanID) {
		return AIModelPricing{}, fmt.Errorf("%w: model %s requires plan %s", ErrPlanUpgradeRequired, modelID, wildcard.MinPlanID)
	}
	return wildcard, nil
}

// ValidateUserSiteModel 供外部（如 ai.resolveAIRoute）校验某用户是否有权调用指定的站点模型。
func (s *Service) ValidateUserSiteModel(ctx context.Context, userID uuid.UUID, feature, modelID string) (AIModelPricing, error) {
	if !s.IsEnabled() || s.db == nil || userID == uuid.Nil {
		return s.ResolveModelPricing(ctx, modelID), nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return AIModelPricing{}, err
	}
	if ent.InGracePeriod {
		return AIModelPricing{}, ErrGracePeriodReadOnly
	}
	return s.ValidateSiteModelForPlan(ctx, ent.Plan.ID, feature, modelID)
}

// CheckAndReserveEmbeddingSearch 为语义检索（HybridSearch 站点 Embedding Key）校验宽限期并冻结 1 点额度，
// 不额外占用 AI 对话并发槽位以避免 StreamChat 内调 search_emails 工具时自锁。
func (s *Service) CheckAndReserveEmbeddingSearch(ctx context.Context, userID uuid.UUID) (func(), error) {
	if !s.IsEnabled() || s.db == nil || userID == uuid.Nil {
		return func() {}, nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return nil, err
	}
	if ent.InGracePeriod {
		return nil, ErrGracePeriodReadOnly
	}
	const holdAmount int64 = 1
	if ent.Wallet.TotalCredits < holdAmount {
		if s.opsSvc != nil {
			s.opsSvc.RecordAIRequest("site", "embedding", "insufficient_credits")
		}
		return nil, ErrInsufficientCredits
	}
	releaseHold, herr := s.acquireAICreditHold(ctx, userID, ent.Wallet.TotalCredits, holdAmount)
	if herr != nil {
		if s.opsSvc != nil {
			s.opsSvc.RecordAIRequest("site", "embedding", "insufficient_credits")
		}
		return nil, herr
	}
	return releaseHold, nil
}

// CheckAndReserveAI 站点托管 AI 前置门禁：检查站点模型白名单、套餐等级权限、防套利最低点数门槛/免费分类额度，原子锁定并发槽位与预占额度。
func (s *Service) CheckAndReserveAI(ctx context.Context, userID uuid.UUID, feature, modelID string) (func(), error) {
	rel, _, err := s.CheckAndReserveAIWithHold(ctx, userID, feature, modelID)
	return rel, err
}

// CheckAndReserveAIWithHold 与 CheckAndReserveAI 等价，额外返回支持多轮 Agent 循环按累计估算动态扩容 Redis 冻结额度的回调。
func (s *Service) CheckAndReserveAIWithHold(
	ctx context.Context,
	userID uuid.UUID,
	feature, modelID string,
) (func(), func(ctx context.Context, minCredits int64) error, error) {
	noopExpand := func(context.Context, int64) error { return nil }
	if !s.IsEnabled() || s.db == nil || userID == uuid.Nil {
		return func() {}, noopExpand, nil
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	if ent.InGracePeriod {
		return nil, nil, ErrGracePeriodReadOnly
	}

	// 若用户当前启用个人 BYOK 且套餐允许（非站点 Embedding 调用），免除站点模型目录校验与点数预扣门槛，仅保留并发槽位保护
	if feature != "embedding" && ent.Plan.AllowBYOK {
		var aiMode string
		if qerr := s.db.QueryRow(ctx, `SELECT mode FROM user_ai_configs WHERE user_id = $1`, userID).Scan(&aiMode); qerr == nil && aiMode == "byok" {
			slotRel, serr := s.AcquireAISlot(ctx, userID)
			if serr != nil {
				return nil, nil, serr
			}
			return slotRel, noopExpand, nil
		}
	}

	pricing, err := s.ValidateSiteModelForPlan(ctx, ent.Plan.ID, feature, modelID)
	if err != nil {
		return nil, nil, err
	}

	var holdAmount int64
	switch feature {
	case "classify":
		hasFree := ent.Plan.MonthlyFreeClassifications > 0 && ent.Subscription.MonthlyClassifyUsed < ent.Plan.MonthlyFreeClassifications
		if !hasFree {
			holdAmount = pricing.ClassifyFixedCredits
			if holdAmount < 1 {
				holdAmount = 1
			}
		}
	case "embedding":
		holdAmount = 1
	default:
		holdAmount = minAIReserveCredits(pricing)
	}

	releaseHold := func() {}
	updateHold := func(context.Context, int64, int64) error { return nil }
	if holdAmount > 0 {
		if ent.Wallet.TotalCredits < holdAmount {
			if s.opsSvc != nil {
				s.opsSvc.RecordAIRequest("site", feature, "insufficient_credits")
			}
			return nil, nil, ErrInsufficientCredits
		}
		var herr error
		releaseHold, updateHold, herr = s.acquireAICreditHoldWithUpdater(ctx, userID, ent.Wallet.TotalCredits, holdAmount)
		if herr != nil {
			if s.opsSvc != nil {
				s.opsSvc.RecordAIRequest("site", feature, "insufficient_credits")
			}
			return nil, nil, herr
		}
	}

	releaseSlot, err := s.AcquireAISlot(ctx, userID)
	if err != nil {
		releaseHold()
		return nil, nil, err
	}

	expandFn := func(ectx context.Context, minCredits int64) error {
		w, werr := s.GetCreditWallet(ectx, userID)
		if werr != nil {
			return werr
		}
		threshold := minCredits
		if pricing.MinChargeCredits > threshold {
			threshold = pricing.MinChargeCredits
		}
		if threshold < 1 {
			threshold = 1
		}
		if w.TotalCredits < threshold {
			return ErrInsufficientCredits
		}
		return updateHold(ectx, w.TotalCredits, threshold)
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			releaseSlot()
			releaseHold()
		})
	}, expandFn, nil
}

// ReserveAIUsage 在账本中按估计基线预先冻结扣点并占用并发槽位，配合 FinalizeAIUsage 实现严格「多退少补」。
func (s *Service) ReserveAIUsage(
	ctx context.Context,
	userID uuid.UUID,
	requestID, feature, modelID string,
	estimatedCredits int64,
) (int64, func(), error) {
	if !s.IsEnabled() || s.db == nil || userID == uuid.Nil {
		return 0, func() {}, nil
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return 0, nil, err
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return 0, nil, err
	}
	if ent.InGracePeriod {
		return 0, nil, ErrGracePeriodReadOnly
	}
	pricing, err := s.ValidateSiteModelForPlan(ctx, ent.Plan.ID, feature, modelID)
	if err != nil {
		return 0, nil, err
	}

	reserve := minAIReserveCredits(pricing)
	if estimatedCredits > reserve {
		reserve = estimatedCredits
	}
	if requestID == "" {
		requestID = uuid.NewString()
	}

	releaseSlot, err := s.AcquireAISlot(ctx, userID)
	if err != nil {
		return 0, nil, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		releaseSlot()
		return 0, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	reserved, derr := s.deductCreditsTx(ctx, tx, userID, reserve, "ai_reserve", requestID, "ai_reserve:"+requestID, map[string]any{
		"feature": feature,
		"model":   modelID,
	}, true)
	if derr != nil {
		releaseSlot()
		return 0, nil, derr
	}
	if err := tx.Commit(ctx); err != nil {
		releaseSlot()
		return 0, nil, err
	}
	return reserved, releaseSlot, nil
}

type bucketDeductionRecord struct {
	BucketID  uuid.UUID `json:"bucket_id"`
	Amount    int64     `json:"amount"`
	ExpiresAt time.Time `json:"expires_at"`
}

// FinalizeAIUsage 根据真实 Token 消耗结算预扣点数，严格执行多退少补；
// 多退差额优先退回扣减过的永久 paid 池，剩余原路退回原有效期的 bonus 桶，彻底消除赠送点变永久点的洗白漏洞。
func (s *Service) FinalizeAIUsage(
	ctx context.Context,
	userID uuid.UUID,
	requestID, feature, modelID string,
	reservedCredits, promptTokens, completionTokens int64,
) (int64, error) {
	if !s.IsEnabled() || s.db == nil || userID == uuid.Nil {
		return 0, nil
	}
	if requestID == "" {
		requestID = uuid.NewString()
	}

	var actual int64
	if promptTokens > 0 || completionTokens > 0 {
		pricing := s.ResolveModelPricing(ctx, modelID)
		switch feature {
		case "classify":
			actual = pricing.ClassifyFixedCredits
			if actual <= 0 {
				actual = 1
			}
		case "embedding":
			actual = 1
		default:
			actual = CalculateTokenCredits(promptTokens, completionTokens, pricing)
		}
	}

	refund, extra := ComputeAISettlementDelta(reservedCredits, actual)
	if refund == 0 && extra == 0 {
		if s.opsSvc != nil && actual > 0 {
			s.opsSvc.RecordAIRequest("site", feature, "ok")
			s.opsSvc.RecordAICreditsCharged(feature, actual)
		}
		return actual, nil
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	idempKey := "ai_finalize:" + requestID
	meta := map[string]any{
		"feature":           feature,
		"model":             modelID,
		"reserved_credits":  reservedCredits,
		"actual_credits":    actual,
		"prompt_tokens":     promptTokens,
		"completion_tokens": completionTokens,
	}

	if refund > 0 {
		if err := s.refundReservedCreditsTx(ctx, tx, userID, requestID, refund, idempKey, meta); err != nil {
			return 0, err
		}
	} else if extra > 0 {
		if _, err := s.deductCreditsTx(ctx, tx, userID, extra, "ai_"+feature, requestID, idempKey, meta, false); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	if s.opsSvc != nil && actual > 0 {
		s.opsSvc.RecordAIRequest("site", feature, "ok")
		s.opsSvc.RecordAICreditsCharged(feature, actual)
	}
	s.emitBillingUpdated(ctx, userID)
	return actual, nil
}

func (s *Service) refundReservedCreditsTx(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	requestID string,
	refund int64,
	idempKey string,
	meta map[string]any,
) error {
	if refund <= 0 {
		return nil
	}
	var existing int64
	if err := tx.QueryRow(ctx, `SELECT balance_after FROM credit_ledger WHERE idempotency_key = $1`, idempKey).Scan(&existing); err == nil {
		return nil // 幂等重放直接跳过
	}

	var paid int64
	if err := tx.QueryRow(ctx, `SELECT paid_credits FROM credit_wallets WHERE user_id = $1 FOR UPDATE`, userID).Scan(&paid); err != nil {
		return fmt.Errorf("billing.refundReservedCreditsTx: lock wallet: %w", err)
	}

	var reservePool string
	var reserveMetaRaw []byte
	var reserveInfo struct {
		DeductedPaid     int64                   `json:"deducted_paid"`
		DeductedBonus    int64                   `json:"deducted_bonus"`
		BucketDeductions []bucketDeductionRecord `json:"bucket_deductions"`
	}
	rErr := tx.QueryRow(ctx, `
		SELECT pool, meta_json
		FROM credit_ledger
		WHERE user_id = $1 AND idempotency_key = $2
	`, userID, "ai_reserve:"+requestID).Scan(&reservePool, &reserveMetaRaw)
	if rErr == nil && len(reserveMetaRaw) > 0 {
		_ = json.Unmarshal(reserveMetaRaw, &reserveInfo)
	}
	if reserveInfo.DeductedPaid == 0 && reserveInfo.DeductedBonus == 0 {
		if reservePool == "bonus" {
			reserveInfo.DeductedBonus = refund
		} else {
			reserveInfo.DeductedPaid = refund
		}
	}

	// 优先退回被预扣占用的永久 paid 池，其余全部原路退回原有效期的 bonus 桶（绝不将 bonus 洗白为 paid）
	refundPaid := refund
	if refundPaid > reserveInfo.DeductedPaid {
		refundPaid = reserveInfo.DeductedPaid
	}
	if refundPaid < 0 {
		refundPaid = 0
	}
	refundBonus := refund - refundPaid

	if refundBonus > 0 {
		leftBonus := refundBonus
		// 按逆序（最晚过期的赠送桶优先退回）还原，使实际扣减保留在最早过期的桶上
		for i := len(reserveInfo.BucketDeductions) - 1; i >= 0 && leftBonus > 0; i-- {
			bd := reserveInfo.BucketDeductions[i]
			restore := bd.Amount
			if restore > leftBonus {
				restore = leftBonus
			}
			if restore <= 0 {
				continue
			}
			tag, uerr := tx.Exec(ctx, `
				UPDATE credit_buckets
				SET remaining_credits = remaining_credits + $1
				WHERE id = $2 AND user_id = $3
			`, restore, bd.BucketID, userID)
			if uerr != nil {
				return uerr
			}
			if tag.RowsAffected() == 0 {
				exp := bd.ExpiresAt
				if exp.IsZero() {
					exp = time.Now().UTC().Add(30 * 24 * time.Hour)
				}
				if _, ierr := tx.Exec(ctx, `
					INSERT INTO credit_buckets (user_id, remaining_credits, expires_at, source)
					VALUES ($1, $2, $3, 'ai_refund')
				`, userID, restore, exp); ierr != nil {
					return ierr
				}
			}
			leftBonus -= restore
		}
		if leftBonus > 0 {
			exp := time.Now().UTC().Add(30 * 24 * time.Hour)
			if _, ierr := tx.Exec(ctx, `
				INSERT INTO credit_buckets (user_id, remaining_credits, expires_at, source)
				VALUES ($1, $2, $3, 'ai_refund')
			`, userID, leftBonus, exp); ierr != nil {
				return ierr
			}
		}
	}

	paid += refundPaid
	var activeBonus int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(remaining_credits), 0)
		FROM credit_buckets
		WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > now()
	`, userID).Scan(&activeBonus); err != nil {
		return err
	}

	balanceAfter := paid + activeBonus
	if _, err := tx.Exec(ctx, `
		UPDATE credit_wallets
		SET paid_credits = $1, bonus_credits = $2, updated_at = now()
		WHERE user_id = $3
	`, paid, activeBonus, userID); err != nil {
		return err
	}

	poolLabel := "paid"
	if refundBonus > 0 && refundPaid > 0 {
		poolLabel = "mixed"
	} else if refundBonus > 0 {
		poolLabel = "bonus"
	}

	mergedMeta := make(map[string]any, len(meta)+2)
	for k, v := range meta {
		mergedMeta[k] = v
	}
	mergedMeta["refunded_paid"] = refundPaid
	mergedMeta["refunded_bonus"] = refundBonus
	metaBytes, _ := json.Marshal(mergedMeta)
	if len(metaBytes) == 0 {
		metaBytes = []byte("{}")
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO credit_ledger (user_id, delta_credits, balance_after, pool, reason, ref_id, idempotency_key, meta_json)
		VALUES ($1, $2, $3, $4, 'ai_refund', $5, $6, $7)
	`, userID, refund, balanceAfter, poolLabel, requestID, idempKey, metaBytes); err != nil {
		return fmt.Errorf("billing.refundReservedCreditsTx: insert ledger: %w", err)
	}
	return nil
}

// SettleAIUsage 在站点托管 AI 调用完成后按真实 Token（或分类免费额度/固定检索点数）原子扣点并写账本。
func (s *Service) SettleAIUsage(
	ctx context.Context,
	userID uuid.UUID,
	requestID, feature, modelID string,
	promptTokens, completionTokens int64,
) (int64, error) {
	if !s.IsEnabled() || s.db == nil || userID == uuid.Nil {
		return 0, nil
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return 0, err
	}
	pricing := s.ResolveModelPricing(ctx, modelID)

	if requestID == "" {
		requestID = uuid.NewString()
	}
	idempKey := "ai:" + requestID

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("billing.SettleAIUsage: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 自动分类优先消耗套餐月度免费分类额度
	if feature == "classify" {
		var used, limit int
		var resetAt time.Time
		err := tx.QueryRow(ctx, `
			SELECT s.monthly_classify_used, s.monthly_classify_reset_at, p.monthly_free_classifications
			FROM user_subscriptions s
			JOIN plans p ON p.id = s.plan_id
			WHERE s.user_id = $1
			FOR UPDATE OF s
		`, userID).Scan(&used, &resetAt, &limit)
		if err == nil {
			now := time.Now().UTC()
			if now.After(resetAt) {
				used = 0
				resetAt = now.Add(30 * 24 * time.Hour)
			}
			if limit > 0 && used < limit {
				_, err = tx.Exec(ctx, `
					UPDATE user_subscriptions
					SET monthly_classify_used = $2, monthly_classify_reset_at = $3, updated_at = now()
					WHERE user_id = $1
				`, userID, used+1, resetAt)
				if err != nil {
					return 0, err
				}
				if err := tx.Commit(ctx); err != nil {
					return 0, err
				}
				if s.opsSvc != nil {
					s.opsSvc.RecordAIRequest("site", feature, "ok")
				}
				return 0, nil
			}
		}
	}

	var charge int64
	switch feature {
	case "classify":
		charge = pricing.ClassifyFixedCredits
		if charge <= 0 {
			charge = 1
		}
	case "embedding":
		charge = 1
	default:
		charge = CalculateTokenCredits(promptTokens, completionTokens, pricing)
	}

	reason := "ai_" + feature
	meta := map[string]any{
		"model":             modelID,
		"prompt_tokens":     promptTokens,
		"completion_tokens": completionTokens,
	}
	charged, err := s.deductCreditsTx(ctx, tx, userID, charge, reason, requestID, idempKey, meta, false)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	if s.opsSvc != nil {
		s.opsSvc.RecordAIRequest("site", feature, "ok")
		s.opsSvc.RecordAICreditsCharged(feature, charged)
	}
	s.emitBillingUpdated(ctx, userID)
	return charged, nil
}

// deductCreditsTx 在事务内锁定钱包并按「最快过期赠送桶 -> 永久充值池」顺序原子扣减点数，同时记录各桶扣减明细供精确多退少补。
func (s *Service) deductCreditsTx(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	amount int64,
	reason, refID, idempotencyKey string,
	meta map[string]any,
	strictReject bool,
) (int64, error) {
	if amount <= 0 {
		return 0, nil
	}
	// 幂等检查：若该 idempotencyKey 已记账直接跳过
	var existingDelta int64
	if err := tx.QueryRow(ctx, `SELECT delta_credits FROM credit_ledger WHERE idempotency_key = $1`, idempotencyKey).Scan(&existingDelta); err == nil {
		return -existingDelta, nil
	}

	var paid int64
	if err := tx.QueryRow(ctx, `
		SELECT paid_credits FROM credit_wallets WHERE user_id = $1 FOR UPDATE
	`, userID).Scan(&paid); err != nil {
		return 0, fmt.Errorf("billing.deductCreditsTx: lock wallet: %w", err)
	}

	type bucketRow struct {
		id  uuid.UUID
		rem int64
		exp time.Time
	}
	rows, err := tx.Query(ctx, `
		SELECT id, remaining_credits, expires_at
		FROM credit_buckets
		WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > now()
		ORDER BY expires_at ASC
		FOR UPDATE
	`, userID)
	if err != nil {
		return 0, fmt.Errorf("billing.deductCreditsTx: lock buckets: %w", err)
	}
	var buckets []bucketRow
	var totalBonus int64
	for rows.Next() {
		var b bucketRow
		if err := rows.Scan(&b.id, &b.rem, &b.exp); err != nil {
			rows.Close()
			return 0, err
		}
		totalBonus += b.rem
		buckets = append(buckets, b)
	}
	rows.Close()

	available := totalBonus + paid
	if strictReject && available < amount {
		return 0, ErrInsufficientCredits
	}
	toDeduct := amount
	if toDeduct > available {
		// 后置结算时若发生微小超额，最多扣光可用余额，不让用户余额跌成负数
		toDeduct = available
	}
	if toDeduct == 0 {
		return 0, nil
	}

	left := toDeduct
	var usedBonus, usedPaid int64
	var bucketDeductions []bucketDeductionRecord
	for _, b := range buckets {
		if left <= 0 {
			break
		}
		take := b.rem
		if take > left {
			take = left
		}
		if _, err := tx.Exec(ctx, `UPDATE credit_buckets SET remaining_credits = remaining_credits - $1 WHERE id = $2`, take, b.id); err != nil {
			return 0, err
		}
		bucketDeductions = append(bucketDeductions, bucketDeductionRecord{
			BucketID:  b.id,
			Amount:    take,
			ExpiresAt: b.exp,
		})
		usedBonus += take
		left -= take
	}
	if left > 0 {
		usedPaid = left
		paid -= left
	}
	newBonus := totalBonus - usedBonus
	balanceAfter := paid + newBonus

	if _, err := tx.Exec(ctx, `
		UPDATE credit_wallets
		SET paid_credits = $1, bonus_credits = $2, updated_at = now()
		WHERE user_id = $3
	`, paid, newBonus, userID); err != nil {
		return 0, err
	}

	poolLabel := "paid"
	if usedBonus > 0 && usedPaid > 0 {
		poolLabel = "mixed"
	} else if usedBonus > 0 {
		poolLabel = "bonus"
	}

	mergedMeta := make(map[string]any, len(meta)+3)
	for k, v := range meta {
		mergedMeta[k] = v
	}
	mergedMeta["deducted_bonus"] = usedBonus
	mergedMeta["deducted_paid"] = usedPaid
	if len(bucketDeductions) > 0 {
		mergedMeta["bucket_deductions"] = bucketDeductions
	}
	metaBytes, _ := json.Marshal(mergedMeta)
	if len(metaBytes) == 0 {
		metaBytes = []byte("{}")
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO credit_ledger (user_id, delta_credits, balance_after, pool, reason, ref_id, idempotency_key, meta_json)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, userID, -toDeduct, balanceAfter, poolLabel, reason, refID, idempotencyKey, metaBytes); err != nil {
		return 0, fmt.Errorf("billing.deductCreditsTx: insert ledger: %w", err)
	}
	return toDeduct, nil
}

// GrantCredits 原子发放（或管理员负向扣减）用户点数并记录不可篡改流水。
func (s *Service) GrantCredits(
	ctx context.Context,
	userID uuid.UUID,
	delta int64,
	pool, reason, refID, idempotencyKey string,
	expiresAt *time.Time,
	meta map[string]any,
) (int64, error) {
	if s.db == nil {
		return 0, fmt.Errorf("billing.GrantCredits: database unavailable")
	}
	if delta == 0 {
		return 0, fmt.Errorf("delta must be non-zero")
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return 0, err
	}
	if idempotencyKey == "" {
		idempotencyKey = "grant:" + uuid.NewString()
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if delta < 0 {
		if _, err := s.deductCreditsTx(ctx, tx, userID, -delta, reason, refID, idempotencyKey, meta, true); err != nil {
			return 0, err
		}
	} else {
		if err := s.grantCreditsTx(ctx, tx, userID, delta, pool, reason, refID, idempotencyKey, expiresAt, meta); err != nil {
			return 0, err
		}
	}

	var paid, bonus int64
	if err := tx.QueryRow(ctx, `SELECT paid_credits, bonus_credits FROM credit_wallets WHERE user_id = $1`, userID).Scan(&paid, &bonus); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	s.emitBillingUpdated(ctx, userID)
	return paid + bonus, nil
}

func (s *Service) grantCreditsTx(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	delta int64,
	pool, reason, refID, idempotencyKey string,
	expiresAt *time.Time,
	meta map[string]any,
) error {
	if delta <= 0 {
		return nil
	}
	var existing int64
	if err := tx.QueryRow(ctx, `SELECT balance_after FROM credit_ledger WHERE idempotency_key = $1`, idempotencyKey).Scan(&existing); err == nil {
		return nil // 幂等重放直接返回成功
	}

	var paid int64
	if err := tx.QueryRow(ctx, `SELECT paid_credits FROM credit_wallets WHERE user_id = $1 FOR UPDATE`, userID).Scan(&paid); err != nil {
		return fmt.Errorf("billing.grantCreditsTx: lock wallet: %w", err)
	}

	var activeBonus int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(remaining_credits), 0)
		FROM credit_buckets
		WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > now()
	`, userID).Scan(&activeBonus); err != nil {
		return err
	}

	if pool != "bonus" {
		pool = "paid"
	}
	if pool == "bonus" {
		exp := time.Now().UTC().Add(30 * 24 * time.Hour)
		if expiresAt != nil && expiresAt.After(time.Now().UTC()) {
			exp = expiresAt.UTC()
		}
		bucketSource := reason
		if strings.HasPrefix(idempotencyKey, "order:") {
			bucketSource = idempotencyKey
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO credit_buckets (user_id, remaining_credits, expires_at, source)
			VALUES ($1, $2, $3, $4)
		`, userID, delta, exp, bucketSource); err != nil {
			return err
		}
		activeBonus += delta
	} else {
		paid += delta
	}

	balanceAfter := paid + activeBonus
	if _, err := tx.Exec(ctx, `
		UPDATE credit_wallets
		SET paid_credits = $1, bonus_credits = $2, updated_at = now()
		WHERE user_id = $3
	`, paid, activeBonus, userID); err != nil {
		return err
	}

	metaBytes, _ := json.Marshal(meta)
	if len(metaBytes) == 0 {
		metaBytes = []byte("{}")
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO credit_ledger (user_id, delta_credits, balance_after, pool, reason, ref_id, idempotency_key, meta_json)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, userID, delta, balanceAfter, pool, reason, refID, idempotencyKey, metaBytes); err != nil {
		return fmt.Errorf("billing.grantCreditsTx: insert ledger: %w", err)
	}
	return nil
}

func normalizeBillingCycle(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yearly", "plan_yearly", "annual":
		return "yearly"
	default:
		return "monthly"
	}
}

// CalculatePlanChangePreview 纯函数按默认国内 CNY 定价计算套餐变更预览（向后兼容旧签名）。
func CalculatePlanChangePreview(curPlan Plan, sub UserSubscription, targetPlan Plan, billingCycle string, now time.Time) *PlanChangePreview {
	return CalculatePlanChangePreviewWithCurrency(curPlan, sub, targetPlan, billingCycle, "CNY", now)
}

// CalculatePlanChangePreviewWithCurrency 纯函数按指定币种（CNY / USD 等）计算套餐升降级折算抵扣、渠道最低起付额与溢出顺延天数：
// 1) 国内 CNY 取 monthly_price_cents / yearly_price_cents；国际 USD 等取 monthly_usd_cents / yearly_usd_cents；
// 2) 仅当 sub.PaidAmountCents > 0 且 sub.PaidCurrency 与目标币种一致时才按实付金额折算剩余天数（免费卡密 PaidAmountCents==0 或跨币种抵扣恒为 0）；
// 3) 当同币种剩余价值超过目标标价或使应付低于渠道最低起付额（USD 50 cents，CNY 1 分）时，将实付锁定在最低起付额并把溢出价值按目标日单价折算为顺延天数累加进 TargetPlanDays。
func CalculatePlanChangePreviewWithCurrency(curPlan Plan, sub UserSubscription, targetPlan Plan, billingCycle, currency string, now time.Time) *PlanChangePreview {
	cycle := normalizeBillingCycle(billingCycle)
	normCur := normalizeOrderCurrency(currency)
	basePrice := planPriceForCurrency(targetPlan, cycle, normCur)
	targetDays := 30
	if cycle == "yearly" {
		targetDays = 365
	}
	if targetPlan.ID == "free" {
		basePrice = 0
		targetDays = 0
	}

	curPlanID := strings.TrimSpace(sub.PlanID)
	if curPlanID == "" {
		curPlanID = "free"
	}
	var expectedEnd *time.Time
	if sub.CurrentPeriodEnd != nil {
		cp := sub.CurrentPeriodEnd.UTC()
		expectedEnd = &cp
	}

	minPayable := minPayableCentsForCurrency(normCur)
	payable := basePrice
	if targetPlan.ID != "free" && basePrice > 0 && payable < minPayable {
		payable = minPayable
	}

	out := &PlanChangePreview{
		CurrentPlanID:      curPlanID,
		TargetPlanID:       targetPlan.ID,
		BillingCycle:       cycle,
		Currency:           normCur,
		BasePriceCents:     basePrice,
		PayableCents:       payable,
		EffectiveImmediate: true,
		TargetPlanDays:     targetDays,
		ExpectedFromPlanID: curPlanID,
		ExpectedPeriodEnd:  expectedEnd,
	}

	activePaid := curPlanID != "free" && sub.CurrentPeriodEnd != nil && sub.CurrentPeriodEnd.After(now)
	if !activePaid {
		if targetPlan.ID == "free" {
			out.ChangeType = "same"
			out.PayableCents = 0
		} else {
			out.ChangeType = "new"
			if basePrice > 0 && basePrice < minPayable && targetDays > 0 {
				extraDays := int(decimal.NewFromInt(int64(minPayable - basePrice)).
					Mul(decimal.NewFromInt(int64(targetDays))).
					Div(decimal.NewFromInt(int64(basePrice))).
					Floor().IntPart())
				out.TargetPlanDays = targetDays + extraDays
			}
		}
		return out
	}

	remDur := sub.CurrentPeriodEnd.Sub(now)
	out.RemainingDays = int(math.Ceil(remDur.Hours() / 24.0))
	if out.RemainingDays < 0 {
		out.RemainingDays = 0
	}

	curRank := planRankFromStruct(curPlan)
	if strings.TrimSpace(curPlan.ID) == "" {
		curRank = PlanRank(curPlanID)
	}
	targetRank := planRankFromStruct(targetPlan)

	switch {
	case targetRank > curRank:
		out.ChangeType = "upgrade"
		out.EffectiveImmediate = true

		subCur := strings.ToUpper(strings.TrimSpace(sub.PaidCurrency))
		if subCur == "" && sub.PaidAmountCents > 0 {
			subCur = "CNY"
		}

		var rawCredit int64
		if sub.PaidAmountCents > 0 && strings.EqualFold(subCur, normCur) {
			var periodSec int64
			if !sub.CurrentPeriodStart.IsZero() && sub.CurrentPeriodEnd.After(sub.CurrentPeriodStart) {
				periodSec = int64(sub.CurrentPeriodEnd.Sub(sub.CurrentPeriodStart).Seconds())
			}
			if periodSec <= 0 {
				periodSec = 30 * 86400
				if out.RemainingDays > 45 {
					periodSec = 365 * 86400
				}
			}
			remSec := int64(remDur.Seconds())
			if remSec < 0 {
				remSec = 0
			}
			if remSec > periodSec {
				remSec = periodSec
			}
			rawCredit = decimal.NewFromInt(int64(sub.PaidAmountCents)).
				Mul(decimal.NewFromInt(remSec)).
				Div(decimal.NewFromInt(periodSec)).
				Floor().IntPart()
			if rawCredit < 0 {
				rawCredit = 0
			}
		}

		if basePrice > 0 {
			var overflowCents int64
			if basePrice <= minPayable {
				out.ProrationCreditCents = 0
				out.PayableCents = minPayable
				overflowCents = rawCredit + int64(minPayable-basePrice)
			} else {
				maxDeductible := int64(basePrice - minPayable)
				if rawCredit > maxDeductible {
					out.ProrationCreditCents = maxDeductible
					out.PayableCents = minPayable
					overflowCents = rawCredit - maxDeductible
				} else {
					out.ProrationCreditCents = rawCredit
					out.PayableCents = basePrice - int(rawCredit)
				}
			}
			if overflowCents > 0 && targetDays > 0 {
				extraDays := int(decimal.NewFromInt(overflowCents).
					Mul(decimal.NewFromInt(int64(targetDays))).
					Div(decimal.NewFromInt(int64(basePrice))).
					Floor().IntPart())
				if extraDays > 0 {
					out.TargetPlanDays = targetDays + extraDays
				}
			}
		}
	case targetRank < curRank:
		out.ChangeType = "downgrade"
		out.EffectiveImmediate = false
		eff := *sub.CurrentPeriodEnd
		out.EffectiveAt = &eff
		out.ProrationCreditCents = 0
		out.PayableCents = basePrice
	default:
		if targetPlan.ID == curPlanID {
			out.ChangeType = "renew"
		} else {
			out.ChangeType = "same"
		}
		out.EffectiveImmediate = true
	}

	return out
}

// PreviewPlanChange 默认按国内 CNY 币种计算用户变更订阅套餐的折算抵扣与生效方式。
func (s *Service) PreviewPlanChange(ctx context.Context, userID uuid.UUID, targetPlanID, billingCycle string) (*PlanChangePreview, error) {
	return s.PreviewPlanChangeWithCurrency(ctx, userID, targetPlanID, billingCycle, "CNY")
}

// PreviewPlanChangeWithCurrency 按指定币种（如 "CNY" 或 Stripe 的 "USD"）计算套餐变更预览。
func (s *Service) PreviewPlanChangeWithCurrency(ctx context.Context, userID uuid.UUID, targetPlanID, billingCycle, currency string) (*PlanChangePreview, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.PreviewPlanChange: database unavailable")
	}
	targetID := strings.ToLower(strings.TrimSpace(targetPlanID))
	targetPlan, err := s.GetPlan(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if targetPlan.ID != "free" && !targetPlan.IsActive {
		return nil, fmt.Errorf("%w: plan %q is inactive", ErrPlanNotFound, targetPlan.ID)
	}
	ent, err := s.GetEntitlements(ctx, userID)
	if err != nil {
		return nil, err
	}
	return CalculatePlanChangePreviewWithCurrency(ent.Plan, ent.Subscription, *targetPlan, billingCycle, currency, time.Now().UTC()), nil
}

// ScheduleDowngrade 为当前活跃付费订阅预约周期末降级：
// 非 Stripe 自动续费订阅仅允许预约到期降为 'free'（防无付款预约低档付费套餐白嫖），不吞没剩余已付周期。
func (s *Service) ScheduleDowngrade(ctx context.Context, userID uuid.UUID, targetPlanID string) (*UserSubscription, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.ScheduleDowngrade: database unavailable")
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return nil, err
	}
	targetID := strings.ToLower(strings.TrimSpace(targetPlanID))
	targetPlan, err := s.GetPlan(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if targetPlan.ID != "free" && !targetPlan.IsActive {
		return nil, fmt.Errorf("%w: plan %q is inactive", ErrPlanNotFound, targetPlan.ID)
	}

	curRankLookup := func(planID string) int {
		return s.ResolvePlanRank(ctx, planID)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var curPlan, stripeSubID string
	var curEnd *time.Time
	if err := tx.QueryRow(ctx, `
		SELECT plan_id, current_period_end, COALESCE(stripe_subscription_id, '')
		FROM user_subscriptions WHERE user_id = $1 FOR UPDATE
	`, userID).Scan(&curPlan, &curEnd, &stripeSubID); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if curPlan == "free" || curEnd == nil || !curEnd.After(now) {
		return nil, fmt.Errorf("%w: no active paid subscription to downgrade", ErrInvalidPlanChange)
	}
	if curRankLookup(targetPlan.ID) >= curRankLookup(curPlan) {
		return nil, fmt.Errorf("%w: target plan %q is not lower than %q", ErrInvalidPlanChange, targetPlan.ID, curPlan)
	}
	// 非 Stripe 自动续费订阅无周期末自动扣款能力，仅允许预约降为 free
	if targetPlan.ID != "free" && strings.TrimSpace(stripeSubID) == "" {
		return nil, fmt.Errorf("%w: non-auto-renewing subscription can only schedule downgrade to 'free'", ErrInvalidPlanChange)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE user_subscriptions
		SET scheduled_plan_id = $2, updated_at = now()
		WHERE user_id = $1
	`, userID, targetPlan.ID); err != nil {
		return nil, err
	}

	var sub UserSubscription
	if err := tx.QueryRow(ctx, `
		SELECT user_id, plan_id, status, current_period_start, current_period_end,
		       paid_amount_cents, COALESCE(NULLIF(paid_currency, ''), 'CNY'),
		       COALESCE(scheduled_plan_id, ''), grace_period_end,
		       COALESCE(stripe_customer_id, ''), COALESCE(stripe_subscription_id, ''),
		       expiry_reminded_stage,
		       monthly_classify_used, monthly_classify_reset_at, updated_at
		FROM user_subscriptions WHERE user_id = $1
	`, userID).Scan(
		&sub.UserID, &sub.PlanID, &sub.Status, &sub.CurrentPeriodStart, &sub.CurrentPeriodEnd,
		&sub.PaidAmountCents, &sub.PaidCurrency,
		&sub.ScheduledPlanID, &sub.GracePeriodEnd,
		&sub.StripeCustomerID, &sub.StripeSubscriptionID,
		&sub.ExpiryRemindedStage,
		&sub.MonthlyClassifyUsed, &sub.MonthlyClassifyResetAt, &sub.UpdatedAt,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.emitBillingUpdated(ctx, userID)
	return &sub, nil
}

// CancelScheduledDowngrade 取消已预约的期末降级。
func (s *Service) CancelScheduledDowngrade(ctx context.Context, userID uuid.UUID) (*UserSubscription, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.CancelScheduledDowngrade: database unavailable")
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return nil, err
	}

	var sub UserSubscription
	err := s.db.QueryRow(ctx, `
		UPDATE user_subscriptions
		SET scheduled_plan_id = NULL, updated_at = now()
		WHERE user_id = $1
		RETURNING user_id, plan_id, status, current_period_start, current_period_end,
		          paid_amount_cents, COALESCE(NULLIF(paid_currency, ''), 'CNY'),
		          COALESCE(scheduled_plan_id, ''), grace_period_end,
		          COALESCE(stripe_customer_id, ''), COALESCE(stripe_subscription_id, ''),
		          expiry_reminded_stage,
		          monthly_classify_used, monthly_classify_reset_at, updated_at
	`, userID).Scan(
		&sub.UserID, &sub.PlanID, &sub.Status, &sub.CurrentPeriodStart, &sub.CurrentPeriodEnd,
		&sub.PaidAmountCents, &sub.PaidCurrency,
		&sub.ScheduledPlanID, &sub.GracePeriodEnd,
		&sub.StripeCustomerID, &sub.StripeSubscriptionID,
		&sub.ExpiryRemindedStage,
		&sub.MonthlyClassifyUsed, &sub.MonthlyClassifyResetAt, &sub.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	s.emitBillingUpdated(ctx, userID)
	return &sub, nil
}

// SetUserPlan 变更或续期用户订阅套餐（后台赋权场景 paid_amount_cents 记为 0），并按幂等键发放该套餐首月（30 天有效期）赠送点数。
func (s *Service) SetUserPlan(ctx context.Context, userID uuid.UUID, planID string, durationDays int, idempotencyKey string) error {
	if s.db == nil {
		return fmt.Errorf("billing.SetUserPlan: database unavailable")
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return err
	}
	plan, err := s.GetPlan(ctx, planID)
	if err != nil {
		return err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := s.setUserPlanWithPaymentTx(ctx, tx, userID, plan, durationDays, idempotencyKey, 0, "CNY"); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.emitBillingUpdated(ctx, userID)
	return nil
}

func (s *Service) setUserPlanTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, plan *Plan, durationDays int, idempotencyKey string) error {
	return s.setUserPlanWithPaymentTx(ctx, tx, userID, plan, durationDays, idempotencyKey, 0, "CNY")
}

func (s *Service) setUserPlanWithPaymentTx(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	plan *Plan,
	durationDays int,
	idempotencyKey string,
	paidAmountCents int,
	paidCurrency string,
) error {
	var (
		curPlan     string
		curStart    time.Time
		curEnd      *time.Time
		curPaidAmt  int
		curPaidCur  string
		stripeSubID string
	)
	if err := tx.QueryRow(ctx, `
		SELECT plan_id, current_period_start, current_period_end,
		       paid_amount_cents, COALESCE(NULLIF(paid_currency, ''), 'CNY'),
		       COALESCE(stripe_subscription_id, '')
		FROM user_subscriptions WHERE user_id = $1 FOR UPDATE
	`, userID).Scan(&curPlan, &curStart, &curEnd, &curPaidAmt, &curPaidCur, &stripeSubID); err != nil {
		return err
	}

	now := time.Now().UTC()
	normPaidCur := normalizeOrderCurrency(paidCurrency)
	if paidAmountCents < 0 {
		paidAmountCents = 0
	}

	// 管理员手动调整（admin: / admin_plan:）与 Stripe 周期同步立即生效；其余非强制高转低仅允许 Stripe 订阅预约或降为 free
	forceSwitch := strings.HasPrefix(idempotencyKey, "admin:") ||
		strings.HasPrefix(idempotencyKey, "admin_plan:") ||
		strings.HasPrefix(idempotencyKey, "stripe:") ||
		strings.HasPrefix(idempotencyKey, "order:STRINV-") ||
		strings.HasPrefix(idempotencyKey, "scheduled_downgrade:")
	if plan.ID != "free" && curEnd != nil && curEnd.After(now) && s.ResolvePlanRank(ctx, plan.ID) < s.ResolvePlanRank(ctx, curPlan) && !forceSwitch {
		if strings.TrimSpace(stripeSubID) == "" {
			return fmt.Errorf("%w: non-auto-renewing subscription can only schedule downgrade to 'free'", ErrInvalidPlanChange)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE user_subscriptions
			SET scheduled_plan_id = $2, updated_at = now()
			WHERE user_id = $1
		`, userID, plan.ID); err != nil {
			return err
		}
		return nil
	}

	var newEnd *time.Time
	effectivePaid := paidAmountCents
	if plan.ID == "free" {
		effectivePaid = 0
		normPaidCur = "CNY"
	} else if durationDays > 0 {
		base := now
		if curPlan == plan.ID && curEnd != nil && curEnd.After(now) {
			base = *curEnd
			// 同档同币种续期时，将上周期未消耗的实付残值与本次新实付额合并，确保后续再次升档折算精确不缩水；
			// 若本次为免费兑换码或后台赋权（paidAmountCents == 0），按规则置 0。
			if paidAmountCents > 0 && curPaidAmt > 0 && strings.EqualFold(curPaidCur, normPaidCur) && curEnd.After(curStart) {
				periodSec := int64(curEnd.Sub(curStart).Seconds())
				remSec := int64(curEnd.Sub(now).Seconds())
				if periodSec > 0 && remSec > 0 {
					if remSec > periodSec {
						remSec = periodSec
					}
					carry := decimal.NewFromInt(int64(curPaidAmt)).
						Mul(decimal.NewFromInt(remSec)).
						Div(decimal.NewFromInt(periodSec)).
						Floor().IntPart()
					if carry > 0 {
						effectivePaid = paidAmountCents + int(carry)
					}
				}
			}
		}
		t := base.Add(time.Duration(durationDays) * 24 * time.Hour)
		newEnd = &t
	}

	if _, err := tx.Exec(ctx, `
		UPDATE user_subscriptions
		SET plan_id = $2,
		    status = 'active',
		    current_period_start = $3,
		    current_period_end = $4,
		    paid_amount_cents = $5,
		    paid_currency = $6,
		    grace_period_end = NULL,
		    scheduled_plan_id = NULL,
		    expiry_reminded_stage = 0,
		    updated_at = now()
		WHERE user_id = $1
	`, userID, plan.ID, now, newEnd, effectivePaid, normPaidCur); err != nil {
		return err
	}

	// 首月赠送点数桶过期时间严格固定为 now + 30 days（绝不拉长至包年 365 天，后续自然月由 maintenance 按月补发）
	if plan.MonthlyBonusCredits > 0 && idempotencyKey != "" {
		exp := now.Add(30 * 24 * time.Hour)
		if err := s.grantCreditsTx(ctx, tx, userID, plan.MonthlyBonusCredits, "bonus", "plan_grant", plan.ID, idempotencyKey, &exp, map[string]any{
			"plan_id":       plan.ID,
			"duration_days": durationDays,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) ListLedger(ctx context.Context, userID uuid.UUID, limit, offset int) ([]CreditLedgerEntry, error) {
	if s.db == nil {
		return []CreditLedgerEntry{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, user_id, delta_credits, balance_after, pool, reason, ref_id, idempotency_key, meta_json, created_at
		FROM credit_ledger
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`, userID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("billing.ListLedger: %w", err)
	}
	defer rows.Close()

	out := make([]CreditLedgerEntry, 0)
	for rows.Next() {
		var e CreditLedgerEntry
		if err := rows.Scan(&e.ID, &e.UserID, &e.DeltaCredits, &e.BalanceAfter, &e.Pool, &e.Reason, &e.RefID, &e.IdempotencyKey, &e.Meta, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Service) ListModelPricing(ctx context.Context, enabledOnly bool) ([]AIModelPricing, error) {
	if s.db == nil {
		return []AIModelPricing{}, nil
	}
	q := `
		SELECT model_id, display_name, enabled, min_plan_id, input_credits_per_1m, output_credits_per_1m,
		       min_charge_credits, classify_fixed_credits, is_default_chat, is_default_classify, updated_at
		FROM ai_model_pricing
	`
	if enabledOnly {
		q += ` WHERE enabled = TRUE`
	}
	q += ` ORDER BY CASE WHEN model_id = '*' THEN 1 ELSE 0 END, display_name ASC`
	rows, err := s.db.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AIModelPricing, 0)
	for rows.Next() {
		var p AIModelPricing
		if err := rows.Scan(&p.ModelID, &p.DisplayName, &p.Enabled, &p.MinPlanID, &p.InputCreditsPer1M, &p.OutputCreditsPer1M,
			&p.MinChargeCredits, &p.ClassifyFixedCredits, &p.IsDefaultChat, &p.IsDefaultClassify, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) UpsertModelPricing(ctx context.Context, p AIModelPricing) (*AIModelPricing, error) {
	if s.db == nil {
		return nil, fmt.Errorf("billing.UpsertModelPricing: database unavailable")
	}
	p.ModelID = strings.TrimSpace(p.ModelID)
	p.DisplayName = strings.TrimSpace(p.DisplayName)
	if p.ModelID == "" {
		return nil, fmt.Errorf("model_id is required")
	}
	if p.InputCreditsPer1M < 0 || p.OutputCreditsPer1M < 0 {
		return nil, fmt.Errorf("input_credits_per_1m and output_credits_per_1m must be >= 0")
	}
	if p.DisplayName == "" {
		p.DisplayName = p.ModelID
	}
	p.MinPlanID = strings.ToLower(strings.TrimSpace(p.MinPlanID))
	if p.MinPlanID == "" {
		p.MinPlanID = "free"
	}
	var planExists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plans WHERE id = $1)`, p.MinPlanID).Scan(&planExists); err != nil {
		return nil, fmt.Errorf("billing.UpsertModelPricing: check min_plan_id: %w", err)
	}
	if !planExists {
		return nil, fmt.Errorf("unknown min_plan_id %q", p.MinPlanID)
	}
	if p.MinChargeCredits <= 0 {
		p.MinChargeCredits = 1
	}
	if p.ClassifyFixedCredits <= 0 {
		p.ClassifyFixedCredits = 1
	}
	err := s.db.QueryRow(ctx, `
		INSERT INTO ai_model_pricing (
			model_id, display_name, enabled, min_plan_id, input_credits_per_1m, output_credits_per_1m,
			min_charge_credits, classify_fixed_credits, is_default_chat, is_default_classify, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now())
		ON CONFLICT (model_id) DO UPDATE SET
			display_name = EXCLUDED.display_name,
			enabled = EXCLUDED.enabled,
			min_plan_id = EXCLUDED.min_plan_id,
			input_credits_per_1m = EXCLUDED.input_credits_per_1m,
			output_credits_per_1m = EXCLUDED.output_credits_per_1m,
			min_charge_credits = EXCLUDED.min_charge_credits,
			classify_fixed_credits = EXCLUDED.classify_fixed_credits,
			is_default_chat = EXCLUDED.is_default_chat,
			is_default_classify = EXCLUDED.is_default_classify,
			updated_at = now()
		RETURNING updated_at
	`, p.ModelID, p.DisplayName, p.Enabled, p.MinPlanID, p.InputCreditsPer1M, p.OutputCreditsPer1M,
		p.MinChargeCredits, p.ClassifyFixedCredits, p.IsDefaultChat, p.IsDefaultClassify).Scan(&p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// DeleteModelPricing 删除指定站点模型定价配置（严格禁止删除 '*' 默认保底项）。
func (s *Service) DeleteModelPricing(ctx context.Context, modelID string) error {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return fmt.Errorf("model_id is required")
	}
	if modelID == "*" {
		return ErrDefaultPricingProtected
	}
	if s.db == nil {
		return fmt.Errorf("billing.DeleteModelPricing: database unavailable")
	}
	_, err := s.db.Exec(ctx, `DELETE FROM ai_model_pricing WHERE model_id = $1 AND model_id <> '*'`, modelID)
	return err
}

func (s *Service) ResolveModelPricing(ctx context.Context, modelID string) AIModelPricing {
	fallback := AIModelPricing{
		ModelID:              "*",
		DisplayName:          "Default",
		Enabled:              true,
		MinPlanID:            "free",
		InputCreditsPer1M:    150,
		OutputCreditsPer1M:   600,
		MinChargeCredits:     1,
		ClassifyFixedCredits: 1,
	}
	if s.db == nil {
		return fallback
	}
	modelID = strings.TrimSpace(modelID)
	if modelID != "" && modelID != "*" {
		var exact AIModelPricing
		err := s.db.QueryRow(ctx, `
			SELECT model_id, display_name, enabled, min_plan_id, input_credits_per_1m, output_credits_per_1m,
			       min_charge_credits, classify_fixed_credits, is_default_chat, is_default_classify, updated_at
			FROM ai_model_pricing
			WHERE model_id = $1
		`, modelID).Scan(&exact.ModelID, &exact.DisplayName, &exact.Enabled, &exact.MinPlanID, &exact.InputCreditsPer1M, &exact.OutputCreditsPer1M,
			&exact.MinChargeCredits, &exact.ClassifyFixedCredits, &exact.IsDefaultChat, &exact.IsDefaultClassify, &exact.UpdatedAt)
		if err == nil {
			return exact
		}
	}
	var p AIModelPricing
	err := s.db.QueryRow(ctx, `
		SELECT model_id, display_name, enabled, min_plan_id, input_credits_per_1m, output_credits_per_1m,
		       min_charge_credits, classify_fixed_credits, is_default_chat, is_default_classify, updated_at
		FROM ai_model_pricing
		WHERE model_id = '*' AND enabled = TRUE
		LIMIT 1
	`).Scan(&p.ModelID, &p.DisplayName, &p.Enabled, &p.MinPlanID, &p.InputCreditsPer1M, &p.OutputCreditsPer1M,
		&p.MinChargeCredits, &p.ClassifyFixedCredits, &p.IsDefaultChat, &p.IsDefaultClassify, &p.UpdatedAt)
	if err != nil {
		return fallback
	}
	return p
}

func (s *Service) emitBillingUpdated(ctx context.Context, userID uuid.UUID) {
	if userID == uuid.Nil {
		return
	}
	s.notifyPlanChanged(ctx, userID, nil)
	if s.hub == nil {
		return
	}
	_ = s.hub.Publish(ctx, userID, "billing.updated", map[string]any{"user_id": userID.String()})
}
