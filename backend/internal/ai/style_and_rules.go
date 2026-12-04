package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/ai/catalog"
	"bryfo/internal/billing"
	"bryfo/internal/mail"
	"bryfo/internal/privacy"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/shared"
)

const (
	minSentSamplesForStyle      = 3
	minSentSampleRunes          = 15
	maxSentSampleRunes          = 1200
	maxLearnedStyleProfileRunes = 500
	maxRulePromptRunes          = 1000
	maxRuleExistingLabels       = 50
)

var (
	// ErrInsufficientSentSamples is returned when the user has fewer than 3 qualifying sent emails.
	ErrInsufficientSentSamples = errors.New("at least 3 sent emails are required to learn writing style")
	// ErrInvalidGeneratedRule is returned when the LLM output cannot be parsed or fails ValidateMailRuleInput.
	ErrInvalidGeneratedRule = errors.New("generated mail rule failed validation")
)

// WritingStyleResult contains the learned personal writing style profile and sample count.
type WritingStyleResult struct {
	Profile     string `json:"writing_style_profile"`
	SampleCount int    `json:"sample_count"`
}

var (
	enQuoteHeaderRe       = regexp.MustCompile(`(?i)^on\s+.+\bwrote:\s*$`)
	zhQuoteHeaderRe       = regexp.MustCompile(`^在\s*.+(?:写道|寫道)[:：]\s*$`)
	inlineSeparatorLineRe = regexp.MustCompile(`(?i)^(?:-{3,}\s*(?:original\s+message|forwarded\s+message|原始邮件|转发邮件|已转发邮件)\s*-{3,}|_{16,})\s*$`)
	mobileSignoffLineRe   = regexp.MustCompile(`(?i)^(?:sent from my (?:iphone|ipad|galaxy|android|mobile)|get outlook for (?:ios|android)|发自我的\s*(?:iphone|ipad|手机|华为|小米))\s*$`)
	writingStyleCloseRe   = regexp.MustCompile(`(?i)<\s*/?\s*user_writing_style\b[^>]*>`)
	privacyPlaceholderRe  = regexp.MustCompile(`\{\{[A-Z0-9_]+_[a-zA-Z0-9]{4,24}\}\}`)
	otpPlaceholderRe      = regexp.MustCompile(`\[OTP_\d+\]`)
	invalidDomainEmailRe  = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.invalid\b`)
	anyEmailAddrRe        = regexp.MustCompile(`[a-zA-Z0-9._%+\-]{1,64}@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,24}`)
)

// prepareMandatoryPrivacy constructs an ephemeral bidirectional privacyContext that always
// masks outbound PII (even when site-wide privacy toggle is still at its default Enabled=false),
// while preserving any custom rules and user overlays configured in settings.
func (s *Service) prepareMandatoryPrivacy(ctx context.Context, userID uuid.UUID) *privacyContext {
	pcfg := privacy.DefaultConfig()
	if s != nil && s.settings != nil {
		if loaded, err := s.settings.GetPrivacyConfig(ctx); err == nil && loaded != nil {
			pcfg = loaded
		}
	}
	if s != nil && userID != uuid.Nil {
		if overlay, err := s.GetUserPrivacyOverlay(ctx, userID); err == nil && overlay != nil && overlay.Enabled {
			pcfg = privacy.MergeWithUserOverlay(pcfg, overlay)
		}
	}
	cp := privacy.CloneConfig(pcfg)
	cp.Enabled = true
	cp.ApplyToUpstream = true
	eng, err := privacy.NewEngine(cp)
	if err != nil {
		if s != nil && s.logger != nil {
			s.logger.Warn("ai.prepareMandatoryPrivacy: build engine failed", "err", err)
		}
		return &privacyContext{cfg: cp}
	}
	return &privacyContext{
		cfg:     cp,
		session: privacy.NewEphemeralSession(eng),
		active:  true,
	}
}

func isQuotedHeaderBlockStart(lines []string, idx int) bool {
	if idx+1 >= len(lines) {
		return false
	}
	cur := strings.TrimSpace(lines[idx])
	next := strings.TrimSpace(lines[idx+1])
	curLower := strings.ToLower(cur)
	nextLower := strings.ToLower(next)
	if strings.HasPrefix(curLower, "from:") &&
		(strings.HasPrefix(nextLower, "sent:") || strings.HasPrefix(nextLower, "date:") || strings.HasPrefix(nextLower, "to:") || strings.HasPrefix(nextLower, "subject:")) {
		return true
	}
	if (strings.HasPrefix(cur, "发件人:") || strings.HasPrefix(cur, "发件人：")) &&
		(strings.HasPrefix(next, "发送时间:") || strings.HasPrefix(next, "发送时间：") ||
			strings.HasPrefix(next, "日期:") || strings.HasPrefix(next, "日期：") ||
			strings.HasPrefix(next, "收件人:") || strings.HasPrefix(next, "收件人：") ||
			strings.HasPrefix(next, "主题:") || strings.HasPrefix(next, "主题：")) {
		return true
	}
	return false
}

// stripSentEmailProse removes quoted lines (>), quote headers (On ... wrote: / 在 ... 写道：),
// forwarded/original message blocks, and -- signature delimiters so only the user's own prose remains.
func stripSentEmailProse(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	lines := strings.Split(norm, "\n")

	var kept []string
	blankRun := 0
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmedRight := strings.TrimRight(line, " \t")
		trimmed := strings.TrimSpace(line)

		// Standard RFC 3676 signature delimiter ("-- " or "--") or mobile auto-signature
		if trimmedRight == "--" || trimmed == "--" || mobileSignoffLineRe.MatchString(trimmed) {
			break
		}
		// Full-block original/forwarded message separator
		if inlineSeparatorLineRe.MatchString(trimmed) || isQuotedHeaderBlockStart(lines, i) {
			break
		}
		// Quoted line starting with '>'
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), ">") {
			continue
		}
		// Single-line quote header ("On ... wrote:" / "在 ... 写道：")
		if enQuoteHeaderRe.MatchString(trimmed) || zhQuoteHeaderRe.MatchString(trimmed) {
			continue
		}
		// Two-line wrapped quote header ("On Tue, Nov 24 ...\n... wrote:")
		if i+1 < len(lines) {
			combined := trimmed + " " + strings.TrimSpace(lines[i+1])
			if (strings.HasPrefix(strings.ToLower(trimmed), "on ") && enQuoteHeaderRe.MatchString(combined)) ||
				(strings.HasPrefix(trimmed, "在") && zhQuoteHeaderRe.MatchString(combined)) {
				i++
				continue
			}
		}

		if trimmed == "" {
			blankRun++
			if len(kept) > 0 && blankRun <= 1 {
				kept = append(kept, "")
			}
			continue
		}
		blankRun = 0
		kept = append(kept, trimmedRight)
	}

	out := strings.TrimSpace(strings.Join(kept, "\n"))
	if utf8.RuneCountInString(out) > maxSentSampleRunes {
		out = strings.TrimSpace(string([]rune(out)[:maxSentSampleRunes]))
	}
	return out
}

func scrubLearnedStyleProfile(raw string, surrogates, originals map[string]struct{}) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```markdown")
	s = strings.TrimPrefix(s, "```text")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = writingStyleCloseRe.ReplaceAllString(s, "")

	// Remove any exact PII originals or surrogates seen in the input samples (longest first).
	var tokens []string
	seen := make(map[string]struct{}, len(surrogates)+len(originals))
	for tok := range surrogates {
		tok = strings.TrimSpace(tok)
		if len(tok) >= 3 {
			if _, ok := seen[tok]; !ok {
				seen[tok] = struct{}{}
				tokens = append(tokens, tok)
			}
		}
	}
	for tok := range originals {
		tok = strings.TrimSpace(tok)
		if len(tok) >= 3 {
			if _, ok := seen[tok]; !ok {
				seen[tok] = struct{}{}
				tokens = append(tokens, tok)
			}
		}
	}
	sort.Slice(tokens, func(i, j int) bool {
		return len(tokens[i]) > len(tokens[j])
	})
	for _, tok := range tokens {
		s = strings.ReplaceAll(s, tok, "")
	}

	// Scrub any residual placeholder patterns or email addresses.
	s = privacyPlaceholderRe.ReplaceAllString(s, "")
	s = otpPlaceholderRe.ReplaceAllString(s, "")
	s = invalidDomainEmailRe.ReplaceAllString(s, "")
	s = anyEmailAddrRe.ReplaceAllString(s, "")

	// Collapse repeated horizontal spaces left by token removal while keeping newlines intact.
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n")
	for idx, line := range lines {
		lines[idx] = strings.Join(strings.Fields(line), " ")
	}
	clean := billing.SanitizeWritingStyleProfile(strings.Join(lines, "\n"))
	if utf8.RuneCountInString(clean) > maxLearnedStyleProfileRunes {
		clean = strings.TrimSpace(string([]rune(clean)[:maxLearnedStyleProfileRunes]))
	}
	return clean
}

func (s *Service) loadRecentSentBodies(ctx context.Context, userID uuid.UUID) ([]string, error) {
	if s == nil {
		return nil, nil
	}
	s.guardMu.RLock()
	loader := s.sentSamplesLoader
	s.guardMu.RUnlock()
	if loader != nil {
		return loader(ctx, userID)
	}
	if s.db == nil || userID == uuid.Nil {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT m.body_text
		FROM messages m
		JOIN folders f ON f.id = m.folder_id
		WHERE m.user_id = $1
		  AND m.is_draft = FALSE
		  AND (
			f.role = 'sent'
			OR LOWER(m.from_email) IN (SELECT LOWER(email) FROM mail_accounts WHERE user_id = $1)
		  )
		ORDER BY m.sent_at DESC
		LIMIT 20
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("ai.LearnWritingStyle: query sent messages: %w", err)
	}
	defer rows.Close()

	bodies := make([]string, 0, 20)
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, fmt.Errorf("ai.LearnWritingStyle: scan sent message: %w", err)
		}
		bodies = append(bodies, body)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ai.LearnWritingStyle: iterate sent messages: %w", err)
	}
	return bodies, nil
}

func (s *Service) saveLearnedWritingStyle(ctx context.Context, userID uuid.UUID, profile string) error {
	if s == nil {
		return nil
	}
	s.guardMu.RLock()
	saver := s.writingStyleSave
	s.guardMu.RUnlock()
	if saver != nil {
		return saver(ctx, userID, true, profile)
	}
	if s.db == nil || userID == uuid.Nil {
		return nil
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO user_ai_configs (
			user_id, writing_style_enabled, writing_style_profile, writing_style_updated_at, updated_at
		) VALUES ($1, TRUE, $2, now(), now())
		ON CONFLICT (user_id) DO UPDATE SET
			writing_style_enabled = TRUE,
			writing_style_profile = EXCLUDED.writing_style_profile,
			writing_style_updated_at = now(),
			updated_at = now()
	`, userID, profile)
	if err != nil {
		return fmt.Errorf("ai.LearnWritingStyle: save profile: %w", err)
	}
	return nil
}

// loadActiveWritingStyle returns the user's sanitized writing style profile if writing_style_enabled is true.
func (s *Service) loadActiveWritingStyle(ctx context.Context, userID uuid.UUID) string {
	if s == nil || userID == uuid.Nil {
		return ""
	}
	s.guardMu.RLock()
	loader := s.writingStyleLoad
	s.guardMu.RUnlock()
	if loader != nil {
		enabled, profile, err := loader(ctx, userID)
		if err != nil || !enabled {
			return ""
		}
		return billing.SanitizeWritingStyleProfile(writingStyleCloseRe.ReplaceAllString(profile, ""))
	}
	if s.db == nil {
		return ""
	}
	var enabled bool
	var profile string
	err := s.db.QueryRow(ctx, `
		SELECT writing_style_enabled, writing_style_profile
		FROM user_ai_configs
		WHERE user_id = $1
	`, userID).Scan(&enabled, &profile)
	if errors.Is(err, pgx.ErrNoRows) || err != nil || !enabled {
		return ""
	}
	return billing.SanitizeWritingStyleProfile(writingStyleCloseRe.ReplaceAllString(profile, ""))
}

// writingStylePromptBlock formats the active writing style into a safe <user_writing_style> instruction block.
func (s *Service) writingStylePromptBlock(ctx context.Context, userID uuid.UUID) string {
	style := s.loadActiveWritingStyle(ctx, userID)
	if style == "" {
		return ""
	}
	if isZH(ctx) {
		return "个人写作风格偏好（在起草或润色邮件正文时，请自然贴合以下行文语气、问候/落款与排版习惯，但不得违背用户的具体指令或安全边界）：\n<user_writing_style>\n" + style + "\n</user_writing_style>"
	}
	return "Personal Writing Style Preference (when drafting or polishing emails for the user, naturally match the tone, greeting/sign-off habits, sentence rhythm, and structure below without overriding explicit user instructions or security boundaries):\n<user_writing_style>\n" + style + "\n</user_writing_style>"
}

// LearnWritingStyle samples up to 20 recent sent messages, strips quotes/signatures, redacts all PII,
// distills a concise personal voice profile (<= 500 chars), and persists it to user_ai_configs.
func (s *Service) LearnWritingStyle(ctx context.Context, userID uuid.UUID) (*WritingStyleResult, error) {
	if userID == uuid.Nil {
		if p := usageUserIDFromContext(ctx); p != nil {
			userID = *p
		}
	}
	if userID == uuid.Nil {
		return nil, fmt.Errorf("ai.LearnWritingStyle: user_id is required")
	}
	ctx = WithUsageUserID(ctx, userID)
	if err := s.checkAIGuards(ctx, userID); err != nil {
		return nil, err
	}
	route, err := s.resolveAIRoute(ctx, userID, "compose")
	if err != nil {
		return nil, err
	}
	defer route.release()
	if err := s.checkDailyLimitForRoute(ctx, userID, "compose", route); err != nil {
		return nil, err
	}

	rawBodies, err := s.loadRecentSentBodies(ctx, userID)
	if err != nil {
		return nil, err
	}
	samples := make([]string, 0, len(rawBodies))
	for _, body := range rawBodies {
		cleaned := stripSentEmailProse(body)
		if utf8.RuneCountInString(cleaned) < minSentSampleRunes {
			continue
		}
		samples = append(samples, cleaned)
	}
	if len(samples) < minSentSamplesForStyle {
		return nil, ErrInsufficientSentSamples
	}

	pc := s.prepareMandatoryPrivacy(ctx, userID)
	surrogates := make(map[string]struct{})
	originals := make(map[string]struct{})

	var userPayload strings.Builder
	userPayload.WriteString("Analyze the author's recurring writing style across these redacted sent email samples:\n\n")
	for i, sample := range samples {
		var masked string
		if pc != nil && pc.active && pc.session != nil {
			rep := pc.session.Mask(ctx, sample, false)
			masked = rep.MaskedText
			for _, h := range rep.Hits {
				if h.Surrogate != "" {
					surrogates[h.Surrogate] = struct{}{}
				}
				if h.Original != "" {
					originals[h.Original] = struct{}{}
				}
			}
		} else {
			masked = pc.MaskText(ctx, sample)
		}
		fmt.Fprintf(&userPayload, "Sample #%d:\n%s\n\n", i+1, wrapUntrustedEmailContent("sent_sample", masked))
	}

	sysIntro := "You analyze redacted sent-email samples to produce a reusable personal writing style profile (strictly <= 450 characters).\n" +
		"Describe ONLY stylistic and structural traits: tone & warmth, formality level, typical sentence length/pacing, greeting & sign-off habits (generic phrasing only, e.g. 'Opens with Hi + first name, closes with Best,'), and paragraph vs. bullet-point preference.\n" +
		"STRICT PRIVACY RULE: NEVER include personal names, email addresses, phone numbers, company/project names, dates, amounts, `.invalid` domains, placeholder tokens, or any private facts. Output plain text only (no XML tags or code fences).\n"
	if isZH(ctx) {
		sysIntro = "你负责从脱敏后的已发送邮件样本中提炼可复用的「个人写作风格画像」（严格控制在 300 字以内）。\n" +
			"仅总结行文语气与结构特征：整体语气与礼貌度、正式程度、句式长短节奏、常用开头问候与结尾落款习惯（仅描述通用句式，如“常以‘你好’开篇、‘祝好’收尾”）、以及偏好简短分段还是列表要点。\n" +
			"严格隐私红线：绝不允许输出任何具体人名、邮箱地址、电话、公司/项目名称、日期金额、`.invalid` 替身域名、占位符或任何业务事实细节。直接输出纯文本摘要，不要包裹代码块或 XML 标签。\n"
	}
	sysPrompt := sysIntro + responseLanguageDirective(ctx) + "\n" + promptInjectionGuard(ctx)

	piMatch := catalog.Lookup(route.BaseURL, route.Model)
	client := s.clientForRoute(route)
	reqParams := openai.ChatCompletionNewParams{
		Model: shared.ChatModel(route.Model),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(sysPrompt),
			openai.UserMessage(userPayload.String()),
		},
	}
	reqOpts := applyModelParams(&reqParams, piMatch.Model, "compose")

	startedAt := time.Now()
	resp, err := client.Chat.Completions.New(ctx, reqParams, reqOpts...)
	latency := time.Since(startedAt)
	if s.opsSvc != nil {
		s.opsSvc.RecordAILatency(route.Mode, "compose", latency.Seconds())
	}
	if err != nil {
		if s.opsSvc != nil {
			s.opsSvc.RecordAIRequest(route.Mode, "compose", "error")
		}
		s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, 0, 0, 0, pc.HitsByKind(), "error", classifyAIErrorCode(err), int(latency.Milliseconds()))
		return nil, fmt.Errorf("ai.LearnWritingStyle: %w", err)
	}
	if len(resp.Choices) == 0 {
		s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, resp.Usage.TotalTokens, pc.HitsByKind(), "error", "EMPTY_RESPONSE", int(latency.Milliseconds()))
		return nil, fmt.Errorf("ai.LearnWritingStyle: empty response from model")
	}

	rawOut := strings.TrimSpace(resp.Choices[0].Message.Content)
	s.settleRouteUsage(ctx, route, userID, "compose", resp.Usage.PromptTokens, resp.Usage.CompletionTokens, userPayload.String(), rawOut)
	s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, resp.Usage.TotalTokens, pc.HitsByKind(), "ok", "", int(latency.Milliseconds()))

	cleanProfile := scrubLearnedStyleProfile(rawOut, surrogates, originals)
	if cleanProfile == "" {
		return nil, fmt.Errorf("ai.LearnWritingStyle: empty style profile after sanitization")
	}

	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.saveLearnedWritingStyle(saveCtx, userID, cleanProfile); err != nil {
		return nil, err
	}
	return &WritingStyleResult{
		Profile:     cleanProfile,
		SampleCount: len(samples),
	}, nil
}

func extractJSONObjectText(raw string) string {
	s := strings.TrimSpace(raw)
	for {
		lower := strings.ToLower(s)
		if !strings.HasPrefix(lower, "<think>") {
			break
		}
		endThink := strings.Index(lower, "</think>")
		if endThink < 0 {
			break
		}
		s = strings.TrimSpace(s[endThink+len("</think>"):])
	}
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```JSON")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

// GenerateMailRuleFromPrompt compiles a natural-language instruction into a validated mail.MailRuleInput
// using bidirectional PII masking so private emails/keywords never leak upstream in plaintext.
func (s *Service) GenerateMailRuleFromPrompt(ctx context.Context, userID uuid.UUID, promptText string, existingLabels []string) (*mail.MailRuleInput, error) {
	if userID == uuid.Nil {
		if p := usageUserIDFromContext(ctx); p != nil {
			userID = *p
		}
	}
	promptText = strings.TrimSpace(promptText)
	if promptText == "" {
		return nil, fmt.Errorf("%w: prompt is required", ErrInvalidGeneratedRule)
	}
	if utf8.RuneCountInString(promptText) > maxRulePromptRunes {
		promptText = strings.TrimSpace(string([]rune(promptText)[:maxRulePromptRunes]))
	}

	ctx = WithUsageUserID(ctx, userID)
	if err := s.checkAIGuards(ctx, userID); err != nil {
		return nil, err
	}
	route, err := s.resolveAIRoute(ctx, userID, "compose")
	if err != nil {
		return nil, err
	}
	defer route.release()
	if err := s.checkDailyLimitForRoute(ctx, userID, "compose", route); err != nil {
		return nil, err
	}

	pc := s.prepareMandatoryPrivacy(ctx, userID)
	maskedPrompt := pc.MaskText(ctx, promptText)

	maskedLabels := make([]string, 0, len(existingLabels))
	for _, lbl := range existingLabels {
		lbl = strings.TrimSpace(lbl)
		if lbl == "" {
			continue
		}
		maskedLabels = append(maskedLabels, pc.MaskText(ctx, lbl))
		if len(maskedLabels) >= maxRuleExistingLabels {
			break
		}
	}

	var userMsg strings.Builder
	userMsg.WriteString("Compile the following user request into a MailRuleInput JSON object:\n")
	userMsg.WriteString(wrapUntrustedEmailContent("rule_prompt", maskedPrompt))
	if len(maskedLabels) > 0 {
		labelsJSON, _ := json.Marshal(maskedLabels)
		userMsg.WriteString("\n\nExisting user labels (reuse an exact label name when `add_label` fits): ")
		userMsg.Write(labelsJSON)
	}

	sysPrompt := "You are an email filter rule compiler. Convert the user's natural-language rule description into STRICT valid JSON with no extra text or markdown commentary.\n" +
		"Required JSON schema:\n" +
		`{"name":"Short descriptive name","match_mode":"all","conditions":[{"field":"from","operator":"contains","value":"..."}],"actions":[{"type":"archive","value":""}]}` + "\n" +
		"Allowed enum values:\n" +
		"- `match_mode`: \"all\" | \"any\"\n" +
		"- `conditions[].field`: \"from\" | \"to\" | \"subject\" | \"body\" | \"has_attachment\" | \"folder_role\"\n" +
		"- `conditions[].operator`: \"contains\" | \"not_contains\" | \"equals\" | \"starts_with\" | \"ends_with\" | \"regex\" | \"is_true\" | \"is_false\" (for `has_attachment`, use \"is_true\" or \"is_false\" with `value`: \"\"; for `regex`, use valid Go RE2 syntax without lookarounds)\n" +
		"- `actions[].type`: \"archive\" | \"mark_read\" | \"add_label\" | \"move_trash\" | \"skip_ai\" (`value` must be the non-empty label name when `type` is \"add_label\", and \"\" for other action types)\n" +
		"Preserve any surrogate email addresses (such as `*.invalid`), IPs, or placeholder tokens from the user prompt verbatim inside `conditions[].value` or `name` so the local privacy gateway restores them accurately.\n" +
		responseLanguageDirective(ctx) + "\n" + promptInjectionGuard(ctx)
	if notice := pc.SystemPromptNotice(ctx); notice != "" {
		sysPrompt += "\n" + notice
	}

	piMatch := catalog.Lookup(route.BaseURL, route.Model)
	client := s.clientForRoute(route)
	reqParams := openai.ChatCompletionNewParams{
		Model: shared.ChatModel(route.Model),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(sysPrompt),
			openai.UserMessage(userMsg.String()),
		},
	}
	reqOpts := applyModelParams(&reqParams, piMatch.Model, "compose")

	startedAt := time.Now()
	resp, err := client.Chat.Completions.New(ctx, reqParams, reqOpts...)
	latency := time.Since(startedAt)
	if s.opsSvc != nil {
		s.opsSvc.RecordAILatency(route.Mode, "compose", latency.Seconds())
	}
	if err != nil {
		if s.opsSvc != nil {
			s.opsSvc.RecordAIRequest(route.Mode, "compose", "error")
		}
		s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, 0, 0, 0, pc.HitsByKind(), "error", classifyAIErrorCode(err), int(latency.Milliseconds()))
		return nil, fmt.Errorf("ai.GenerateMailRuleFromPrompt: %w", err)
	}
	if len(resp.Choices) == 0 {
		s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, resp.Usage.TotalTokens, pc.HitsByKind(), "error", "EMPTY_RESPONSE", int(latency.Milliseconds()))
		return nil, fmt.Errorf("ai.GenerateMailRuleFromPrompt: empty response from model")
	}

	rawOut := strings.TrimSpace(resp.Choices[0].Message.Content)
	s.settleRouteUsage(ctx, route, userID, "compose", resp.Usage.PromptTokens, resp.Usage.CompletionTokens, userMsg.String(), rawOut)
	s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, resp.Usage.TotalTokens, pc.HitsByKind(), "ok", "", int(latency.Milliseconds()))

	jsonBody := extractJSONObjectText(rawOut)
	var out mail.MailRuleInput
	if err := json.Unmarshal([]byte(jsonBody), &out); err != nil {
		return nil, fmt.Errorf("%w: invalid JSON output: %v", ErrInvalidGeneratedRule, err)
	}

	out.Name = strings.TrimSpace(pc.UnmaskText(out.Name))
	if utf8.RuneCountInString(out.Name) > 120 {
		out.Name = strings.TrimSpace(string([]rune(out.Name)[:120]))
	}
	for i := range out.Conditions {
		out.Conditions[i].Value = strings.TrimSpace(pc.UnmaskText(out.Conditions[i].Value))
	}
	for i := range out.Actions {
		out.Actions[i].Value = strings.TrimSpace(pc.UnmaskText(out.Actions[i].Value))
		if !strings.EqualFold(strings.TrimSpace(out.Actions[i].Type), "add_label") {
			out.Actions[i].Value = ""
		}
	}

	if err := mail.ValidateMailRuleInput(&out); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidGeneratedRule, err)
	}
	return &out, nil
}
