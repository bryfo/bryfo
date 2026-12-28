//go:build !local_lite

package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
	"github.com/stripe/stripe-go/v82"
	"github.com/stripe/stripe-go/v82/webhook"
)

// StripeCheckoutRequest 描述创建 Stripe Checkout 会话的请求参数。
type StripeCheckoutRequest struct {
	UserEmail   string `json:"user_email,omitempty"`
	ProductType string `json:"product_type"` // "credits_pack" | "plan_monthly" | "plan_yearly"
	ProductID   string `json:"product_id"`
	SuccessURL  string `json:"success_url,omitempty"`
	CancelURL   string `json:"cancel_url,omitempty"`
}

// StripeSessionResult 表示 Stripe Checkout 或 Customer Portal 会话响应。
type StripeSessionResult struct {
	SessionID string `json:"session_id"`
	URL       string `json:"url"`
	OrderNo   string `json:"order_no,omitempty"`
}

// stripeWebhookStore 抽象 Stripe Webhook 落库与状态变更操作，便于单测无外网、无 DB 精确验证幂等与分支。
type stripeWebhookStore interface {
	LinkCustomerAndSubscription(ctx context.Context, userID uuid.UUID, customerID, subscriptionID string) error
	FulfillCheckoutOrder(ctx context.Context, orderNo, providerTradeNo, currency string, paidCents int64, source string) error
	ProcessRenewalInvoice(ctx context.Context, invoiceID, customerID, subscriptionID, planID, paymentIntentID, currency string, billingReason stripe.InvoiceBillingReason, amountPaid int64, periodEndUnix int64) error
	SyncSubscription(ctx context.Context, customerID, subscriptionID string, fallbackUserID uuid.UUID, planID string, status stripe.SubscriptionStatus, cancelAtPeriodEnd bool, periodEndUnix int64) error
	DeleteSubscription(ctx context.Context, customerID, subscriptionID string, fallbackUserID uuid.UUID) error
	RefundByCharge(ctx context.Context, chargeID, paymentIntentID, metadataOrderNo, reason string) error
	PartialRefundByCharge(ctx context.Context, chargeID, paymentIntentID, metadataOrderNo string, totalAmountCents, refundedAmountCents int64, reason string) error
}

var newStripeClient = func(secretKey string) *stripe.Client {
	return stripe.NewClient(strings.TrimSpace(secretKey))
}

func normalizeStripeCurrency(raw string) string {
	c := strings.ToLower(strings.TrimSpace(raw))
	if c == "" {
		return "usd"
	}
	return c
}

// resolveSameOriginAppURL 校验前端或管理员配置的跳转 URL 必须与 AppPublicURL 同源（允许 "/" 开头的站内相对路径，拦截开放重定向）。
func resolveSameOriginAppURL(rawTarget, appPublicURL, fieldName string) (string, error) {
	target := strings.TrimSpace(rawTarget)
	if target == "" {
		return "", nil
	}
	appBase := strings.TrimRight(strings.TrimSpace(appPublicURL), "/")
	if strings.HasPrefix(target, "/") {
		if strings.HasPrefix(target, "//") {
			return "", fmt.Errorf("invalid protocol-relative %s", fieldName)
		}
		if appBase == "" {
			return "", fmt.Errorf("%s cannot be relative when APP_PUBLIC_URL is unset", fieldName)
		}
		return appBase + target, nil
	}
	if _, err := NormalizeEndpointOrigin(target); err != nil {
		return "", fmt.Errorf("invalid %s URL: %w", fieldName, err)
	}
	if appBase != "" && !SameEndpointOrigin(target, appBase) {
		return "", fmt.Errorf("%s must share the same scheme://host:port origin as APP_PUBLIC_URL", fieldName)
	}
	return target, nil
}

func extractStripeObjectID(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var idStr string
	if err := json.Unmarshal(raw, &idStr); err == nil {
		return strings.TrimSpace(idStr)
	}
	var obj struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return strings.TrimSpace(obj.ID)
	}
	return ""
}

// GetStripeConfig 从 PaymentGatewayConfig（已合并 system_settings 与 .env 回退值）读取 Stripe 配置。
func (s *Service) GetStripeConfig(ctx context.Context) (StripeConfig, error) {
	gw, err := s.GetPaymentGatewayConfig(ctx)
	if err != nil {
		return StripeConfig{}, err
	}
	sc := gw.Stripe
	sc.Currency = normalizeStripeCurrency(sc.Currency)
	return sc, nil
}

// CreateStripeCheckoutSession 为套餐订阅或点数包充值创建 Stripe Checkout Session（30m 过期对齐 + 同源跳转校验 + 币种落库）。
func (s *Service) CreateStripeCheckoutSession(ctx context.Context, userID uuid.UUID, req StripeCheckoutRequest) (*StripeSessionResult, error) {
	if !s.IsEnabled() {
		return nil, ErrBillingDisabled
	}
	if s.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	scfg, err := s.GetStripeConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !scfg.Enabled || strings.TrimSpace(scfg.SecretKey) == "" {
		return nil, ErrPaymentProviderOff
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return nil, err
	}

	orderCurrency := strings.ToUpper(normalizeStripeCurrency(scfg.Currency))
	isPlanOrder := req.ProductType == "plan_monthly" || req.ProductType == "plan_yearly"

	// 清理超时 pending 订单并前置校验并发未付订单上限（套餐订单会在落库事务内作废此前所有待付套餐单）
	_, _ = s.db.Exec(ctx, `UPDATE payment_orders SET status = 'expired' WHERE user_id = $1 AND status = 'pending' AND expires_at <= now()`, userID)
	var pendingCount int
	pendingCountSQL := `SELECT COUNT(*) FROM payment_orders WHERE user_id = $1 AND status = 'pending' AND expires_at > now()`
	if isPlanOrder {
		pendingCountSQL += ` AND product_type NOT IN ('plan_monthly', 'plan_yearly')`
	}
	if err := s.db.QueryRow(ctx, pendingCountSQL, userID).Scan(&pendingCount); err != nil {
		return nil, err
	}
	if pendingCount >= maxPendingOrdersPerUser {
		return nil, ErrTooManyPendingOrders
	}

	var (
		amountCents          int
		prorationCreditCents int64
		creditsGranted       int64
		planDays             int
		defaultCycleDays     int
		productTitle         string
		recurringInterval    string
		expectedFromPlanID   string
		expectedPeriodEnd    *time.Time
	)
	switch req.ProductType {
	case "credits_pack":
		var pkg CreditPackage
		err := s.db.QueryRow(ctx, `
			SELECT id, name, price_cents, usd_price_cents, credits_amount, bonus_credits
			FROM credit_packages WHERE id = $1 AND is_active = TRUE
		`, req.ProductID).Scan(&pkg.ID, &pkg.Name, &pkg.PriceCents, &pkg.USDPriceCents, &pkg.CreditsAmount, &pkg.BonusCredits)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPackageNotFound
		}
		if err != nil {
			return nil, err
		}
		amountCents = packagePriceForCurrency(pkg, orderCurrency)
		creditsGranted = pkg.CreditsAmount + pkg.BonusCredits
		productTitle = "Bryfo " + pkg.Name
	case "plan_monthly", "plan_yearly":
		plan, err := s.GetPlan(ctx, req.ProductID)
		if err != nil {
			return nil, err
		}
		if !plan.IsActive || plan.ID == "free" {
			return nil, fmt.Errorf("%w: plan %q is not purchasable", ErrPlanNotFound, plan.ID)
		}
		cycle := "monthly"
		recurringInterval = "month"
		defaultCycleDays = 30
		planDays = 30
		productTitle = fmt.Sprintf("Bryfo %s (Monthly)", plan.Name)
		if req.ProductType == "plan_yearly" {
			cycle = "yearly"
			recurringInterval = "year"
			defaultCycleDays = 365
			planDays = 365
			productTitle = fmt.Sprintf("Bryfo %s (Yearly)", plan.Name)
		}
		preview, err := s.PreviewPlanChangeWithCurrency(ctx, userID, plan.ID, cycle, orderCurrency)
		if err != nil {
			return nil, err
		}
		if preview.ChangeType == "downgrade" {
			return nil, fmt.Errorf("%w: use scheduled downgrade instead of immediate stripe checkout for lower plan", ErrInvalidPlanChange)
		}
		amountCents = preview.PayableCents
		prorationCreditCents = preview.ProrationCreditCents
		if preview.TargetPlanDays > 0 {
			planDays = preview.TargetPlanDays
		}
		expectedFromPlanID = preview.ExpectedFromPlanID
		expectedPeriodEnd = preview.ExpectedPeriodEnd
		if amountCents <= 0 {
			return nil, fmt.Errorf("plan %q is not purchasable", plan.ID)
		}
	default:
		return nil, fmt.Errorf("invalid product_type %q", req.ProductType)
	}

	appURL := ""
	if s.cfg != nil {
		appURL = strings.TrimRight(strings.TrimSpace(s.cfg.AppPublicURL), "/")
	}

	orderNo := generateOrderNo()
	invoiceNo := generateInvoiceNo()

	rawSuccess := strings.TrimSpace(req.SuccessURL)
	if rawSuccess == "" {
		rawSuccess = strings.TrimSpace(scfg.SuccessURL)
	}
	successURL, err := resolveSameOriginAppURL(rawSuccess, appURL, "success_url")
	if err != nil {
		return nil, err
	}
	if successURL == "" && appURL != "" {
		successURL = appURL + "/billing?stripe=success&order=" + url.QueryEscape(orderNo)
	}

	rawCancel := strings.TrimSpace(req.CancelURL)
	if rawCancel == "" {
		rawCancel = strings.TrimSpace(scfg.CancelURL)
	}
	cancelURL, err := resolveSameOriginAppURL(rawCancel, appURL, "cancel_url")
	if err != nil {
		return nil, err
	}
	if cancelURL == "" && appURL != "" {
		cancelURL = appURL + "/billing?stripe=cancel&order=" + url.QueryEscape(orderNo)
	}

	var stripeCustomerID, userEmail string
	_ = s.db.QueryRow(ctx, `SELECT COALESCE(stripe_customer_id, '') FROM user_subscriptions WHERE user_id = $1`, userID).Scan(&stripeCustomerID)
	_ = s.db.QueryRow(ctx, `SELECT COALESCE(email, '') FROM users WHERE id = $1`, userID).Scan(&userEmail)
	if strings.TrimSpace(req.UserEmail) != "" {
		userEmail = strings.TrimSpace(req.UserEmail)
	}

	client := newStripeClient(scfg.SecretKey)
	if stripeCustomerID == "" {
		custParams := &stripe.CustomerCreateParams{
			Metadata: map[string]string{"user_id": userID.String()},
		}
		if userEmail != "" {
			custParams.Email = stripe.String(userEmail)
		}
		cust, cerr := client.V1Customers.Create(ctx, custParams)
		if cerr != nil {
			return nil, fmt.Errorf("stripe.Customers.Create: %w", cerr)
		}
		stripeCustomerID = cust.ID
		_, _ = s.db.Exec(ctx, `UPDATE user_subscriptions SET stripe_customer_id = $2, updated_at = now() WHERE user_id = $1`, userID, stripeCustomerID)
	}

	// 存在升级折算抵扣或顺延天数时走一次性 payment 模式避免把折后价/变长周期锁定为未来自动续费价格
	mode := string(stripe.CheckoutSessionModePayment)
	var recurring *stripe.CheckoutSessionCreateLineItemPriceDataRecurringParams
	if recurringInterval != "" && prorationCreditCents == 0 && planDays == defaultCycleDays {
		mode = string(stripe.CheckoutSessionModeSubscription)
		recurring = &stripe.CheckoutSessionCreateLineItemPriceDataRecurringParams{
			Interval: stripe.String(recurringInterval),
		}
	}

	meta := map[string]string{
		"order_no":        orderNo,
		"user_id":         userID.String(),
		"product_type":    req.ProductType,
		"product_id":      req.ProductID,
		"plan_id":         req.ProductID,
		"plan_days":       strconv.Itoa(planDays),
		"credits_granted": strconv.FormatInt(creditsGranted, 10),
	}

	now := time.Now().UTC()
	stripeExpiresAt := now.Add(30*time.Minute + 30*time.Second).Unix()
	orderExpiresAt := now.Add(30 * time.Minute)

	params := &stripe.CheckoutSessionCreateParams{
		Mode:              stripe.String(mode),
		Customer:          stripe.String(stripeCustomerID),
		ClientReferenceID: stripe.String(orderNo),
		SuccessURL:        stripe.String(successURL),
		CancelURL:         stripe.String(cancelURL),
		ExpiresAt:         stripe.Int64(stripeExpiresAt),
		Metadata:          meta,
		LineItems: []*stripe.CheckoutSessionCreateLineItemParams{
			{
				Quantity: stripe.Int64(1),
				PriceData: &stripe.CheckoutSessionCreateLineItemPriceDataParams{
					Currency:   stripe.String(scfg.Currency),
					UnitAmount: stripe.Int64(int64(amountCents)),
					ProductData: &stripe.CheckoutSessionCreateLineItemPriceDataProductDataParams{
						Name: stripe.String(productTitle),
					},
					Recurring: recurring,
				},
			},
		},
	}
	if mode == string(stripe.CheckoutSessionModeSubscription) {
		params.SubscriptionData = &stripe.CheckoutSessionCreateSubscriptionDataParams{
			Metadata: meta,
		}
	} else {
		params.PaymentIntentData = &stripe.CheckoutSessionCreatePaymentIntentDataParams{
			Metadata: meta,
		}
	}

	sess, err := client.V1CheckoutSessions.Create(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("stripe.CheckoutSessions.Create: %w", err)
	}

	tradeNo := sess.ID
	stripePI := ""
	if sess.PaymentIntent != nil && sess.PaymentIntent.ID != "" {
		stripePI = strings.TrimSpace(sess.PaymentIntent.ID)
		tradeNo = stripePI
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	curSnap, err := loadSubscriptionSnapshotTx(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if isPlanOrder {
		if prorationCreditCents > 0 && !sameSubscriptionAnchor(curSnap.PlanID, curSnap.CurrentPeriodEnd, expectedFromPlanID, expectedPeriodEnd) {
			return nil, fmt.Errorf("%w: %w", ErrInvalidPlanChange, ErrProrationStateChanged)
		}
		expectedFromPlanID = strings.TrimSpace(curSnap.PlanID)
		if expectedFromPlanID == "" {
			expectedFromPlanID = "free"
		}
		expectedPeriodEnd = curSnap.CurrentPeriodEnd

		if _, err := tx.Exec(ctx, `
			UPDATE payment_orders
			SET status = 'expired'
			WHERE user_id = $1
			  AND status = 'pending'
			  AND product_type IN ('plan_monthly', 'plan_yearly')
		`, userID); err != nil {
			return nil, err
		}
	}

	var txPending int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM payment_orders WHERE user_id = $1 AND status = 'pending' AND expires_at > now()
	`, userID).Scan(&txPending); err != nil {
		return nil, err
	}
	if txPending >= maxPendingOrdersPerUser {
		return nil, ErrTooManyPendingOrders
	}

	var expPlanArg *string
	if expectedFromPlanID != "" {
		v := expectedFromPlanID
		expPlanArg = &v
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO payment_orders (
			order_no, invoice_no, user_id, provider, channel, currency, product_type, product_id,
			amount_cents, proration_credit_cents, credits_granted, plan_days,
			expected_from_plan_id, expected_period_end, stripe_payment_intent_id,
			status, provider_trade_no, pay_url, expires_at
		) VALUES ($1,$2,$3,'stripe','card',$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'pending',$14,$15,$16)
	`, orderNo, invoiceNo, userID, orderCurrency, req.ProductType, req.ProductID, amountCents, prorationCreditCents,
		creditsGranted, planDays, expPlanArg, expectedPeriodEnd, stripePI, tradeNo, sess.URL, orderExpiresAt); err != nil {
		return nil, fmt.Errorf("billing.CreateStripeCheckoutSession: insert order: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &StripeSessionResult{
		SessionID: sess.ID,
		URL:       sess.URL,
		OrderNo:   orderNo,
	}, nil
}

// CreateStripePortalSession 为已绑定 Stripe Customer 的用户生成 Stripe Customer Portal 自助管理链接（强制 ReturnURL 同源校验）。
func (s *Service) CreateStripePortalSession(ctx context.Context, userID uuid.UUID, returnURL string) (*StripeSessionResult, error) {
	if !s.IsEnabled() {
		return nil, ErrBillingDisabled
	}
	if s.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	scfg, err := s.GetStripeConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !scfg.Enabled || strings.TrimSpace(scfg.SecretKey) == "" {
		return nil, ErrPaymentProviderOff
	}

	appURL := ""
	if s.cfg != nil {
		appURL = strings.TrimRight(strings.TrimSpace(s.cfg.AppPublicURL), "/")
	}
	rawRet := strings.TrimSpace(returnURL)
	if rawRet == "" {
		rawRet = strings.TrimSpace(scfg.PortalReturnURL)
	}
	retURL, err := resolveSameOriginAppURL(rawRet, appURL, "return_url")
	if err != nil {
		return nil, err
	}
	if retURL == "" && appURL != "" {
		retURL = appURL + "/billing"
	}

	var customerID string
	err = s.db.QueryRow(ctx, `
		SELECT COALESCE(stripe_customer_id, '') FROM user_subscriptions WHERE user_id = $1
	`, userID).Scan(&customerID)
	if errors.Is(err, pgx.ErrNoRows) || strings.TrimSpace(customerID) == "" {
		return nil, fmt.Errorf("no stripe customer linked to this user")
	}
	if err != nil {
		return nil, err
	}

	client := newStripeClient(scfg.SecretKey)
	ps, err := client.V1BillingPortalSessions.Create(ctx, &stripe.BillingPortalSessionCreateParams{
		Customer:  stripe.String(customerID),
		ReturnURL: stripe.String(retURL),
	})
	if err != nil {
		return nil, fmt.Errorf("stripe.BillingPortalSessions.Create: %w", err)
	}
	return &StripeSessionResult{
		SessionID: ps.ID,
		URL:       ps.URL,
	}, nil
}

// HandleStripeWebhook 验证 Stripe-Signature 并跨版本兼容处理订阅/支付/全额与部分退款事件。
func (s *Service) HandleStripeWebhook(ctx context.Context, payload []byte, sigHeader string) error {
	scfg, err := s.GetStripeConfig(ctx)
	if err != nil {
		return err
	}
	if !scfg.Enabled || strings.TrimSpace(scfg.WebhookSecret) == "" {
		return ErrPaymentProviderOff
	}

	secret := strings.TrimSpace(scfg.WebhookSecret)
	event, err := webhook.ConstructEvent(payload, sigHeader, secret)
	if err != nil && strings.Contains(err.Error(), "Received event with API version") {
		event, err = webhook.ConstructEventWithOptions(payload, sigHeader, secret, webhook.ConstructEventOptions{
			IgnoreAPIVersionMismatch: true,
		})
	}
	if err != nil {
		if s.opsSvc != nil {
			s.opsSvc.RecordPaymentCallback("stripe", "invalid", 0)
		}
		return fmt.Errorf("%w: stripe signature verify: %v", ErrInvalidCallback, err)
	}

	store := s.stripeStore()
	if store == nil {
		return fmt.Errorf("database unavailable")
	}

	switch event.Type {
	case stripe.EventTypeCheckoutSessionCompleted:
		var sess stripe.CheckoutSession
		if err := json.Unmarshal(event.Data.Raw, &sess); err != nil {
			return fmt.Errorf("%w: decode checkout.session: %v", ErrInvalidCallback, err)
		}
		if sess.PaymentStatus != stripe.CheckoutSessionPaymentStatusPaid {
			return nil
		}
		if sess.AmountTotal <= 0 {
			return fmt.Errorf("%w: stripe checkout session non-positive amount_total %d", ErrInvalidCallback, sess.AmountTotal)
		}
		sessCurrency := strings.TrimSpace(string(sess.Currency))
		if sessCurrency == "" {
			return fmt.Errorf("%w: stripe checkout session missing currency", ErrInvalidCallback)
		}
		orderNo := strings.TrimSpace(sess.Metadata["order_no"])
		if orderNo == "" {
			orderNo = strings.TrimSpace(sess.ClientReferenceID)
		}
		if orderNo == "" {
			return fmt.Errorf("%w: stripe checkout session missing order_no", ErrInvalidCallback)
		}
		uid, _ := uuid.Parse(strings.TrimSpace(sess.Metadata["user_id"]))
		var custID, subID string
		if sess.Customer != nil {
			custID = strings.TrimSpace(sess.Customer.ID)
		}
		if sess.Subscription != nil {
			subID = strings.TrimSpace(sess.Subscription.ID)
		}
		if uid != uuid.Nil && (custID != "" || subID != "") {
			_ = store.LinkCustomerAndSubscription(ctx, uid, custID, subID)
		}
		tradeNo := sess.ID
		if sess.PaymentIntent != nil && strings.TrimSpace(sess.PaymentIntent.ID) != "" {
			tradeNo = strings.TrimSpace(sess.PaymentIntent.ID)
		}
		return store.FulfillCheckoutOrder(ctx, orderNo, tradeNo, sessCurrency, sess.AmountTotal, "stripe_webhook:"+event.ID)

	case stripe.EventTypeInvoicePaid:
		var inv stripe.Invoice
		if err := json.Unmarshal(event.Data.Raw, &inv); err != nil {
			return fmt.Errorf("%w: decode invoice: %v", ErrInvalidCallback, err)
		}
		if inv.Status != stripe.InvoiceStatusPaid {
			return nil
		}

		// 同时解析 pre-2025 Webhook 顶层字段（subscription / payment_intent / charge / subscription_details / metadata / lines）与 2025 Basil Parent / Payments
		var legacyInv struct {
			Customer            json.RawMessage   `json:"customer"`
			Subscription        json.RawMessage   `json:"subscription"`
			PaymentIntent       json.RawMessage   `json:"payment_intent"`
			Charge              json.RawMessage   `json:"charge"`
			Metadata            map[string]string `json:"metadata"`
			SubscriptionDetails *struct {
				Metadata map[string]string `json:"metadata"`
			} `json:"subscription_details"`
			Payments *struct {
				Data []struct {
					Payment *struct {
						PaymentIntent json.RawMessage `json:"payment_intent"`
						Charge        json.RawMessage `json:"charge"`
					} `json:"payment"`
				} `json:"data"`
			} `json:"payments"`
			Lines *struct {
				Data []struct {
					Subscription json.RawMessage   `json:"subscription"`
					Metadata     map[string]string `json:"metadata"`
					Period       *struct {
						End int64 `json:"end"`
					} `json:"period"`
				} `json:"data"`
			} `json:"lines"`
		}
		_ = json.Unmarshal(event.Data.Raw, &legacyInv)

		var custID, subID, planID, orderNo, piID, chID string
		if inv.Customer != nil {
			custID = strings.TrimSpace(inv.Customer.ID)
		}
		if custID == "" {
			custID = extractStripeObjectID(legacyInv.Customer)
		}
		piID = extractStripeObjectID(legacyInv.PaymentIntent)
		chID = extractStripeObjectID(legacyInv.Charge)
		if legacyInv.Payments != nil {
			for _, pm := range legacyInv.Payments.Data {
				if pm.Payment == nil {
					continue
				}
				if piID == "" {
					piID = extractStripeObjectID(pm.Payment.PaymentIntent)
				}
				if chID == "" {
					chID = extractStripeObjectID(pm.Payment.Charge)
				}
			}
		}
		piOrChargeID := piID
		if piOrChargeID == "" {
			piOrChargeID = chID
		}
		if inv.Parent != nil && inv.Parent.SubscriptionDetails != nil {
			if inv.Parent.SubscriptionDetails.Subscription != nil {
				subID = strings.TrimSpace(inv.Parent.SubscriptionDetails.Subscription.ID)
			}
			planID = strings.TrimSpace(inv.Parent.SubscriptionDetails.Metadata["plan_id"])
			orderNo = strings.TrimSpace(inv.Parent.SubscriptionDetails.Metadata["order_no"])
		}
		if subID == "" {
			subID = extractStripeObjectID(legacyInv.Subscription)
		}
		if legacyInv.SubscriptionDetails != nil {
			if planID == "" {
				planID = strings.TrimSpace(legacyInv.SubscriptionDetails.Metadata["plan_id"])
			}
			if orderNo == "" {
				orderNo = strings.TrimSpace(legacyInv.SubscriptionDetails.Metadata["order_no"])
			}
		}
		if planID == "" {
			planID = strings.TrimSpace(inv.Metadata["plan_id"])
		}
		if planID == "" {
			planID = strings.TrimSpace(legacyInv.Metadata["plan_id"])
		}
		if orderNo == "" {
			orderNo = strings.TrimSpace(inv.Metadata["order_no"])
		}
		if orderNo == "" {
			orderNo = strings.TrimSpace(legacyInv.Metadata["order_no"])
		}

		var periodEnd int64 = inv.PeriodEnd
		if inv.Lines != nil {
			for _, ln := range inv.Lines.Data {
				if ln != nil && ln.Period != nil && ln.Period.End > periodEnd {
					periodEnd = ln.Period.End
				}
			}
		}
		if legacyInv.Lines != nil {
			for _, ln := range legacyInv.Lines.Data {
				if subID == "" {
					subID = extractStripeObjectID(ln.Subscription)
				}
				if planID == "" {
					planID = strings.TrimSpace(ln.Metadata["plan_id"])
				}
				if orderNo == "" {
					orderNo = strings.TrimSpace(ln.Metadata["order_no"])
				}
				if ln.Period != nil && ln.Period.End > periodEnd {
					periodEnd = ln.Period.End
				}
			}
		}

		invCurrency := strings.TrimSpace(string(inv.Currency))
		// 首单 subscription_create 绝不允许落入 ProcessRenewalInvoice 新建二次 STRINV- 订单导致双倍发时长和赠点！
		if inv.BillingReason == stripe.InvoiceBillingReasonSubscriptionCreate {
			if orderNo != "" {
				if invCurrency == "" {
					return fmt.Errorf("%w: stripe invoice missing currency", ErrInvalidCallback)
				}
				tradeRef := inv.ID
				if piOrChargeID != "" {
					tradeRef = piOrChargeID
				}
				return store.FulfillCheckoutOrder(ctx, orderNo, tradeRef, invCurrency, inv.AmountPaid, "stripe_invoice:"+inv.ID)
			}
			return nil
		}
		// 忽略 Customer Portal 变更/取消等产生的 $0 非续费账单，仅允许真实扣款的周期续费进入 ProcessRenewalInvoice。
		if inv.AmountPaid <= 0 || inv.BillingReason != stripe.InvoiceBillingReasonSubscriptionCycle {
			return nil
		}
		if invCurrency == "" {
			return fmt.Errorf("%w: stripe renewal invoice missing currency", ErrInvalidCallback)
		}
		return store.ProcessRenewalInvoice(ctx, inv.ID, custID, subID, planID, piOrChargeID, invCurrency, inv.BillingReason, inv.AmountPaid, periodEnd)

	case stripe.EventTypeCustomerSubscriptionUpdated:
		var sub stripe.Subscription
		if err := json.Unmarshal(event.Data.Raw, &sub); err != nil {
			return fmt.Errorf("%w: decode subscription: %v", ErrInvalidCallback, err)
		}
		var legacySub struct {
			CurrentPeriodEnd int64 `json:"current_period_end"`
		}
		_ = json.Unmarshal(event.Data.Raw, &legacySub)

		var custID string
		if sub.Customer != nil {
			custID = strings.TrimSpace(sub.Customer.ID)
		}
		fallbackUID, _ := uuid.Parse(strings.TrimSpace(sub.Metadata["user_id"]))
		planID := strings.TrimSpace(sub.Metadata["plan_id"])
		var periodEnd int64 = legacySub.CurrentPeriodEnd
		if sub.Items != nil {
			for _, item := range sub.Items.Data {
				if item != nil && item.CurrentPeriodEnd > periodEnd {
					periodEnd = item.CurrentPeriodEnd
				}
			}
		}
		return store.SyncSubscription(ctx, custID, sub.ID, fallbackUID, planID, sub.Status, sub.CancelAtPeriodEnd, periodEnd)

	case stripe.EventTypeCustomerSubscriptionDeleted:
		var sub stripe.Subscription
		if err := json.Unmarshal(event.Data.Raw, &sub); err != nil {
			return fmt.Errorf("%w: decode deleted subscription: %v", ErrInvalidCallback, err)
		}
		var custID string
		if sub.Customer != nil {
			custID = strings.TrimSpace(sub.Customer.ID)
		}
		fallbackUID, _ := uuid.Parse(strings.TrimSpace(sub.Metadata["user_id"]))
		return store.DeleteSubscription(ctx, custID, sub.ID, fallbackUID)

	case stripe.EventTypeChargeRefunded:
		var ch stripe.Charge
		if err := json.Unmarshal(event.Data.Raw, &ch); err != nil {
			return fmt.Errorf("%w: decode charge: %v", ErrInvalidCallback, err)
		}
		if !ch.Refunded && ch.AmountRefunded <= 0 {
			return nil
		}
		var piID string
		if ch.PaymentIntent != nil {
			piID = strings.TrimSpace(ch.PaymentIntent.ID)
		}
		orderNo := strings.TrimSpace(ch.Metadata["order_no"])
		isFullRefund := ch.Refunded || (ch.Amount > 0 && ch.AmountRefunded >= ch.Amount)
		if isFullRefund {
			return store.RefundByCharge(ctx, ch.ID, piID, orderNo, "stripe_charge_refunded:"+ch.ID)
		}
		return store.PartialRefundByCharge(ctx, ch.ID, piID, orderNo, ch.Amount, ch.AmountRefunded, "stripe_partial_refund:"+ch.ID)

	default:
		return nil
	}
}

func (s *Service) stripeStore() stripeWebhookStore {
	if s == nil {
		return nil
	}
	if s.stripeTestStore != nil {
		return s.stripeTestStore
	}
	if s.db == nil {
		return nil
	}
	return &pgStripeStore{s: s}
}

type pgStripeStore struct {
	s *Service
}

func (p *pgStripeStore) LinkCustomerAndSubscription(ctx context.Context, userID uuid.UUID, customerID, subscriptionID string) error {
	if p.s.db == nil || userID == uuid.Nil {
		return nil
	}
	_, err := p.s.db.Exec(ctx, `
		UPDATE user_subscriptions
		SET stripe_customer_id = COALESCE(NULLIF($2, ''), stripe_customer_id),
		    stripe_subscription_id = COALESCE(NULLIF($3, ''), stripe_subscription_id),
		    updated_at = now()
		WHERE user_id = $1
	`, userID, customerID, subscriptionID)
	return err
}

func (p *pgStripeStore) FulfillCheckoutOrder(ctx context.Context, orderNo, providerTradeNo, currency string, paidCents int64, source string) error {
	return p.s.FulfillOrderForProviderWithCurrency(ctx, "stripe", currency, orderNo, providerTradeNo, paidCents, source)
}

func (p *pgStripeStore) ProcessRenewalInvoice(ctx context.Context, invoiceID, customerID, subscriptionID, planID, paymentIntentID, invoiceCurrency string, billingReason stripe.InvoiceBillingReason, amountPaid int64, periodEndUnix int64) error {
	if p.s.db == nil {
		return fmt.Errorf("database unavailable")
	}
	if amountPaid <= 0 || billingReason != stripe.InvoiceBillingReasonSubscriptionCycle {
		return nil
	}
	currency := strings.ToUpper(strings.TrimSpace(invoiceCurrency))
	if currency != "USD" && currency != "CNY" {
		if p.s.opsSvc != nil {
			p.s.opsSvc.RecordPaymentCallback("stripe", "currency_mismatch", 0)
		}
		return fmt.Errorf("%w: unsupported stripe invoice currency %q", ErrInvalidCallback, invoiceCurrency)
	}
	scfg, _ := p.s.GetStripeConfig(ctx)
	expectedGatewayCur := strings.ToUpper(normalizeStripeCurrency(scfg.Currency))
	cleanInvoiceID := strings.TrimSpace(invoiceID)
	orderNo := "STRINV-" + cleanInvoiceID

	tx, err := p.s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var exists int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM payment_orders WHERE order_no = $1`, orderNo).Scan(&exists); err == nil {
		if strings.TrimSpace(paymentIntentID) != "" {
			_, _ = tx.Exec(ctx, `
				UPDATE payment_orders
				SET stripe_payment_intent_id = $2
				WHERE order_no = $1 AND stripe_payment_intent_id = ''
			`, orderNo, strings.TrimSpace(paymentIntentID))
			_ = tx.Commit(ctx)
		}
		return nil // 幂等重放
	}

	userID, curPlanID, err := p.findUserByStripeTx(ctx, tx, customerID, subscriptionID, uuid.Nil)
	if err != nil {
		return err
	}
	if planID == "" {
		planID = curPlanID
	}
	if planID == "" || planID == "free" {
		return nil
	}
	plan, err := p.s.GetPlan(ctx, planID)
	if err != nil {
		return err
	}

	curSnap, err := loadSubscriptionSnapshotTx(ctx, tx, userID)
	if err != nil {
		return err
	}
	expectedCur := expectedGatewayCur
	if curSnap.PaidAmountCents > 0 && strings.TrimSpace(curSnap.PaidCurrency) != "" {
		expectedCur = strings.ToUpper(strings.TrimSpace(curSnap.PaidCurrency))
	}
	if !strings.EqualFold(currency, expectedCur) {
		if p.s.opsSvc != nil {
			p.s.opsSvc.RecordPaymentCallback("stripe", "currency_mismatch", 0)
		}
		return fmt.Errorf("%w: stripe renewal currency %q != expected %q", ErrInvalidCallback, currency, expectedCur)
	}
	prevSnapJSON, _ := json.Marshal(curSnap)

	now := time.Now().UTC()
	days := 30
	productType := "plan_monthly"
	var exactPeriodEnd *time.Time
	if periodEndUnix > 0 {
		pe := time.Unix(periodEndUnix, 0).UTC()
		if pe.After(now) {
			exactPeriodEnd = &pe
			remDays := int(pe.Sub(now).Hours()/24.0 + 0.5)
			if remDays > 180 {
				days = 365
				productType = "plan_yearly"
			} else if remDays > 0 {
				days = remDays
			}
		}
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO payment_orders (
			order_no, invoice_no, user_id, provider, channel, currency, product_type, product_id,
			amount_cents, credits_granted, plan_days, status, provider_trade_no, stripe_payment_intent_id,
			prev_plan_snapshot, paid_at
		) VALUES ($1,$2,$3,'stripe','card',$4,$5,$6,$7,0,$8,'paid',$9,$10,$11,now())
		ON CONFLICT (order_no) DO NOTHING
	`, orderNo, generateInvoiceNo(), userID, currency, productType, plan.ID, int(amountPaid), days,
		cleanInvoiceID, strings.TrimSpace(paymentIntentID), prevSnapJSON)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}

	idempKey := "order:" + orderNo
	if err := p.s.setUserPlanWithPaymentTx(ctx, tx, userID, plan, days, idempKey, int(amountPaid), currency); err != nil {
		return err
	}
	// 直接对齐 Stripe Invoice 的精确 period_end，消除在旧 current_period_end 上累加天数产生的正向漂移
	if exactPeriodEnd != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE user_subscriptions
			SET current_period_end = $2, updated_at = now()
			WHERE user_id = $1
		`, userID, *exactPeriodEnd); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if p.s.opsSvc != nil {
		p.s.opsSvc.RecordPaymentCallbackWithCurrency("stripe", "paid", currency, amountPaid)
	}
	p.s.emitBillingUpdated(ctx, userID)
	return nil
}

func (p *pgStripeStore) SyncSubscription(ctx context.Context, customerID, subscriptionID string, fallbackUserID uuid.UUID, planID string, status stripe.SubscriptionStatus, cancelAtPeriodEnd bool, periodEndUnix int64) error {
	if p.s.db == nil {
		return fmt.Errorf("database unavailable")
	}
	tx, err := p.s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	userID, curPlanID, err := p.findUserByStripeTx(ctx, tx, customerID, subscriptionID, fallbackUserID)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	var periodEnd *time.Time
	if periodEndUnix > 0 {
		t := time.Unix(periodEndUnix, 0).UTC()
		periodEnd = &t
	}

	switch status {
	case stripe.SubscriptionStatusActive, stripe.SubscriptionStatusTrialing:
		targetPlan := curPlanID
		if planID != "" && planID != "free" {
			if _, perr := p.s.GetPlan(ctx, planID); perr == nil {
				targetPlan = planID
			}
		}
		var scheduled *string
		if cancelAtPeriodEnd {
			freeStr := "free"
			scheduled = &freeStr
		}
		if _, err := tx.Exec(ctx, `
			UPDATE user_subscriptions
			SET plan_id = $2,
			    status = 'active',
			    current_period_end = COALESCE($3, current_period_end),
			    grace_period_end = NULL,
			    scheduled_plan_id = $4,
			    stripe_customer_id = COALESCE(NULLIF($5, ''), stripe_customer_id),
			    stripe_subscription_id = COALESCE(NULLIF($6, ''), stripe_subscription_id),
			    expiry_reminded_stage = 0,
			    updated_at = $7
			WHERE user_id = $1
		`, userID, targetPlan, periodEnd, scheduled, customerID, subscriptionID, now); err != nil {
			return err
		}
	case stripe.SubscriptionStatusPastDue, stripe.SubscriptionStatusUnpaid, stripe.SubscriptionStatusPaused:
		graceEnd := now.Add(defaultGracePeriodDays * 24 * time.Hour)
		if _, err := tx.Exec(ctx, `
			UPDATE user_subscriptions
			SET status = 'expired',
			    grace_period_end = COALESCE(grace_period_end, $2),
			    updated_at = $3
			WHERE user_id = $1
		`, userID, graceEnd, now); err != nil {
			return err
		}
	case stripe.SubscriptionStatusCanceled, stripe.SubscriptionStatusIncompleteExpired:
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
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	p.s.emitBillingUpdated(ctx, userID)
	return nil
}

func (p *pgStripeStore) DeleteSubscription(ctx context.Context, customerID, subscriptionID string, fallbackUserID uuid.UUID) error {
	return p.SyncSubscription(ctx, customerID, subscriptionID, fallbackUserID, "free", stripe.SubscriptionStatusCanceled, false, 0)
}

func (p *pgStripeStore) findStripeOrderNo(ctx context.Context, chargeID, paymentIntentID, metadataOrderNo string) (string, error) {
	orderNo := strings.TrimSpace(metadataOrderNo)
	if orderNo != "" {
		return orderNo, nil
	}
	ch := strings.TrimSpace(chargeID)
	pi := strings.TrimSpace(paymentIntentID)
	if ch == "" && pi == "" {
		return "", nil
	}
	var found string
	err := p.s.db.QueryRow(ctx, `
		SELECT order_no FROM payment_orders
		WHERE provider = 'stripe'
		  AND (
		    ($1 <> '' AND (provider_trade_no = $1 OR stripe_payment_intent_id = $1))
		    OR ($2 <> '' AND (provider_trade_no = $2 OR stripe_payment_intent_id = $2))
		  )
		ORDER BY created_at DESC
		LIMIT 1
	`, ch, pi).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return found, err
}

func (p *pgStripeStore) RefundByCharge(ctx context.Context, chargeID, paymentIntentID, metadataOrderNo, reason string) error {
	if p.s.db == nil {
		return fmt.Errorf("database unavailable")
	}
	orderNo, err := p.findStripeOrderNo(ctx, chargeID, paymentIntentID, metadataOrderNo)
	if err != nil || orderNo == "" {
		return err
	}
	// Stripe 网关侧已完成全额退款，使用 Force: true 确保账单与剩余点数强制追回并记差额
	_, err = p.s.AdminRefundOrderWithOptions(ctx, orderNo, reason, RefundOrderOptions{Force: true})
	if errors.Is(err, ErrOrderNotRefundable) || errors.Is(err, ErrOrderNotFound) {
		return nil // 幂等忽略已退款或非本系统订单
	}
	return err
}

func (p *pgStripeStore) PartialRefundByCharge(ctx context.Context, chargeID, paymentIntentID, metadataOrderNo string, totalAmountCents, refundedAmountCents int64, reason string) error {
	if p.s.db == nil || totalAmountCents <= 0 || refundedAmountCents <= 0 {
		return nil
	}
	orderNo, err := p.findStripeOrderNo(ctx, chargeID, paymentIntentID, metadataOrderNo)
	if err != nil || orderNo == "" {
		return err
	}

	tx, err := p.s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		userID         uuid.UUID
		productType    string
		creditsGranted int64
		status         string
	)
	err = tx.QueryRow(ctx, `
		SELECT user_id, product_type, credits_granted, status
		FROM payment_orders
		WHERE order_no = $1
		FOR UPDATE
	`, orderNo).Scan(&userID, &productType, &creditsGranted, &status)
	if errors.Is(err, pgx.ErrNoRows) || status != "paid" {
		return nil
	}
	if err != nil {
		return err
	}

	// 部分退款绝不把整张订单置为 refunded；对充值包按累计退款金额占订单总额比例幂等扣回 paid_credits
	if productType == "credits_pack" && creditsGranted > 0 {
		idempKey := fmt.Sprintf("partial_refund:%s:%d", orderNo, refundedAmountCents)
		var existing int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM credit_ledger WHERE idempotency_key = $1`, idempKey).Scan(&existing); err == nil {
			return nil
		}

		targetClaw := decimal.NewFromInt(creditsGranted).
			Mul(decimal.NewFromInt(refundedAmountCents)).
			Div(decimal.NewFromInt(totalAmountCents)).
			Floor().IntPart()

		var alreadyClawed int64
		_ = tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(-delta_credits), 0)
			FROM credit_ledger
			WHERE user_id = $1 AND ref_id = $2 AND reason = 'order_partial_refund' AND delta_credits < 0
		`, userID, orderNo).Scan(&alreadyClawed)

		deltaToClaw := targetClaw - alreadyClawed
		if deltaToClaw > 0 {
			now := time.Now().UTC()
			var paid int64
			if err := tx.QueryRow(ctx, `SELECT paid_credits FROM credit_wallets WHERE user_id = $1 FOR UPDATE`, userID).Scan(&paid); err == nil {
				actualClaw := deltaToClaw
				if actualClaw > paid {
					actualClaw = paid
				}
				shortfall := deltaToClaw - actualClaw
				var activeBonus int64
				_ = tx.QueryRow(ctx, `
					SELECT COALESCE(SUM(remaining_credits), 0)
					FROM credit_buckets
					WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > $2
				`, userID, now).Scan(&activeBonus)
				newPaid := paid - actualClaw
				balanceAfter := newPaid + activeBonus
				if _, err := tx.Exec(ctx, `
					UPDATE credit_wallets SET paid_credits = $1, bonus_credits = $2, updated_at = $3 WHERE user_id = $4
				`, newPaid, activeBonus, now, userID); err != nil {
					return err
				}
				metaBytes, _ := json.Marshal(map[string]any{
					"order_no":              orderNo,
					"reason":                reason,
					"refunded_amount_cents": refundedAmountCents,
					"total_amount_cents":    totalAmountCents,
					"clawed_back_credits":   actualClaw,
					"unrecovered_credits":   shortfall,
				})
				if _, err := tx.Exec(ctx, `
					INSERT INTO credit_ledger (user_id, delta_credits, balance_after, pool, reason, ref_id, idempotency_key, meta_json)
					VALUES ($1, $2, $3, 'paid', 'order_partial_refund', $4, $5, $6)
					ON CONFLICT (idempotency_key) DO NOTHING
				`, userID, -actualClaw, balanceAfter, orderNo, idempKey, metaBytes); err != nil {
					return err
				}
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	p.s.emitBillingUpdated(ctx, userID)
	return nil
}

func (p *pgStripeStore) findUserByStripeTx(ctx context.Context, tx pgx.Tx, customerID, subscriptionID string, fallbackUserID uuid.UUID) (uuid.UUID, string, error) {
	var uid uuid.UUID
	var planID string
	if subscriptionID != "" {
		err := tx.QueryRow(ctx, `
			SELECT user_id, plan_id FROM user_subscriptions WHERE stripe_subscription_id = $1 FOR UPDATE
		`, subscriptionID).Scan(&uid, &planID)
		if err == nil {
			return uid, planID, nil
		}
	}
	if customerID != "" {
		err := tx.QueryRow(ctx, `
			SELECT user_id, plan_id FROM user_subscriptions WHERE stripe_customer_id = $1 FOR UPDATE
		`, customerID).Scan(&uid, &planID)
		if err == nil {
			return uid, planID, nil
		}
	}
	if fallbackUserID != uuid.Nil {
		err := tx.QueryRow(ctx, `
			SELECT user_id, plan_id FROM user_subscriptions WHERE user_id = $1 FOR UPDATE
		`, fallbackUserID).Scan(&uid, &planID)
		if err == nil {
			return uid, planID, nil
		}
	}
	return uuid.Nil, "", fmt.Errorf("stripe subscription user not found (customer=%s, sub=%s)", customerID, subscriptionID)
}
