//go:build !local_lite

package billing

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"

	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	"github.com/go-pay/gopay/wechat/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

const paymentGatewaysSettingsKey = "payment_gateways_config"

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

	stripeProvided bool
}

// UnmarshalJSON 记录前端请求体是否显式携带了 "stripe" 对象，防止旧版表单未传 stripe 时静默覆盖清空已启用的 Stripe 配置。
func (c *PaymentGatewayConfig) UnmarshalJSON(data []byte) error {
	type alias PaymentGatewayConfig
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawMap); err == nil {
		if rawStripe, exists := rawMap["stripe"]; exists && strings.TrimSpace(string(rawStripe)) != "" && strings.TrimSpace(string(rawStripe)) != "null" {
			decoded.stripeProvided = true
		}
	}
	*c = PaymentGatewayConfig(decoded)
	return nil
}

func (c PaymentGatewayConfig) populateHasFlags() PaymentGatewayConfig {
	out := c
	out.EPay.HasKey = strings.TrimSpace(c.EPay.Key) != ""
	out.Alipay.HasPrivateKey = strings.TrimSpace(c.Alipay.PrivateKey) != ""
	out.Alipay.HasAlipayPublicKey = strings.TrimSpace(c.Alipay.AlipayPublicKey) != ""
	out.WxPay.HasAPIv3Key = strings.TrimSpace(c.WxPay.APIv3Key) != ""
	out.WxPay.HasPrivateKey = strings.TrimSpace(c.WxPay.PrivateKey) != ""
	out.Stripe.HasSecretKey = strings.TrimSpace(c.Stripe.SecretKey) != ""
	out.Stripe.HasWebhookSecret = strings.TrimSpace(c.Stripe.WebhookSecret) != ""
	out.Stripe.Currency = normalizeStripeCurrency(c.Stripe.Currency)
	return out
}

// Masked 返回适合管理后台回显的脱敏副本（永不向前端明文回传私钥或商户 Key）。
func (c PaymentGatewayConfig) Masked() PaymentGatewayConfig {
	out := c.populateHasFlags()
	out.EPay.Key = ""
	out.Alipay.PrivateKey = ""
	out.Alipay.AlipayPublicKey = ""
	out.WxPay.APIv3Key = ""
	out.WxPay.PrivateKey = ""
	out.Stripe.SecretKey = ""
	out.Stripe.WebhookSecret = ""
	return out
}

// EnabledProviders 返回面向用户收银台展示的可用支付通道清单。
func (c PaymentGatewayConfig) EnabledProviders() []map[string]any {
	list := make([]map[string]any, 0, 4)
	if c.EPay.Enabled && strings.TrimSpace(c.EPay.GatewayURL) != "" && strings.TrimSpace(c.EPay.PID) != "" && strings.TrimSpace(c.EPay.Key) != "" {
		list = append(list, map[string]any{"provider": "epay", "channels": []string{"alipay", "wxpay"}})
	}
	if c.Alipay.Enabled && strings.TrimSpace(c.Alipay.AppID) != "" && strings.TrimSpace(c.Alipay.PrivateKey) != "" {
		list = append(list, map[string]any{"provider": "alipay", "channels": []string{"alipay"}})
	}
	if c.WxPay.Enabled && strings.TrimSpace(c.WxPay.MchID) != "" && strings.TrimSpace(c.WxPay.PrivateKey) != "" && strings.TrimSpace(c.WxPay.APIv3Key) != "" {
		list = append(list, map[string]any{"provider": "wxpay", "channels": []string{"wxpay"}})
	}
	if c.Stripe.Enabled && strings.TrimSpace(c.Stripe.SecretKey) != "" {
		list = append(list, map[string]any{
			"provider":        "stripe",
			"channels":        []string{"card"},
			"publishable_key": strings.TrimSpace(c.Stripe.PublishableKey),
			"currency":        normalizeStripeCurrency(c.Stripe.Currency),
		})
	}
	return list
}

type CheckoutResult struct {
	PayURL string
	QRCode string
}

type PaidNotification struct {
	OrderNo         string
	ProviderTradeNo string
	PaidCents       int64
}

// PaymentProvider 统一收款通道接口，隔离第三方 SDK 与核心账本。
type PaymentProvider interface {
	Name() string
	CreateOrder(ctx context.Context, order *PaymentOrder, productTitle string, cfg PaymentGatewayConfig, appPublicURL string) (*CheckoutResult, error)
	VerifyCallback(r *http.Request, cfg PaymentGatewayConfig) (*PaidNotification, error)
}

func centsToYuanString(cents int) string {
	return decimal.NewFromInt(int64(cents)).Div(decimal.NewFromInt(100)).StringFixed(2)
}

func yuanStringToCents(raw string) (int64, error) {
	d, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("invalid yuan amount %q: %w", raw, err)
	}
	cents := d.Mul(decimal.NewFromInt(100))
	if !cents.IsInteger() || cents.IsNegative() {
		return 0, fmt.Errorf("non-integer or negative cents for %q", raw)
	}
	return cents.IntPart(), nil
}

// ============================================================
// 1. 易支付（标准彩虹易支付协议 MD5 签名 + netguard 安全 HTTP 客户端）
// ============================================================

type epayProvider struct {
	httpClient *http.Client
}

func newEPaySafeHTTPClient() *http.Client {
	return netguard.NewSafeHTTPClient(10*time.Second, false, 3)
}

func (p epayProvider) client() *http.Client {
	if p.httpClient != nil {
		return p.httpClient
	}
	return newEPaySafeHTTPClient()
}

func (epayProvider) Name() string { return "epay" }

func validateSafeExternalPayURL(raw string, requireHTTPS bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("invalid external pay_url returned by payment gateway")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if requireHTTPS {
		if scheme != "https" {
			return "", fmt.Errorf("insecure pay_url scheme %q: https is required in cloud mode", scheme)
		}
	} else if scheme != "https" && scheme != "http" {
		return "", fmt.Errorf("disallowed pay_url scheme %q", scheme)
	}
	return trimmed, nil
}

func signEPayParams(params map[string]string, key string) string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if k == "sign" || k == "sign_type" || strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(params[k])
	}
	b.WriteString(key)
	sum := md5.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func (p epayProvider) CreateOrder(ctx context.Context, order *PaymentOrder, productTitle string, cfg PaymentGatewayConfig, appPublicURL string) (*CheckoutResult, error) {
	ec := cfg.EPay
	if !ec.Enabled || strings.TrimSpace(ec.GatewayURL) == "" || strings.TrimSpace(ec.PID) == "" || strings.TrimSpace(ec.Key) == "" {
		return nil, ErrPaymentProviderOff
	}
	gw := strings.TrimRight(strings.TrimSpace(ec.GatewayURL), "/")
	if err := ValidatePublicURLContext(ctx, gw); err != nil {
		return nil, err
	}

	notifyURL := strings.TrimSpace(ec.NotifyURL)
	if notifyURL == "" && appPublicURL != "" {
		notifyURL = strings.TrimRight(appPublicURL, "/") + "/api/v1/payments/callback/epay"
	}
	returnURL := strings.TrimSpace(ec.ReturnURL)
	if returnURL == "" && appPublicURL != "" {
		returnURL = strings.TrimRight(appPublicURL, "/") + "/billing?order=" + url.QueryEscape(order.OrderNo)
	}
	ch := strings.ToLower(strings.TrimSpace(order.Channel))
	if ch != "wxpay" {
		ch = "alipay"
	}
	params := map[string]string{
		"pid":          strings.TrimSpace(ec.PID),
		"type":         ch,
		"out_trade_no": order.OrderNo,
		"notify_url":   notifyURL,
		"return_url":   returnURL,
		"name":         productTitle,
		"money":        centsToYuanString(order.AmountCents),
	}

	// 当网关显式配置为 /mapi.php 接口模式时，通过 netguard.NewSafeHTTPClient 发起服务端统一下单请求
	if strings.HasSuffix(strings.ToLower(gw), "/mapi.php") {
		params["clientip"] = "127.0.0.1"
		sign := signEPayParams(params, strings.TrimSpace(ec.Key))
		form := url.Values{}
		for k, v := range params {
			form.Set(k, v)
		}
		form.Set("sign", sign)
		form.Set("sign_type", "MD5")

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, gw, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := p.client().Do(httpReq)
		if err != nil {
			return nil, fmt.Errorf("epay.mapi request failed: %w", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var mapiRes struct {
			Code   int    `json:"code"`
			Msg    string `json:"msg"`
			PayURL string `json:"payurl"`
			QRCode string `json:"qrcode"`
		}
		if err := json.Unmarshal(body, &mapiRes); err != nil {
			return nil, fmt.Errorf("epay.mapi decode failed: %w", err)
		}
		if mapiRes.Code != 1 || (strings.TrimSpace(mapiRes.PayURL) == "" && strings.TrimSpace(mapiRes.QRCode) == "") {
			return nil, fmt.Errorf("epay.mapi error: %s", strings.TrimSpace(mapiRes.Msg))
		}
		safePayURL, uErr := validateSafeExternalPayURL(mapiRes.PayURL, false)
		if uErr != nil {
			return nil, fmt.Errorf("epay.mapi invalid payurl: %w", uErr)
		}
		return &CheckoutResult{
			PayURL: safePayURL,
			QRCode: strings.TrimSpace(mapiRes.QRCode),
		}, nil
	}

	sign := signEPayParams(params, strings.TrimSpace(ec.Key))
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	q.Set("sign", sign)
	q.Set("sign_type", "MD5")

	if !strings.HasSuffix(gw, ".php") {
		gw += "/submit.php"
	}
	return &CheckoutResult{PayURL: gw + "?" + q.Encode()}, nil
}

func (epayProvider) VerifyCallback(r *http.Request, cfg PaymentGatewayConfig) (*PaidNotification, error) {
	ec := cfg.EPay
	if !ec.Enabled || strings.TrimSpace(ec.Key) == "" || strings.TrimSpace(ec.PID) == "" {
		return nil, ErrPaymentProviderOff
	}
	if err := r.ParseForm(); err != nil {
		return nil, fmt.Errorf("%w: parse form: %v", ErrInvalidCallback, err)
	}
	params := make(map[string]string, len(r.Form))
	for k, vals := range r.Form {
		if len(vals) > 0 {
			params[k] = vals[0]
		}
	}
	gotPID := strings.TrimSpace(params["pid"])
	wantPID := strings.TrimSpace(ec.PID)
	if gotPID == "" || subtle.ConstantTimeCompare([]byte(gotPID), []byte(wantPID)) != 1 {
		return nil, fmt.Errorf("%w: epay pid mismatch", ErrInvalidCallback)
	}
	if params["trade_status"] != "TRADE_SUCCESS" {
		return nil, fmt.Errorf("%w: trade_status=%q", ErrInvalidCallback, params["trade_status"])
	}
	gotSign := strings.ToLower(strings.TrimSpace(params["sign"]))
	wantSign := signEPayParams(params, strings.TrimSpace(ec.Key))
	if gotSign == "" || subtle.ConstantTimeCompare([]byte(gotSign), []byte(wantSign)) != 1 {
		return nil, fmt.Errorf("%w: epay signature mismatch", ErrInvalidCallback)
	}
	paidCents, err := yuanStringToCents(params["money"])
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidCallback, err)
	}
	orderNo := strings.TrimSpace(params["out_trade_no"])
	if orderNo == "" {
		return nil, fmt.Errorf("%w: missing out_trade_no", ErrInvalidCallback)
	}
	return &PaidNotification{
		OrderNo:         orderNo,
		ProviderTradeNo: strings.TrimSpace(params["trade_no"]),
		PaidCents:       paidCents,
	}, nil
}

// ============================================================
// 2. 支付宝官方（github.com/go-pay/gopay/alipay 当面付扫码，30m 关单对齐）
// ============================================================

type alipayProvider struct{}

func (alipayProvider) Name() string { return "alipay" }

func (alipayProvider) CreateOrder(ctx context.Context, order *PaymentOrder, productTitle string, cfg PaymentGatewayConfig, appPublicURL string) (*CheckoutResult, error) {
	ac := cfg.Alipay
	if !ac.Enabled || strings.TrimSpace(ac.AppID) == "" || strings.TrimSpace(ac.PrivateKey) == "" {
		return nil, ErrPaymentProviderOff
	}
	cli, err := alipay.NewClient(strings.TrimSpace(ac.AppID), strings.TrimSpace(ac.PrivateKey), ac.IsProd)
	if err != nil {
		return nil, fmt.Errorf("alipay.NewClient: %w", err)
	}
	notifyURL := strings.TrimSpace(ac.NotifyURL)
	if notifyURL == "" && appPublicURL != "" {
		notifyURL = strings.TrimRight(appPublicURL, "/") + "/api/v1/payments/callback/alipay"
	}
	if notifyURL != "" {
		cli.SetNotifyUrl(notifyURL)
	}
	bm := make(gopay.BodyMap)
	bm.Set("subject", productTitle).
		Set("out_trade_no", order.OrderNo).
		Set("total_amount", centsToYuanString(order.AmountCents)).
		Set("timeout_express", "30m")

	rsp, err := cli.TradePrecreate(ctx, bm)
	if err != nil {
		return nil, fmt.Errorf("alipay.TradePrecreate: %w", err)
	}
	if rsp == nil || rsp.Response == nil || rsp.Response.QrCode == "" {
		return nil, fmt.Errorf("alipay.TradePrecreate: empty qr_code")
	}
	return &CheckoutResult{QRCode: rsp.Response.QrCode}, nil
}

func (alipayProvider) VerifyCallback(r *http.Request, cfg PaymentGatewayConfig) (*PaidNotification, error) {
	ac := cfg.Alipay
	if !ac.Enabled || strings.TrimSpace(ac.AlipayPublicKey) == "" || strings.TrimSpace(ac.AppID) == "" {
		return nil, ErrPaymentProviderOff
	}
	bm, err := alipay.ParseNotifyToBodyMap(r)
	if err != nil {
		return nil, fmt.Errorf("%w: alipay parse notify: %v", ErrInvalidCallback, err)
	}
	if strings.TrimSpace(bm.GetString("sign")) == "" {
		return nil, fmt.Errorf("%w: alipay missing sign", ErrInvalidCallback)
	}
	signType := strings.ToUpper(strings.TrimSpace(bm.GetString("sign_type")))
	if signType != "" && signType != "RSA2" && signType != "RSA" {
		return nil, fmt.Errorf("%w: alipay unsupported sign_type %q", ErrInvalidCallback, signType)
	}
	ok, err := alipay.VerifySign(strings.TrimSpace(ac.AlipayPublicKey), bm)
	if err != nil || !ok {
		return nil, fmt.Errorf("%w: alipay signature verify failed", ErrInvalidCallback)
	}
	gotAppID := strings.TrimSpace(bm.GetString("app_id"))
	wantAppID := strings.TrimSpace(ac.AppID)
	if gotAppID == "" || subtle.ConstantTimeCompare([]byte(gotAppID), []byte(wantAppID)) != 1 {
		return nil, fmt.Errorf("%w: alipay app_id mismatch", ErrInvalidCallback)
	}
	status := bm.GetString("trade_status")
	if status != "TRADE_SUCCESS" && status != "TRADE_FINISHED" {
		return nil, fmt.Errorf("%w: alipay trade_status=%q", ErrInvalidCallback, status)
	}
	paidCents, err := yuanStringToCents(bm.GetString("total_amount"))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidCallback, err)
	}
	orderNo := strings.TrimSpace(bm.GetString("out_trade_no"))
	if orderNo == "" {
		return nil, fmt.Errorf("%w: alipay missing out_trade_no", ErrInvalidCallback)
	}
	return &PaidNotification{
		OrderNo:         orderNo,
		ProviderTradeNo: strings.TrimSpace(bm.GetString("trade_no")),
		PaidCents:       paidCents,
	}, nil
}

// ============================================================
// 3. 微信支付 Native V3（github.com/go-pay/gopay/wechat/v3，time_expire 30m 关单对齐）
// ============================================================

type wxCertCacheEntry struct {
	pkMap     map[string]*rsa.PublicKey
	expiresAt time.Time
}

var (
	wxCertCacheMu       sync.RWMutex
	wxCertCache         = make(map[string]wxCertCacheEntry)
	wxCertCacheTTL      = 10 * time.Minute
	wxFetchPlatformKeys = defaultFetchWxPlatformKeys
)

func resetWxCertCache() {
	wxCertCacheMu.Lock()
	wxCertCache = make(map[string]wxCertCacheEntry)
	wxCertCacheMu.Unlock()
}

func wxCertCacheKey(wc WxPayConfig) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(wc.APIv3Key)))
	return strings.TrimSpace(wc.MchID) + "|" + strings.TrimSpace(wc.SerialNo) + "|" + hex.EncodeToString(sum[:8])
}

func defaultFetchWxPlatformKeys(wc WxPayConfig) (map[string]*rsa.PublicKey, error) {
	cli, err := wechat.NewClientV3(
		strings.TrimSpace(wc.MchID),
		strings.TrimSpace(wc.SerialNo),
		strings.TrimSpace(wc.APIv3Key),
		strings.TrimSpace(wc.PrivateKey),
	)
	if err != nil {
		return nil, fmt.Errorf("wechat client init: %w", err)
	}
	if err := cli.AutoVerifySign(false); err != nil {
		return nil, fmt.Errorf("wechat auto verify sign: %w", err)
	}
	pkMap := cli.WxPublicKeyMap()
	if len(pkMap) == 0 {
		return nil, fmt.Errorf("empty wechat platform public key map")
	}
	return pkMap, nil
}

func getWxPlatformPublicKeys(wc WxPayConfig, headerSerial string) (map[string]*rsa.PublicKey, error) {
	key := wxCertCacheKey(wc)
	now := time.Now()

	wxCertCacheMu.RLock()
	entry, ok := wxCertCache[key]
	wxCertCacheMu.RUnlock()
	if ok && now.Before(entry.expiresAt) && len(entry.pkMap) > 0 {
		if _, hasSerial := entry.pkMap[headerSerial]; hasSerial {
			return entry.pkMap, nil
		}
	}

	pkMap, err := wxFetchPlatformKeys(wc)
	if err != nil {
		return nil, err
	}
	if len(pkMap) == 0 {
		return nil, fmt.Errorf("empty wechat platform public key map")
	}
	cloned := make(map[string]*rsa.PublicKey, len(pkMap))
	for k, v := range pkMap {
		if v != nil {
			cloned[k] = v
		}
	}
	if len(cloned) == 0 {
		return nil, fmt.Errorf("no valid wechat platform public keys")
	}

	wxCertCacheMu.Lock()
	wxCertCache[key] = wxCertCacheEntry{
		pkMap:     cloned,
		expiresAt: time.Now().Add(wxCertCacheTTL),
	}
	wxCertCacheMu.Unlock()
	return cloned, nil
}

type wxpayProvider struct{}

func (wxpayProvider) Name() string { return "wxpay" }

func (wxpayProvider) CreateOrder(ctx context.Context, order *PaymentOrder, productTitle string, cfg PaymentGatewayConfig, appPublicURL string) (*CheckoutResult, error) {
	wc := cfg.WxPay
	if !wc.Enabled || strings.TrimSpace(wc.MchID) == "" || strings.TrimSpace(wc.AppID) == "" ||
		strings.TrimSpace(wc.SerialNo) == "" || strings.TrimSpace(wc.APIv3Key) == "" || strings.TrimSpace(wc.PrivateKey) == "" {
		return nil, ErrPaymentProviderOff
	}
	cli, err := wechat.NewClientV3(strings.TrimSpace(wc.MchID), strings.TrimSpace(wc.SerialNo), strings.TrimSpace(wc.APIv3Key), strings.TrimSpace(wc.PrivateKey))
	if err != nil {
		return nil, fmt.Errorf("wechat.NewClientV3: %w", err)
	}
	notifyURL := strings.TrimSpace(wc.NotifyURL)
	if notifyURL == "" && appPublicURL != "" {
		notifyURL = strings.TrimRight(appPublicURL, "/") + "/api/v1/payments/callback/wxpay"
	}
	expAt := order.ExpiresAt
	if expAt.IsZero() {
		expAt = time.Now().UTC().Add(30 * time.Minute)
	}
	bm := make(gopay.BodyMap)
	bm.Set("appid", strings.TrimSpace(wc.AppID)).
		Set("mchid", strings.TrimSpace(wc.MchID)).
		Set("description", productTitle).
		Set("out_trade_no", order.OrderNo).
		Set("time_expire", expAt.UTC().Format(time.RFC3339)).
		Set("notify_url", notifyURL).
		SetBodyMap("amount", func(b gopay.BodyMap) {
			b.Set("total", order.AmountCents).Set("currency", "CNY")
		})

	rsp, err := cli.V3TransactionNative(ctx, bm)
	if err != nil {
		return nil, fmt.Errorf("wechat.V3TransactionNative: %w", err)
	}
	if rsp == nil || rsp.Code != wechat.Success || rsp.Response == nil || rsp.Response.CodeUrl == "" {
		errText := ""
		if rsp != nil {
			errText = rsp.Error
		}
		return nil, fmt.Errorf("wechat.V3TransactionNative failed: %s", errText)
	}
	return &CheckoutResult{QRCode: rsp.Response.CodeUrl}, nil
}

func (wxpayProvider) VerifyCallback(r *http.Request, cfg PaymentGatewayConfig) (*PaidNotification, error) {
	wc := cfg.WxPay
	if !wc.Enabled || strings.TrimSpace(wc.APIv3Key) == "" || strings.TrimSpace(wc.MchID) == "" ||
		strings.TrimSpace(wc.AppID) == "" || strings.TrimSpace(wc.PrivateKey) == "" {
		return nil, ErrPaymentProviderOff
	}
	notifyReq, err := wechat.V3ParseNotify(r)
	if err != nil {
		return nil, fmt.Errorf("%w: wechat parse notify: %v", ErrInvalidCallback, err)
	}
	if notifyReq.SignInfo == nil ||
		strings.TrimSpace(notifyReq.SignInfo.HeaderSerial) == "" ||
		strings.TrimSpace(notifyReq.SignInfo.HeaderSignature) == "" ||
		strings.TrimSpace(notifyReq.SignInfo.HeaderTimestamp) == "" ||
		strings.TrimSpace(notifyReq.SignInfo.HeaderNonce) == "" {
		return nil, fmt.Errorf("%w: wechat missing signature headers", ErrInvalidCallback)
	}

	// 严格 Fail-Closed：平台证书/公钥缓存拉取失败或为空时绝不跳过验签
	pkMap, err := getWxPlatformPublicKeys(wc, strings.TrimSpace(notifyReq.SignInfo.HeaderSerial))
	if err != nil || len(pkMap) == 0 {
		return nil, fmt.Errorf("%w: wechat platform public key unavailable: %v", ErrInvalidCallback, err)
	}
	if verr := notifyReq.VerifySignByPKMap(pkMap); verr != nil {
		return nil, fmt.Errorf("%w: wechat sign verify: %v", ErrInvalidCallback, verr)
	}

	res, err := notifyReq.DecryptPayCipherText(strings.TrimSpace(wc.APIv3Key))
	if err != nil {
		return nil, fmt.Errorf("%w: wechat decrypt: %v", ErrInvalidCallback, err)
	}
	if strings.TrimSpace(res.Appid) != strings.TrimSpace(wc.AppID) ||
		strings.TrimSpace(res.Mchid) != strings.TrimSpace(wc.MchID) {
		return nil, fmt.Errorf("%w: wechat appid/mchid mismatch", ErrInvalidCallback)
	}
	if res.TradeState != "SUCCESS" {
		return nil, fmt.Errorf("%w: wechat trade_state=%q", ErrInvalidCallback, res.TradeState)
	}
	var paidCents int64
	if res.Amount != nil {
		paidCents = int64(res.Amount.Total)
	}
	orderNo := strings.TrimSpace(res.OutTradeNo)
	if orderNo == "" || paidCents <= 0 {
		return nil, fmt.Errorf("%w: wechat missing out_trade_no or invalid amount", ErrInvalidCallback)
	}
	return &PaidNotification{
		OrderNo:         orderNo,
		ProviderTradeNo: strings.TrimSpace(res.TransactionId),
		PaidCents:       paidCents,
	}, nil
}

func resolveProvider(name string) (PaymentProvider, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "epay":
		return epayProvider{httpClient: newEPaySafeHTTPClient()}, nil
	case "alipay":
		return alipayProvider{}, nil
	case "wxpay":
		return wxpayProvider{}, nil
	default:
		return nil, fmt.Errorf("%w: unknown provider %q", ErrPaymentProviderOff, name)
	}
}

// ============================================================
// 网关配置存取（AES-256-GCM 加密落 system_settings，合并 .env 回退并防静默清空 Stripe）
// ============================================================

func mergeStripeConfigFallback(sc *StripeConfig, appCfg *config.Config, storedHasStripe bool) {
	var envSK, envWH, envPK, envCur string
	if appCfg != nil {
		envSK = strings.TrimSpace(appCfg.StripeSecretKey)
		envWH = strings.TrimSpace(appCfg.StripeWebhookSecret)
		envPK = strings.TrimSpace(appCfg.StripePublishableKey)
		envCur = strings.TrimSpace(appCfg.StripeCurrency)
	}

	if strings.TrimSpace(sc.SecretKey) == "" && envSK != "" {
		sc.SecretKey = envSK
	}
	if strings.TrimSpace(sc.WebhookSecret) == "" && envWH != "" {
		sc.WebhookSecret = envWH
	}
	if strings.TrimSpace(sc.PublishableKey) == "" && envPK != "" {
		sc.PublishableKey = envPK
	}
	if strings.TrimSpace(sc.Currency) == "" {
		sc.Currency = envCur
	}
	if !storedHasStripe && (envSK != "" || envWH != "") {
		sc.Enabled = true
	}
	sc.Currency = normalizeStripeCurrency(sc.Currency)
}

func (s *Service) GetPaymentGatewayConfig(ctx context.Context) (PaymentGatewayConfig, error) {
	var cfg PaymentGatewayConfig
	storedHasStripe := false

	if s != nil && s.settings != nil {
		raw, ok, err := s.settings.Get(ctx, paymentGatewaysSettingsKey)
		if err != nil {
			return cfg, err
		}
		if ok && strings.TrimSpace(raw) != "" {
			_ = json.Unmarshal([]byte(raw), &cfg)
			storedHasStripe = cfg.stripeProvided ||
				cfg.Stripe.Enabled ||
				strings.TrimSpace(cfg.Stripe.SecretKey) != "" ||
				strings.TrimSpace(cfg.Stripe.WebhookSecret) != "" ||
				strings.TrimSpace(cfg.Stripe.PublishableKey) != ""
		}
	}
	var appCfg *config.Config
	if s != nil {
		appCfg = s.cfg
	}
	mergeStripeConfigFallback(&cfg.Stripe, appCfg, storedHasStripe)
	return cfg.populateHasFlags(), nil
}

// GetMaskedPaymentGatewayConfig 返回合并 .env 回退值后已完整脱敏的网关配置副本。
func (s *Service) GetMaskedPaymentGatewayConfig(ctx context.Context) (PaymentGatewayConfig, error) {
	cfg, err := s.GetPaymentGatewayConfig(ctx)
	if err != nil {
		return PaymentGatewayConfig{}, err
	}
	return cfg.Masked(), nil
}

func isZeroStripeConfig(sc StripeConfig) bool {
	return !sc.Enabled &&
		strings.TrimSpace(sc.SecretKey) == "" &&
		!sc.HasSecretKey &&
		strings.TrimSpace(sc.PublishableKey) == "" &&
		strings.TrimSpace(sc.WebhookSecret) == "" &&
		!sc.HasWebhookSecret &&
		strings.TrimSpace(sc.Currency) == "" &&
		strings.TrimSpace(sc.SuccessURL) == "" &&
		strings.TrimSpace(sc.CancelURL) == "" &&
		strings.TrimSpace(sc.PortalReturnURL) == ""
}

func (s *Service) SavePaymentGatewayConfig(ctx context.Context, upd PaymentGatewayConfig) (PaymentGatewayConfig, error) {
	if s.settings == nil {
		return PaymentGatewayConfig{}, fmt.Errorf("settings store unavailable")
	}
	cur, _ := s.GetPaymentGatewayConfig(ctx)

	if gw := strings.TrimSpace(upd.EPay.GatewayURL); gw != "" {
		if err := ValidatePublicURLContext(ctx, gw); err != nil {
			return PaymentGatewayConfig{}, err
		}
	}

	// 留空的密钥字段自动保留原密文，避免管理员仅改普通字段时误清空私钥；但若更改了 EPay 网关 origin 则强制要求重填密钥
	if strings.TrimSpace(upd.EPay.Key) == "" {
		newGW := strings.TrimRight(strings.TrimSpace(upd.EPay.GatewayURL), "/")
		oldGW := strings.TrimRight(strings.TrimSpace(cur.EPay.GatewayURL), "/")
		if newGW != "" && strings.TrimSpace(cur.EPay.Key) != "" && (oldGW == "" || !SameEndpointOrigin(newGW, oldGW)) {
			return PaymentGatewayConfig{}, fmt.Errorf("%w: epay.gateway_url origin changed; please re-enter epay.key", settings.ErrAPIKeyRequiredOnOriginChange)
		}
		upd.EPay.Key = cur.EPay.Key
	}
	if strings.TrimSpace(upd.Alipay.PrivateKey) == "" {
		upd.Alipay.PrivateKey = cur.Alipay.PrivateKey
	}
	if strings.TrimSpace(upd.Alipay.AlipayPublicKey) == "" {
		upd.Alipay.AlipayPublicKey = cur.Alipay.AlipayPublicKey
	}
	if strings.TrimSpace(upd.WxPay.APIv3Key) == "" {
		upd.WxPay.APIv3Key = cur.WxPay.APIv3Key
	}
	if strings.TrimSpace(upd.WxPay.PrivateKey) == "" {
		upd.WxPay.PrivateKey = cur.WxPay.PrivateKey
	}

	// 若请求未传 stripe 对象，完整保留原 cur.Stripe 配置；若传了 stripe 但密钥留空，则保留已存密钥
	if !upd.stripeProvided && isZeroStripeConfig(upd.Stripe) {
		upd.Stripe = cur.Stripe
	} else {
		if strings.TrimSpace(upd.Stripe.SecretKey) == "" {
			upd.Stripe.SecretKey = cur.Stripe.SecretKey
		}
		if strings.TrimSpace(upd.Stripe.WebhookSecret) == "" {
			upd.Stripe.WebhookSecret = cur.Stripe.WebhookSecret
		}
		if strings.TrimSpace(upd.Stripe.Currency) == "" {
			upd.Stripe.Currency = cur.Stripe.Currency
		}
		upd.Stripe.Currency = normalizeStripeCurrency(upd.Stripe.Currency)
	}

	// 校验配置的 Stripe 跳转地址必须与 AppPublicURL 同源，防后台被植入开放重定向
	appURL := ""
	if s.cfg != nil {
		appURL = strings.TrimRight(strings.TrimSpace(s.cfg.AppPublicURL), "/")
	}
	if u, err := resolveSameOriginAppURL(upd.Stripe.SuccessURL, appURL, "stripe.success_url"); err != nil {
		return PaymentGatewayConfig{}, err
	} else {
		upd.Stripe.SuccessURL = u
	}
	if u, err := resolveSameOriginAppURL(upd.Stripe.CancelURL, appURL, "stripe.cancel_url"); err != nil {
		return PaymentGatewayConfig{}, err
	} else {
		upd.Stripe.CancelURL = u
	}
	if u, err := resolveSameOriginAppURL(upd.Stripe.PortalReturnURL, appURL, "stripe.portal_return_url"); err != nil {
		return PaymentGatewayConfig{}, err
	} else {
		upd.Stripe.PortalReturnURL = u
	}

	upd = upd.populateHasFlags()
	raw, err := json.Marshal(upd)
	if err != nil {
		return PaymentGatewayConfig{}, err
	}
	if err := s.settings.Set(ctx, paymentGatewaysSettingsKey, string(raw), true); err != nil {
		return PaymentGatewayConfig{}, err
	}
	return upd.Masked(), nil
}

const maxPendingOrdersPerUser = 3

// ============================================================
// 点数充值包、订单创建、幂等履约、收据、退款与管理台分币种统计/分页检索
// ============================================================

func applyDefaultPackageUSD(p *CreditPackage) {
	if p == nil || p.USDPriceCents > 0 || p.PriceCents <= 0 {
		return
	}
	switch strings.ToLower(strings.TrimSpace(p.ID)) {
	case "pack_starter":
		if p.PriceCents == 1000 {
			p.USDPriceCents = 200
			return
		}
	case "pack_plus":
		if p.PriceCents == 5000 {
			p.USDPriceCents = 900
			return
		}
	case "pack_max":
		if p.PriceCents == 20000 {
			p.USDPriceCents = 3500
			return
		}
	}
	v := int(math.Round(float64(p.PriceCents) / 7.0))
	if v < 100 {
		v = 100
	}
	p.USDPriceCents = v
}

func packagePriceForCurrency(p CreditPackage, currency string) int {
	if isDomesticCNYCurrency(currency) {
		return p.PriceCents
	}
	cp := p
	applyDefaultPackageUSD(&cp)
	return cp.USDPriceCents
}

func samePeriodEndAnchor(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	diff := a.UTC().Sub(b.UTC())
	if diff < 0 {
		diff = -diff
	}
	return diff < time.Second
}

func sameSubscriptionAnchor(curPlan string, curEnd *time.Time, expectedPlan string, expectedEnd *time.Time) bool {
	curNorm := strings.ToLower(strings.TrimSpace(curPlan))
	if curNorm == "" {
		curNorm = "free"
	}
	expNorm := strings.ToLower(strings.TrimSpace(expectedPlan))
	if expNorm == "" {
		// 兼容未携带 expected_from_plan_id 的旧数据：仅允许从非目标活跃付费套餐首次消费折算
		return curNorm != "free" && curEnd != nil
	}
	if curNorm != expNorm {
		return false
	}
	return samePeriodEndAnchor(curEnd, expectedEnd)
}

func loadSubscriptionSnapshotTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (PrevPlanSnapshot, error) {
	var snap PrevPlanSnapshot
	err := tx.QueryRow(ctx, `
		SELECT plan_id, status, current_period_start, current_period_end,
		       paid_amount_cents, COALESCE(NULLIF(paid_currency, ''), 'CNY'),
		       COALESCE(stripe_subscription_id, '')
		FROM user_subscriptions
		WHERE user_id = $1
		FOR UPDATE
	`, userID).Scan(
		&snap.PlanID, &snap.Status, &snap.CurrentPeriodStart, &snap.CurrentPeriodEnd,
		&snap.PaidAmountCents, &snap.PaidCurrency, &snap.StripeSubscriptionID,
	)
	return snap, err
}

func (s *Service) ListCreditPackages(ctx context.Context, includeInactive bool) ([]CreditPackage, error) {
	if s.db == nil {
		return []CreditPackage{}, nil
	}
	q := `
		SELECT id, name, description, price_cents, usd_price_cents, credits_amount, bonus_credits, is_active, sort_order, updated_at
		FROM credit_packages
	`
	if !includeInactive {
		q += ` WHERE is_active = TRUE`
	}
	q += ` ORDER BY sort_order ASC, price_cents ASC`
	rows, err := s.db.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CreditPackage, 0)
	for rows.Next() {
		var p CreditPackage
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.PriceCents, &p.USDPriceCents, &p.CreditsAmount, &p.BonusCredits, &p.IsActive, &p.SortOrder, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) UpsertCreditPackage(ctx context.Context, p CreditPackage) (*CreditPackage, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	p.ID = strings.TrimSpace(p.ID)
	p.Name = strings.TrimSpace(p.Name)
	if p.ID == "" || p.Name == "" || p.PriceCents <= 0 || p.USDPriceCents < 0 || p.CreditsAmount <= 0 || p.BonusCredits < 0 {
		return nil, fmt.Errorf("invalid credit package fields")
	}
	applyDefaultPackageUSD(&p)
	err := s.db.QueryRow(ctx, `
		INSERT INTO credit_packages (id, name, description, price_cents, usd_price_cents, credits_amount, bonus_credits, is_active, sort_order, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,now())
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			description = EXCLUDED.description,
			price_cents = EXCLUDED.price_cents,
			usd_price_cents = EXCLUDED.usd_price_cents,
			credits_amount = EXCLUDED.credits_amount,
			bonus_credits = EXCLUDED.bonus_credits,
			is_active = EXCLUDED.is_active,
			sort_order = EXCLUDED.sort_order,
			updated_at = now()
		RETURNING updated_at
	`, p.ID, p.Name, p.Description, p.PriceCents, p.USDPriceCents, p.CreditsAmount, p.BonusCredits, p.IsActive, p.SortOrder).Scan(&p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

type CreateOrderRequest struct {
	Provider    string `json:"provider"`     // "epay" | "alipay" | "wxpay"
	Channel     string `json:"channel"`      // "alipay" | "wxpay"
	ProductType string `json:"product_type"` // "credits_pack" | "plan_monthly" | "plan_yearly"
	ProductID   string `json:"product_id"`
}

func generateOrderNo() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("BRY%s%s", time.Now().UTC().Format("20060102150405"), strings.ToUpper(hex.EncodeToString(b[:])))
}

func generateInvoiceNo() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("INV-%s-%s", time.Now().UTC().Format("20060102"), strings.ToUpper(hex.EncodeToString(b[:])))
}

func (s *Service) CreatePaymentOrder(ctx context.Context, userID uuid.UUID, req CreateOrderRequest) (*PaymentOrder, error) {
	if !s.IsEnabled() {
		return nil, ErrBillingDisabled
	}
	if s.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	prov, err := resolveProvider(req.Provider)
	if err != nil {
		return nil, err
	}
	gwCfg, err := s.GetPaymentGatewayConfig(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.EnsureUserBilling(ctx, userID); err != nil {
		return nil, err
	}

	// 清理超时 pending 并前置校验未付订单上限（套餐订单入库时会自动作废既有待付套餐单，故仅统计非套餐待付单）
	_, _ = s.db.Exec(ctx, `UPDATE payment_orders SET status = 'expired' WHERE user_id = $1 AND status = 'pending' AND expires_at <= now()`, userID)
	isPlanOrder := req.ProductType == "plan_monthly" || req.ProductType == "plan_yearly"
	var prePending int
	pendingCountSQL := `SELECT COUNT(*) FROM payment_orders WHERE user_id = $1 AND status = 'pending' AND expires_at > now()`
	if isPlanOrder {
		pendingCountSQL += ` AND product_type NOT IN ('plan_monthly', 'plan_yearly')`
	}
	if err := s.db.QueryRow(ctx, pendingCountSQL, userID).Scan(&prePending); err != nil {
		return nil, err
	}
	if prePending >= maxPendingOrdersPerUser {
		return nil, ErrTooManyPendingOrders
	}

	var (
		amountCents          int
		prorationCreditCents int64
		creditsGranted       int64
		planDays             int
		productTitle         string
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
		amountCents = packagePriceForCurrency(pkg, "CNY")
		creditsGranted = pkg.CreditsAmount + pkg.BonusCredits
		productTitle = "Bryfo " + pkg.Name
	case "plan_monthly", "plan_yearly":
		plan, err := s.GetPlan(ctx, req.ProductID)
		if err != nil {
			return nil, err
		}
		if !plan.IsActive || plan.ID == "free" {
			return nil, fmt.Errorf("%w: plan %q is inactive", ErrPlanNotFound, plan.ID)
		}
		cycle := "monthly"
		planDays = 30
		productTitle = fmt.Sprintf("Bryfo %s (Monthly)", plan.Name)
		if req.ProductType == "plan_yearly" {
			cycle = "yearly"
			planDays = 365
			productTitle = fmt.Sprintf("Bryfo %s (Yearly)", plan.Name)
		}
		preview, err := s.PreviewPlanChangeWithCurrency(ctx, userID, plan.ID, cycle, "CNY")
		if err != nil {
			return nil, err
		}
		if preview.ChangeType == "downgrade" {
			return nil, fmt.Errorf("%w: use scheduled downgrade instead of immediate payment order", ErrInvalidPlanChange)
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

	order := &PaymentOrder{
		OrderNo:              generateOrderNo(),
		InvoiceNo:            generateInvoiceNo(),
		UserID:               userID,
		Provider:             prov.Name(),
		Channel:              strings.ToLower(strings.TrimSpace(req.Channel)),
		Currency:             "CNY",
		ProductType:          req.ProductType,
		ProductID:            req.ProductID,
		AmountCents:          amountCents,
		ProrationCreditCents: prorationCreditCents,
		CreditsGranted:       creditsGranted,
		PlanDays:             planDays,
		ExpectedFromPlanID:   expectedFromPlanID,
		ExpectedPeriodEnd:    expectedPeriodEnd,
		Status:               "pending",
		ExpiresAt:            time.Now().UTC().Add(30 * time.Minute),
	}
	if order.Channel == "" {
		order.Channel = order.Provider
	}

	appURL := ""
	if s.cfg != nil {
		appURL = s.cfg.AppPublicURL
	}
	checkout, err := prov.CreateOrder(ctx, order, productTitle, gwCfg, appURL)
	if err != nil {
		return nil, err
	}
	safePayURL, uErr := validateSafeExternalPayURL(checkout.PayURL, s.cfg != nil && s.cfg.IsCloud())
	if uErr != nil {
		return nil, uErr
	}
	order.PayURL = safePayURL
	order.QRCode = checkout.QRCode

	// 事务加锁：对套餐单自动作废此前所有 pending 套餐单并校验折算锚点，彻底封堵并发 3 分钱套利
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
		if order.ProrationCreditCents > 0 && !sameSubscriptionAnchor(curSnap.PlanID, curSnap.CurrentPeriodEnd, order.ExpectedFromPlanID, order.ExpectedPeriodEnd) {
			return nil, fmt.Errorf("%w: %w", ErrInvalidPlanChange, ErrProrationStateChanged)
		}
		order.ExpectedFromPlanID = strings.TrimSpace(curSnap.PlanID)
		if order.ExpectedFromPlanID == "" {
			order.ExpectedFromPlanID = "free"
		}
		order.ExpectedPeriodEnd = curSnap.CurrentPeriodEnd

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
	if order.ExpectedFromPlanID != "" {
		v := order.ExpectedFromPlanID
		expPlanArg = &v
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO payment_orders (
			order_no, invoice_no, user_id, provider, channel, currency, product_type, product_id,
			amount_cents, proration_credit_cents, credits_granted, plan_days,
			expected_from_plan_id, expected_period_end,
			status, pay_url, qr_code, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'pending',$15,$16,$17)
		RETURNING id, created_at
	`, order.OrderNo, order.InvoiceNo, order.UserID, order.Provider, order.Channel, order.Currency, order.ProductType, order.ProductID,
		order.AmountCents, order.ProrationCreditCents, order.CreditsGranted, order.PlanDays,
		expPlanArg, order.ExpectedPeriodEnd,
		order.PayURL, order.QRCode, order.ExpiresAt).Scan(&order.ID, &order.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("billing.CreatePaymentOrder: insert: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return order, nil
}

func (s *Service) GetPaymentOrder(ctx context.Context, userID uuid.UUID, orderNo string) (*PaymentOrder, error) {
	if s.db == nil {
		return nil, ErrOrderNotFound
	}
	var o PaymentOrder
	err := s.db.QueryRow(ctx, `
		SELECT id, order_no, COALESCE(invoice_no, ''), user_id, provider, channel, COALESCE(NULLIF(currency, ''), 'CNY'),
		       product_type, product_id, amount_cents, proration_credit_cents, credits_granted, plan_days, status,
		       provider_trade_no, COALESCE(stripe_payment_intent_id, ''), COALESCE(expected_from_plan_id, ''),
		       expected_period_end, prev_plan_snapshot,
		       pay_url, qr_code, paid_at, refunded_at, COALESCE(refund_reason, ''), expires_at, created_at
		FROM payment_orders
		WHERE order_no = $1 AND user_id = $2
	`, strings.TrimSpace(orderNo), userID).Scan(
		&o.ID, &o.OrderNo, &o.InvoiceNo, &o.UserID, &o.Provider, &o.Channel, &o.Currency,
		&o.ProductType, &o.ProductID, &o.AmountCents, &o.ProrationCreditCents, &o.CreditsGranted, &o.PlanDays, &o.Status,
		&o.ProviderTradeNo, &o.StripePaymentIntentID, &o.ExpectedFromPlanID, &o.ExpectedPeriodEnd, &o.PrevPlanSnapshot,
		&o.PayURL, &o.QRCode, &o.PaidAt, &o.RefundedAt, &o.RefundReason, &o.ExpiresAt, &o.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrOrderNotFound
	}
	return &o, err
}

// ListUserOrders 分页查询单个用户的历史订单列表。
func (s *Service) ListUserOrders(ctx context.Context, userID uuid.UUID, limit, offset int) ([]PaymentOrder, error) {
	if s.db == nil || userID == uuid.Nil {
		return []PaymentOrder{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, order_no, COALESCE(invoice_no, ''), user_id, provider, channel, COALESCE(NULLIF(currency, ''), 'CNY'),
		       product_type, product_id, amount_cents, proration_credit_cents, credits_granted, plan_days, status,
		       provider_trade_no, COALESCE(stripe_payment_intent_id, ''), COALESCE(expected_from_plan_id, ''),
		       expected_period_end, prev_plan_snapshot,
		       pay_url, qr_code, paid_at, refunded_at, COALESCE(refund_reason, ''), expires_at, created_at
		FROM payment_orders
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`, userID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("billing.ListUserOrders: %w", err)
	}
	defer rows.Close()

	out := make([]PaymentOrder, 0)
	for rows.Next() {
		var o PaymentOrder
		if err := rows.Scan(
			&o.ID, &o.OrderNo, &o.InvoiceNo, &o.UserID, &o.Provider, &o.Channel, &o.Currency,
			&o.ProductType, &o.ProductID, &o.AmountCents, &o.ProrationCreditCents, &o.CreditsGranted, &o.PlanDays, &o.Status,
			&o.ProviderTradeNo, &o.StripePaymentIntentID, &o.ExpectedFromPlanID, &o.ExpectedPeriodEnd, &o.PrevPlanSnapshot,
			&o.PayURL, &o.QRCode, &o.PaidAt, &o.RefundedAt, &o.RefundReason, &o.ExpiresAt, &o.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// GetUserOrderForReceipt 查询用于生成收据/发票的已支付或已退款订单（自动关联用户邮箱）。
func (s *Service) GetUserOrderForReceipt(ctx context.Context, userID uuid.UUID, orderNo string) (*PaymentOrder, error) {
	if s.db == nil {
		return nil, ErrOrderNotFound
	}
	var o PaymentOrder
	err := s.db.QueryRow(ctx, `
		SELECT o.id, o.order_no, COALESCE(o.invoice_no, ''), o.user_id, COALESCE(u.email, ''), o.provider, o.channel,
		       COALESCE(NULLIF(o.currency, ''), CASE WHEN o.provider = 'stripe' THEN 'USD' ELSE 'CNY' END),
		       o.product_type, o.product_id, o.amount_cents, o.proration_credit_cents, o.credits_granted, o.plan_days,
		       o.status, o.provider_trade_no, COALESCE(o.stripe_payment_intent_id, ''),
		       COALESCE(o.expected_from_plan_id, ''), o.expected_period_end, o.prev_plan_snapshot,
		       o.pay_url, o.qr_code, o.paid_at, o.refunded_at, COALESCE(o.refund_reason, ''),
		       o.expires_at, o.created_at
		FROM payment_orders o
		JOIN users u ON u.id = o.user_id
		WHERE o.order_no = $1 AND o.user_id = $2
	`, strings.TrimSpace(orderNo), userID).Scan(
		&o.ID, &o.OrderNo, &o.InvoiceNo, &o.UserID, &o.UserEmail, &o.Provider, &o.Channel, &o.Currency,
		&o.ProductType, &o.ProductID, &o.AmountCents, &o.ProrationCreditCents, &o.CreditsGranted, &o.PlanDays,
		&o.Status, &o.ProviderTradeNo, &o.StripePaymentIntentID,
		&o.ExpectedFromPlanID, &o.ExpectedPeriodEnd, &o.PrevPlanSnapshot,
		&o.PayURL, &o.QRCode, &o.PaidAt, &o.RefundedAt, &o.RefundReason,
		&o.ExpiresAt, &o.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if o.Status != "paid" && o.Status != "refunded" {
		return nil, fmt.Errorf("%w: receipt is only available for paid or refunded orders", ErrOrderNotPending)
	}
	return &o, nil
}

func isZeroDecimalCurrency(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "BIF", "CLP", "DJF", "GNF", "JPY", "KMF", "KRW", "MGA", "PYG", "RWF", "UGX", "VND", "VUV", "XAF", "XOF", "XPF":
		return true
	default:
		return false
	}
}

func currencySymbolForCode(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "USD", "CAD", "AUD", "SGD", "HKD", "NZD", "TWD":
		return "$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "KRW":
		return "₩"
	case "CNY", "RMB", "JPY", "":
		return "¥"
	default:
		return ""
	}
}

func formatReceiptCurrencyAmount(amount int64, currencyCode string) string {
	if isZeroDecimalCurrency(currencyCode) {
		return strconv.FormatInt(amount, 10)
	}
	return decimal.NewFromInt(amount).Div(decimal.NewFromInt(100)).StringFixed(2)
}

// RenderOrderReceiptHTML 生成规范可打印、带抬头与税号样式的 HTML 收据/发票（所有字段严格 HTML 转义防 XSS）。
func RenderOrderReceiptHTML(order *PaymentOrder, userEmail string) string {
	if order == nil {
		return ""
	}
	email := strings.TrimSpace(userEmail)
	if email == "" {
		email = strings.TrimSpace(order.UserEmail)
	}
	invoiceNo := strings.TrimSpace(order.InvoiceNo)
	if invoiceNo == "" {
		invoiceNo = order.OrderNo
	}
	currencyCode := strings.ToUpper(strings.TrimSpace(order.Currency))
	if currencyCode == "" {
		if strings.EqualFold(order.Provider, "stripe") {
			currencyCode = "USD"
		} else {
			currencyCode = "CNY"
		}
	}
	currencySymbol := currencySymbolForCode(currencyCode)

	issuedAt := order.CreatedAt
	if order.PaidAt != nil {
		issuedAt = *order.PaidAt
	}

	itemDesc := fmt.Sprintf("%s (%s)", order.ProductType, order.ProductID)
	switch order.ProductType {
	case "plan_monthly":
		itemDesc = fmt.Sprintf("Subscription Plan %s (%d days)", order.ProductID, order.PlanDays)
	case "plan_yearly":
		itemDesc = fmt.Sprintf("Annual Subscription Plan %s (%d days)", order.ProductID, order.PlanDays)
	case "credits_pack":
		itemDesc = fmt.Sprintf("AI Credit Pack %s (%d credits)", order.ProductID, order.CreditsGranted)
	}

	subtotalCents := int64(order.AmountCents) + order.ProrationCreditCents
	statusBadge := strings.ToUpper(strings.TrimSpace(order.Status))
	if statusBadge == "" {
		statusBadge = "PAID"
	}

	var prorationRow string
	if order.ProrationCreditCents > 0 {
		prorationRow = fmt.Sprintf(
			`<tr><td>Proration Credit (Unused Plan Balance)</td><td class="num">-%s%s %s</td></tr>`,
			html.EscapeString(currencySymbol), formatReceiptCurrencyAmount(order.ProrationCreditCents, currencyCode), html.EscapeString(currencyCode),
		)
	}

	var refundBlock string
	if order.Status == "refunded" {
		refundDate := ""
		if order.RefundedAt != nil {
			refundDate = order.RefundedAt.UTC().Format("2006-01-02 15:04:05 UTC")
		}
		refundBlock = fmt.Sprintf(
			`<div class="refund-box"><strong>REFUNDED</strong> · %s<br/>Reason: %s</div>`,
			html.EscapeString(refundDate),
			html.EscapeString(order.RefundReason),
		)
	}

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width,initial-scale=1"/>
<title>Receipt %s</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; color: #111827; background: #f9fafb; margin: 0; padding: 32px; }
  .sheet { max-width: 720px; margin: 0 auto; background: #ffffff; border: 1px solid #e5e7eb; border-radius: 10px; padding: 36px; box-shadow: 0 2px 10px rgba(0,0,0,.04); }
  .header { display: flex; justify-content: space-between; align-items: flex-start; border-bottom: 2px solid #111827; padding-bottom: 20px; margin-bottom: 24px; }
  .brand h1 { margin: 0 0 4px 0; font-size: 22px; letter-spacing: -0.02em; }
  .brand p { margin: 2px 0; color: #4b5563; font-size: 13px; }
  .meta { text-align: right; font-size: 13px; color: #374151; }
  .badge { display: inline-block; padding: 3px 10px; border-radius: 999px; font-size: 11px; font-weight: 700; background: #ecfdf5; color: #065f46; border: 1px solid #a7f3d0; margin-bottom: 6px; }
  .grid { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; margin-bottom: 24px; font-size: 13px; }
  .label { color: #6b7280; font-size: 11px; text-transform: uppercase; letter-spacing: .04em; margin-bottom: 3px; }
  table { width: 100%%; border-collapse: collapse; margin: 16px 0 20px; font-size: 14px; }
  th, td { text-align: left; padding: 12px 8px; border-bottom: 1px solid #e5e7eb; }
  th { font-size: 12px; color: #6b7280; text-transform: uppercase; }
  .num { text-align: right; font-variant-numeric: tabular-nums; }
  .total-row td { border-top: 2px solid #111827; border-bottom: none; font-weight: 700; font-size: 16px; padding-top: 14px; }
  .refund-box { margin-top: 16px; padding: 12px 14px; background: #fef2f2; border: 1px solid #fecaca; border-radius: 6px; color: #991b1b; font-size: 13px; }
  .footer { margin-top: 28px; padding-top: 16px; border-top: 1px solid #e5e7eb; font-size: 12px; color: #6b7280; }
  @media print { body { background: #fff; padding: 0; } .sheet { border: none; box-shadow: none; } }
</style>
</head>
<body>
<div class="sheet">
  <div class="header">
    <div class="brand">
      <h1>BRYFO MAIL CLOUD</h1>
      <p>Official Payment Receipt / Tax Invoice</p>
      <p>Tax ID / Reg No.: BRYFO-CLOUD-TAX-001</p>
    </div>
    <div class="meta">
      <div class="badge">%s</div><br/>
      <strong>Invoice:</strong> %s<br/>
      <strong>Order No.:</strong> %s<br/>
      <strong>Issued:</strong> %s
    </div>
  </div>
  <div class="grid">
    <div>
      <div class="label">Billed To</div>
      <div>%s</div>
    </div>
    <div>
      <div class="label">Payment Method &amp; Reference</div>
      <div>%s / %s (%s)</div>
    </div>
  </div>
  <table>
    <thead>
      <tr><th>Description</th><th class="num">Amount</th></tr>
    </thead>
    <tbody>
      <tr><td>%s</td><td class="num">%s%s %s</td></tr>
      %s
      <tr class="total-row"><td>Total Paid</td><td class="num">%s%s %s</td></tr>
    </tbody>
  </table>
  %s
  <div class="footer">
    This receipt was generated electronically by Bryfo Mail Cloud and is valid without a physical signature.
  </div>
</div>
</body>
</html>`,
		html.EscapeString(invoiceNo),
		html.EscapeString(statusBadge),
		html.EscapeString(invoiceNo),
		html.EscapeString(order.OrderNo),
		html.EscapeString(issuedAt.UTC().Format("2006-01-02 15:04:05 UTC")),
		html.EscapeString(email),
		html.EscapeString(strings.ToUpper(order.Provider)),
		html.EscapeString(strings.ToUpper(order.Channel)),
		html.EscapeString(order.ProviderTradeNo),
		html.EscapeString(itemDesc),
		html.EscapeString(currencySymbol), formatReceiptCurrencyAmount(subtotalCents, currencyCode), html.EscapeString(currencyCode),
		prorationRow,
		html.EscapeString(currencySymbol), formatReceiptCurrencyAmount(int64(order.AmountCents), currencyCode), html.EscapeString(currencyCode),
		refundBlock,
	)
}

func (s *Service) ListPaymentOrders(ctx context.Context, limit int, status string) ([]PaymentOrder, error) {
	if limit <= 0 || limit > 300 {
		limit = 100
	}
	orders, _, err := s.ListAdminOrdersPaginated(ctx, AdminOrderFilter{
		Status: status,
		Limit:  limit,
		Offset: 0,
	})
	return orders, err
}

// ListAdminOrdersPaginated 支持按订单状态、支付通道及关键字（订单号/发票号/第三方交易号/用户邮箱）真分页检索全站订单并返回总数。
func (s *Service) ListAdminOrdersPaginated(ctx context.Context, filter AdminOrderFilter) ([]PaymentOrder, int, error) {
	if s.db == nil {
		return []PaymentOrder{}, 0, nil
	}
	limit := filter.Limit
	if limit <= 0 || limit > 300 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	var conds []string
	var args []any
	argPos := 1

	if st := strings.TrimSpace(filter.Status); st != "" && st != "all" {
		conds = append(conds, fmt.Sprintf(`o.status = $%d`, argPos))
		args = append(args, st)
		argPos++
	}
	if prov := strings.ToLower(strings.TrimSpace(filter.Provider)); prov != "" && prov != "all" {
		conds = append(conds, fmt.Sprintf(`o.provider = $%d`, argPos))
		args = append(args, prov)
		argPos++
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		pat := "%" + escapeSQLLike(q) + "%"
		conds = append(conds, fmt.Sprintf(`(o.order_no ILIKE $%d ESCAPE '\' OR COALESCE(o.invoice_no, '') ILIKE $%d ESCAPE '\' OR o.provider_trade_no ILIKE $%d ESCAPE '\' OR COALESCE(o.stripe_payment_intent_id, '') ILIKE $%d ESCAPE '\' OR u.email ILIKE $%d ESCAPE '\')`, argPos, argPos, argPos, argPos, argPos))
		args = append(args, pat)
		argPos++
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = " WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	if err := s.db.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM payment_orders o
		JOIN users u ON u.id = o.user_id
	`+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("billing.ListAdminOrdersPaginated(count): %w", err)
	}

	queryArgs := append([]any{}, args...)
	queryArgs = append(queryArgs, limit, offset)
	rows, err := s.db.Query(ctx, fmt.Sprintf(`
		SELECT o.id, o.order_no, COALESCE(o.invoice_no, ''), o.user_id, u.email, o.provider, o.channel,
		       COALESCE(NULLIF(o.currency, ''), CASE WHEN o.provider = 'stripe' THEN 'USD' ELSE 'CNY' END),
		       o.product_type, o.product_id, o.amount_cents, o.proration_credit_cents, o.credits_granted, o.plan_days, o.status,
		       o.provider_trade_no, COALESCE(o.stripe_payment_intent_id, ''),
		       COALESCE(o.expected_from_plan_id, ''), o.expected_period_end, o.prev_plan_snapshot,
		       o.pay_url, o.qr_code, o.paid_at, o.refunded_at, COALESCE(o.refund_reason, ''), o.expires_at, o.created_at
		FROM payment_orders o
		JOIN users u ON u.id = o.user_id
		%s
		ORDER BY o.created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argPos, argPos+1), queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("billing.ListAdminOrdersPaginated(query): %w", err)
	}
	defer rows.Close()

	out := make([]PaymentOrder, 0)
	for rows.Next() {
		var o PaymentOrder
		if err := rows.Scan(&o.ID, &o.OrderNo, &o.InvoiceNo, &o.UserID, &o.UserEmail, &o.Provider, &o.Channel, &o.Currency,
			&o.ProductType, &o.ProductID, &o.AmountCents, &o.ProrationCreditCents, &o.CreditsGranted, &o.PlanDays, &o.Status,
			&o.ProviderTradeNo, &o.StripePaymentIntentID, &o.ExpectedFromPlanID, &o.ExpectedPeriodEnd, &o.PrevPlanSnapshot,
			&o.PayURL, &o.QRCode, &o.PaidAt, &o.RefundedAt, &o.RefundReason, &o.ExpiresAt, &o.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

// HandlePaymentCallback 验签 -> 强校验通道归属与实付金额 -> 幂等入账。
func (s *Service) HandlePaymentCallback(ctx context.Context, providerName string, r *http.Request) error {
	prov, err := resolveProvider(providerName)
	if err != nil {
		return err
	}
	gwCfg, err := s.GetPaymentGatewayConfig(ctx)
	if err != nil {
		return err
	}
	notif, err := prov.VerifyCallback(r, gwCfg)
	if err != nil {
		if s.opsSvc != nil {
			s.opsSvc.RecordPaymentCallback(prov.Name(), "invalid", 0)
		}
		return err
	}
	return s.FulfillOrderForProvider(ctx, prov.Name(), notif.OrderNo, notif.ProviderTradeNo, notif.PaidCents, "callback")
}

// FulfillOrder 兼容外部直接履约入口（不校验指定通道名称）。
func (s *Service) FulfillOrder(ctx context.Context, orderNo, providerTradeNo string, paidCents int64, source string) error {
	return s.FulfillOrderForProviderWithCurrency(ctx, "", "", orderNo, providerTradeNo, paidCents, source)
}

// FulfillOrderForProvider 在单 PG 事务内用 FOR UPDATE 锁订单并校验渠道与实付金额。
func (s *Service) FulfillOrderForProvider(ctx context.Context, expectedProvider, orderNo, providerTradeNo string, paidCents int64, source string) error {
	return s.FulfillOrderForProviderWithCurrency(ctx, expectedProvider, "", orderNo, providerTradeNo, paidCents, source)
}

// FulfillOrderForProviderWithCurrency 在单 PG 事务内用 FOR UPDATE 锁订单：
// 1) 若指定 expectedProvider，强校验 o.Provider == expectedProvider；
// 2) 若指定 expectedCurrency，强校验 o.Currency == expectedCurrency；
// 3) 允许 status == 'pending' 或 'expired' 流转至 'paid'（闭环晚付回调与后台手动补单；refunded/cancelled/failed 绝不重开篡改）；
// 4) 校验实付金额 == 订单金额并按 idempotency_key 幂等发放权益。
func (s *Service) FulfillOrderForProviderWithCurrency(ctx context.Context, expectedProvider, expectedCurrency, orderNo, providerTradeNo string, paidCents int64, source string) error {
	if s.db == nil {
		return fmt.Errorf("database unavailable")
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var o PaymentOrder
	err = tx.QueryRow(ctx, `
		SELECT id, order_no, user_id, provider, channel,
		       COALESCE(NULLIF(currency, ''), CASE WHEN provider = 'stripe' THEN 'USD' ELSE 'CNY' END),
		       product_type, product_id, amount_cents, proration_credit_cents, credits_granted, plan_days, status,
		       COALESCE(stripe_payment_intent_id, ''), COALESCE(expected_from_plan_id, ''), expected_period_end
		FROM payment_orders
		WHERE order_no = $1
		FOR UPDATE
	`, strings.TrimSpace(orderNo)).Scan(
		&o.ID, &o.OrderNo, &o.UserID, &o.Provider, &o.Channel, &o.Currency,
		&o.ProductType, &o.ProductID, &o.AmountCents, &o.ProrationCreditCents, &o.CreditsGranted, &o.PlanDays, &o.Status,
		&o.StripePaymentIntentID, &o.ExpectedFromPlanID, &o.ExpectedPeriodEnd,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOrderNotFound
	}
	if err != nil {
		return err
	}

	if exp := strings.ToLower(strings.TrimSpace(expectedProvider)); exp != "" && !strings.EqualFold(o.Provider, exp) {
		if s.opsSvc != nil {
			s.opsSvc.RecordPaymentCallback(exp, "provider_mismatch", 0)
		}
		if s.logger != nil {
			s.logger.Warn("payment callback provider mismatch",
				"order_no", o.OrderNo, "order_provider", o.Provider, "callback_provider", exp, "source", source)
		}
		return fmt.Errorf("%w: provider mismatch", ErrInvalidCallback)
	}
	if expCur := strings.TrimSpace(expectedCurrency); expCur != "" && !strings.EqualFold(o.Currency, expCur) {
		if s.opsSvc != nil {
			s.opsSvc.RecordPaymentCallback(o.Provider, "currency_mismatch", 0)
		}
		if s.logger != nil {
			s.logger.Warn("payment callback currency mismatch",
				"order_no", o.OrderNo, "order_currency", o.Currency, "callback_currency", expCur, "source", source)
		}
		return fmt.Errorf("%w: paid currency %q != order currency %q", ErrInvalidCallback, expCur, o.Currency)
	}

	switch o.Status {
	case "paid":
		// 幂等重放：若回调补齐了 Stripe PaymentIntent / Charge ID，顺手补写映射
		trimmedTrade := strings.TrimSpace(providerTradeNo)
		if strings.EqualFold(o.Provider, "stripe") && (strings.HasPrefix(trimmedTrade, "pi_") || strings.HasPrefix(trimmedTrade, "ch_")) && o.StripePaymentIntentID == "" {
			_, _ = tx.Exec(ctx, `UPDATE payment_orders SET stripe_payment_intent_id = $2 WHERE id = $1 AND stripe_payment_intent_id = ''`, o.ID, trimmedTrade)
			_ = tx.Commit(ctx)
		}
		return nil
	case "pending", "expired":
		// 允许流转（含第 31 分钟晚付扫码回调及管理员后台手动补单）
		if o.Status == "expired" && s.logger != nil {
			s.logger.Info("fulfilling late-paid expired order",
				"order_no", o.OrderNo, "provider", o.Provider, "source", source)
		}
	default:
		// 已退款 / 已取消 / 失败：记录审计告警，绝不重开或篡改已退单
		if s.logger != nil {
			s.logger.Warn("payment callback ignored on terminal order",
				"order_no", o.OrderNo,
				"status", o.Status,
				"provider", o.Provider,
				"provider_trade_no", strings.TrimSpace(providerTradeNo),
				"paid_cents", paidCents,
				"source", source,
			)
		}
		if s.opsSvc != nil {
			s.opsSvc.RecordPaymentCallback(o.Provider, "ignored_"+o.Status, 0)
		}
		return fmt.Errorf("%w: status=%s", ErrOrderNotPending, o.Status)
	}

	if expectedProvider != "" && (paidCents <= 0 || paidCents != int64(o.AmountCents)) {
		if s.opsSvc != nil {
			s.opsSvc.RecordPaymentCallback(o.Provider, "amount_mismatch", 0)
		}
		return fmt.Errorf("%w: paid %d cents != order %d cents", ErrInvalidCallback, paidCents, o.AmountCents)
	}
	if expectedProvider == "" && paidCents >= 0 && paidCents != int64(o.AmountCents) {
		if s.opsSvc != nil {
			s.opsSvc.RecordPaymentCallback(o.Provider, "amount_mismatch", 0)
		}
		return fmt.Errorf("%w: paid %d cents != order %d cents", ErrInvalidCallback, paidCents, o.AmountCents)
	}

	// 确保用户钱包与订阅记录存在
	_, _ = tx.Exec(ctx, `INSERT INTO credit_wallets (user_id, paid_credits, bonus_credits) VALUES ($1, 0, 0) ON CONFLICT (user_id) DO NOTHING`, o.UserID)
	_, _ = tx.Exec(ctx, `INSERT INTO user_subscriptions (user_id, plan_id, status, paid_amount_cents, paid_currency) VALUES ($1, 'free', 'active', 0, 'CNY') ON CONFLICT (user_id) DO NOTHING`, o.UserID)

	var prevSnapshotJSON []byte
	if o.ProductType == "plan_monthly" || o.ProductType == "plan_yearly" {
		curSnap, serr := loadSubscriptionSnapshotTx(ctx, tx, o.UserID)
		if serr != nil {
			return serr
		}
		if o.ProrationCreditCents > 0 && !sameSubscriptionAnchor(curSnap.PlanID, curSnap.CurrentPeriodEnd, o.ExpectedFromPlanID, o.ExpectedPeriodEnd) {
			if s.logger != nil {
				s.logger.Warn("proration base subscription changed before fulfillment; rejecting arbitrage order for manual refund",
					"order_no", o.OrderNo,
					"user_id", o.UserID,
					"expected_plan", o.ExpectedFromPlanID,
					"current_plan", curSnap.PlanID,
					"paid_cents", o.AmountCents,
					"proration_cents", o.ProrationCreditCents,
				)
			}
			if s.opsSvc != nil {
				s.opsSvc.RecordPaymentCallback(o.Provider, "proration_conflict", 0)
			}
			return fmt.Errorf("%w: %w", ErrInvalidPlanChange, ErrProrationStateChanged)
		}
		prevSnapshotJSON, _ = json.Marshal(curSnap)
	}

	trimmedTradeNo := strings.TrimSpace(providerTradeNo)
	stripePI := ""
	if strings.EqualFold(o.Provider, "stripe") && (strings.HasPrefix(trimmedTradeNo, "pi_") || strings.HasPrefix(trimmedTradeNo, "ch_")) {
		stripePI = trimmedTradeNo
	}

	if _, err := tx.Exec(ctx, `
		UPDATE payment_orders
		SET status = 'paid',
		    provider_trade_no = CASE WHEN $2 <> '' THEN $2 ELSE provider_trade_no END,
		    stripe_payment_intent_id = CASE WHEN $3 <> '' THEN $3 ELSE stripe_payment_intent_id END,
		    prev_plan_snapshot = COALESCE($4, prev_plan_snapshot),
		    paid_at = now()
		WHERE id = $1
	`, o.ID, trimmedTradeNo, stripePI, prevSnapshotJSON); err != nil {
		return err
	}

	idempKey := "order:" + o.OrderNo
	switch o.ProductType {
	case "credits_pack":
		if err := s.grantCreditsTx(ctx, tx, o.UserID, o.CreditsGranted, "paid", "topup", o.OrderNo, idempKey, nil, map[string]any{
			"order_no":   o.OrderNo,
			"product_id": o.ProductID,
			"source":     source,
		}); err != nil {
			return err
		}
	case "plan_monthly", "plan_yearly":
		plan, err := s.GetPlan(ctx, o.ProductID)
		if err != nil {
			return err
		}
		if err := s.setUserPlanWithPaymentTx(ctx, tx, o.UserID, plan, o.PlanDays, idempKey, o.AmountCents, o.Currency); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if s.opsSvc != nil {
		s.opsSvc.RecordPaymentCallbackWithCurrency(o.Provider, "paid", o.Currency, int64(o.AmountCents))
	}
	s.emitBillingUpdated(ctx, o.UserID)
	return nil
}

// AdminRefundOrder 默认以非强制模式（Force: false）退单：对已花光充值点数的订单予以拦截防无损白嫖。
func (s *Service) AdminRefundOrder(ctx context.Context, orderNo, reason string) (*PaymentOrder, error) {
	return s.AdminRefundOrderWithOptions(ctx, orderNo, reason, RefundOrderOptions{Force: false})
}

// AdminRefundOrderWithOptions 在单事务内将已支付订单置为 refunded（不调用外部支付网关退款 API，由管理员在商户后台人工原路退款），
// 并对本地账本、目标赠点桶与升级前原套餐快照执行精准回滚：
//   - 充值包订单：若 paid_credits 小于需追回点数且 !opts.Force，返回 ErrRefundInsufficientCredits；Force: true 时扣空可用差额并记账；
//   - 套餐订单：仅针对该订单专属赠点桶（source = 'order:' + orderNo）核查已消耗点数，不足且 !opts.Force 时同样返回 ErrRefundInsufficientCredits，
//     Force: true 时仅扣空该订单所属桶（绝不误扣管理员手工补偿桶）；若 prev_plan_snapshot 含未过期合法原套餐则完整恢复原套餐与到期日，绝不误切 free。
func (s *Service) AdminRefundOrderWithOptions(ctx context.Context, orderNo, reason string, opts RefundOrderOptions) (*PaymentOrder, error) {
	if s.db == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	orderNo = strings.TrimSpace(orderNo)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "admin_refund"
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var o PaymentOrder
	err = tx.QueryRow(ctx, `
		SELECT id, order_no, COALESCE(invoice_no, ''), user_id, provider, channel,
		       COALESCE(NULLIF(currency, ''), CASE WHEN provider = 'stripe' THEN 'USD' ELSE 'CNY' END),
		       product_type, product_id, amount_cents, proration_credit_cents, credits_granted, plan_days, status,
		       provider_trade_no, COALESCE(stripe_payment_intent_id, ''),
		       COALESCE(expected_from_plan_id, ''), expected_period_end, prev_plan_snapshot,
		       pay_url, qr_code, paid_at, expires_at, created_at
		FROM payment_orders
		WHERE order_no = $1
		FOR UPDATE
	`, orderNo).Scan(
		&o.ID, &o.OrderNo, &o.InvoiceNo, &o.UserID, &o.Provider, &o.Channel, &o.Currency,
		&o.ProductType, &o.ProductID, &o.AmountCents, &o.ProrationCreditCents, &o.CreditsGranted, &o.PlanDays, &o.Status,
		&o.ProviderTradeNo, &o.StripePaymentIntentID,
		&o.ExpectedFromPlanID, &o.ExpectedPeriodEnd, &o.PrevPlanSnapshot,
		&o.PayURL, &o.QRCode, &o.PaidAt, &o.ExpiresAt, &o.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if o.Status != "paid" {
		return nil, fmt.Errorf("%w: order status is %s", ErrOrderNotRefundable, o.Status)
	}

	now := time.Now().UTC()

	switch o.ProductType {
	case "credits_pack":
		if o.CreditsGranted > 0 {
			var paid int64
			if err := tx.QueryRow(ctx, `SELECT paid_credits FROM credit_wallets WHERE user_id = $1 FOR UPDATE`, o.UserID).Scan(&paid); err != nil {
				return nil, err
			}
			var alreadyPartialClawed int64
			_ = tx.QueryRow(ctx, `
				SELECT COALESCE(SUM(-delta_credits), 0)
				FROM credit_ledger
				WHERE user_id = $1 AND ref_id = $2 AND reason = 'order_partial_refund' AND delta_credits < 0
			`, o.UserID, o.OrderNo).Scan(&alreadyPartialClawed)

			requiredClaw := o.CreditsGranted - alreadyPartialClawed
			if requiredClaw < 0 {
				requiredClaw = 0
			}
			if paid < requiredClaw && !opts.Force {
				return nil, fmt.Errorf("%w (%w): user has %d paid credits remaining, less than %d credits required to claw back; pass force=true to force refund",
					ErrRefundInsufficientCredits, ErrOrderNotRefundable, paid, requiredClaw)
			}

			claw := requiredClaw
			if claw > paid {
				claw = paid
			}
			shortfall := requiredClaw - claw

			var activeBonus int64
			_ = tx.QueryRow(ctx, `
				SELECT COALESCE(SUM(remaining_credits), 0)
				FROM credit_buckets
				WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > $2
			`, o.UserID, now).Scan(&activeBonus)
			newPaid := paid - claw
			balanceAfter := newPaid + activeBonus
			if _, err := tx.Exec(ctx, `
				UPDATE credit_wallets SET paid_credits = $1, bonus_credits = $2, updated_at = $3 WHERE user_id = $4
			`, newPaid, activeBonus, now, o.UserID); err != nil {
				return nil, err
			}

			note := fmt.Sprintf("clawed back %d/%d credits", claw, requiredClaw)
			if shortfall > 0 {
				note = fmt.Sprintf("forced refund: clawed back %d/%d credits (shortfall %d unrecovered)", claw, requiredClaw, shortfall)
			}
			metaBytes, _ := json.Marshal(map[string]any{
				"order_no":            o.OrderNo,
				"reason":              reason,
				"force":               opts.Force,
				"credits_granted":     o.CreditsGranted,
				"clawed_back_credits": claw,
				"unrecovered_credits": shortfall,
				"note":                note,
			})
			if _, err := tx.Exec(ctx, `
				INSERT INTO credit_ledger (user_id, delta_credits, balance_after, pool, reason, ref_id, idempotency_key, meta_json)
				VALUES ($1, $2, $3, 'paid', 'order_refund', $4, $5, $6)
				ON CONFLICT (idempotency_key) DO NOTHING
			`, o.UserID, -claw, balanceAfter, o.OrderNo, "refund:"+o.OrderNo, metaBytes); err != nil {
				return nil, err
			}
		}

	case "plan_monthly", "plan_yearly":
		// 1) 严格对齐全局加锁顺序（payment_orders -> user_subscriptions -> credit_wallets -> credit_buckets），
		// 先锁定 user_subscriptions 再执行赠点桶扣回，彻底消除并发退款与 AI 结算之间的 40P01 死锁。
		var curPlan string
		var curEnd *time.Time
		subLocked := false
		if err := tx.QueryRow(ctx, `
			SELECT plan_id, current_period_end FROM user_subscriptions WHERE user_id = $1 FOR UPDATE
		`, o.UserID).Scan(&curPlan, &curEnd); err == nil {
			subLocked = true
		}

		// 2) 核查并追回该套餐订单专属发放的赠点桶（source = 'order:' + o.OrderNo），严格尊重 !opts.Force 且绝不误扣其他来源赠点桶
		orderBucketSource := "order:" + o.OrderNo
		var grantedBonus int64
		_ = tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(delta_credits), 0)
			FROM credit_ledger
			WHERE user_id = $1 AND idempotency_key = $2 AND delta_credits > 0
		`, o.UserID, orderBucketSource).Scan(&grantedBonus)
		if grantedBonus == 0 && strings.HasPrefix(o.OrderNo, "STRINV-") {
			legacyKey := "stripe:invoice:" + strings.TrimPrefix(o.OrderNo, "STRINV-")
			_ = tx.QueryRow(ctx, `
				SELECT COALESCE(SUM(delta_credits), 0)
				FROM credit_ledger
				WHERE user_id = $1 AND idempotency_key = $2 AND delta_credits > 0
			`, o.UserID, legacyKey).Scan(&grantedBonus)
		}

		if grantedBonus > 0 {
			if err := s.clawbackOrderBonusBucketTx(ctx, tx, o.UserID, grantedBonus, o.OrderNo, reason, opts.Force, now); err != nil {
				return nil, err
			}
		}

		// 3) 回滚订阅状态：若 prev_plan_snapshot 存有尚未过期的原合法付费套餐，精确恢复原套餐、原到期日与原实付信息
		if subLocked {
			var snap PrevPlanSnapshot
			hasActivePrev := false
			if len(o.PrevPlanSnapshot) > 0 && json.Unmarshal(o.PrevPlanSnapshot, &snap) == nil {
				if snap.PlanID != "" && snap.PlanID != "free" && snap.CurrentPeriodEnd != nil && snap.CurrentPeriodEnd.After(now) {
					hasActivePrev = true
				}
			}

			if hasActivePrev {
				restoredStatus := strings.TrimSpace(snap.Status)
				if restoredStatus == "" {
					restoredStatus = "active"
				}
				restoredCur := normalizeOrderCurrency(snap.PaidCurrency)
				var restoredStripeSub *string
				if sID := strings.TrimSpace(snap.StripeSubscriptionID); sID != "" {
					restoredStripeSub = &sID
				}
				if _, err := tx.Exec(ctx, `
					UPDATE user_subscriptions
					SET plan_id = $2,
					    status = $3,
					    current_period_start = $4,
					    current_period_end = $5,
					    paid_amount_cents = $6,
					    paid_currency = $7,
					    stripe_subscription_id = $8,
					    grace_period_end = NULL,
					    scheduled_plan_id = NULL,
					    expiry_reminded_stage = 0,
					    updated_at = $9
					WHERE user_id = $1
				`, o.UserID, snap.PlanID, restoredStatus, snap.CurrentPeriodStart, snap.CurrentPeriodEnd,
					snap.PaidAmountCents, restoredCur, restoredStripeSub, now); err != nil {
					return nil, err
				}
			} else if curPlan == o.ProductID && curEnd != nil && curEnd.After(now) && o.PlanDays > 0 {
				rolledEnd := curEnd.Add(-time.Duration(o.PlanDays) * 24 * time.Hour)
				if !rolledEnd.After(now) {
					if _, err := tx.Exec(ctx, `
						UPDATE user_subscriptions
						SET plan_id = 'free',
						    status = 'active',
						    current_period_end = NULL,
						    paid_amount_cents = 0,
						    paid_currency = 'CNY',
						    stripe_subscription_id = NULL,
						    grace_period_end = NULL,
						    scheduled_plan_id = NULL,
						    expiry_reminded_stage = 0,
						    updated_at = $2
						WHERE user_id = $1
					`, o.UserID, now); err != nil {
						return nil, err
					}
				} else {
					if _, err := tx.Exec(ctx, `
						UPDATE user_subscriptions
						SET current_period_end = $2, updated_at = $3
						WHERE user_id = $1
					`, o.UserID, rolledEnd, now); err != nil {
						return nil, err
					}
				}
			}
		}
	}

	if err := tx.QueryRow(ctx, `
		UPDATE payment_orders
		SET status = 'refunded', refunded_at = $2, refund_reason = $3
		WHERE id = $1
		RETURNING refunded_at
	`, o.ID, now, reason).Scan(&o.RefundedAt); err != nil {
		return nil, err
	}
	o.Status = "refunded"
	o.RefundReason = reason

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if s.opsSvc != nil {
		s.opsSvc.RecordPaymentCallback(o.Provider, "refunded", 0)
	}
	s.emitBillingUpdated(ctx, o.UserID)
	return &o, nil
}

func (s *Service) clawbackOrderBonusBucketTx(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	grantedBonus int64,
	orderNo, reason string,
	force bool,
	now time.Time,
) error {
	if grantedBonus <= 0 {
		return nil
	}
	var paid int64
	if err := tx.QueryRow(ctx, `SELECT paid_credits FROM credit_wallets WHERE user_id = $1 FOR UPDATE`, userID).Scan(&paid); err != nil {
		return err
	}

	bucketSource := "order:" + orderNo
	rows, err := tx.Query(ctx, `
		SELECT id, remaining_credits, expires_at
		FROM credit_buckets
		WHERE user_id = $1 AND source = $2
		ORDER BY created_at DESC
		FOR UPDATE
	`, userID, bucketSource)
	if err != nil {
		return err
	}
	type bRow struct {
		id  uuid.UUID
		rem int64
		exp time.Time
	}
	var orderBuckets []bRow
	var bucketRemaining int64
	for rows.Next() {
		var b bRow
		if err := rows.Scan(&b.id, &b.rem, &b.exp); err != nil {
			rows.Close()
			return err
		}
		if b.rem > 0 && b.exp.After(now) {
			bucketRemaining += b.rem
		}
		orderBuckets = append(orderBuckets, b)
	}
	rows.Close()

	if bucketRemaining < grantedBonus && !force {
		return fmt.Errorf("%w (%w): order bonus bucket has %d remaining credits, less than %d granted; pass force=true to force refund",
			ErrRefundInsufficientCredits, ErrOrderNotRefundable, bucketRemaining, grantedBonus)
	}

	left := grantedBonus
	var clawed int64
	for _, b := range orderBuckets {
		if left <= 0 {
			break
		}
		if b.rem <= 0 {
			continue
		}
		take := b.rem
		if take > left {
			take = left
		}
		if _, err := tx.Exec(ctx, `UPDATE credit_buckets SET remaining_credits = remaining_credits - $1 WHERE id = $2`, take, b.id); err != nil {
			return err
		}
		if b.exp.After(now) {
			clawed += take
		}
		left -= take
	}
	shortfall := grantedBonus - clawed
	if shortfall < 0 {
		shortfall = 0
	}

	var activeBonus int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(remaining_credits), 0)
		FROM credit_buckets
		WHERE user_id = $1 AND remaining_credits > 0 AND expires_at > $2
	`, userID, now).Scan(&activeBonus); err != nil {
		return err
	}
	balanceAfter := paid + activeBonus
	if _, err := tx.Exec(ctx, `
		UPDATE credit_wallets SET bonus_credits = $1, updated_at = $2 WHERE user_id = $3
	`, activeBonus, now, userID); err != nil {
		return err
	}

	note := fmt.Sprintf("clawed back %d/%d plan bonus credits from %s", clawed, grantedBonus, bucketSource)
	if shortfall > 0 {
		note = fmt.Sprintf("forced plan refund: clawed back %d/%d bonus credits from %s (shortfall %d unrecovered)", clawed, grantedBonus, bucketSource, shortfall)
	}
	metaBytes, _ := json.Marshal(map[string]any{
		"order_no":            orderNo,
		"reason":              reason,
		"force":               force,
		"credits_granted":     grantedBonus,
		"clawed_back_credits": clawed,
		"unrecovered_credits": shortfall,
		"bucket_source":       bucketSource,
		"note":                note,
	})
	_, err = tx.Exec(ctx, `
		INSERT INTO credit_ledger (user_id, delta_credits, balance_after, pool, reason, ref_id, idempotency_key, meta_json)
		VALUES ($1, $2, $3, 'bonus', 'order_refund', $4, $5, $6)
		ON CONFLICT (idempotency_key) DO NOTHING
	`, userID, -clawed, balanceAfter, orderNo, "refund:"+orderNo, metaBytes)
	return err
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

func (s *Service) GetAdminOverview(ctx context.Context, days int) (*AdminOverview, error) {
	if days <= 0 || days > 90 {
		days = 14
	}
	res := &AdminOverview{
		DeploymentMode: s.DeploymentMode(),
		BillingEnabled: s.IsEnabled(),
		Trend:          make([]AdminOverviewDay, 0, days),
	}
	if s.db == nil {
		return res, nil
	}

	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&res.TotalUsers)
	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM mail_accounts WHERE sync_status != 'paused'`).Scan(&res.ActiveMailAccounts)
	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM ai_usage_logs WHERE created_at >= now() - INTERVAL '7 days'`).Scan(&res.AIRequests7d)
	_ = s.db.QueryRow(ctx, `SELECT COALESCE(SUM(-delta_credits), 0) FROM credit_ledger WHERE delta_credits < 0 AND reason LIKE 'ai_%' AND created_at >= now() - INTERVAL '7 days'`).Scan(&res.CreditsCharged7d)
	_ = s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount_cents), 0),
		       COALESCE(SUM(amount_cents) FILTER (WHERE UPPER(COALESCE(NULLIF(currency, ''), CASE WHEN provider = 'stripe' THEN 'USD' ELSE 'CNY' END)) = 'CNY'), 0),
		       COALESCE(SUM(amount_cents) FILTER (WHERE UPPER(COALESCE(NULLIF(currency, ''), CASE WHEN provider = 'stripe' THEN 'USD' ELSE 'CNY' END)) = 'USD'), 0)
		FROM payment_orders
		WHERE status = 'paid' AND paid_at >= now() - INTERVAL '30 days'
	`).Scan(&res.Revenue30dCents, &res.Revenue30dCNYCents, &res.Revenue30dUSDCents)
	_ = s.db.QueryRow(ctx, `SELECT COALESCE(SUM(storage_used_bytes), 0) FROM users`).Scan(&res.TotalStorageUsedBytes)
	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM attachments WHERE stored_remotely = TRUE`).Scan(&res.RemoteAttachmentsCnt)

	// 构建连续 N 天 UTC 日期桶，并在 SQL 层统一使用 AT TIME ZONE 'UTC' 对齐跨日边界
	dayMap := make(map[string]*AdminOverviewDay, days)
	now := time.Now().UTC()
	cutoffUTC := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(days - 1))
	for i := days - 1; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		entry := &AdminOverviewDay{Date: d}
		dayMap[d] = entry
		res.Trend = append(res.Trend, *entry)
	}

	if rows, err := s.db.Query(ctx, `
		SELECT to_char((paid_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'),
		       COALESCE(SUM(amount_cents), 0),
		       COALESCE(SUM(amount_cents) FILTER (WHERE UPPER(COALESCE(NULLIF(currency, ''), CASE WHEN provider = 'stripe' THEN 'USD' ELSE 'CNY' END)) = 'CNY'), 0),
		       COALESCE(SUM(amount_cents) FILTER (WHERE UPPER(COALESCE(NULLIF(currency, ''), CASE WHEN provider = 'stripe' THEN 'USD' ELSE 'CNY' END)) = 'USD'), 0)
		FROM payment_orders
		WHERE status = 'paid' AND paid_at >= $1
		GROUP BY 1
	`, cutoffUTC); err == nil {
		for rows.Next() {
			var d string
			var totalV, cnyV, usdV int64
			if rows.Scan(&d, &totalV, &cnyV, &usdV) == nil && dayMap[d] != nil {
				dayMap[d].RevenueCents = totalV
				dayMap[d].RevenueCNYCents = cnyV
				dayMap[d].RevenueUSDCents = usdV
			}
		}
		rows.Close()
	}

	if rows, err := s.db.Query(ctx, `
		SELECT to_char((created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'), COALESCE(SUM(-delta_credits), 0)
		FROM credit_ledger
		WHERE delta_credits < 0 AND reason LIKE 'ai_%' AND created_at >= $1
		GROUP BY 1
	`, cutoffUTC); err == nil {
		for rows.Next() {
			var d string
			var v int64
			if rows.Scan(&d, &v) == nil && dayMap[d] != nil {
				dayMap[d].CreditsUsed = v
			}
		}
		rows.Close()
	}

	if rows, err := s.db.Query(ctx, `
		SELECT to_char((created_at AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD'), COUNT(*)
		FROM users
		WHERE created_at >= $1
		GROUP BY 1
	`, cutoffUTC); err == nil {
		for rows.Next() {
			var d string
			var v int64
			if rows.Scan(&d, &v) == nil && dayMap[d] != nil {
				dayMap[d].NewUsers = v
			}
		}
		rows.Close()
	}

	for i := range res.Trend {
		if ptr := dayMap[res.Trend[i].Date]; ptr != nil {
			res.Trend[i] = *ptr
		}
	}
	return res, nil
}
