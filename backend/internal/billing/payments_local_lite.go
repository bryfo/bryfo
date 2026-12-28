//go:build local_lite

package billing

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
)

// ErrPaymentUnavailableInLocalLite is returned when payment gateways are invoked in local_lite builds.
var ErrPaymentUnavailableInLocalLite = errors.New("payment gateways are unavailable in local_lite builds")

type EPayConfig struct {
	Enabled    bool   `json:"enabled"`
	GatewayURL string `json:"gateway_url"`
	PID        string `json:"pid"`
	Key        string `json:"key,omitempty"`
	HasKey     bool   `json:"has_key"`
	NotifyURL  string `json:"notify_url"`
	ReturnURL  string `json:"return_url"`
}

type AlipayConfig struct {
	Enabled            bool   `json:"enabled"`
	IsProd             bool   `json:"is_prod"`
	AppID              string `json:"app_id"`
	PrivateKey         string `json:"private_key,omitempty"`
	HasPrivateKey      bool   `json:"has_private_key"`
	AlipayPublicKey    string `json:"alipay_public_key,omitempty"`
	HasAlipayPublicKey bool   `json:"has_alipay_public_key"`
	NotifyURL          string `json:"notify_url"`
	ReturnURL          string `json:"return_url"`
}

type WxPayConfig struct {
	Enabled       bool   `json:"enabled"`
	MchID         string `json:"mch_id"`
	AppID         string `json:"app_id"`
	SerialNo      string `json:"serial_no"`
	APIv3Key      string `json:"apiv3_key,omitempty"`
	HasAPIv3Key   bool   `json:"has_apiv3_key"`
	PrivateKey    string `json:"private_key,omitempty"`
	HasPrivateKey bool   `json:"has_private_key"`
	NotifyURL     string `json:"notify_url"`
}

type StripeConfig struct {
	Enabled          bool   `json:"enabled"`
	SecretKey        string `json:"secret_key,omitempty"`
	HasSecretKey     bool   `json:"has_secret_key"`
	PublishableKey   string `json:"publishable_key"`
	WebhookSecret    string `json:"webhook_secret,omitempty"`
	HasWebhookSecret bool   `json:"has_webhook_secret"`
	Currency         string `json:"currency"`
	SuccessURL       string `json:"success_url,omitempty"`
	CancelURL        string `json:"cancel_url,omitempty"`
	PortalReturnURL  string `json:"portal_return_url,omitempty"`
}

type PaymentGatewayConfig struct {
	EPay   EPayConfig   `json:"epay"`
	Alipay AlipayConfig `json:"alipay"`
	WxPay  WxPayConfig  `json:"wxpay"`
	Stripe StripeConfig `json:"stripe"`
}

func (c PaymentGatewayConfig) Masked() PaymentGatewayConfig {
	return c
}

func (c PaymentGatewayConfig) EnabledProviders() []map[string]any {
	return []map[string]any{}
}

type StripeCheckoutRequest struct {
	UserEmail   string `json:"user_email,omitempty"`
	ProductType string `json:"product_type"`
	ProductID   string `json:"product_id"`
	SuccessURL  string `json:"success_url,omitempty"`
	CancelURL   string `json:"cancel_url,omitempty"`
}

type StripeSessionResult struct {
	SessionID string `json:"session_id"`
	URL       string `json:"url"`
	OrderNo   string `json:"order_no,omitempty"`
}

type CreateOrderRequest struct {
	Provider    string `json:"provider"`
	Channel     string `json:"channel"`
	ProductType string `json:"product_type"`
	ProductID   string `json:"product_id"`
}

type AdminOverviewDay struct {
	Date            string `json:"date"`
	RevenueCents    int64  `json:"revenue_cents"`
	RevenueCNYCents int64  `json:"revenue_cny_cents"`
	RevenueUSDCents int64  `json:"revenue_usd_cents"`
	CreditsUsed     int64  `json:"credits_used"`
	NewUsers        int64  `json:"new_users"`
}

type AdminOverview struct {
	DeploymentMode        string             `json:"deployment_mode"`
	BillingEnabled        bool               `json:"billing_enabled"`
	TotalUsers            int64              `json:"total_users"`
	ActiveMailAccounts    int64              `json:"active_mail_accounts"`
	AIRequests7d          int64              `json:"ai_requests_7d"`
	CreditsCharged7d      int64              `json:"credits_charged_7d"`
	Revenue30dCents       int64              `json:"revenue_30d_cents"`
	Revenue30dCNYCents    int64              `json:"revenue_30d_cny_cents"`
	Revenue30dUSDCents    int64              `json:"revenue_30d_usd_cents"`
	TotalStorageUsedBytes int64              `json:"total_storage_used_bytes"`
	RemoteAttachmentsCnt  int64              `json:"remote_attachments_count"`
	Trend                 []AdminOverviewDay `json:"trend"`
}

type stripeWebhookStore interface{}

func (*Service) GetPaymentGatewayConfig(context.Context) (PaymentGatewayConfig, error) {
	return PaymentGatewayConfig{}, nil
}

func (*Service) GetMaskedPaymentGatewayConfig(context.Context) (PaymentGatewayConfig, error) {
	return PaymentGatewayConfig{}, nil
}

func (*Service) SavePaymentGatewayConfig(context.Context, PaymentGatewayConfig) (PaymentGatewayConfig, error) {
	return PaymentGatewayConfig{}, ErrPaymentUnavailableInLocalLite
}

func (*Service) GetStripeConfig(context.Context) (StripeConfig, error) {
	return StripeConfig{}, nil
}

func (*Service) CreateStripeCheckoutSession(context.Context, uuid.UUID, StripeCheckoutRequest) (*StripeSessionResult, error) {
	return nil, ErrPaymentUnavailableInLocalLite
}

func (*Service) CreateStripePortalSession(context.Context, uuid.UUID, string) (*StripeSessionResult, error) {
	return nil, ErrPaymentUnavailableInLocalLite
}

func (*Service) HandleStripeWebhook(context.Context, []byte, string) error {
	return ErrPaymentUnavailableInLocalLite
}

func (*Service) ListCreditPackages(context.Context, bool) ([]CreditPackage, error) {
	return []CreditPackage{}, nil
}

func (*Service) UpsertCreditPackage(context.Context, CreditPackage) (*CreditPackage, error) {
	return nil, ErrPaymentUnavailableInLocalLite
}

func (*Service) CreatePaymentOrder(context.Context, uuid.UUID, CreateOrderRequest) (*PaymentOrder, error) {
	return nil, ErrPaymentUnavailableInLocalLite
}

func (*Service) GetPaymentOrder(context.Context, uuid.UUID, string) (*PaymentOrder, error) {
	return nil, ErrPaymentUnavailableInLocalLite
}

func (*Service) ListUserOrders(context.Context, uuid.UUID, int, int) ([]PaymentOrder, error) {
	return []PaymentOrder{}, nil
}

func (*Service) GetUserOrderForReceipt(context.Context, uuid.UUID, string) (*PaymentOrder, error) {
	return nil, ErrPaymentUnavailableInLocalLite
}

func (*Service) ListPaymentOrders(context.Context, int, string) ([]PaymentOrder, error) {
	return []PaymentOrder{}, nil
}

func (*Service) ListAdminOrdersPaginated(context.Context, AdminOrderFilter) ([]PaymentOrder, int, error) {
	return []PaymentOrder{}, 0, nil
}

func (*Service) HandlePaymentCallback(context.Context, string, *http.Request) error {
	return ErrPaymentUnavailableInLocalLite
}

func (*Service) FulfillOrder(context.Context, string, string, int64, string) error {
	return ErrPaymentUnavailableInLocalLite
}

func (*Service) FulfillOrderForProvider(context.Context, string, string, string, int64, string) error {
	return ErrPaymentUnavailableInLocalLite
}

func (*Service) FulfillOrderForProviderWithCurrency(context.Context, string, string, string, string, string, int64, string) error {
	return ErrPaymentUnavailableInLocalLite
}

func (*Service) AdminRefundOrder(context.Context, string, string) (*PaymentOrder, error) {
	return nil, ErrPaymentUnavailableInLocalLite
}

func (*Service) AdminRefundOrderWithOptions(context.Context, string, string, RefundOrderOptions) (*PaymentOrder, error) {
	return nil, ErrPaymentUnavailableInLocalLite
}

func (*Service) GetAdminOverview(context.Context, int) (*AdminOverview, error) {
	return nil, ErrPaymentUnavailableInLocalLite
}

func RenderOrderReceiptHTML(*PaymentOrder, string) string {
	return ""
}
