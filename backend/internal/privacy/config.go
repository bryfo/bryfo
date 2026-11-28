package privacy

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	ModeObfuscate   = "obfuscate"
	ModePlaceholder = "placeholder"

	RetentionSurrogate = "surrogate"
	RetentionRedact    = "redact"
	RetentionOriginal  = "original"

	EmbeddingModeHighRiskOnly = "high_risk_only"
	EmbeddingModeFull         = "full"
	EmbeddingModeOff          = "off"

	KindEmail    = "EMAIL"
	KindPhone    = "PHONE"
	KindIDCard   = "ID_CARD"
	KindBankCard = "BANK_CARD"
	KindOTP      = "OTP"
	KindSecret   = "SECRET"
	KindIP       = "IP"

	MaxCustomRules      = 32
	MaxCustomPatternLen = 512
	MaxAllowlistEntries = 200
	MaxAllowlistItemLen = 128
	MaxTryItTextBytes   = 64 * 1024
)

type Scopes struct {
	Chat          bool   `json:"chat"`
	Classify      bool   `json:"classify"`
	EmbeddingMode string `json:"embedding_mode"` // high_risk_only | full | off
}

type Rule struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Pattern  string `json:"pattern"`
	Builtin  bool   `json:"builtin"`
	Enabled  bool   `json:"enabled"`
	HighRisk bool   `json:"high_risk"`
}

type Config struct {
	Enabled                bool     `json:"enabled"`
	Mode                   string   `json:"mode"`
	ApplyToUpstream        bool     `json:"apply_to_upstream"`
	ObservabilityRetention string   `json:"observability_retention"`
	ArchiveRetention       string   `json:"archive_retention"`
	Scopes                 Scopes   `json:"scopes"`
	Allowlist              []string `json:"allowlist"`
	OverlayAllowlist       []string `json:"overlay_allowlist,omitempty"`
	Rules                  []Rule   `json:"rules"`
	NEREndpoint            string   `json:"ner_endpoint"`
}

type ScopesPatch struct {
	Chat          *bool   `json:"chat"`
	Classify      *bool   `json:"classify"`
	EmbeddingMode *string `json:"embedding_mode"`
}

type ConfigPatch struct {
	Enabled                *bool        `json:"enabled"`
	Mode                   *string      `json:"mode"`
	ApplyToUpstream        *bool        `json:"apply_to_upstream"`
	ObservabilityRetention *string      `json:"observability_retention"`
	ArchiveRetention       *string      `json:"archive_retention"`
	Scopes                 *ScopesPatch `json:"scopes"`
	Allowlist              *[]string    `json:"allowlist"`
	Rules                  *[]Rule      `json:"rules"`
	NEREndpoint            *string      `json:"ner_endpoint"`
}

type RulesExport struct {
	Version    int       `json:"version"`
	ExportedAt time.Time `json:"exported_at"`
	Rules      []Rule    `json:"rules"`
	Allowlist  []string  `json:"allowlist"`
}

type RulesImportRequest struct {
	Rules     []Rule   `json:"rules"`
	Allowlist []string `json:"allowlist,omitempty"`
	Mode      string   `json:"mode,omitempty"` // merge (default) | replace
}

func BuiltinRules() []Rule {
	return []Rule{
		{
			ID:       "builtin_email",
			Name:     "Email Address",
			Kind:     KindEmail,
			Pattern:  `[a-zA-Z0-9._%+\-]{1,64}@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,24}`,
			Builtin:  true,
			Enabled:  true,
			HighRisk: false,
		},
		{
			ID:       "builtin_phone",
			Name:     "Phone Number (Mobile / E.164)",
			Kind:     KindPhone,
			Pattern:  `(?:\+?[1-9]\d{0,2}[\s\-]?)?(?:1[3-9]\d[\s\-]?\d{4}[\s\-]?\d{4}|\(\d{1,4}\)[\s\-]?\d{2,4}[\s\-]?\d{3,6})`,
			Builtin:  true,
			Enabled:  true,
			HighRisk: false,
		},
		{
			ID:       "builtin_id_card",
			Name:     "PRC Resident ID Card (GB 11643-1999)",
			Kind:     KindIDCard,
			Pattern:  `[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]`,
			Builtin:  true,
			Enabled:  true,
			HighRisk: true,
		},
		{
			ID:       "builtin_bank_card",
			Name:     "Bank Card Number (Luhn Verified)",
			Kind:     KindBankCard,
			Pattern:  `\d(?:[ -]?\d){12,18}`,
			Builtin:  true,
			Enabled:  true,
			HighRisk: true,
		},
		{
			ID:       "builtin_otp",
			Name:     "Verification Code & OTP (Context-Gated)",
			Kind:     KindOTP,
			Pattern:  `(?i)(?:验证码|校验码|安全码|动态密码|PIN码|verification\s+code|security\s+code|one-?time|otp|passcode|pin\s+code)[\s\S]{0,48}(?:\d{3}[ -]\d{3}|\d{4,8})`,
			Builtin:  true,
			Enabled:  true,
			HighRisk: true,
		},
		{
			ID:       "builtin_secret",
			Name:     "API Key / Token / Private Key / Password / URI",
			Kind:     KindSecret,
			Pattern:  `(?:sk-|ghp_|gho_|AKIA|xoxb-|glpat-|AIza|eyJ|-----BEGIN .* PRIVATE KEY-----|Bearer |(?:postgres|mysql|redis)://|(?i)(?:password|passwd|pwd|passcode)\s*[:=])`,
			Builtin:  true,
			Enabled:  true,
			HighRisk: true,
		},
		{
			ID:       "builtin_ip",
			Name:     "IP Address (IPv4 / IPv6)",
			Kind:     KindIP,
			Pattern:  `(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?:\.(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}|[0-9a-fA-F:]{3,39}`,
			Builtin:  true,
			Enabled:  true,
			HighRisk: false,
		},
	}
}

func DefaultConfig() *Config {
	return &Config{
		Enabled:                false,
		Mode:                   ModeObfuscate,
		ApplyToUpstream:        true,
		ObservabilityRetention: RetentionSurrogate,
		ArchiveRetention:       RetentionOriginal,
		Scopes: Scopes{
			Chat:          true,
			Classify:      true,
			EmbeddingMode: EmbeddingModeHighRiskOnly,
		},
		Allowlist:   []string{},
		Rules:       BuiltinRules(),
		NEREndpoint: "",
	}
}

func CloneConfig(cfg *Config) *Config {
	if cfg == nil {
		return DefaultConfig()
	}
	cp := *cfg
	cp.Allowlist = append([]string{}, cfg.Allowlist...)
	if len(cfg.OverlayAllowlist) > 0 {
		cp.OverlayAllowlist = append([]string{}, cfg.OverlayAllowlist...)
	} else {
		cp.OverlayAllowlist = nil
	}
	cp.Rules = append([]Rule{}, cfg.Rules...)
	return &cp
}

func ApplyPatch(base *Config, p ConfigPatch) *Config {
	out := CloneConfig(base)
	if p.Enabled != nil {
		out.Enabled = *p.Enabled
	}
	if p.Mode != nil {
		out.Mode = strings.TrimSpace(*p.Mode)
	}
	if p.ApplyToUpstream != nil {
		out.ApplyToUpstream = *p.ApplyToUpstream
	}
	if p.ObservabilityRetention != nil {
		out.ObservabilityRetention = strings.TrimSpace(*p.ObservabilityRetention)
	}
	if p.ArchiveRetention != nil {
		out.ArchiveRetention = strings.TrimSpace(*p.ArchiveRetention)
	}
	if p.Scopes != nil {
		if p.Scopes.Chat != nil {
			out.Scopes.Chat = *p.Scopes.Chat
		}
		if p.Scopes.Classify != nil {
			out.Scopes.Classify = *p.Scopes.Classify
		}
		if p.Scopes.EmbeddingMode != nil {
			out.Scopes.EmbeddingMode = strings.TrimSpace(*p.Scopes.EmbeddingMode)
		}
	}
	if p.Allowlist != nil {
		out.Allowlist = append([]string{}, (*p.Allowlist)...)
	}
	if p.Rules != nil {
		out.Rules = append([]Rule{}, (*p.Rules)...)
	}
	if p.NEREndpoint != nil {
		out.NEREndpoint = strings.TrimSpace(*p.NEREndpoint)
	}
	return out
}

// NormalizeAndValidate 补齐默认值、合并内置规则并强校验枚举与自定义 RE2 正则。
func NormalizeAndValidate(in *Config) (*Config, error) {
	cfg := CloneConfig(in)

	if cfg.Mode == "" {
		cfg.Mode = ModeObfuscate
	}
	switch cfg.Mode {
	case ModeObfuscate, ModePlaceholder:
	default:
		return nil, fmt.Errorf("invalid privacy mode %q (expected %q or %q)", cfg.Mode, ModeObfuscate, ModePlaceholder)
	}

	if cfg.ObservabilityRetention == "" {
		cfg.ObservabilityRetention = RetentionSurrogate
	}
	switch cfg.ObservabilityRetention {
	case RetentionSurrogate, RetentionRedact, RetentionOriginal:
	default:
		return nil, fmt.Errorf("invalid observability_retention %q", cfg.ObservabilityRetention)
	}

	if cfg.ArchiveRetention == "" {
		cfg.ArchiveRetention = RetentionOriginal
	}
	switch cfg.ArchiveRetention {
	case RetentionSurrogate, RetentionOriginal:
	default:
		return nil, fmt.Errorf("invalid archive_retention %q", cfg.ArchiveRetention)
	}

	if cfg.Scopes.EmbeddingMode == "" {
		cfg.Scopes.EmbeddingMode = EmbeddingModeHighRiskOnly
	}
	switch cfg.Scopes.EmbeddingMode {
	case EmbeddingModeHighRiskOnly, EmbeddingModeFull, EmbeddingModeOff:
	default:
		return nil, fmt.Errorf("invalid scopes.embedding_mode %q", cfg.Scopes.EmbeddingMode)
	}

	cfg.NEREndpoint = strings.TrimSpace(cfg.NEREndpoint)
	if cfg.NEREndpoint != "" {
		u, err := url.Parse(cfg.NEREndpoint)
		scheme := ""
		if u != nil {
			scheme = strings.ToLower(u.Scheme)
		}
		if err != nil || (scheme != "http" && scheme != "https") || u.Hostname() == "" {
			return nil, fmt.Errorf("invalid ner_endpoint %q (expected http:// or https:// URL)", cfg.NEREndpoint)
		}
		if scheme != "https" && !isLoopbackEndpointHost(u.Hostname()) {
			return nil, fmt.Errorf("invalid ner_endpoint %q: https:// is required for non-loopback endpoints", cfg.NEREndpoint)
		}
	}

	// 去重并清洗允许列表（拦截纯通配符击穿与超大列表/超长条目）
	seenAllow := make(map[string]struct{}, len(cfg.Allowlist))
	cleanAllow := make([]string, 0, len(cfg.Allowlist))
	for _, entry := range cfg.Allowlist {
		e := strings.TrimSpace(entry)
		if e == "" {
			continue
		}
		if len(e) > MaxAllowlistItemLen {
			return nil, fmt.Errorf("allowlist entry exceeds maximum length of %d bytes", MaxAllowlistItemLen)
		}
		if IsBroadWildcardAllowlist(e) {
			return nil, fmt.Errorf("allowlist entry %q is overly broad wildcard and not permitted", e)
		}
		key := strings.ToLower(e)
		if _, dup := seenAllow[key]; dup {
			continue
		}
		seenAllow[key] = struct{}{}
		cleanAllow = append(cleanAllow, e)
		if len(cleanAllow) > MaxAllowlistEntries {
			return nil, fmt.Errorf("allowlist exceeds maximum of %d entries", MaxAllowlistEntries)
		}
	}
	cfg.Allowlist = cleanAllow

	// 合并内置规则（保留用户对内置规则的 enabled 开关）+ 校验自定义规则（上限 32 条）
	builtins := BuiltinRules()
	builtinByID := make(map[string]Rule, len(builtins))
	for _, b := range builtins {
		builtinByID[b.ID] = b
	}

	providedBuiltins := make(map[string]Rule)
	customRules := make([]Rule, 0)
	seenCustomID := make(map[string]struct{})

	for _, r := range cfg.Rules {
		r.ID = strings.TrimSpace(r.ID)
		if b, isBuiltin := builtinByID[r.ID]; isBuiltin {
			b.Enabled = r.Enabled
			providedBuiltins[r.ID] = b
			continue
		}
		if r.Builtin {
			// 未知历史 builtin ID 忽略
			continue
		}
		cleaned, err := ValidateCustomRule(r)
		if err != nil {
			return nil, err
		}
		if _, dup := seenCustomID[cleaned.ID]; dup {
			cleaned.ID = generateRuleID()
		}
		seenCustomID[cleaned.ID] = struct{}{}
		customRules = append(customRules, cleaned)
		if len(customRules) > MaxCustomRules {
			return nil, fmt.Errorf("custom rules exceed maximum of %d rules", MaxCustomRules)
		}
	}

	finalRules := make([]Rule, 0, len(builtins)+len(customRules))
	for _, b := range builtins {
		if ov, ok := providedBuiltins[b.ID]; ok {
			finalRules = append(finalRules, ov)
		} else {
			finalRules = append(finalRules, b)
		}
	}
	finalRules = append(finalRules, customRules...)
	cfg.Rules = finalRules

	return cfg, nil
}

// ValidateCustomRule 强制校验自定义规则的 Go RE2 正则合法性并禁止匹配空串。
func ValidateCustomRule(r Rule) (Rule, error) {
	r.Builtin = false
	r.ID = strings.TrimSpace(r.ID)
	if r.ID == "" {
		r.ID = generateRuleID()
	}
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		r.Name = r.ID
	}
	r.Kind = normalizeKind(r.Kind)
	r.Pattern = strings.TrimSpace(r.Pattern)
	if r.Pattern == "" {
		return Rule{}, fmt.Errorf("custom rule %q: pattern cannot be empty", r.Name)
	}
	if len(r.Pattern) > MaxCustomPatternLen {
		return Rule{}, fmt.Errorf("custom rule %q: pattern exceeds maximum length of %d bytes", r.Name, MaxCustomPatternLen)
	}
	re, err := regexp.Compile(r.Pattern)
	if err != nil {
		return Rule{}, fmt.Errorf("custom rule %q: invalid RE2 pattern: %w", r.Name, err)
	}
	if re.MatchString("") {
		return Rule{}, fmt.Errorf("custom rule %q: pattern must not match empty string", r.Name)
	}
	return r, nil
}

func normalizeKind(kind string) string {
	k := strings.ToUpper(strings.TrimSpace(kind))
	if k == "" {
		return "CUSTOM"
	}
	var b strings.Builder
	for _, r := range k {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else if r == '-' || r == ' ' {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "CUSTOM"
	}
	return b.String()
}

func generateRuleID() string {
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	return "custom_" + hex.EncodeToString(buf[:])
}

func ExportRules(cfg *Config, customOnly bool) RulesExport {
	norm, err := NormalizeAndValidate(cfg)
	if err != nil {
		norm = DefaultConfig()
	}
	rules := make([]Rule, 0, len(norm.Rules))
	for _, r := range norm.Rules {
		if customOnly && r.Builtin {
			continue
		}
		rules = append(rules, r)
	}
	return RulesExport{
		Version:    1,
		ExportedAt: time.Now().UTC(),
		Rules:      rules,
		Allowlist:  append([]string{}, norm.Allowlist...),
	}
}

func ImportRules(base *Config, req RulesImportRequest) (*Config, int, error) {
	cur, err := NormalizeAndValidate(base)
	if err != nil {
		cur = DefaultConfig()
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "merge"
	}
	if mode != "merge" && mode != "replace" {
		return nil, 0, fmt.Errorf("invalid import mode %q (expected merge or replace)", req.Mode)
	}

	builtins := BuiltinRules()
	builtinIDs := make(map[string]bool, len(builtins))
	for _, b := range builtins {
		builtinIDs[b.ID] = true
	}

	// 预先校验所有待导入自定义规则，失败时不修改现有配置
	validatedCustom := make([]Rule, 0)
	builtinOverrides := make(map[string]bool)
	importedCount := 0
	for _, r := range req.Rules {
		id := strings.TrimSpace(r.ID)
		if builtinIDs[id] {
			builtinOverrides[id] = r.Enabled
			importedCount++
			continue
		}
		if r.Builtin {
			continue
		}
		vr, err := ValidateCustomRule(r)
		if err != nil {
			return nil, 0, err
		}
		validatedCustom = append(validatedCustom, vr)
		importedCount++
	}

	next := CloneConfig(cur)
	nextRules := make([]Rule, 0, len(cur.Rules)+len(validatedCustom))

	// 内置规则
	for _, r := range cur.Rules {
		if r.Builtin {
			if en, ok := builtinOverrides[r.ID]; ok {
				r.Enabled = en
			}
			nextRules = append(nextRules, r)
		}
	}

	// 自定义规则
	if mode == "replace" {
		nextRules = append(nextRules, validatedCustom...)
	} else {
		customIdx := make(map[string]int)
		existingCustom := make([]Rule, 0)
		for _, r := range cur.Rules {
			if !r.Builtin {
				customIdx[r.ID] = len(existingCustom)
				existingCustom = append(existingCustom, r)
			}
		}
		for _, r := range validatedCustom {
			if idx, ok := customIdx[r.ID]; ok {
				existingCustom[idx] = r
			} else {
				customIdx[r.ID] = len(existingCustom)
				existingCustom = append(existingCustom, r)
			}
		}
		nextRules = append(nextRules, existingCustom...)
	}
	next.Rules = nextRules

	if len(req.Allowlist) > 0 {
		if mode == "replace" {
			next.Allowlist = append([]string{}, req.Allowlist...)
		} else {
			next.Allowlist = append(next.Allowlist, req.Allowlist...)
		}
	}

	finalCfg, err := NormalizeAndValidate(next)
	if err != nil {
		return nil, 0, err
	}
	return finalCfg, importedCount, nil
}

func isLoopbackEndpointHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func isLoopbackNERURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil {
		return false
	}
	return isLoopbackEndpointHost(u.Hostname())
}

// IsHighRiskKind 判断类型是否属于高危敏感凭据/身份规则（密钥/OTP/银行卡/身份证）。
func IsHighRiskKind(kind string) bool {
	switch strings.ToUpper(strings.TrimSpace(kind)) {
	case KindSecret, KindOTP, KindBankCard, KindIDCard:
		return true
	default:
		return false
	}
}

// IsBroadWildcardAllowlist 判断放行项是否为纯通配符或过宽通配（如 *、*@*、*.*、?、*.com）。
func IsBroadWildcardAllowlist(raw string) bool {
	pat := strings.ToLower(strings.TrimSpace(raw))
	if pat == "" {
		return true
	}
	alnumCount := 0
	for _, r := range pat {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			alnumCount++
		}
	}
	if alnumCount == 0 {
		return true
	}
	// 拦截 *.com / *@*.com 等仅含顶级域名的通配绕过
	dom := pat
	if _, afterAt, hasAt := strings.Cut(pat, "@"); hasAt {
		dom = afterAt
	}
	if strings.ContainsAny(dom, "*?") {
		labels := strings.Split(strings.Trim(dom, "."), ".")
		concreteLabels := 0
		for _, lb := range labels {
			if lb != "" && !strings.ContainsAny(lb, "*?") {
				concreteLabels++
			}
		}
		// 若不是 IP 前缀（如 192.168.*），域名通配至少需包含二级具体域名（如 *.example.com = 2 个具体标签）
		isIPWildcard := true
		for _, lb := range labels {
			if lb == "" || strings.ContainsAny(lb, "*?") {
				continue
			}
			for i := 0; i < len(lb); i++ {
				if lb[i] < '0' || lb[i] > '9' {
					isIPWildcard = false
					break
				}
			}
		}
		if !isIPWildcard && concreteLabels < 2 {
			return true
		}
	}
	return false
}

// EffectiveAllowlist 返回针对给定命中项风险等级生效的允许列表：
// HighRisk == true 时严禁任何个人叠加层（OverlayAllowlist）豁免站点强制底线规则。
func (c *Config) EffectiveAllowlist(highRisk bool) []string {
	if c == nil || len(c.Allowlist) == 0 {
		return nil
	}
	if !highRisk || len(c.OverlayAllowlist) == 0 {
		return c.Allowlist
	}
	overlayOnly := make(map[string]struct{}, len(c.OverlayAllowlist))
	for _, item := range c.OverlayAllowlist {
		overlayOnly[strings.ToLower(strings.TrimSpace(item))] = struct{}{}
	}
	siteOnly := make([]string, 0, len(c.Allowlist))
	for _, item := range c.Allowlist {
		if _, isPersonal := overlayOnly[strings.ToLower(strings.TrimSpace(item))]; !isPersonal {
			siteOnly = append(siteOnly, item)
		}
	}
	return siteOnly
}

// MatchAllowlistForSpan 检查命中 Span 是否允许被放行（严禁个人叠加层豁免 HighRisk == true 规则）。
func MatchAllowlistForSpan(sp Span, cfg *Config) bool {
	if cfg == nil {
		return false
	}
	highRisk := sp.HighRisk || IsHighRiskKind(sp.Kind)
	return MatchAllowlist(sp.Text, sp.Kind, cfg.EffectiveAllowlist(highRisk))
}

// MatchAllowlist 检查敏感命中值是否位于允许列表（支持精确匹配、邮箱域名匹配及受限通配符 * / ?，拒绝纯通配符）。
func MatchAllowlist(value, kind string, allowlist []string) bool {
	if len(allowlist) == 0 {
		return false
	}
	valLower := strings.ToLower(strings.TrimSpace(value))
	if valLower == "" {
		return false
	}
	var emailDomain string
	if kind == KindEmail || strings.Contains(valLower, "@") {
		if _, dom, ok := strings.Cut(valLower, "@"); ok {
			emailDomain = dom
		}
	}

	for _, raw := range allowlist {
		pat := strings.ToLower(strings.TrimSpace(raw))
		if pat == "" || IsBroadWildcardAllowlist(pat) {
			continue
		}
		// 1. 精确匹配
		if pat == valLower {
			return true
		}
		// 2. 通配符匹配 (*, ?)
		if strings.ContainsAny(pat, "*?") {
			if globMatch(pat, valLower) {
				return true
			}
			if emailDomain != "" && !strings.Contains(pat, "@") && globMatch(pat, emailDomain) {
				return true
			}
		}
		// 3. 域名快捷匹配：@example.com 或 example.com 匹配 user@example.com
		if emailDomain != "" {
			domPat := strings.TrimPrefix(pat, "@")
			if domPat == emailDomain {
				return true
			}
			if strings.HasPrefix(domPat, ".") && strings.HasSuffix(emailDomain, domPat) {
				return true
			}
		}
	}
	return false
}

func globMatch(pattern, s string) bool {
	// path.Match treats '/' specially; replace '/' with placeholder for general string globbing
	p := strings.ReplaceAll(pattern, "/", "\x01")
	t := strings.ReplaceAll(s, "/", "\x01")
	ok, err := path.Match(p, t)
	if err != nil {
		return false
	}
	return ok
}
