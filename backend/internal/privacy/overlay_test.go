package privacy

import (
	"context"
	"strings"
	"testing"
)

func TestMergeWithUserOverlayCannotWeakenSiteBaseline(t *testing.T) {
	base := DefaultConfig()
	base.Enabled = true
	base.ApplyToUpstream = true
	base.Allowlist = []string{"support@example.com"}
	baseRuleCount := len(base.Rules)

	overlay := &UserPrivacyOverlay{
		Enabled:   true,
		Mode:      "placeholder",
		Allowlist: []string{"ops@example.com", "support@example.com", "*", "*@*", "*.*", "*.com"},
		CustomRules: []Rule{
			{Name: "EMP_ID", Kind: "CUSTOM", Pattern: `EMP-\d{6}`, Enabled: true},
			{Name: "INVALID_REGEX", Kind: "CUSTOM", Pattern: `[unclosed`, Enabled: true},
			{Name: "EMPTY_MATCH", Kind: "CUSTOM", Pattern: `a*`, Enabled: true},
		},
	}

	merged := MergeWithUserOverlay(base, overlay)
	if !merged.Enabled || !merged.ApplyToUpstream {
		t.Fatal("user overlay must never disable site baseline")
	}
	if merged.Mode != ModePlaceholder {
		t.Fatalf("expected placeholder mode override, got %q", merged.Mode)
	}
	// 纯通配符（*、*@*、*.*、*.com）必须全部被剥离，只保留合法的 2 项
	if len(merged.Allowlist) != 2 {
		t.Fatalf("expected deduplicated 2 valid allowlist entries, got %v", merged.Allowlist)
	}
	if len(merged.Rules) != baseRuleCount+1 {
		t.Fatalf("expected %d rules (baseline + 1 valid custom), got %d", baseRuleCount+1, len(merged.Rules))
	}
	// Original baseline must remain untouched
	if len(base.Allowlist) != 1 || len(base.Rules) != baseRuleCount || base.Mode == ModePlaceholder {
		t.Fatal("MergeWithUserOverlay mutated baseline config")
	}
}

func TestValidateUserOverlayAndHighRiskExemptionBlocked(t *testing.T) {
	for _, bad := range []string{"*", "*@*", "*.*", "?", "*.com", "*@*.org"} {
		if _, err := ValidateUserOverlay(&UserPrivacyOverlay{Enabled: true, Allowlist: []string{bad}}); err == nil {
			t.Fatalf("expected ValidateUserOverlay to reject broad wildcard %q", bad)
		}
	}
	if _, err := ValidateUserOverlay(&UserPrivacyOverlay{
		Enabled:     true,
		CustomRules: []Rule{{Name: "empty", Pattern: ""}},
	}); err == nil {
		t.Fatal("expected ValidateUserOverlay to reject empty regex pattern")
	}

	// 个人叠加层 Allowlist 即便精确填入高危密钥或 OTP，也绝不可豁免 HighRisk==true 的站点强制底线规则！
	base := DefaultConfig()
	base.Enabled = true
	secretKey := "ghp_9xK2mP7qR4vW8zL1nB5cT3yJ6hD0fG2s"
	overlay := &UserPrivacyOverlay{
		Enabled:   true,
		Allowlist: []string{secretKey, "482-910", "ops@example.com"},
	}
	merged := MergeWithUserOverlay(base, overlay)
	eng, err := NewEngine(merged)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	sess := NewEphemeralSession(eng)
	rep := sess.Mask(context.Background(), "联系 ops@example.com，密钥 "+secretKey+"，验证码 482-910", false)
	if !strings.Contains(rep.MaskedText, "ops@example.com") {
		t.Fatalf("non-high-risk email in personal allowlist should be allowed: %s", rep.MaskedText)
	}
	if strings.Contains(rep.MaskedText, secretKey) || strings.Contains(rep.MaskedText, "482-910") {
		t.Fatalf("personal overlay allowlist MUST NOT exempt HighRisk SECRET/OTP rules: %s", rep.MaskedText)
	}

	// 非回环 NEREndpoint 强制要求 https://
	nonLoopbackHTTP := DefaultConfig()
	nonLoopbackHTTP.NEREndpoint = "http://ner.example.com:8080/detect"
	if _, err := NormalizeAndValidate(nonLoopbackHTTP); err == nil {
		t.Fatal("expected non-loopback http:// NEREndpoint to be rejected")
	}
	nonLoopbackHTTPS := DefaultConfig()
	nonLoopbackHTTPS.NEREndpoint = "https://ner.example.com/detect"
	if _, err := NormalizeAndValidate(nonLoopbackHTTPS); err != nil {
		t.Fatalf("expected https:// NEREndpoint to pass, got %v", err)
	}
	loopbackHTTP := DefaultConfig()
	loopbackHTTP.NEREndpoint = "http://127.0.0.1:8090/detect"
	if _, err := NormalizeAndValidate(loopbackHTTP); err != nil {
		t.Fatalf("expected loopback http://127.0.0.1 NEREndpoint to pass, got %v", err)
	}
}

func TestMergeWithUserOverlayActivatesWhenSiteDisabled(t *testing.T) {
	base := DefaultConfig()
	base.Enabled = false
	base.ApplyToUpstream = false
	base.Scopes.Chat = false
	base.Scopes.Classify = false

	overlay := &UserPrivacyOverlay{
		Enabled: true,
		Mode:    ModeObfuscate,
		CustomRules: []Rule{
			{Name: "PROJ_CODE", Kind: "PROJ", Pattern: `PRJ-\d{4}`, Enabled: true},
		},
	}

	merged := MergeWithUserOverlay(base, overlay)
	if !merged.Enabled || !merged.ApplyToUpstream {
		t.Fatalf("expected personal overlay to force Enabled=true & ApplyToUpstream=true when site disabled, got enabled=%v upstream=%v", merged.Enabled, merged.ApplyToUpstream)
	}
	if !merged.Scopes.Chat || !merged.Scopes.Classify {
		t.Fatalf("expected chat & classify scopes enabled by default when both false, got %+v", merged.Scopes)
	}
	if base.Enabled || base.ApplyToUpstream || base.Scopes.Chat || base.Scopes.Classify {
		t.Fatal("baseline config must not be mutated")
	}

	// Even if baseline had only Classify=true and Chat=false, user overlay must enforce Chat=true & Classify=true.
	classifyOnlyBase := DefaultConfig()
	classifyOnlyBase.Enabled = true
	classifyOnlyBase.ApplyToUpstream = true
	classifyOnlyBase.Scopes.Chat = false
	classifyOnlyBase.Scopes.Classify = true
	mergedBoth := MergeWithUserOverlay(classifyOnlyBase, overlay)
	if !mergedBoth.Scopes.Chat || !mergedBoth.Scopes.Classify {
		t.Fatalf("expected personal overlay to enforce both Chat and Classify scopes even when baseline had Chat=false, got %+v", mergedBoth.Scopes)
	}
}
