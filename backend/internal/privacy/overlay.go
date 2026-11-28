package privacy

import (
	"fmt"
	"regexp"
	"strings"
)

// UserPrivacyOverlay 表示普通用户叠加在站点隐私底线之上的个人偏好配置。
// 安全红线：个人配置只能叠加受限放行列表（仅限非高危规则）或新增自定义 RE2 规则，绝对不能关闭站点底线规则、豁免 HighRisk 规则或关闭脱敏总开关。
type UserPrivacyOverlay struct {
	Enabled     bool     `json:"enabled"`
	Mode        string   `json:"mode"` // "" (inherit) | "obfuscate" | "placeholder"
	Allowlist   []string `json:"allowlist"`
	CustomRules []Rule   `json:"custom_rules"`
}

// ValidateUserOverlay 严格校验个人隐私叠加配置：拦截纯通配符放行项（*、*@*、*.* 等）以及空正则或匹配空串的非法 RE2 规则。
func ValidateUserOverlay(overlay *UserPrivacyOverlay) (*UserPrivacyOverlay, error) {
	if overlay == nil {
		return &UserPrivacyOverlay{Allowlist: []string{}, CustomRules: []Rule{}}, nil
	}
	mode := strings.ToLower(strings.TrimSpace(overlay.Mode))
	if mode != "" && mode != ModeObfuscate && mode != ModePlaceholder {
		return nil, fmt.Errorf("invalid personal privacy mode %q", overlay.Mode)
	}

	seenAllow := make(map[string]struct{}, len(overlay.Allowlist))
	cleanAllow := make([]string, 0, len(overlay.Allowlist))
	for _, raw := range overlay.Allowlist {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if len(s) > MaxAllowlistItemLen {
			return nil, fmt.Errorf("personal allowlist entry exceeds maximum length of %d bytes", MaxAllowlistItemLen)
		}
		if IsBroadWildcardAllowlist(s) {
			return nil, fmt.Errorf("personal allowlist entry %q cannot be a broad wildcard", s)
		}
		k := strings.ToLower(s)
		if _, dup := seenAllow[k]; dup {
			continue
		}
		seenAllow[k] = struct{}{}
		cleanAllow = append(cleanAllow, s)
		if len(cleanAllow) > MaxAllowlistEntries {
			return nil, fmt.Errorf("personal allowlist exceeds maximum of %d entries", MaxAllowlistEntries)
		}
	}

	cleanRules := make([]Rule, 0, len(overlay.CustomRules))
	for idx, r := range overlay.CustomRules {
		r.Name = strings.TrimSpace(r.Name)
		r.Pattern = strings.TrimSpace(r.Pattern)
		if r.Name == "" && r.Pattern == "" {
			continue
		}
		if r.Pattern == "" {
			return nil, fmt.Errorf("personal custom rule %q: pattern cannot be empty", r.Name)
		}
		if len(r.Pattern) > MaxCustomPatternLen {
			return nil, fmt.Errorf("personal custom rule %q: pattern exceeds maximum length of %d bytes", r.Name, MaxCustomPatternLen)
		}
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("personal custom rule %q: invalid RE2 pattern: %w", r.Name, err)
		}
		if re.MatchString("") {
			return nil, fmt.Errorf("personal custom rule %q: pattern must not match empty string", r.Name)
		}
		if r.Name == "" {
			r.Name = fmt.Sprintf("user-custom-%d", idx+1)
		}
		if strings.TrimSpace(r.ID) == "" {
			r.ID = fmt.Sprintf("user-custom-%d", idx+1)
		}
		r.Kind = normalizeKind(r.Kind)
		r.Builtin = false
		r.Enabled = true
		cleanRules = append(cleanRules, r)
		if len(cleanRules) > MaxCustomRules {
			return nil, fmt.Errorf("personal custom rules exceed maximum of %d rules", MaxCustomRules)
		}
	}

	return &UserPrivacyOverlay{
		Enabled:     overlay.Enabled,
		Mode:        mode,
		Allowlist:   cleanAllow,
		CustomRules: cleanRules,
	}, nil
}

// MergeWithUserOverlay 将个人规则叠加到站点底线配置副本上，确保不修改原站点配置且不削弱任何底线开关。
// 个人叠加放行项单独记录在 OverlayAllowlist 中，Engine.Detect 对 HighRisk == true 规则一律忽略个人放行项。
func MergeWithUserOverlay(baseline *Config, overlay *UserPrivacyOverlay) *Config {
	if baseline == nil {
		baseline = DefaultConfig()
	}
	if overlay == nil || !overlay.Enabled {
		return baseline
	}
	cp := *baseline
	cp.Enabled = true
	cp.ApplyToUpstream = true
	cp.Scopes.Chat = true
	cp.Scopes.Classify = true
	cp.Allowlist = append([]string(nil), baseline.Allowlist...)
	cp.OverlayAllowlist = append([]string(nil), baseline.OverlayAllowlist...)
	cp.Rules = append([]Rule(nil), baseline.Rules...)

	switch strings.ToLower(strings.TrimSpace(overlay.Mode)) {
	case ModeObfuscate:
		cp.Mode = ModeObfuscate
	case ModePlaceholder:
		cp.Mode = ModePlaceholder
	}

	seenAllow := make(map[string]bool, len(cp.Allowlist))
	for _, item := range cp.Allowlist {
		seenAllow[strings.ToLower(strings.TrimSpace(item))] = true
	}
	for _, raw := range overlay.Allowlist {
		if len(cp.Allowlist) >= MaxAllowlistEntries {
			break
		}
		s := strings.TrimSpace(raw)
		if s == "" || len(s) > MaxAllowlistItemLen || IsBroadWildcardAllowlist(s) {
			continue
		}
		k := strings.ToLower(s)
		if !seenAllow[k] {
			seenAllow[k] = true
			cp.Allowlist = append(cp.Allowlist, s)
			cp.OverlayAllowlist = append(cp.OverlayAllowlist, s)
		}
	}

	customCount := 0
	for _, r := range cp.Rules {
		if !r.Builtin {
			customCount++
		}
	}
	for idx, rule := range overlay.CustomRules {
		if customCount >= MaxCustomRules {
			break
		}
		rule.Pattern = strings.TrimSpace(rule.Pattern)
		rule.Name = strings.TrimSpace(rule.Name)
		if rule.Pattern == "" || len(rule.Pattern) > MaxCustomPatternLen || rule.Name == "" {
			continue
		}
		re, err := regexp.Compile(rule.Pattern)
		if err != nil || re.MatchString("") {
			continue
		}
		if strings.TrimSpace(rule.ID) == "" {
			rule.ID = fmt.Sprintf("user-custom-%d", idx+1)
		}
		if strings.TrimSpace(rule.Kind) == "" {
			rule.Kind = "CUSTOM"
		}
		rule.Builtin = false
		rule.Enabled = true
		cp.Rules = append(cp.Rules, rule)
		customCount++
	}
	return &cp
}
