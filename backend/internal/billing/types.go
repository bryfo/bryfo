package billing

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrBillingDisabled           = errors.New("commercial billing is disabled")
	ErrInsufficientCredits       = errors.New("insufficient AI credits")
	ErrBYOKNotAllowed            = errors.New("current plan does not allow BYOK")
	ErrModelNotAllowed           = errors.New("requested AI model is not available on this site")
	ErrPlanUpgradeRequired       = errors.New("current plan does not meet model tier requirement")
	ErrMCPNotAllowed             = errors.New("current plan does not allow MCP access")
	ErrPersonalPrivacyNotAllowed = errors.New("current plan does not allow personal privacy overrides")
	ErrBackfillQuotaExceeded     = errors.New("history backfill reached plan limit")
	ErrBYOKSSRFBlocked           = errors.New("custom AI base URL must point to a public HTTP(S) endpoint")
	ErrAPIKeyReentryRequired     = errors.New("API key must be re-entered when changing endpoint origin")
	ErrAccountQuotaExceeded      = errors.New("connected mail accounts reached plan limit")
	ErrStorageQuotaExceeded      = errors.New("storage quota exceeded")
	ErrRecipientLimitExceeded    = errors.New("recipient count exceeds plan limit")
	ErrDailySendLimitExceeded    = errors.New("daily email send limit reached for current plan")
	ErrRedeemInvalid             = errors.New("redeem code is invalid, expired, or exhausted")
	ErrRedeemAlreadyUsed         = errors.New("redeem code has already been redeemed")
	ErrConcurrencyLimited        = errors.New("too many concurrent AI requests")
	ErrPlanNotFound              = errors.New("plan not found")
	ErrPackageNotFound           = errors.New("credit package not found")
	ErrOrderNotFound             = errors.New("payment order not found")
	ErrOrderAlreadyPaid          = errors.New("payment order already paid")
	ErrOrderNotPending           = errors.New("payment order is not in pending state")
	ErrOrderNotRefundable        = errors.New("payment order cannot be refunded")
	ErrRefundInsufficientCredits = errors.New("insufficient remaining paid credits to claw back for refund")
	ErrDefaultPricingProtected   = errors.New("default wildcard '*' model pricing cannot be deleted")
	ErrTooManyPendingOrders      = errors.New("too many pending payment orders")
	ErrGracePeriodReadOnly       = errors.New("subscription is in read-only grace period")
	ErrInvalidPlanChange         = errors.New("invalid subscription plan change")
	ErrProrationStateChanged     = errors.New("subscription state changed since proration quote; manual refund required")
	ErrPaymentProviderOff        = errors.New("payment provider is not configured or enabled")
	ErrInvalidCallback           = errors.New("payment callback signature or amount verification failed")
)

type Plan struct {
	ID                         string    `json:"id"`
	Name                       string    `json:"name"`
	Description                string    `json:"description"`
	MonthlyPriceCents          int       `json:"monthly_price_cents"`
	YearlyPriceCents           int       `json:"yearly_price_cents"`
	MonthlyUSDCents            int       `json:"monthly_usd_cents"`
	YearlyUSDCents             int       `json:"yearly_usd_cents"`
	MaxMailAccounts            int       `json:"max_mail_accounts"`
	StorageQuotaBytes          int64     `json:"storage_quota_bytes"`
	MonthlyBonusCredits        int64     `json:"monthly_bonus_credits"`
	MonthlyFreeClassifications int       `json:"monthly_free_classifications"`
	AllowBYOK                  bool      `json:"allow_byok"`
	AllowMCP                   bool      `json:"allow_mcp"`
	AllowPersonalPrivacy       bool      `json:"allow_personal_privacy"`
	HistoryBackfillLimit       int       `json:"history_backfill_limit"`
	MaxRecipientsPerEmail      int       `json:"max_recipients_per_email"`
	DailySendLimit             int       `json:"daily_send_limit"`
	IsActive                   bool      `json:"is_active"`
	SortOrder                  int       `json:"sort_order"`
	ActiveSubscribers          int       `json:"active_subscribers,omitempty"`
	UpdatedAt                  time.Time `json:"updated_at"`
}

type UserSubscription struct {
	UserID                 uuid.UUID  `json:"user_id"`
	PlanID                 string     `json:"plan_id"`
	Status                 string     `json:"status"`
	CurrentPeriodStart     time.Time  `json:"current_period_start"`
	CurrentPeriodEnd       *time.Time `json:"current_period_end,omitempty"`
	PaidAmountCents        int        `json:"paid_amount_cents"`
	PaidCurrency           string     `json:"paid_currency"`
	ScheduledPlanID        string     `json:"scheduled_plan_id,omitempty"`
	GracePeriodEnd         *time.Time `json:"grace_period_end,omitempty"`
	StripeCustomerID       string     `json:"stripe_customer_id,omitempty"`
	StripeSubscriptionID   string     `json:"stripe_subscription_id,omitempty"`
	ExpiryRemindedStage    int        `json:"expiry_reminded_stage,omitempty"`
	MonthlyClassifyUsed    int        `json:"monthly_classify_used"`
	MonthlyClassifyResetAt time.Time  `json:"monthly_classify_reset_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

type CreditWallet struct {
	UserID       uuid.UUID `json:"user_id"`
	PaidCredits  int64     `json:"paid_credits"`
	BonusCredits int64     `json:"bonus_credits"`
	TotalCredits int64     `json:"total_credits"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type CreditBucket struct {
	ID               uuid.UUID `json:"id"`
	UserID           uuid.UUID `json:"user_id"`
	RemainingCredits int64     `json:"remaining_credits"`
	ExpiresAt        time.Time `json:"expires_at"`
	Source           string    `json:"source"`
	CreatedAt        time.Time `json:"created_at"`
}

type CreditLedgerEntry struct {
	ID             uuid.UUID       `json:"id"`
	UserID         uuid.UUID       `json:"user_id"`
	DeltaCredits   int64           `json:"delta_credits"`
	BalanceAfter   int64           `json:"balance_after"`
	Pool           string          `json:"pool"`
	Reason         string          `json:"reason"`
	RefID          string          `json:"ref_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Meta           json.RawMessage `json:"meta"`
	CreatedAt      time.Time       `json:"created_at"`
}

type AIModelPricing struct {
	ModelID              string    `json:"model_id"`
	DisplayName          string    `json:"display_name"`
	Enabled              bool      `json:"enabled"`
	MinPlanID            string    `json:"min_plan_id"`
	InputCreditsPer1M    int64     `json:"input_credits_per_1m"`
	OutputCreditsPer1M   int64     `json:"output_credits_per_1m"`
	MinChargeCredits     int64     `json:"min_charge_credits"`
	ClassifyFixedCredits int64     `json:"classify_fixed_credits"`
	IsDefaultChat        bool      `json:"is_default_chat"`
	IsDefaultClassify    bool      `json:"is_default_classify"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type UserAIConfig struct {
	UserID                uuid.UUID  `json:"user_id"`
	Mode                  string     `json:"mode"` // "site" | "byok"
	SiteChatModel         string     `json:"site_chat_model"`
	BYOKBaseURL           string     `json:"byok_base_url"`
	BYOKHasAPIKey         bool       `json:"byok_has_api_key"`
	BYOKAPIKeyPlain       string     `json:"-"`
	BYOKChatModel         string     `json:"byok_chat_model"`
	BYOKClassifyModel     string     `json:"byok_classify_model"`
	BYOKUserAgent         string     `json:"byok_user_agent"`
	AllowBYOK             bool       `json:"allow_byok"`
	WritingStyleEnabled   bool       `json:"writing_style_enabled"`
	WritingStyleProfile   string     `json:"writing_style_profile"`
	WritingStyleUpdatedAt *time.Time `json:"writing_style_updated_at,omitempty"`
	AutoPreDraftEnabled   bool       `json:"auto_predraft_enabled"`
	DigestEnabled         bool       `json:"digest_enabled"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

type UserAIConfigUpdate struct {
	Mode                string  `json:"mode"`
	SiteChatModel       string  `json:"site_chat_model"`
	BYOKBaseURL         string  `json:"byok_base_url"`
	BYOKAPIKey          string  `json:"byok_api_key"`
	BYOKChatModel       string  `json:"byok_chat_model"`
	BYOKClassifyModel   string  `json:"byok_classify_model"`
	BYOKUserAgent       string  `json:"byok_user_agent"`
	WritingStyleEnabled *bool   `json:"writing_style_enabled,omitempty"`
	WritingStyleProfile *string `json:"writing_style_profile,omitempty"`
	AutoPreDraftEnabled *bool   `json:"auto_predraft_enabled,omitempty"`
	DigestEnabled       *bool   `json:"digest_enabled,omitempty"`
}

type SaveUserAIConfigInput = UserAIConfigUpdate

type CreditPackage struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	PriceCents    int       `json:"price_cents"`
	USDPriceCents int       `json:"usd_price_cents"`
	CreditsAmount int64     `json:"credits_amount"`
	BonusCredits  int64     `json:"bonus_credits"`
	IsActive      bool      `json:"is_active"`
	SortOrder     int       `json:"sort_order"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type PrevPlanSnapshot struct {
	PlanID               string     `json:"plan_id"`
	Status               string     `json:"status"`
	CurrentPeriodStart   time.Time  `json:"current_period_start"`
	CurrentPeriodEnd     *time.Time `json:"current_period_end,omitempty"`
	PaidAmountCents      int        `json:"paid_amount_cents"`
	PaidCurrency         string     `json:"paid_currency"`
	StripeSubscriptionID string     `json:"stripe_subscription_id,omitempty"`
}

type PaymentOrder struct {
	ID                    uuid.UUID       `json:"id"`
	OrderNo               string          `json:"order_no"`
	InvoiceNo             string          `json:"invoice_no,omitempty"`
	UserID                uuid.UUID       `json:"user_id"`
	UserEmail             string          `json:"user_email,omitempty"`
	Provider              string          `json:"provider"`
	Channel               string          `json:"channel"`
	Currency              string          `json:"currency"`
	ProductType           string          `json:"product_type"`
	ProductID             string          `json:"product_id"`
	AmountCents           int             `json:"amount_cents"`
	ProrationCreditCents  int64           `json:"proration_credit_cents,omitempty"`
	CreditsGranted        int64           `json:"credits_granted"`
	PlanDays              int             `json:"plan_days"`
	Status                string          `json:"status"`
	ProviderTradeNo       string          `json:"provider_trade_no,omitempty"`
	StripePaymentIntentID string          `json:"stripe_payment_intent_id,omitempty"`
	ExpectedFromPlanID    string          `json:"expected_from_plan_id,omitempty"`
	ExpectedPeriodEnd     *time.Time      `json:"expected_period_end,omitempty"`
	PrevPlanSnapshot      json.RawMessage `json:"prev_plan_snapshot,omitempty"`
	PayURL                string          `json:"pay_url,omitempty"`
	QRCode                string          `json:"qr_code,omitempty"`
	PaidAt                *time.Time      `json:"paid_at,omitempty"`
	RefundedAt            *time.Time      `json:"refunded_at,omitempty"`
	RefundReason          string          `json:"refund_reason,omitempty"`
	ExpiresAt             time.Time       `json:"expires_at"`
	CreatedAt             time.Time       `json:"created_at"`
}

type RefundOrderOptions struct {
	Force bool `json:"force"`
}

type AdminOrderFilter struct {
	Status   string `json:"status"`
	Provider string `json:"provider,omitempty"`
	Query    string `json:"query"`
	Limit    int    `json:"limit"`
	Offset   int    `json:"offset"`
}

type RedeemCodeRecord struct {
	ID            uuid.UUID  `json:"id"`
	CodeHint      string     `json:"code_hint"`
	BatchLabel    string     `json:"batch_label"`
	RewardType    string     `json:"reward_type"`
	CreditsAmount int64      `json:"credits_amount"`
	PlanID        string     `json:"plan_id"`
	PlanDays      int        `json:"plan_days"`
	MaxUses       int        `json:"max_uses"`
	UsedCount     int        `json:"used_count"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type RedeemCodeFilter struct {
	Query      string `json:"query"`
	BatchLabel string `json:"batch_label"`
	RewardType string `json:"reward_type"`
	Status     string `json:"status"`
	Limit      int    `json:"limit"`
	Offset     int    `json:"offset"`
}

type RedeemCodeUsageRecord struct {
	CodeID      uuid.UUID `json:"code_id"`
	UserID      uuid.UUID `json:"user_id"`
	UserEmail   string    `json:"user_email"`
	DisplayName string    `json:"display_name,omitempty"`
	RedeemedAt  time.Time `json:"redeemed_at"`
}

type RedeemResult struct {
	RewardType    string `json:"reward_type"`
	CreditsAmount int64  `json:"credits_amount,omitempty"`
	PlanID        string `json:"plan_id,omitempty"`
	PlanDays      int    `json:"plan_days,omitempty"`
	BalanceAfter  int64  `json:"balance_after"`
}

type UserEntitlements struct {
	DeploymentMode         string           `json:"deployment_mode"`
	BillingEnabled         bool             `json:"billing_enabled"`
	InGracePeriod          bool             `json:"in_grace_period"`
	Plan                   Plan             `json:"plan"`
	Subscription           UserSubscription `json:"subscription"`
	Wallet                 CreditWallet     `json:"wallet"`
	Buckets                []CreditBucket   `json:"buckets"`
	StorageUsedBytes       int64            `json:"storage_used_bytes"`
	StorageQuotaBytes      int64            `json:"storage_quota_bytes"`
	OnDemandThresholdBytes int64            `json:"ondemand_threshold_bytes"`
	ConnectedAccountsCount int              `json:"connected_accounts_count"`
}

type PlanChangePreview struct {
	CurrentPlanID        string     `json:"current_plan_id"`
	TargetPlanID         string     `json:"target_plan_id"`
	BillingCycle         string     `json:"billing_cycle"`
	Currency             string     `json:"currency,omitempty"`
	ChangeType           string     `json:"change_type"` // "new" | "renew" | "upgrade" | "downgrade" | "same"
	BasePriceCents       int        `json:"base_price_cents"`
	ProrationCreditCents int64      `json:"proration_credit_cents"`
	PayableCents         int        `json:"payable_cents"`
	RemainingDays        int        `json:"remaining_days"`
	EffectiveAt          *time.Time `json:"effective_at,omitempty"`
	EffectiveImmediate   bool       `json:"effective_immediate"`
	TargetPlanDays       int        `json:"target_plan_days"`
	ExpectedFromPlanID   string     `json:"expected_from_plan_id,omitempty"`
	ExpectedPeriodEnd    *time.Time `json:"expected_period_end,omitempty"`
}
