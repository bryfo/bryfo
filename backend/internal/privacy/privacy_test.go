package privacy

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"bryfo/internal/crypto"
	"bryfo/internal/netguard"

	"github.com/redis/go-redis/v9"
)

func enabledConfig(mode string) *Config {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Mode = mode
	return cfg
}

func TestValidateChineseIDCard(t *testing.T) {
	// 官方标准测试身份证（含 X 校验位）与合法数字校验位
	validCases := []string{
		"11010519491231002X",
		"11010519491231002x",
		"440524188001010014", // 1880 < 1900 should fail below! Wait: use 1988
	}
	_ = validCases

	// 构造两个合法 18 位身份证（数字校验位 & X 校验位）
	chk1, ok := ComputeChineseIDCardCheck("31011519920518231")
	if !ok {
		t.Fatal("failed to compute check digit")
	}
	idNum := "31011519920518231" + string(chk1)

	if !ValidateChineseIDCard("11010519491231002X") {
		t.Fatal("expected 11010519491231002X to be valid")
	}
	if !ValidateChineseIDCard("11010519491231002x") {
		t.Fatal("expected lowercase x check digit to be valid")
	}
	if !ValidateChineseIDCard(idNum) {
		t.Fatalf("expected generated ID %s to be valid", idNum)
	}

	invalidCases := []string{
		"110105194912310020", // 校验位错误
		"99010519900101001X", // 非法省份码 99
		"110105202102290010", // 2021 非闰年 2 月 29 日
		"202611250000123456", // 普通 18 位订单号
		"11010519900101123",  // 17 位
	}
	for _, bad := range invalidCases {
		if ValidateChineseIDCard(bad) {
			t.Errorf("expected %q to be rejected as invalid ID card", bad)
		}
	}

	// 验证检测器只命中合法身份证，忽略普通 18 位订单号
	eng, err := NewEngine(enabledConfig(ModeObfuscate))
	if err != nil {
		t.Fatal(err)
	}
	text := "订单号 202611250000123456，运单 110105194912310020，真实身份证 11010519491231002X 和 " + idNum
	sess := NewEphemeralSession(eng)
	rep := sess.Mask(context.Background(), text, false)
	if len(rep.Hits) != 2 {
		t.Fatalf("expected exactly 2 valid ID card hits, got %d: %+v", len(rep.Hits), rep.Hits)
	}
	for _, h := range rep.Hits {
		if h.Kind != KindIDCard {
			t.Fatalf("expected kind ID_CARD, got %s", h.Kind)
		}
		if !ValidateChineseIDCard(h.Surrogate) {
			t.Errorf("obfuscated ID card surrogate %q should pass GB 11643-1999 checksum", h.Surrogate)
		}
		if h.Surrogate == h.Original {
			t.Errorf("surrogate should differ from original")
		}
	}
	if got := sess.Unmask(rep.MaskedText); got != text {
		t.Fatalf("round-trip mismatch:\ngot:  %q\nwant: %q", got, text)
	}
}

func TestBankCardLuhnDetectionAndObfuscation(t *testing.T) {
	// 构造标准 Luhn 银行卡（Visa 16 位 + 银联 19 位）
	visa15 := "453201511283036"
	visa := visa15 + string(ComputeLuhnCheckDigit(visa15))
	visaDash := visa[:4] + "-" + visa[4:8] + "-" + visa[8:12] + "-" + visa[12:]

	union18 := "622202123456789012"
	union := union18 + string(ComputeLuhnCheckDigit(union18))

	// 故意破坏校验位
	badCard := visa[:15] + string('0'+((visa[15]-'0'+1)%10))

	if !ValidateLuhn(visa) || !ValidateLuhn(visaDash) || !ValidateLuhn(union) {
		t.Fatal("expected constructed cards to pass Luhn")
	}
	if ValidateLuhn(badCard) {
		t.Fatal("expected modified card to fail Luhn")
	}
	if ValidateLuhn("0000000000000000") {
		t.Fatal("expected all-zero card to fail Luhn")
	}

	eng, err := NewEngine(enabledConfig(ModeObfuscate))
	if err != nil {
		t.Fatal(err)
	}
	text := "无效卡号 " + badCard + "，全零 0000000000000000，Visa卡 " + visaDash + "，银联卡 " + union
	sess := NewEphemeralSession(eng)
	rep := sess.Mask(context.Background(), text, false)
	if len(rep.Hits) != 2 {
		t.Fatalf("expected 2 valid bank card hits, got %d: %+v", len(rep.Hits), rep.Hits)
	}
	for _, h := range rep.Hits {
		if h.Kind != KindBankCard || !h.HighRisk {
			t.Fatalf("expected high_risk BANK_CARD, got %+v", h)
		}
		if !ValidateLuhn(h.Surrogate) {
			t.Errorf("bank card surrogate %q must pass Luhn", h.Surrogate)
		}
		if h.Surrogate == h.Original {
			t.Errorf("surrogate equals original")
		}
	}
	// 带短横线的卡号应保留短横线排版和前 6 位 BIN
	if !strings.HasPrefix(rep.Hits[0].Surrogate, visaDash[:7]) || strings.Count(rep.Hits[0].Surrogate, "-") != 3 {
		t.Errorf("expected formatted bank card surrogate preserving prefix & dashes, got %q", rep.Hits[0].Surrogate)
	}
	if got := sess.Unmask(rep.MaskedText); got != text {
		t.Fatalf("round-trip mismatch: got %q want %q", got, text)
	}
}

func TestPhoneDetectionAndObfuscation(t *testing.T) {
	eng, err := NewEngine(enabledConfig(ModeObfuscate))
	if err != nil {
		t.Fatal(err)
	}

	text := "联系手机 13812345678，国际号 +86-186-0000-1234 与 +1-415-555-2671；" +
		"非手机号：12812345678、长串 99913999998888999、日期 +2026-11-25"
	sess := NewEphemeralSession(eng)
	rep := sess.Mask(context.Background(), text, false)
	if len(rep.Hits) != 3 {
		t.Fatalf("expected 3 phone hits, got %d: %+v", len(rep.Hits), rep.Hits)
	}
	if !strings.HasPrefix(rep.Hits[0].Surrogate, "138") || len(rep.Hits[0].Surrogate) != 11 {
		t.Errorf("expected CN mobile surrogate preserving 138 prefix & len 11, got %q", rep.Hits[0].Surrogate)
	}
	if !strings.HasPrefix(rep.Hits[1].Surrogate, "+86-186-") {
		t.Errorf("expected +86-186- prefix preserved, got %q", rep.Hits[1].Surrogate)
	}
	if !strings.HasPrefix(rep.Hits[2].Surrogate, "+1-415-") {
		t.Errorf("expected +1-415- prefix preserved, got %q", rep.Hits[2].Surrogate)
	}
	if strings.Contains(rep.MaskedText, "13812345678") || strings.Contains(rep.MaskedText, "555-2671") {
		t.Fatalf("masked text leaked original phone: %s", rep.MaskedText)
	}
	if got := sess.Unmask(rep.MaskedText); got != text {
		t.Fatalf("round-trip mismatch: got %q want %q", got, text)
	}
}

func TestOTPContextSensitiveDetection(t *testing.T) {
	eng, err := NewEngine(enabledConfig(ModeObfuscate))
	if err != nil {
		t.Fatal(err)
	}

	// 1. 无关键词上下文：绝不误伤年份、金额、普通数字
	benign := "2026年11月账单合计 5000 元，订单号 482910，消费 $12345，邮编 100080。"
	sessBenign := NewEphemeralSession(eng)
	repBenign := sessBenign.Mask(context.Background(), benign, false)
	if len(repBenign.Hits) != 0 {
		t.Fatalf("expected 0 OTP hits for benign text without keywords, got %+v", repBenign.Hits)
	}

	// 2. 含中英文验证码关键词（含前置数字与后置数字，以及夹杂年份/金额）
	cases := []struct {
		text    string
		wantOTP string
	}{
		{"2026年您的验证码是 482910，消费 ¥5000 元，5分钟内有效。", "482910"},
		{"【某银行】动态密码：839201，切勿告知他人。", "839201"},
		{"Your verification code is: 739204", "739204"},
		{"Use one-time passcode 49182736 to sign in.", "49182736"},
		{"5829 is your GitHub security code.", "5829"},
		{"OTP: 661293 (expires in 10 minutes)", "661293"},
	}

	for _, tc := range cases {
		sess := NewEphemeralSession(eng)
		rep := sess.Mask(context.Background(), tc.text, false)
		if len(rep.Hits) != 1 {
			t.Fatalf("text %q: expected 1 OTP hit, got %d: %+v", tc.text, len(rep.Hits), rep.Hits)
		}
		h := rep.Hits[0]
		if h.Kind != KindOTP || !h.HighRisk || h.Original != tc.wantOTP {
			t.Fatalf("text %q: unexpected hit %+v (want OTP=%s)", tc.text, h, tc.wantOTP)
		}
		if h.Surrogate != "[OTP_1]" {
			t.Errorf("expected structured OTP surrogate [OTP_1], got %q", h.Surrogate)
		}
		if got := sess.Unmask(rep.MaskedText); got != tc.text {
			t.Fatalf("text %q: round-trip failed: got %q", tc.text, got)
		}
		// 模型输出普通 4 位数字（如年份/金额/分机号）绝不会被误还原为真实验证码
		if benignLLM := sess.Unmask("2026年账单 5829 元，验证码为 [OTP_1]"); benignLLM != "2026年账单 5829 元，验证码为 "+tc.wantOTP {
			t.Fatalf("unexpected OTP unmask collision: got %q", benignLLM)
		}
	}
}

func TestSecretDetectionEntropyAndPrefixes(t *testing.T) {
	eng, err := NewEngine(enabledConfig(ModeObfuscate))
	if err != nil {
		t.Fatal(err)
	}

	jwtHeader := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	jwtPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user_9812","role":"admin"}`))
	jwt := jwtHeader + "." + jwtPayload + ".SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"

	pemKey := "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA7VJTUt9Us8cKjMzEfYyjiWA4R4/M2bS1GB4t7\n-----END RSA PRIVATE KEY-----"
	openaiKey := "sk-proj-AbCdEf9876543210XyZaBcDeFgHiJkLm"
	ghToken := "ghp_9xK2mP7qR4vW8zL1nB5cT3yJ6hD0fG2s"
	awsKey := "AKIAIOSFODNN7EXAMPLE"
	dbURL := "postgres://admin:S3cr3tP@ssw0rd!@db.internal.corp:5432/prod"
	dbURLClean := "postgres://admin:S3cr3tPass99@db.internal.corp:5432/prod"
	_ = dbURL
	bearerTok := "Bearer vK9mP2xR7qW4zL8nB3cT6yJ1hD5fG0sA9eU2"

	// 低熵占位密钥与普通 UUID 不应误报
	lowEntropy := "sk-aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	normalUUID := "550e8400-e29b-41d4-a716-446655440000"

	text := strings.Join([]string{
		"OpenAI: " + openaiKey,
		"GitHub: " + ghToken,
		"AWS: " + awsKey,
		"JWT: " + jwt,
		"DB: " + dbURLClean,
		"Auth: " + bearerTok,
		"Key:\n" + pemKey,
		"Dummy: " + lowEntropy,
		"ThreadID: " + normalUUID,
	}, "\n")

	sess := NewEphemeralSession(eng)
	rep := sess.Mask(context.Background(), text, false)

	// 验证低熵示例与 UUID 未被脱敏
	if !strings.Contains(rep.MaskedText, lowEntropy) {
		t.Errorf("low-entropy dummy key should not be masked by entropy gate")
	}
	if !strings.Contains(rep.MaskedText, normalUUID) {
		t.Errorf("standard UUID should not be falsely masked as secret")
	}
	// 验证真实密钥全部脱敏且保留前缀形态
	for _, rawSec := range []string{openaiKey, ghToken, awsKey, jwt, dbURLClean, "vK9mP2xR7qW4zL8nB3cT6yJ1hD5fG0sA9eU2", "MIIEowIBAAKCAQEA7VJTUt9Us8cKjMzEfYyjiWA4R4/M2bS1GB4t7"} {
		if strings.Contains(rep.MaskedText, rawSec) {
			t.Errorf("secret %q leaked into masked text:\n%s", rawSec, rep.MaskedText)
		}
	}
	if !strings.Contains(rep.MaskedText, "sk-proj-") || !strings.Contains(rep.MaskedText, "ghp_") || !strings.Contains(rep.MaskedText, "AKIA") {
		t.Errorf("expected format-preserving secret prefixes in masked text:\n%s", rep.MaskedText)
	}
	if !strings.Contains(rep.MaskedText, "-----BEGIN RSA PRIVATE KEY-----") {
		t.Errorf("expected PEM header preserved")
	}
	if !strings.Contains(rep.MaskedText, "postgres://") {
		t.Errorf("expected DB URI scheme preserved")
	}
	if got := sess.Unmask(rep.MaskedText); got != text {
		t.Fatalf("secret round-trip mismatch:\ngot:\n%s\nwant:\n%s", got, text)
	}
}

func TestIPDetectionAndVersionExclusion(t *testing.T) {
	eng, err := NewEngine(enabledConfig(ModeObfuscate))
	if err != nil {
		t.Fatal(err)
	}
	text := "服务器 IP 192.168.10.25 与公网 203.0.114.9，IPv6 2001:db8:85a3::8a2e:370:7334 与 fe80::1: 备注；" +
		"排除版本号 v1.2.3.4、Version 2.4.6.8、Chrome/120.0.6099.109、0.1.2.3、时间 12:34:56、std::vector"

	sess := NewEphemeralSession(eng)
	rep := sess.Mask(context.Background(), text, false)
	if len(rep.Hits) != 4 {
		t.Fatalf("expected 4 IP hits (2 IPv4 + 2 IPv6), got %d: %+v", len(rep.Hits), rep.Hits)
	}
	for _, h := range rep.Hits {
		if h.Kind != KindIP {
			t.Fatalf("expected kind IP, got %s", h.Kind)
		}
		if strings.Contains(h.Original, ".") {
			if !strings.HasPrefix(h.Surrogate, "198.51.100.") && !strings.HasPrefix(h.Surrogate, "203.0.113.") {
				t.Errorf("expected IPv4 surrogate in RFC 5737 doc range, got %q", h.Surrogate)
			}
		} else {
			if !strings.HasPrefix(h.Surrogate, "2001:db8:") {
				t.Errorf("expected IPv6 surrogate in RFC 3849 doc range, got %q", h.Surrogate)
			}
		}
	}
	for _, keep := range []string{"v1.2.3.4", "Version 2.4.6.8", "Chrome/120.0.6099.109", "12:34:56", "std::vector"} {
		if !strings.Contains(rep.MaskedText, keep) {
			t.Errorf("non-IP token %q should not be masked", keep)
		}
	}
	if got := sess.Unmask(rep.MaskedText); got != text {
		t.Fatalf("round-trip mismatch:\ngot:  %q\nwant: %q", got, text)
	}
}

func TestEmailDomainConsistencyAndAssetExclusion(t *testing.T) {
	eng, err := NewEngine(enabledConfig(ModeObfuscate))
	if err != nil {
		t.Fatal(err)
	}
	text := "发件人 alice.wang@acme-corp.com 抄送 bob@acme-corp.com，再联系 alice.wang@acme-corp.com，图标 logo@2x.png"
	sess := NewEphemeralSession(eng)
	rep := sess.Mask(context.Background(), text, false)
	if len(rep.Hits) != 3 {
		t.Fatalf("expected 3 email hits (excluding logo@2x.png), got %d: %+v", len(rep.Hits), rep.Hits)
	}
	if !strings.Contains(rep.MaskedText, "logo@2x.png") {
		t.Errorf("expected retina asset logo@2x.png excluded from email detection")
	}
	// 同一原文映射同一替身
	if rep.Hits[0].Surrogate != rep.Hits[2].Surrogate {
		t.Errorf("same email mapped to different surrogates: %q vs %q", rep.Hits[0].Surrogate, rep.Hits[2].Surrogate)
	}
	// 同域名映射到同一 .invalid 保形域
	_, dom1, _ := strings.Cut(rep.Hits[0].Surrogate, "@")
	_, dom2, _ := strings.Cut(rep.Hits[1].Surrogate, "@")
	if dom1 != dom2 || !strings.HasSuffix(dom1, ".invalid") {
		t.Errorf("expected shared .invalid domain for same-company emails, got %q and %q", dom1, dom2)
	}
	if got := sess.Unmask(rep.MaskedText); got != text {
		t.Fatalf("round-trip mismatch")
	}
}

func TestAllowlistCustomRulesAndExportImport(t *testing.T) {
	cfg := enabledConfig(ModePlaceholder)
	cfg.Allowlist = []string{"noreply@example.com", "@public.org", "192.168.*"}
	cfg.Rules = append(cfg.Rules, Rule{
		ID:       "custom_emp",
		Name:     "员工工号",
		Kind:     "EMP_ID",
		Pattern:  `EMP-\d{6}`,
		Builtin:  false,
		Enabled:  true,
		HighRisk: false,
	})

	eng, err := NewEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	text := "系统 noreply@example.com 与 info@public.org，私密 ceo@secret.io，内网 192.168.1.5，公网 8.8.8.8，工号 EMP-952701"
	sess := NewEphemeralSession(eng)
	rep := sess.Mask(context.Background(), text, false)

	if !strings.Contains(rep.MaskedText, "noreply@example.com") ||
		!strings.Contains(rep.MaskedText, "info@public.org") ||
		!strings.Contains(rep.MaskedText, "192.168.1.5") {
		t.Fatalf("allowlisted items should remain unmasked: %s", rep.MaskedText)
	}
	if strings.Contains(rep.MaskedText, "ceo@secret.io") || strings.Contains(rep.MaskedText, "8.8.8.8") || strings.Contains(rep.MaskedText, "EMP-952701") {
		t.Fatalf("non-allowlisted items should be masked: %s", rep.MaskedText)
	}
	if !strings.Contains(rep.MaskedText, "{{EMAIL_") || !strings.Contains(rep.MaskedText, "{{EMP_ID_") {
		t.Fatalf("expected placeholder format in masked text: %s", rep.MaskedText)
	}
	if got := sess.Unmask(rep.MaskedText); got != text {
		t.Fatalf("placeholder round-trip failed: got %q want %q", got, text)
	}

	// 非法 RE2 正则与空串匹配正则必须被拒绝
	badCfg := CloneConfig(cfg)
	badCfg.Rules = append(badCfg.Rules, Rule{Name: "bad", Kind: "BAD", Pattern: `[unclosed`, Enabled: true})
	if _, err := NormalizeAndValidate(badCfg); err == nil {
		t.Fatal("expected invalid RE2 regex to fail validation")
	}
	emptyMatchCfg := CloneConfig(cfg)
	emptyMatchCfg.Rules = append(emptyMatchCfg.Rules, Rule{Name: "empty", Kind: "BAD", Pattern: `a*`, Enabled: true})
	if _, err := NormalizeAndValidate(emptyMatchCfg); err == nil {
		t.Fatal("expected empty-matching regex to fail validation")
	}

	// 导出与导入（merge & replace）
	exported := ExportRules(cfg, false)
	if len(exported.Rules) != len(BuiltinRules())+1 {
		t.Fatalf("expected %d exported rules, got %d", len(BuiltinRules())+1, len(exported.Rules))
	}
	base := DefaultConfig()
	merged, cnt, err := ImportRules(base, RulesImportRequest{
		Rules:     exported.Rules,
		Allowlist: exported.Allowlist,
		Mode:      "merge",
	})
	if err != nil || cnt == 0 {
		t.Fatalf("import merge failed: cnt=%d err=%v", cnt, err)
	}
	if len(merged.Rules) != len(BuiltinRules())+1 || len(merged.Allowlist) != 3 {
		t.Fatalf("unexpected merged config: rules=%d allowlist=%d", len(merged.Rules), len(merged.Allowlist))
	}
	// replace 模式清空自定义规则只留新导入的
	replaced, _, err := ImportRules(merged, RulesImportRequest{
		Rules: []Rule{{ID: "custom_only", Name: "新规则", Kind: "PROJ", Pattern: `PRJ-\d{4}`, Enabled: true}},
		Mode:  "replace",
	})
	if err != nil {
		t.Fatalf("import replace failed: %v", err)
	}
	if len(replaced.Rules) != len(BuiltinRules())+1 {
		t.Fatalf("expected exactly 1 custom rule after replace, got %d total rules", len(replaced.Rules))
	}
}

func TestBoundaryPunctuationAndStreamUnmasker(t *testing.T) {
	modes := []string{ModeObfuscate, ModePlaceholder}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			eng, err := NewEngine(enabledConfig(mode))
			if err != nil {
				t.Fatal(err)
			}
			sess := NewEphemeralSession(eng)

			// 包含各种相邻标点/前后缀边界（mailto:、<surrogate>.json、括号、引号、中文标点、流尾 OTP）
			input := "请发送至 mailto:alice.chen@corp.io，附件 alice.chen@corp.io.json，" +
				"地址 <10.20.30.40> (http://10.20.30.40:8080/status)，" +
				"密钥 \"sk-proj-AbCdEf9876543210XyZaBcDe\"，手机号(13912345678)，" +
				"您的验证码是 739204"
			rep := sess.Mask(context.Background(), input, false)
			masked := rep.MaskedText

			if strings.Contains(masked, "alice.chen@corp.io") ||
				strings.Contains(masked, "10.20.30.40") ||
				strings.Contains(masked, "sk-proj-AbCdEf9876543210XyZaBcDe") ||
				strings.Contains(masked, "13912345678") ||
				strings.Contains(masked, "739204") {
				t.Fatalf("masked output leaked original sensitive data: %s", masked)
			}

			// 1. 逐字符（1 rune）流式切块还原测试
			u1 := sess.NewStreamUnmasker()
			var sb1 strings.Builder
			for _, r := range masked {
				sb1.WriteString(u1.Write(string(r)))
			}
			sb1.WriteString(u1.Flush())
			if sb1.String() != input {
				t.Fatalf("1-rune streaming unmask mismatch:\ngot:  %q\nwant: %q", sb1.String(), input)
			}

			// 2. 逐字节（1 byte）流式切块还原测试（测试跨 UTF-8 多字节边界 + 跨替身边界）
			uByte := sess.NewStreamUnmasker()
			var sbByte strings.Builder
			for i := 0; i < len(masked); i++ {
				sbByte.WriteString(uByte.Write(masked[i : i+1]))
			}
			sbByte.WriteString(uByte.Flush())
			if sbByte.String() != input {
				t.Fatalf("1-byte streaming unmask mismatch:\ngot:  %q\nwant: %q", sbByte.String(), input)
			}

			// 3. 100 轮随机切片流式还原测试（每块 1..9 字节随机长度）
			rng := rand.New(rand.NewSource(20261125))
			for trial := 0; trial < 100; trial++ {
				ur := sess.NewStreamUnmasker()
				var sbr strings.Builder
				for pos := 0; pos < len(masked); {
					step := 1 + rng.Intn(9)
					if pos+step > len(masked) {
						step = len(masked) - pos
					}
					sbr.WriteString(ur.Write(masked[pos : pos+step]))
					pos += step
				}
				sbr.WriteString(ur.Flush())
				if sbr.String() != input {
					t.Fatalf("random chunk trial %d mismatch:\ngot:  %q\nwant: %q", trial, sbr.String(), input)
				}
			}
		})
	}
}

func TestStreamUnmaskerDigitBoundaryAndZeroLatencyPlainText(t *testing.T) {
	u := NewStreamUnmasker(map[string]string{
		"739204":        "482910",
		"198.51.100.1":  "10.0.0.1",
		"198.51.100.12": "10.0.0.12",
	})

	// 普通不冲突中文/英文文本应零阻塞立即吐出
	if got := u.Write("你好世界 hello "); got != "你好世界 hello " {
		t.Fatalf("expected immediate flush for plain text, got %q", got)
	}
	// 短数字替身嵌入更长数字串不应被误替换
	if got := u.Write("订单号 97392045 与 "); got != "订单号 97392045 与 " {
		t.Fatalf("embedded digit sequence should not trigger OTP unmask, got %q", got)
	}
	// 前缀冲突 IP（198.51.100.1 vs 198.51.100.12）应精确区分，且不误伤 198.51.100.19
	var out strings.Builder
	for _, ch := range "IP1=198.51.100.1, IP2=198.51.100.12, IP3=198.51.100.19, OTP=739204" {
		out.WriteString(u.Write(string(ch)))
	}
	out.WriteString(u.Flush())
	want := "IP1=10.0.0.1, IP2=10.0.0.12, IP3=198.51.100.19, OTP=482910"
	if out.String() != want {
		t.Fatalf("prefix/boundary unmask mismatch:\ngot:  %q\nwant: %q", out.String(), want)
	}
}

func TestJSONMaskAndUnmaskToolCallingRoundTrip(t *testing.T) {
	eng, err := NewEngine(enabledConfig(ModeObfuscate))
	if err != nil {
		t.Fatal(err)
	}
	sess := NewEphemeralSession(eng)

	// 模拟含多行 PEM 私钥、邮箱、验证码的 JSON 工具返回值 -> 脱敏 -> LLM 回传工具入参 -> 还原
	rawToolOutput, _ := json.Marshal(map[string]any{
		"from": "Alice <alice@company.com>",
		"body": "验证码 654321\n-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA7VJTUt9Us8cKjMzEfYyjiWA4R4/M2bS1GB4t7\n-----END RSA PRIVATE KEY-----",
	})
	maskedJSON := sess.MaskJSON(context.Background(), string(rawToolOutput), false)

	// 脱敏后仍必须是合法 JSON 且不含原文
	var checkMap map[string]string
	if err := json.Unmarshal([]byte(maskedJSON), &checkMap); err != nil {
		t.Fatalf("MaskJSON produced invalid JSON: %v\nraw: %s", err, maskedJSON)
	}
	if strings.Contains(maskedJSON, "alice@company.com") || strings.Contains(maskedJSON, "654321") {
		t.Fatalf("MaskJSON leaked original content: %s", maskedJSON)
	}

	// 还原后仍为合法 JSON 且内容与原文逐字一致
	unmaskedJSON := sess.UnmaskJSON(maskedJSON)
	var restoredMap map[string]string
	if err := json.Unmarshal([]byte(unmaskedJSON), &restoredMap); err != nil {
		t.Fatalf("UnmaskJSON produced invalid JSON: %v\nraw: %s", err, unmaskedJSON)
	}
	var origMap map[string]string
	_ = json.Unmarshal(rawToolOutput, &origMap)
	if restoredMap["from"] != origMap["from"] || restoredMap["body"] != origMap["body"] {
		t.Fatalf("JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", restoredMap, origMap)
	}
}

func TestTryItRuneOffsetsAndHighRiskOnly(t *testing.T) {
	cfg := DefaultConfig() // 注意：Try-It 即使草稿 enabled=false 也能正常预演命中项
	sample := "你好，邮箱 alice@example.com，手机号 13812345678，密钥 ghp_9xK2mP7qR4vW8zL1nB5cT3yJ6hD0fG2s，验证码 882910"

	res, err := TryIt(context.Background(), cfg, sample, false)
	if err != nil {
		t.Fatalf("TryIt failed: %v", err)
	}
	if len(res.Hits) != 4 {
		t.Fatalf("expected 4 hits, got %d: %+v", len(res.Hits), res.Hits)
	}
	runes := []rune(sample)
	for _, h := range res.Hits {
		if h.Start < 0 || h.End > len(runes) || h.Start >= h.End {
			t.Fatalf("invalid rune range [%d:%d] for rune len %d", h.Start, h.End, len(runes))
		}
		if got := string(runes[h.Start:h.End]); got != h.Original {
			t.Errorf("rune slice [%d:%d]=%q != original %q (utf8 len=%d)", h.Start, h.End, got, h.Original, utf8.RuneCountInString(sample))
		}
	}
	if res.RestoredText != sample {
		t.Fatalf("TryIt restored text mismatch:\ngot:  %q\nwant: %q", res.RestoredText, sample)
	}

	// high_risk_only 模式只脱敏高危项（SECRET、OTP），保留 EMAIL、PHONE
	resHR, err := TryIt(context.Background(), cfg, sample, true)
	if err != nil {
		t.Fatalf("TryIt high_risk_only failed: %v", err)
	}
	if len(resHR.Hits) != 2 {
		t.Fatalf("expected 2 high-risk hits (SECRET + OTP), got %d: %+v", len(resHR.Hits), resHR.Hits)
	}
	if !strings.Contains(resHR.MaskedText, "alice@example.com") || !strings.Contains(resHR.MaskedText, "13812345678") {
		t.Errorf("high_risk_only should preserve EMAIL and PHONE: %s", resHR.MaskedText)
	}
	if strings.Contains(resHR.MaskedText, "ghp_9xK2mP7qR4vW8zL1nB5cT3yJ6hD0fG2s") || strings.Contains(resHR.MaskedText, "882910") {
		t.Errorf("high_risk_only should mask SECRET and OTP: %s", resHR.MaskedText)
	}
}

func TestEncryptedSessionSnapshotWithKeyRing(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	kr, err := crypto.NewKeyRing("1:" + base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}

	eng, _ := NewEngine(enabledConfig(ModeObfuscate))
	sess := NewEphemeralSession(eng)
	rep := sess.Mask(context.Background(), "联系 ceo@example.com 验证码 551122", false)
	snap := sess.snapshotLocked()

	enc, err := EncryptSnapshot(kr, snap)
	if err != nil {
		t.Fatalf("EncryptSnapshot failed: %v", err)
	}
	if strings.Contains(string(enc), "ceo@example.com") || strings.Contains(string(enc), "551122") {
		t.Fatalf("encrypted snapshot leaked plaintext: %s", string(enc))
	}
	dec, err := DecryptSnapshot(kr, enc)
	if err != nil {
		t.Fatalf("DecryptSnapshot failed: %v", err)
	}
	restoredSess := newSession(eng, nil, "conv:test", dec)
	if got := restoredSess.Unmask(rep.MaskedText); got != "联系 ceo@example.com 验证码 551122" {
		t.Fatalf("restored session failed to unmask: got %q", got)
	}
}

func TestHTTPNERDetectorExtension(t *testing.T) {
	// 1. 默认构造必须通过 netguard.NewSafeHTTPClient 拦截内网与云元数据地址防 SSRF
	ctx := context.Background()
	for _, blocked := range []string{
		"http://169.254.169.254/latest/meta-data",
		"http://127.0.0.1:8080/ner",
	} {
		det := NewHTTPNERDetector(blocked)
		_, err := det.Detect(ctx, "hello")
		if err == nil || !errors.Is(err, netguard.ErrBlockedAddress) {
			t.Fatalf("expected netguard.ErrBlockedAddress for %q, got %v", blocked, err)
		}
	}

	// 2. 显式放行私网的本地侧车可正常完成 NER 检测与双端脱敏还原闭环
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		// 模拟本地 NER 识别出中文人名 "张伟"（rune offset 2..4）
		_ = json.NewEncoder(w).Encode(map[string]any{
			"entities": []map[string]any{
				{"kind": "PERSON", "start": 2, "end": 4, "text": "张伟"},
			},
		})
	}))
	defer srv.Close()

	cfg := enabledConfig(ModeObfuscate)
	text := "您好张伟，请查收邮箱 alice@example.com"
	res, err := TryIt(ctx, cfg, text, false, NewHTTPNERDetectorWithPolicy(srv.URL, true))
	if err != nil {
		t.Fatalf("TryIt with NER sidecar failed: %v", err)
	}
	if res.SummaryByKind["PERSON"] != 1 || res.SummaryByKind[KindEmail] != 1 {
		t.Fatalf("expected PERSON + EMAIL hits, got summary=%+v hits=%+v", res.SummaryByKind, res.Hits)
	}
	if strings.Contains(res.MaskedText, "张伟") {
		t.Fatalf("expected NER entity 张伟 to be masked: %s", res.MaskedText)
	}
	if res.RestoredText != text {
		t.Fatalf("NER round-trip mismatch: got %q want %q", res.RestoredText, text)
	}
}

func TestExpandedOTPAndPasswordDetection(t *testing.T) {
	eng, err := NewEngine(enabledConfig(ModeObfuscate))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 1. 分组 6 位验证码（482-910 / 482 910）与 PIN 码
	otpCases := []struct {
		text    string
		wantOTP string
	}{
		{"2026年您的验证码是 482-910，5分钟内有效。", "482-910"},
		{"Verification code: 482 910 (valid for 5 min)", "482 910"},
		{"Your ATM PIN: 8492 for this card.", "8492"},
		{"您的交易PIN码：739104，请勿泄露。", "739104"},
	}
	for _, tc := range otpCases {
		sess := NewEphemeralSession(eng)
		rep := sess.Mask(ctx, tc.text, false)
		if len(rep.Hits) != 1 || rep.Hits[0].Kind != KindOTP || rep.Hits[0].Original != tc.wantOTP {
			t.Fatalf("text %q: expected 1 OTP=%q, got %+v", tc.text, tc.wantOTP, rep.Hits)
		}
		if rep.Hits[0].Surrogate != "[OTP_1]" {
			t.Fatalf("expected structured OTP surrogate [OTP_1] for %q, got %q", tc.wantOTP, rep.Hits[0].Surrogate)
		}
		if got := sess.Unmask(rep.MaskedText); got != tc.text {
			t.Fatalf("round-trip failed for %q: got %q", tc.text, got)
		}
	}

	// 2. 显式密码赋值（password=/passcode:/密码：）
	secText := "Config: password=MyP@ss2026, passcode: X9k#mP2v, 登录密码：Secret#99"
	sessSec := NewEphemeralSession(eng)
	repSec := sessSec.Mask(ctx, secText, false)
	if len(repSec.Hits) != 3 {
		t.Fatalf("expected 3 secret password hits, got %d: %+v", len(repSec.Hits), repSec.Hits)
	}
	for _, secret := range []string{"MyP@ss2026", "X9k#mP2v", "Secret#99"} {
		if strings.Contains(repSec.MaskedText, secret) {
			t.Fatalf("password %q leaked into masked text: %s", secret, repSec.MaskedText)
		}
	}
	if got := sessSec.Unmask(repSec.MaskedText); got != secText {
		t.Fatalf("password round-trip failed: got %q", got)
	}

	// 3. 低误报保证：普通英文提示语、占位掩码、动词 pin 不误伤
	benign := "Note: pin the message from 2026, password: please reset if password=******"
	sessBenign := NewEphemeralSession(eng)
	repBenign := sessBenign.Mask(ctx, benign, false)
	if len(repBenign.Hits) != 0 {
		t.Fatalf("expected 0 hits for benign prose/placeholder, got %+v", repBenign.Hits)
	}
}

type miniHashRedis struct {
	ln   net.Listener
	mu   sync.Mutex
	hash map[string]map[string]string
	exp  map[string]time.Time
}

func startMiniHashRedis(t *testing.T) (*redis.Client, *miniHashRedis, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen miniHashRedis: %v", err)
	}
	srv := &miniHashRedis{
		ln:   ln,
		hash: make(map[string]map[string]string),
		exp:  make(map[string]time.Time),
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serveConn(c)
		}
	}()
	rdb := redis.NewClient(&redis.Options{Addr: ln.Addr().String(), Protocol: 2, DisableIdentity: true})
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		_ = ln.Close()
		t.Fatalf("ping miniHashRedis: %v", err)
	}
	return rdb, srv, func() {
		_ = rdb.Close()
		_ = ln.Close()
	}
}

func (m *miniHashRedis) serveConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	for {
		args, err := readPrivacyRESP(r)
		if err != nil || len(args) == 0 {
			return
		}
		cmd := strings.ToUpper(args[0])
		m.mu.Lock()
		switch cmd {
		case "PING":
			_, _ = w.WriteString("+PONG\r\n")
		case "CLIENT":
			_, _ = w.WriteString("+OK\r\n")
		case "HSETNX":
			key, field, val := args[1], args[2], args[3]
			if m.hash[key] == nil {
				m.hash[key] = make(map[string]string)
			}
			if _, exists := m.hash[key][field]; exists {
				_, _ = w.WriteString(":0\r\n")
			} else {
				m.hash[key][field] = val
				_, _ = w.WriteString(":1\r\n")
			}
		case "HSET":
			key := args[1]
			if m.hash[key] == nil {
				m.hash[key] = make(map[string]string)
			}
			added := 0
			for i := 2; i+1 < len(args); i += 2 {
				if _, exists := m.hash[key][args[i]]; !exists {
					added++
				}
				m.hash[key][args[i]] = args[i+1]
			}
			_, _ = fmt.Fprintf(w, ":%d\r\n", added)
		case "HGETALL":
			h := m.hash[args[1]]
			_, _ = fmt.Fprintf(w, "*%d\r\n", len(h)*2)
			for k, v := range h {
				_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n$%d\r\n%s\r\n", len(k), k, len(v), v)
			}
		case "EXPIRE":
			secs, _ := strconv.Atoi(args[2])
			m.exp[args[1]] = time.Now().Add(time.Duration(secs) * time.Second)
			_, _ = w.WriteString(":1\r\n")
		default:
			_, _ = fmt.Fprintf(w, "-ERR unsupported %s\r\n", cmd)
		}
		m.mu.Unlock()
		if err := w.Flush(); err != nil {
			return
		}
	}
}

func readPrivacyRESP(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil || n < 0 {
		return nil, io.ErrUnexpectedEOF
	}
	args := make([]string, 0, n)
	for i := 0; i < n; i++ {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		sz, err := strconv.Atoi(strings.TrimPrefix(strings.TrimRight(hdr, "\r\n"), "$"))
		if err != nil || sz < 0 {
			return nil, io.ErrUnexpectedEOF
		}
		buf := make([]byte, sz+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:sz]))
	}
	return args, nil
}

func TestSessionStoreRedisHashConcurrentNoLostUpdateAndEngineCache(t *testing.T) {
	cfg := enabledConfig(ModeObfuscate)
	eng1, err := NewEngine(cfg)
	if err != nil {
		t.Fatal(err)
	}
	eng2, err := NewEngine(CloneConfig(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if eng1 != eng2 {
		t.Fatal("expected identical privacy Config to reuse cached compiled *Engine")
	}

	rdb, srv, cleanup := startMiniHashRedis(t)
	defer cleanup()

	rawKey := make([]byte, 32)
	for i := range rawKey {
		rawKey[i] = byte(i + 3)
	}
	kr, err := crypto.NewKeyRing("1:" + base64.StdEncoding.EncodeToString(rawKey))
	if err != nil {
		t.Fatal(err)
	}
	store := NewSessionStore(rdb, kr)
	ctx := context.Background()
	scope := "conv:concurrent-hash"

	// 两个并发会话在各自加载空状态后分别脱敏不同邮箱并依次 Save，Redis Hash 不得发生 Lost Update
	sessA := LoadOrCreateSession(ctx, eng1, store, scope)
	sessB := LoadOrCreateSession(ctx, eng1, store, scope)

	repA := sessA.Mask(ctx, "联系 alice@alpha.com", false)
	repB := sessB.Mask(ctx, "联系 bob@beta.com", false)

	if err := sessA.Save(ctx); err != nil {
		t.Fatalf("sessA.Save: %v", err)
	}
	if err := sessB.Save(ctx); err != nil {
		t.Fatalf("sessB.Save: %v", err)
	}

	// 验证 Redis Hash 内部无明文泄露且存在 TTL
	srv.mu.Lock()
	rawHash := srv.hash[SessionRedisPrefix+scope]
	_, hasTTL := srv.exp[SessionRedisPrefix+scope]
	srv.mu.Unlock()
	if !hasTTL {
		t.Fatal("expected Redis Hash key to have TTL")
	}
	for field, val := range rawHash {
		if strings.Contains(field, "alice") || strings.Contains(field, "bob") ||
			strings.Contains(val, "alice") || strings.Contains(val, "bob") {
			t.Fatalf("Redis Hash leaked plaintext in field=%q val=%q", field, val)
		}
	}

	// 重新加载后两条映射均必须保留且可精确还原
	sessC := LoadOrCreateSession(ctx, eng1, store, scope)
	if got := sessC.Unmask(repA.MaskedText); got != "联系 alice@alpha.com" {
		t.Fatalf("sessA mapping lost after concurrent sessB save! got=%q", got)
	}
	if got := sessC.Unmask(repB.MaskedText); got != "联系 bob@beta.com" {
		t.Fatalf("sessB mapping missing! got=%q", got)
	}
}

func TestPrivacyBoundsIPFallbackAndSelfHostedLoopbackNER(t *testing.T) {
	ctx := context.Background()

	// 1. TryIt 限制最大 64 KiB 输入
	if _, err := TryIt(ctx, DefaultConfig(), strings.Repeat("a", MaxTryItTextBytes+1), false); err == nil {
		t.Fatal("expected TryIt to reject input > 64 KiB")
	}

	// 2. CustomRules <= 32, Pattern <= 512, Allowlist <= 200 (<= 128B)
	tooManyRulesCfg := DefaultConfig()
	for i := 0; i < MaxCustomRules+1; i++ {
		tooManyRulesCfg.Rules = append(tooManyRulesCfg.Rules, Rule{
			Name:    fmt.Sprintf("r%d", i),
			Kind:    "CUSTOM",
			Pattern: fmt.Sprintf(`TOK_%d_\d+`, i),
			Enabled: true,
		})
	}
	if _, err := NormalizeAndValidate(tooManyRulesCfg); err == nil {
		t.Fatal("expected >32 custom rules to fail NormalizeAndValidate")
	}

	longPatCfg := DefaultConfig()
	longPatCfg.Rules = append(longPatCfg.Rules, Rule{
		Name:    "long",
		Kind:    "CUSTOM",
		Pattern: strings.Repeat("a", MaxCustomPatternLen+1),
		Enabled: true,
	})
	if _, err := NormalizeAndValidate(longPatCfg); err == nil {
		t.Fatal("expected >512 byte pattern to fail NormalizeAndValidate")
	}

	longAllowCfg := DefaultConfig()
	longAllowCfg.Allowlist = []string{strings.Repeat("x", MaxAllowlistItemLen+1) + "@example.com"}
	if _, err := NormalizeAndValidate(longAllowCfg); err == nil {
		t.Fatal("expected >128 byte allowlist item to fail NormalizeAndValidate")
	}

	// 3. obfuscateIP attempt >= 32 回退至 192.0.2.x
	ipFallback := obfuscateIP([]byte("0123456789abcdef0123456789abcdef"), "10.0.0.1", 32)
	if !strings.HasPrefix(ipFallback, "192.0.2.") {
		t.Fatalf("expected obfuscateIP attempt=32 to use 192.0.2.0/24 fallback, got %q", ipFallback)
	}

	// 4. self_hosted 模式下允许本机回环 NER，cloud 策略下拒绝
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"entities": []map[string]any{
				{"kind": "PERSON", "start": 0, "end": 2, "text": "李明"},
			},
		})
	}))
	defer srv.Close()

	SetAllowPrivateNER(true)
	defer func() {
		nerPolicyMu.Lock()
		nerPolicyOverride = nil
		nerPolicyMu.Unlock()
	}()
	nerCfg := enabledConfig(ModeObfuscate)
	nerCfg.NEREndpoint = srv.URL
	resSelf, err := TryIt(ctx, nerCfg, "李明你好", false)
	if err != nil {
		t.Fatalf("TryIt self_hosted loopback NER: %v", err)
	}
	if resSelf.SummaryByKind["PERSON"] != 1 {
		t.Fatalf("expected loopback NER entity detected in self_hosted mode, got %+v", resSelf)
	}

	SetAllowPrivateNER(false)
	resCloud, err := TryIt(ctx, nerCfg, "李明你好", false)
	if err != nil {
		t.Fatalf("TryIt cloud NER fail-open: %v", err)
	}
	if resCloud.SummaryByKind["PERSON"] != 0 {
		t.Fatalf("expected loopback NER blocked when allowPrivate=false, got %+v", resCloud)
	}
}
