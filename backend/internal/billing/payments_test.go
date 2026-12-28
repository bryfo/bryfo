//go:build !local_lite

package billing

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/settings"

	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	"github.com/go-pay/gopay/wechat/v3"
	"github.com/google/uuid"
)

func TestYuanToCentsExactDecimal(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
	}{
		{"10.00", 1000},
		{"19.99", 1999},
		{"0.01", 1},
		{"200", 20000},
	}
	for _, tc := range cases {
		got, err := yuanStringToCents(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("yuanStringToCents(%q) = (%d, %v), want %d", tc.raw, got, err, tc.want)
		}
	}
	if _, err := yuanStringToCents("10.005"); err == nil {
		t.Fatal("expected sub-cent fractional amount to fail")
	}
	if _, err := yuanStringToCents("-5.00"); err == nil {
		t.Fatal("expected negative amount to fail")
	}
	if got := centsToYuanString(1990); got != "19.90" {
		t.Fatalf("centsToYuanString(1990) = %q, want 19.90", got)
	}
}

func TestEPaySignAndCallbackVerification(t *testing.T) {
	cfg := PaymentGatewayConfig{
		EPay: EPayConfig{
			Enabled:    true,
			GatewayURL: "https://pay.example.com",
			PID:        "1001",
			Key:        "test_epay_secret_key",
		},
	}

	prov := epayProvider{}
	order := &PaymentOrder{
		OrderNo:     "INL202611250001",
		Channel:     "alipay",
		AmountCents: 1990,
	}
	res, err := prov.CreateOrder(t.Context(), order, "Bryfo Pro", cfg, "https://app.example.com")
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if !strings.HasPrefix(res.PayURL, "https://pay.example.com/submit.php?") || !strings.Contains(res.PayURL, "sign=") {
		t.Fatalf("unexpected pay_url: %q", res.PayURL)
	}

	// Build valid callback
	cbParams := map[string]string{
		"pid":          "1001",
		"trade_no":     "EPAY998877",
		"out_trade_no": "INL202611250001",
		"type":         "alipay",
		"name":         "Bryfo Pro",
		"money":        "19.90",
		"trade_status": "TRADE_SUCCESS",
	}
	cbParams["sign"] = signEPayParams(cbParams, cfg.EPay.Key)
	cbParams["sign_type"] = "MD5"

	q := url.Values{}
	for k, v := range cbParams {
		q.Set(k, v)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/payments/callback/epay?"+q.Encode(), nil)
	notif, err := prov.VerifyCallback(req, cfg)
	if err != nil {
		t.Fatalf("VerifyCallback valid failed: %v", err)
	}
	if notif.OrderNo != "INL202611250001" || notif.ProviderTradeNo != "EPAY998877" || notif.PaidCents != 1990 {
		t.Fatalf("unexpected callback notification: %+v", notif)
	}

	// Tampered amount must fail signature check
	q.Set("money", "0.01")
	tamperedReq := httptest.NewRequest(http.MethodGet, "/api/v1/payments/callback/epay?"+q.Encode(), nil)
	if _, err := prov.VerifyCallback(tamperedReq, cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on tampered money, got %v", err)
	}

	// Mismatched PID must fail
	badPID := map[string]string{
		"pid":          "9999",
		"trade_no":     "EPAY998877",
		"out_trade_no": "INL202611250001",
		"type":         "alipay",
		"name":         "Bryfo Pro",
		"money":        "19.90",
		"trade_status": "TRADE_SUCCESS",
	}
	badPID["sign"] = signEPayParams(badPID, cfg.EPay.Key)
	badPID["sign_type"] = "MD5"
	qBadPID := url.Values{}
	for k, v := range badPID {
		qBadPID.Set(k, v)
	}
	if _, err := prov.VerifyCallback(httptest.NewRequest(http.MethodGet, "/api/v1/payments/callback/epay?"+qBadPID.Encode(), nil), cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on pid mismatch, got %v", err)
	}

	// Non-success status must fail
	cbParams["trade_status"] = "WAIT_BUYER_PAY"
	cbParams["sign"] = signEPayParams(cbParams, cfg.EPay.Key)
	q2 := url.Values{}
	for k, v := range cbParams {
		q2.Set(k, v)
	}
	pendingReq := httptest.NewRequest(http.MethodGet, "/api/v1/payments/callback/epay?"+q2.Encode(), nil)
	if _, err := prov.VerifyCallback(pendingReq, cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on non-success status, got %v", err)
	}
}

func TestAlipayRSA2CallbackFailClosedAndValid(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey: %v", err)
	}
	pubBase64 := base64.StdEncoding.EncodeToString(pubDER)

	cfg := PaymentGatewayConfig{
		Alipay: AlipayConfig{
			Enabled:         true,
			AppID:           "2021000111222333",
			AlipayPublicKey: pubBase64,
		},
	}

	makeReq := func(fields map[string]string, signKey *rsa.PrivateKey, overrideSign string) *http.Request {
		bm := make(gopay.BodyMap)
		form := url.Values{}
		for k, v := range fields {
			if k != "sign" && k != "sign_type" {
				bm.Set(k, v)
			}
			form.Set(k, v)
		}
		if overrideSign != "" {
			form.Set("sign", overrideSign)
		} else if signKey != nil {
			sig, serr := alipay.GetRsaSign(bm, alipay.RSA2, signKey)
			if serr != nil {
				t.Fatalf("GetRsaSign: %v", serr)
			}
			form.Set("sign", sig)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback/alipay", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req
	}

	prov := alipayProvider{}
	baseFields := map[string]string{
		"app_id":       "2021000111222333",
		"out_trade_no": "INL202611250099",
		"trade_no":     "202611252200140001",
		"total_amount": "19.00",
		"trade_status": "TRADE_SUCCESS",
		"sign_type":    "RSA2",
	}

	// 1. 合法 RSA2 签名通过
	notif, err := prov.VerifyCallback(makeReq(baseFields, priv, ""), cfg)
	if err != nil {
		t.Fatalf("expected valid alipay RSA2 callback to pass, got %v", err)
	}
	if notif.OrderNo != "INL202611250099" || notif.PaidCents != 1900 {
		t.Fatalf("unexpected alipay notification: %+v", notif)
	}

	// 2. 错误签名必拒
	if _, err := prov.VerifyCallback(makeReq(baseFields, nil, base64.StdEncoding.EncodeToString([]byte("forged-signature"))), cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on forged signature, got %v", err)
	}

	// 3. 缺失签名必拒
	if _, err := prov.VerifyCallback(makeReq(baseFields, nil, ""), cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on missing sign, got %v", err)
	}

	// 4. 用另一把私钥签名必拒
	otherPriv, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, err := prov.VerifyCallback(makeReq(baseFields, otherPriv, ""), cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on wrong RSA2 key, got %v", err)
	}

	// 5. 签名合法但 app_id 不匹配必拒
	mismatchFields := map[string]string{
		"app_id":       "2021999999999999",
		"out_trade_no": "INL202611250099",
		"trade_no":     "202611252200140001",
		"total_amount": "19.00",
		"trade_status": "TRADE_SUCCESS",
		"sign_type":    "RSA2",
	}
	if _, err := prov.VerifyCallback(makeReq(mismatchFields, priv, ""), cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on app_id mismatch, got %v", err)
	}
}

func TestWxPayV3CallbackFailClosedAndCache(t *testing.T) {
	platPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	apiV3Key := "0123456789abcdef0123456789abcdef" // 32 bytes AES-256-GCM
	const wxSerial = "WXPLATSERIAL001"

	cfg := PaymentGatewayConfig{
		WxPay: WxPayConfig{
			Enabled:    true,
			MchID:      "1900000001",
			AppID:      "wx1122334455667788",
			SerialNo:   "MCHSERIAL001",
			APIv3Key:   apiV3Key,
			PrivateKey: "dummy-mch-key",
		},
	}

	buildWxNotifyReq := func(appID, mchID string, signKey *rsa.PrivateKey, headerSerial string, tamperBody bool) *http.Request {
		plain := wechat.V3DecryptPayResult{
			Appid:         appID,
			Mchid:         mchID,
			OutTradeNo:    "INL202611250777",
			TransactionId: "420000000120261125",
			TradeState:    "SUCCESS",
			Amount:        &wechat.Amount{Total: 4900, Currency: "CNY"},
		}
		plainBytes, _ := json.Marshal(plain)

		nonce := "123456789012"
		aad := "transaction"
		block, _ := aes.NewCipher([]byte(apiV3Key))
		gcm, _ := cipher.NewGCM(block)
		ct := gcm.Seal(nil, []byte(nonce), plainBytes, []byte(aad))

		bodyObj := map[string]any{
			"id":            "EV-001",
			"create_time":   "2026-11-25T12:00:00+08:00",
			"event_type":    "TRANSACTION.SUCCESS",
			"resource_type": "encrypt-resource",
			"resource": map[string]any{
				"algorithm":       "AEAD_AES_256_GCM",
				"ciphertext":      base64.StdEncoding.EncodeToString(ct),
				"associated_data": aad,
				"nonce":           nonce,
			},
		}
		bodyBytes, _ := json.Marshal(bodyObj)

		ts := "1764043200"
		wxNonce := "wxnonceabc"
		signStr := ts + "\n" + wxNonce + "\n" + string(bodyBytes) + "\n"
		sum := sha256.Sum256([]byte(signStr))
		sigBytes, _ := rsa.SignPKCS1v15(rand.Reader, signKey, crypto.SHA256, sum[:])
		sig := base64.StdEncoding.EncodeToString(sigBytes)

		wireBody := bodyBytes
		if tamperBody {
			wireBody = append(wireBody, ' ')
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback/wxpay", bytes.NewReader(wireBody))
		req.Header.Set(wechat.HeaderTimestamp, ts)
		req.Header.Set(wechat.HeaderNonce, wxNonce)
		req.Header.Set(wechat.HeaderSignature, sig)
		req.Header.Set(wechat.HeaderSerial, headerSerial)
		return req
	}

	origFetcher := wxFetchPlatformKeys
	defer func() {
		wxFetchPlatformKeys = origFetcher
		resetWxCertCache()
	}()

	prov := wxpayProvider{}

	// 1. 拉取平台证书/公钥失败：必须 Fail-Closed 返回 ErrInvalidCallback，绝不可跳过验签
	resetWxCertCache()
	wxFetchPlatformKeys = func(WxPayConfig) (map[string]*rsa.PublicKey, error) {
		return nil, errors.New("wechat cert endpoint unreachable")
	}
	reqValidPayload := buildWxNotifyReq(cfg.WxPay.AppID, cfg.WxPay.MchID, platPriv, wxSerial, false)
	if _, err := prov.VerifyCallback(reqValidPayload, cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected Fail-Closed ErrInvalidCallback when platform cert fetch fails, got %v", err)
	}

	// 2. WxPublicKeyMap 返回空 map：必须 Fail-Closed 返回 ErrInvalidCallback
	resetWxCertCache()
	wxFetchPlatformKeys = func(WxPayConfig) (map[string]*rsa.PublicKey, error) {
		return map[string]*rsa.PublicKey{}, nil
	}
	reqValidPayload2 := buildWxNotifyReq(cfg.WxPay.AppID, cfg.WxPay.MchID, platPriv, wxSerial, false)
	if _, err := prov.VerifyCallback(reqValidPayload2, cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected Fail-Closed ErrInvalidCallback when pkMap is empty, got %v", err)
	}

	// 3. 篡改请求体 / 伪造签名：必须返回 ErrInvalidCallback
	resetWxCertCache()
	fetchCalls := 0
	wxFetchPlatformKeys = func(WxPayConfig) (map[string]*rsa.PublicKey, error) {
		fetchCalls++
		return map[string]*rsa.PublicKey{wxSerial: &platPriv.PublicKey}, nil
	}
	tamperedReq := buildWxNotifyReq(cfg.WxPay.AppID, cfg.WxPay.MchID, platPriv, wxSerial, true)
	if _, err := prov.VerifyCallback(tamperedReq, cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on tampered body, got %v", err)
	}

	// 4. 缺失微信签名头：直接拒绝
	noHeaderReq := httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback/wxpay", strings.NewReader(`{}`))
	if _, err := prov.VerifyCallback(noHeaderReq, cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on missing headers, got %v", err)
	}

	// 5. 签名合法但解密出的 appid / mchid 不匹配：必须返回 ErrInvalidCallback
	wrongAppReq := buildWxNotifyReq("wxOTHERAPPID", cfg.WxPay.MchID, platPriv, wxSerial, false)
	if _, err := prov.VerifyCallback(wrongAppReq, cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on appid mismatch, got %v", err)
	}
	wrongMchReq := buildWxNotifyReq(cfg.WxPay.AppID, "9999999999", platPriv, wxSerial, false)
	if _, err := prov.VerifyCallback(wrongMchReq, cfg); !errors.Is(err, ErrInvalidCallback) {
		t.Fatalf("expected ErrInvalidCallback on mchid mismatch, got %v", err)
	}

	// 6. 合法请求通过，且二次调用命中平台公钥内存缓存（fetchCalls 不再增长）
	okReq1 := buildWxNotifyReq(cfg.WxPay.AppID, cfg.WxPay.MchID, platPriv, wxSerial, false)
	notif, err := prov.VerifyCallback(okReq1, cfg)
	if err != nil {
		t.Fatalf("expected valid wxpay callback to succeed, got %v", err)
	}
	if notif.OrderNo != "INL202611250777" || notif.PaidCents != 4900 {
		t.Fatalf("unexpected wxpay notif: %+v", notif)
	}
	beforeCalls := fetchCalls
	okReq2 := buildWxNotifyReq(cfg.WxPay.AppID, cfg.WxPay.MchID, platPriv, wxSerial, false)
	if _, err := prov.VerifyCallback(okReq2, cfg); err != nil {
		t.Fatalf("expected cached wxpay callback to succeed, got %v", err)
	}
	if fetchCalls != beforeCalls {
		t.Fatalf("expected wx cert cache hit (fetchCalls=%d, want %d)", fetchCalls, beforeCalls)
	}
}

func TestRenderOrderReceiptHTMLAndEscaping(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	order := &PaymentOrder{
		ID:                   uuid.New(),
		OrderNo:              "INL202611250088",
		InvoiceNo:            "INV-20261125-ABCD",
		Provider:             "stripe",
		Channel:              "card",
		ProductType:          "plan_monthly",
		ProductID:            "ultra",
		AmountCents:          3950,
		ProrationCreditCents: 950,
		PlanDays:             30,
		Status:               "refunded",
		ProviderTradeNo:      "pi_123",
		PaidAt:               &now,
		RefundedAt:           &now,
		RefundReason:         `<script>alert("xss")</script>`,
	}
	htmlOut := RenderOrderReceiptHTML(order, `alice+<test>@example.com`)
	if !strings.Contains(htmlOut, "INV-20261125-ABCD") || !strings.Contains(htmlOut, "Tax ID / Reg No.") {
		t.Fatalf("receipt missing invoice no or tax header: %s", htmlOut)
	}
	if !strings.Contains(htmlOut, "-$9.50 USD") || !strings.Contains(htmlOut, "$39.50 USD") {
		t.Fatalf("receipt missing proration or total: %s", htmlOut)
	}
	if strings.Contains(htmlOut, "<script>") {
		t.Fatalf("XSS payload was not escaped in receipt HTML")
	}

	// 零小数币种（JPY / KRW）收据绝不可除以 100
	jpyOrder := &PaymentOrder{
		ID:          uuid.New(),
		OrderNo:     "INL202611250089",
		Provider:    "stripe",
		Channel:     "card",
		Currency:    "JPY",
		ProductType: "plan_monthly",
		ProductID:   "pro",
		AmountCents: 1500,
		PlanDays:    30,
		Status:      "paid",
		PaidAt:      &now,
	}
	jpyHTML := RenderOrderReceiptHTML(jpyOrder, "bob@example.com")
	if !strings.Contains(jpyHTML, "¥1500 JPY") {
		t.Fatalf("expected zero-decimal JPY formatting ¥1500 JPY, got: %s", jpyHTML)
	}
	krwOrder := *jpyOrder
	krwOrder.Currency = "KRW"
	krwOrder.AmountCents = 15000
	krwHTML := RenderOrderReceiptHTML(&krwOrder, "bob@example.com")
	if !strings.Contains(krwHTML, "₩15000 KRW") {
		t.Fatalf("expected zero-decimal KRW formatting ₩15000 KRW, got: %s", krwHTML)
	}
}

func TestPaymentGatewayConfigMaskedHidesSecrets(t *testing.T) {
	cfg := PaymentGatewayConfig{
		EPay:   EPayConfig{Enabled: true, GatewayURL: "https://pay.example.com", PID: "1", Key: "secret1"},
		Alipay: AlipayConfig{Enabled: true, AppID: "app1", PrivateKey: "priv1", AlipayPublicKey: "pub1"},
		WxPay:  WxPayConfig{Enabled: true, MchID: "mch1", APIv3Key: "v3key", PrivateKey: "wxpriv"},
	}
	masked := cfg.Masked()
	if masked.EPay.Key != "" || !masked.EPay.HasKey {
		t.Fatalf("epay secret not masked: %+v", masked.EPay)
	}
	if masked.Alipay.PrivateKey != "" || !masked.Alipay.HasPrivateKey || masked.Alipay.AlipayPublicKey != "" || !masked.Alipay.HasAlipayPublicKey {
		t.Fatalf("alipay secret not masked: %+v", masked.Alipay)
	}
	if masked.WxPay.APIv3Key != "" || !masked.WxPay.HasAPIv3Key || masked.WxPay.PrivateKey != "" || !masked.WxPay.HasPrivateKey {
		t.Fatalf("wxpay secret not masked: %+v", masked.WxPay)
	}
	if len(cfg.EnabledProviders()) != 3 {
		t.Fatalf("expected 3 enabled providers, got %d", len(cfg.EnabledProviders()))
	}

	cfg.Stripe = StripeConfig{
		Enabled:        true,
		SecretKey:      "sk_test_123",
		PublishableKey: "pk_test_123",
		WebhookSecret:  "whsec_123",
	}
	maskedWithStripe := cfg.Masked()
	if maskedWithStripe.Stripe.SecretKey != "" || !maskedWithStripe.Stripe.HasSecretKey ||
		maskedWithStripe.Stripe.WebhookSecret != "" || !maskedWithStripe.Stripe.HasWebhookSecret ||
		maskedWithStripe.Stripe.PublishableKey != "pk_test_123" {
		t.Fatalf("stripe secrets not masked properly: %+v", maskedWithStripe.Stripe)
	}
	if len(cfg.EnabledProviders()) != 4 {
		t.Fatalf("expected 4 enabled providers when stripe enabled, got %d", len(cfg.EnabledProviders()))
	}
}

func TestSavePaymentGatewayConfigPreservesStripeAndEnvFallback(t *testing.T) {
	appCfg := &config.Config{
		DeploymentMode:       "cloud",
		BillingEnabled:       true,
		AppPublicURL:         "https://mail.example.com",
		StripeSecretKey:      "sk_test_env_fallback",
		StripePublishableKey: "pk_test_env_fallback",
		StripeWebhookSecret:  "whsec_env_fallback",
		StripeCurrency:       "usd",
	}
	st := settings.NewMemoryStore(appCfg, nil)
	svc := NewService(nil, nil, nil, appCfg, st, nil, nil, nil)
	ctx := t.Context()

	maskedInit, err := svc.GetMaskedPaymentGatewayConfig(ctx)
	if err != nil {
		t.Fatalf("GetMaskedPaymentGatewayConfig initial: %v", err)
	}
	if !maskedInit.Stripe.Enabled || !maskedInit.Stripe.HasSecretKey || !maskedInit.Stripe.HasWebhookSecret ||
		maskedInit.Stripe.SecretKey != "" || maskedInit.Stripe.PublishableKey != "pk_test_env_fallback" {
		t.Fatalf("unexpected initial masked stripe config from env fallback: %+v", maskedInit.Stripe)
	}

	// 旧版管理台请求体未携带 "stripe" 对象时，绝不可静默清空已启用的 Stripe 配置
	var partialPayload PaymentGatewayConfig
	if err := json.Unmarshal([]byte(`{
		"epay": {"enabled": true, "gateway_url": "https://pay.example.com", "pid": "1001", "key": "epay_k1"}
	}`), &partialPayload); err != nil {
		t.Fatalf("json.Unmarshal partial gateway payload: %v", err)
	}
	saved, err := svc.SavePaymentGatewayConfig(ctx, partialPayload)
	if err != nil {
		t.Fatalf("SavePaymentGatewayConfig partial: %v", err)
	}
	if !saved.Stripe.Enabled || !saved.Stripe.HasSecretKey || saved.Stripe.PublishableKey != "pk_test_env_fallback" {
		t.Fatalf("SavePaymentGatewayConfig silently wiped Stripe config: %+v", saved.Stripe)
	}

	// 跨源 SuccessURL 必须被同源校验拒绝
	var badRedirect PaymentGatewayConfig
	_ = json.Unmarshal([]byte(`{
		"stripe": {"enabled": true, "publishable_key": "pk_test_env_fallback", "success_url": "https://evil.example.org/steal"}
	}`), &badRedirect)
	if _, err := svc.SavePaymentGatewayConfig(ctx, badRedirect); err == nil {
		t.Fatal("expected cross-origin stripe.success_url to be rejected")
	}

	// Changing epay.gateway_url origin with empty epay.key must return ErrAPIKeyRequiredOnOriginChange
	var epayOriginChange PaymentGatewayConfig
	_ = json.Unmarshal([]byte(`{
		"epay": {"enabled": true, "gateway_url": "https://other-pay.example.com", "pid": "1001", "key": ""}
	}`), &epayOriginChange)
	if _, err := svc.SavePaymentGatewayConfig(ctx, epayOriginChange); !errors.Is(err, settings.ErrAPIKeyRequiredOnOriginChange) {
		t.Fatalf("expected ErrAPIKeyRequiredOnOriginChange on epay.gateway_url origin change, got %v", err)
	}

	if ordNo := generateOrderNo(); !strings.HasPrefix(ordNo, "BRY") {
		t.Fatalf("expected order number prefix BRY, got %q", ordNo)
	}

	// External pay_url scheme validation blocks javascript:/data: and enforces https:// in cloud mode
	for _, bad := range []string{"javascript:alert(1)", "data:text/html,<script>", "//evil.example/pay", "/relative/pay"} {
		if _, err := validateSafeExternalPayURL(bad, false); err == nil {
			t.Fatalf("expected unsafe external pay_url %q to be rejected", bad)
		}
	}
	if _, err := validateSafeExternalPayURL("http://pay.example.com/checkout", true); err == nil {
		t.Fatal("expected plaintext http pay_url to be rejected in cloud mode")
	}
	if got, err := validateSafeExternalPayURL("https://pay.example.com/checkout?id=1", true); err != nil || got == "" {
		t.Fatalf("expected https pay_url allowed in cloud mode, got %q err=%v", got, err)
	}
}
