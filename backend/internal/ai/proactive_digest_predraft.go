package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bryfo/internal/ai/catalog"
	"bryfo/internal/dbx"
	"bryfo/internal/i18n"
	"bryfo/internal/mail"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/shared"
)

const (
	defaultDigestListLimit      = 10
	maxDigestListLimit          = 30
	digestPrimaryWindow         = 12 * time.Hour
	digestManualFallbackWindow  = 72 * time.Hour
	digestPrimaryMaxThreads     = 25
	digestManualFallbackThreads = 20
	digestAutoSweepUserCap      = 50
	digestAutoDedupTTL          = 36 * time.Hour
	preDraftMaxThreadMessages   = 6
	preDraftMaxMsgBodyRunes     = 2400
	digestMaxSnippetRunes       = 320
)

// DigestHighlight represents a single thread entry inside an AI brief.
type DigestHighlight struct {
	ThreadID     uuid.UUID `json:"thread_id"`
	Subject      string    `json:"subject"`
	FromName     string    `json:"from_name"`
	FromEmail    string    `json:"from_email"`
	Category     string    `json:"category"`
	ActionNeeded bool      `json:"action_needed"`
	OneLiner     string    `json:"one_liner"`
}

// DigestRecord represents a stored twice-daily or on-demand AI inbox brief.
type DigestRecord struct {
	ID              uuid.UUID         `json:"id"`
	PeriodLabel     string            `json:"period_label"`
	WindowStart     time.Time         `json:"window_start"`
	WindowEnd       time.Time         `json:"window_end"`
	ThreadCount     int               `json:"thread_count"`
	SummaryMarkdown string            `json:"summary_markdown"`
	Highlights      []DigestHighlight `json:"highlights"`
	CreatedAt       time.Time         `json:"created_at"`
}

type preDraftMessage struct {
	FromName           string
	FromEmail          string
	ReplyTo            []mail.Address
	Subject            string
	BodyText           string
	Snippet            string
	SentAt             time.Time
	RFCMessageID       string
	ReferencesIDs      []string
	ListUnsubscribeURL string
}

type preDraftCandidate struct {
	AccountID          uuid.UUID
	AccountEmail       string
	AccountDisplayName string
	OwnAddresses       []string
	PrimaryRole        string
	ScreenerStatus     string
	AICategory         string
	HasActiveDraft     bool
	Subject            string
	Messages           []preDraftMessage
}

type savePreDraftParams struct {
	UserID             uuid.UUID
	AccountID          uuid.UUID
	AccountEmail       string
	AccountDisplayName string
	ThreadID           uuid.UUID
	ReplyToName        string
	ReplyToEmail       string
	Subject            string
	BodyText           string
	BodyHTML           string
	InReplyTo          string
	References         []string
}

type digestThreadCandidate struct {
	ThreadID      uuid.UUID
	Subject       string
	FromName      string
	FromEmail     string
	Category      string
	Snippet       string
	UnreadCount   int
	LastMessageAt time.Time
}

// proactiveTestHooks allows unit tests to inject deterministic data loaders/savers
// per *Service instance without live PostgreSQL/Redis or modifying Service fields in embeddings.go.
type proactiveTestHooks struct {
	nowFunc                func() time.Time
	autoPreDraftEnabled    func(ctx context.Context, userID uuid.UUID) (bool, error)
	loadPreDraftCandidate  func(ctx context.Context, userID, threadID uuid.UUID) (*preDraftCandidate, error)
	savePreDraft           func(ctx context.Context, in savePreDraftParams) (bool, error)
	listDigests            func(ctx context.Context, userID uuid.UUID, limit int) ([]DigestRecord, bool, error)
	loadDigestCandidates   func(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]digestThreadCandidate, error)
	saveDigest             func(ctx context.Context, userID uuid.UUID, rec *DigestRecord) error
	loadDigestHighlights   func(ctx context.Context, userID, digestID uuid.UUID) ([]DigestHighlight, error)
	filterInboxThreads     func(ctx context.Context, userID uuid.UUID, threadIDs []uuid.UUID) ([]uuid.UUID, error)
	listDigestEnabledUsers func(ctx context.Context, limit int) ([]uuid.UUID, error)
	hasRecentUnreadInbox   func(ctx context.Context, userID uuid.UUID, since time.Time) (bool, error)
	claimDigestAutoSlot    func(ctx context.Context, key string, ttl time.Duration) (bool, error)
}

var (
	proactiveHooksMu    sync.RWMutex
	proactiveHooksBySvc = make(map[*Service]*proactiveTestHooks)

	digestMemSlotsMu sync.Mutex
	digestMemSlots   = make(map[string]time.Time)
)

func (s *Service) setProactiveTestHooks(h *proactiveTestHooks) {
	if s == nil {
		return
	}
	proactiveHooksMu.Lock()
	if h == nil {
		delete(proactiveHooksBySvc, s)
	} else {
		proactiveHooksBySvc[s] = h
	}
	proactiveHooksMu.Unlock()
}

func (s *Service) getProactiveTestHooks() *proactiveTestHooks {
	if s == nil {
		return nil
	}
	proactiveHooksMu.RLock()
	h := proactiveHooksBySvc[s]
	proactiveHooksMu.RUnlock()
	return h
}

func (s *Service) proactiveNow() time.Time {
	if h := s.getProactiveTestHooks(); h != nil && h.nowFunc != nil {
		return h.nowFunc()
	}
	return time.Now()
}

func (s *Service) isEmergencyReadOnly(ctx context.Context) bool {
	if s == nil || s.settings == nil {
		return false
	}
	raw, ok, err := s.settings.Get(ctx, "site_policy_config")
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return false
	}
	var pol struct {
		EmergencyReadOnly *bool `json:"emergency_read_only"`
	}
	if json.Unmarshal([]byte(raw), &pol) == nil && pol.EmergencyReadOnly != nil {
		return *pol.EmergencyReadOnly
	}
	return false
}

func (s *Service) syncUserLocaleAndTimezone(ctx context.Context, userID uuid.UUID) {
	if s == nil || s.db == nil || userID == uuid.Nil || !i18n.HasLocale(ctx) {
		return
	}
	loc := i18n.FromContext(ctx)
	tz := i18n.TimezoneFromContext(ctx)

	var settingsRaw json.RawMessage
	if err := s.db.QueryRow(ctx, `SELECT settings_json FROM users WHERE id = $1`, userID).Scan(&settingsRaw); err != nil {
		return
	}
	settingsMap := make(map[string]any)
	if len(settingsRaw) > 0 {
		_ = json.Unmarshal(settingsRaw, &settingsMap)
	}
	curLoc, _ := settingsMap["locale"].(string)
	curTZ, _ := settingsMap["timezone"].(string)
	changed := curLoc != loc
	if tz != "" && curTZ != tz {
		changed = true
	}
	if !changed {
		return
	}
	settingsMap["locale"] = loc
	if tz != "" {
		settingsMap["timezone"] = tz
	}
	updated, err := json.Marshal(settingsMap)
	if err != nil {
		return
	}
	_, _ = s.db.Exec(ctx, `UPDATE users SET settings_json = $2 WHERE id = $1`, userID, json.RawMessage(updated))
}

func (s *Service) enrichBackgroundUserLocale(ctx context.Context, userID uuid.UUID) context.Context {
	if i18n.HasLocale(ctx) || s == nil || s.db == nil || userID == uuid.Nil {
		return ctx
	}
	var settingsRaw json.RawMessage
	var pushLocale string
	err := s.db.QueryRow(ctx, `
		SELECT u.settings_json, COALESCE(p.locale, '')
		FROM users u
		LEFT JOIN user_push_preferences p ON p.user_id = u.id
		WHERE u.id = $1
	`, userID).Scan(&settingsRaw, &pushLocale)
	if err != nil {
		if !dbx.IsNoRows(err) && s.logger != nil {
			s.logger.Warn("ai.enrichBackgroundUserLocale: query failed", "user_id", userID, "err", err)
		}
		return ctx
	}
	var dbLocale string
	if len(settingsRaw) > 0 {
		var settingsMap map[string]any
		if json.Unmarshal(settingsRaw, &settingsMap) == nil {
			if sLoc, ok := settingsMap["locale"].(string); ok {
				dbLocale = strings.TrimSpace(sLoc)
			}
		}
	}
	if dbLocale == "" {
		dbLocale = strings.TrimSpace(pushLocale)
	}
	if dbLocale != "" {
		return i18n.WithLocale(ctx, dbLocale)
	}
	return ctx
}

// ============================================================
// 1. Auto Pre-Drafting (ProcessAutoPreDraft)
// ============================================================

func (s *Service) isAutoPreDraftEnabled(ctx context.Context, userID uuid.UUID) (bool, error) {
	if h := s.getProactiveTestHooks(); h != nil && h.autoPreDraftEnabled != nil {
		return h.autoPreDraftEnabled(ctx, userID)
	}
	if s == nil || s.db == nil || userID == uuid.Nil {
		return false, nil
	}
	var enabled bool
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(auto_predraft_enabled, FALSE)
		FROM user_ai_configs
		WHERE user_id = $1
	`, userID).Scan(&enabled)
	if dbx.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ai.ProcessAutoPreDraft: check config: %w", err)
	}
	return enabled, nil
}

func parseAliasListJSON(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	var strList []string
	if err := json.Unmarshal(raw, &strList); err == nil {
		out := make([]string, 0, len(strList))
		for _, item := range strList {
			if clean := strings.ToLower(strings.TrimSpace(item)); clean != "" {
				out = append(out, clean)
			}
		}
		return out
	}
	var objList []mail.Address
	if err := json.Unmarshal(raw, &objList); err == nil {
		out := make([]string, 0, len(objList))
		for _, item := range objList {
			if clean := strings.ToLower(strings.TrimSpace(item.Email)); clean != "" {
				out = append(out, clean)
			}
		}
		return out
	}
	return nil
}

func (s *Service) loadPreDraftCandidateData(ctx context.Context, userID, threadID uuid.UUID) (*preDraftCandidate, error) {
	if h := s.getProactiveTestHooks(); h != nil && h.loadPreDraftCandidate != nil {
		return h.loadPreDraftCandidate(ctx, userID, threadID)
	}
	if s == nil || s.db == nil || userID == uuid.Nil || threadID == uuid.Nil {
		return nil, nil
	}

	var cand preDraftCandidate
	err := s.db.QueryRow(ctx, `
		SELECT t.account_id,
		       t.primary_role,
		       COALESCE(t.screener_status, 'approved'),
		       COALESCE(t.ai_category, ''),
		       t.subject,
		       ma.email,
		       ma.display_name,
		       EXISTS (
		           SELECT 1 FROM messages md
		           WHERE md.thread_id = t.id
		             AND md.user_id = $2
		             AND md.is_draft = TRUE
		             AND COALESCE(md.send_status, 'draft') IN ('draft', 'failed')
		       ) AS has_active_draft
		FROM threads t
		JOIN mail_accounts ma ON ma.id = t.account_id AND ma.user_id = t.user_id
		WHERE t.id = $1 AND t.user_id = $2
	`, threadID, userID).Scan(
		&cand.AccountID,
		&cand.PrimaryRole,
		&cand.ScreenerStatus,
		&cand.AICategory,
		&cand.Subject,
		&cand.AccountEmail,
		&cand.AccountDisplayName,
		&cand.HasActiveDraft,
	)
	if dbx.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ai.ProcessAutoPreDraft: load thread: %w", err)
	}

	// Short-circuit before loading account aliases or messages if thread-level gates already fail.
	if cand.PrimaryRole != "inbox" ||
		(cand.ScreenerStatus != "" && cand.ScreenerStatus != "approved") ||
		(cand.AICategory != "" && cand.AICategory != "primary") ||
		cand.HasActiveDraft {
		return &cand, nil
	}

	accRows, err := s.db.Query(ctx, `
		SELECT email, send_as_aliases
		FROM mail_accounts
		WHERE user_id = $1
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("ai.ProcessAutoPreDraft: load user accounts: %w", err)
	}
	for accRows.Next() {
		var em string
		var aliasesRaw json.RawMessage
		if sErr := accRows.Scan(&em, &aliasesRaw); sErr == nil {
			if clean := strings.ToLower(strings.TrimSpace(em)); clean != "" {
				cand.OwnAddresses = append(cand.OwnAddresses, clean)
			}
			cand.OwnAddresses = append(cand.OwnAddresses, parseAliasListJSON(aliasesRaw)...)
		}
	}
	accRows.Close()

	mRows, err := s.db.Query(ctx, `
		SELECT from_name,
		       from_email,
		       reply_to_json,
		       subject,
		       body_text,
		       snippet,
		       sent_at,
		       COALESCE(rfc_message_id, ''),
		       references_ids,
		       COALESCE(list_unsubscribe_url, '')
		FROM messages
		WHERE thread_id = $1 AND user_id = $2 AND is_draft = FALSE
		ORDER BY sent_at DESC
		LIMIT $3
	`, threadID, userID, preDraftMaxThreadMessages)
	if err != nil {
		return nil, fmt.Errorf("ai.ProcessAutoPreDraft: load messages: %w", err)
	}
	defer mRows.Close()

	revMsgs := make([]preDraftMessage, 0, preDraftMaxThreadMessages)
	for mRows.Next() {
		var m preDraftMessage
		var replyToRaw json.RawMessage
		if err := mRows.Scan(
			&m.FromName,
			&m.FromEmail,
			&replyToRaw,
			&m.Subject,
			&m.BodyText,
			&m.Snippet,
			&m.SentAt,
			&m.RFCMessageID,
			&m.ReferencesIDs,
			&m.ListUnsubscribeURL,
		); err != nil {
			return nil, fmt.Errorf("ai.ProcessAutoPreDraft: scan message: %w", err)
		}
		if len(replyToRaw) > 0 {
			_ = json.Unmarshal(replyToRaw, &m.ReplyTo)
		}
		revMsgs = append(revMsgs, m)
	}
	if err := mRows.Err(); err != nil {
		return nil, fmt.Errorf("ai.ProcessAutoPreDraft: iterate messages: %w", err)
	}

	// Reverse into chronological order (oldest -> latest non-draft message).
	cand.Messages = make([]preDraftMessage, len(revMsgs))
	for i := range revMsgs {
		cand.Messages[i] = revMsgs[len(revMsgs)-1-i]
	}
	return &cand, nil
}

func evaluatePreDraftCandidate(cand *preDraftCandidate) (eligible bool, replyToName, replyToEmail, inReplyTo string, references []string) {
	if cand == nil {
		return false, "", "", "", nil
	}
	if strings.TrimSpace(cand.PrimaryRole) != "inbox" {
		return false, "", "", "", nil
	}
	sc := strings.TrimSpace(cand.ScreenerStatus)
	if sc != "" && sc != "approved" {
		return false, "", "", "", nil
	}
	cat := strings.ToLower(strings.TrimSpace(cand.AICategory))
	if cat != "" && cat != "primary" {
		return false, "", "", "", nil
	}
	if cand.HasActiveDraft || len(cand.Messages) == 0 {
		return false, "", "", "", nil
	}

	ownSet := make(map[string]struct{}, len(cand.OwnAddresses)+1)
	if ae := strings.ToLower(strings.TrimSpace(cand.AccountEmail)); ae != "" {
		ownSet[ae] = struct{}{}
	}
	for _, a := range cand.OwnAddresses {
		if clean := strings.ToLower(strings.TrimSpace(a)); clean != "" {
			ownSet[clean] = struct{}{}
		}
	}

	latest := cand.Messages[len(cand.Messages)-1]
	if strings.TrimSpace(latest.ListUnsubscribeURL) != "" {
		return false, "", "", "", nil
	}
	latestFrom := strings.ToLower(strings.TrimSpace(latest.FromEmail))
	if latestFrom == "" || !strings.Contains(latestFrom, "@") {
		return false, "", "", "", nil
	}
	if _, isOwn := ownSet[latestFrom]; isOwn {
		return false, "", "", "", nil
	}

	for _, rt := range latest.ReplyTo {
		em := strings.ToLower(strings.TrimSpace(rt.Email))
		if em == "" || !strings.Contains(em, "@") {
			continue
		}
		if _, isOwn := ownSet[em]; isOwn {
			continue
		}
		replyToName = strings.TrimSpace(rt.Name)
		replyToEmail = em
		break
	}
	if replyToEmail == "" {
		replyToName = strings.TrimSpace(latest.FromName)
		replyToEmail = latestFrom
	}

	inReplyTo = mail.NormalizeMessageID(latest.RFCMessageID)
	seenRef := make(map[string]struct{}, len(latest.ReferencesIDs)+1)
	references = make([]string, 0, len(latest.ReferencesIDs)+1)
	for _, ref := range latest.ReferencesIDs {
		norm := mail.NormalizeMessageID(ref)
		if norm == "" {
			continue
		}
		if _, dup := seenRef[norm]; dup {
			continue
		}
		seenRef[norm] = struct{}{}
		references = append(references, norm)
	}
	if inReplyTo != "" {
		if _, dup := seenRef[inReplyTo]; !dup {
			references = append(references, inReplyTo)
		}
	}
	return true, replyToName, replyToEmail, inReplyTo, references
}

func ensureReplySubject(threadSubject string) string {
	subj := strings.TrimSpace(threadSubject)
	if subj == "" {
		return "Re:"
	}
	lower := strings.ToLower(subj)
	if strings.HasPrefix(lower, "re:") || strings.HasPrefix(subj, "回复:") || strings.HasPrefix(subj, "回复：") || strings.HasPrefix(subj, "回覆:") || strings.HasPrefix(subj, "回覆：") {
		return subj
	}
	return "Re: " + subj
}

func plainTextToSafeHTMLParagraphs(bodyText string) string {
	norm := strings.ReplaceAll(bodyText, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	norm = strings.TrimSpace(norm)
	if norm == "" {
		return ""
	}
	blocks := strings.Split(norm, "\n\n")
	var b strings.Builder
	for _, blk := range blocks {
		blk = strings.Trim(blk, "\n")
		if strings.TrimSpace(blk) == "" {
			continue
		}
		escaped := html.EscapeString(blk)
		b.WriteString("<p>")
		b.WriteString(strings.ReplaceAll(escaped, "\n", "<br/>"))
		b.WriteString("</p>")
	}
	return mail.SanitizeEmailHTML(b.String())
}

func compactSnippet(bodyText string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(bodyText), " ")
	if maxRunes > 0 && utf8.RuneCountInString(collapsed) > maxRunes {
		return strings.TrimSpace(string([]rune(collapsed)[:maxRunes])) + "…"
	}
	return collapsed
}

func (s *Service) persistAIPreDraft(ctx context.Context, in savePreDraftParams) (bool, error) {
	if h := s.getProactiveTestHooks(); h != nil && h.savePreDraft != nil {
		return h.savePreDraft(ctx, in)
	}
	if s == nil || s.db == nil {
		return false, nil
	}
	if s.isEmergencyReadOnly(ctx) {
		return false, nil
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("ai.ProcessAutoPreDraft: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock thread row and re-verify eligibility + no concurrent active draft raced while LLM ran.
	var (
		accountID      uuid.UUID
		primaryRole    string
		screenerStatus string
		aiCategory     string
	)
	err = tx.QueryRow(ctx, `
		SELECT account_id, primary_role, COALESCE(screener_status, 'approved'), COALESCE(ai_category, '')
		FROM threads
		WHERE id = $1 AND user_id = $2`+tx.Dialect().ForUpdate(),
		in.ThreadID, in.UserID).Scan(&accountID, &primaryRole, &screenerStatus, &aiCategory)
	if dbx.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ai.ProcessAutoPreDraft: lock thread: %w", err)
	}
	if primaryRole != "inbox" ||
		(screenerStatus != "" && screenerStatus != "approved") ||
		(aiCategory != "" && aiCategory != "primary") {
		return false, nil
	}

	var draftExists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM messages
			WHERE thread_id = $1
			  AND user_id = $2
			  AND is_draft = TRUE
			  AND COALESCE(send_status, 'draft') IN ('draft', 'failed')
		)
	`, in.ThreadID, in.UserID).Scan(&draftExists); err != nil {
		return false, fmt.Errorf("ai.ProcessAutoPreDraft: check racing draft: %w", err)
	}
	if draftExists {
		return false, nil
	}

	// Resolve or create the account's local 'drafts' folder.
	now := dbx.NowUTC()
	var folderID uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT id FROM folders
		WHERE user_id = $1 AND account_id = $2 AND role = 'drafts'
		LIMIT 1
	`, in.UserID, accountID).Scan(&folderID)
	if dbx.IsNoRows(err) {
		err = tx.QueryRow(ctx, `
			INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role)
			VALUES ($1, $2, $3, 'Drafts', 'Drafts', 'drafts')
			ON CONFLICT (account_id, remote_path) DO UPDATE SET role = EXCLUDED.role
			RETURNING id
		`, uuid.New(), in.UserID, accountID).Scan(&folderID)
	}
	if err != nil {
		return false, fmt.Errorf("ai.ProcessAutoPreDraft: ensure drafts folder: %w", err)
	}

	toAddrs := []mail.Address{{
		Name:  strings.TrimSpace(in.ReplyToName),
		Email: strings.ToLower(strings.TrimSpace(in.ReplyToEmail)),
	}}
	toJSON, _ := json.Marshal(toAddrs)
	refs := in.References
	if refs == nil {
		refs = []string{}
	}
	snippet := compactSnippet(in.BodyText, 160)
	searchText := strings.ToLower(strings.TrimSpace(strings.Join([]string{
		in.Subject,
		in.AccountDisplayName,
		in.AccountEmail,
		in.ReplyToName,
		in.ReplyToEmail,
		in.BodyText,
	}, " ")))

	_, err = tx.Exec(ctx, `
		INSERT INTO messages (
			id, user_id, account_id, thread_id, folder_id,
			in_reply_to, references_ids,
			from_name, from_email, from_alias, to_json, cc_json, bcc_json,
			subject, snippet, body_text, body_html_clean, search_text,
			is_read, is_draft, send_status, is_ai_predraft, attachment_ids, sent_at, received_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7,
			$8, $9, '', $10, $11, $11,
			$12, $13, $14, $15, $16,
			TRUE, TRUE, 'draft', TRUE, $17, $18, $18
		)
	`,
		uuid.New(), in.UserID, accountID, in.ThreadID, folderID,
		in.InReplyTo, refs,
		in.AccountDisplayName, strings.ToLower(strings.TrimSpace(in.AccountEmail)), json.RawMessage(toJSON), json.RawMessage("[]"),
		in.Subject, snippet, in.BodyText, in.BodyHTML, searchText,
		[]uuid.UUID{}, now,
	)
	if err != nil {
		return false, fmt.Errorf("ai.ProcessAutoPreDraft: insert predraft: %w", err)
	}

	_, _ = tx.Exec(ctx, `UPDATE threads SET updated_at = $1 WHERE id = $2 AND user_id = $3`, now, in.ThreadID, in.UserID)

	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("ai.ProcessAutoPreDraft: commit: %w", err)
	}
	return true, nil
}

// ProcessAutoPreDraft evaluates whether a newly ingested primary Inbox thread requires a human reply
// and, when enabled by the user, pre-drafts a PII-protected, voice-matched reply into messages.
func (s *Service) ProcessAutoPreDraft(ctx context.Context, userID, threadID uuid.UUID) error {
	if s == nil || userID == uuid.Nil || threadID == uuid.Nil {
		return nil
	}

	// Fast gate: zero LLM cost when auto_predraft_enabled is false or missing.
	enabled, err := s.isAutoPreDraftEnabled(ctx, userID)
	if err != nil {
		return err
	}
	if !enabled {
		return nil
	}
	if s.isEmergencyReadOnly(ctx) {
		return nil
	}

	// Eligibility gate: primary approved Inbox thread, no existing draft, external non-mailing-list sender.
	cand, err := s.loadPreDraftCandidateData(ctx, userID, threadID)
	if err != nil {
		return err
	}
	eligible, replyToName, replyToEmail, inReplyTo, references := evaluatePreDraftCandidate(cand)
	if !eligible {
		return nil
	}

	s.syncUserLocaleAndTimezone(ctx, userID)
	ctx = s.enrichBackgroundUserLocale(ctx, userID)
	ctx = WithUsageUserID(ctx, userID)
	if err := s.checkAIGuards(ctx, userID); err != nil {
		return err
	}
	if s.shouldSkipAutoPreDraftViaJev(ctx, userID, threadID, cand) {
		return nil
	}
	route, err := s.resolveAIRoute(ctx, userID, "compose")
	if err != nil {
		return err
	}
	defer route.release()
	if err := s.checkDailyLimitForRoute(ctx, userID, "compose", route); err != nil {
		return err
	}

	ctx, userLoc, tzName := s.ResolveUserLocation(ctx, userID)
	pc := s.prepareMandatoryPrivacy(ctx, userID)

	var threadBuf strings.Builder
	maskedThreadSubj := pc.MaskText(ctx, sanitizePromptHeaderInline(cand.Subject))
	threadBuf.WriteString("Thread Subject: " + maskedThreadSubj + "\n\n")
	for i, m := range cand.Messages {
		body := strings.TrimSpace(m.BodyText)
		if body == "" {
			body = strings.TrimSpace(m.Snippet)
		}
		if utf8.RuneCountInString(body) > preDraftMaxMsgBodyRunes {
			body = strings.TrimSpace(string([]rune(body)[:preDraftMaxMsgBodyRunes])) + "…"
		}
		maskedFromName := pc.MaskText(ctx, sanitizePromptHeaderInline(m.FromName))
		maskedFromEmail := pc.MaskText(ctx, sanitizePromptHeaderInline(m.FromEmail))
		maskedBody := pc.MaskText(ctx, body)
		fmt.Fprintf(&threadBuf, "--- #%d | From: %s <%s> | Date: %s ---\n%s\n\n",
			i+1,
			maskedFromName,
			maskedFromEmail,
			m.SentAt.In(userLoc).Format("2006-01-02 15:04 -07:00"),
			maskedBody,
		)
	}

	userPayload := "Evaluate whether the latest incoming message in this email thread genuinely warrants a human reply from the recipient, and if so, draft a concise, ready-to-review reply.\n\n" +
		wrapUntrustedEmailContent("thread_messages", threadBuf.String())

	sysIntro := "You are a proactive executive email assistant. Decide if the latest message in the thread requires a human reply, and return STRICT valid JSON only:\n" +
		`{"needs_reply":true,"subject":"Re: ...","body_text":"Plain-text reply"}` + "\n" +
		"Decision rules:\n" +
		"- Set `needs_reply: false` (with `subject: \"\"` and `body_text: \"\"`) for automated receipts, invoices/statements that ask no question, OTP/verification codes, login/security alerts, shipping/order notifications, system alerts, newsletters, marketing, or pure FYIs that do not ask a question or expect a human response.\n" +
		"- Set `needs_reply: true` ONLY when a real person or business contact asks a question, requests confirmation/scheduling/feedback, or clearly expects a human response.\n" +
		"- Write `body_text` in the same language as the incoming message, natural and ready for review without inventing commitments or unknown facts. Preserve any surrogate tokens (such as `*.invalid` emails or RFC 5737 IPs) verbatim if referenced so the local privacy gateway restores them.\n"
	if isZH(ctx) {
		sysIntro = "你是主动式邮件回复预起草助手。请判断会话中最新一封来信是否确实需要收件人人工回复，并严格仅返回合法 JSON：\n" +
			`{"needs_reply":true,"subject":"Re: ...","body_text":"纯文本回复草稿"}` + "\n" +
			"判断准则：\n" +
			"- 对于自动收据/账单通知、一次性验证码（OTP）、安全登录提醒、物流/订单状态播报、系统自动通知、订阅简报或无需表态的纯知会（FYI）邮件，必须返回 `needs_reply: false`（且 `subject` 与 `body_text` 置为空字符串）。\n" +
			"- 仅当发件人提出了明确问题、请求确认/排期/审批或确实期待人工回复时，才返回 `needs_reply: true`。\n" +
			"- `body_text` 应与来信语言一致，语气自然得体，不虚构未确认的承诺或事实；若引用邮件中的替身邮箱（`*.invalid`）或替身标识，请原样保留以便本地隐私网关自动还原。\n"
	}

	sysPrompt := sysIntro +
		s.userTimeDirective(ctx, userLoc, tzName) + "\n" +
		promptInjectionGuard(ctx)
	if notice := pc.SystemPromptNotice(ctx); notice != "" {
		sysPrompt += "\n" + notice
	}
	if styleBlock := s.writingStylePromptBlock(ctx, userID); styleBlock != "" {
		sysPrompt += "\n\n" + styleBlock
	}

	piMatch := catalog.Lookup(route.BaseURL, route.Model)
	client := s.clientForRoute(route)
	reqParams := openai.ChatCompletionNewParams{
		Model: shared.ChatModel(route.Model),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(sysPrompt),
			openai.UserMessage(userPayload),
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
		return fmt.Errorf("ai.ProcessAutoPreDraft: %w", err)
	}
	if len(resp.Choices) == 0 {
		s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, resp.Usage.TotalTokens, pc.HitsByKind(), "error", "EMPTY_RESPONSE", int(latency.Milliseconds()))
		return fmt.Errorf("ai.ProcessAutoPreDraft: empty response from model")
	}

	rawOut := strings.TrimSpace(resp.Choices[0].Message.Content)
	s.settleRouteUsage(ctx, route, userID, "compose", resp.Usage.PromptTokens, resp.Usage.CompletionTokens, userPayload, rawOut)
	s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, resp.Usage.TotalTokens, pc.HitsByKind(), "ok", "", int(latency.Milliseconds()))

	var parsed struct {
		NeedsReply bool   `json:"needs_reply"`
		Subject    string `json:"subject"`
		BodyText   string `json:"body_text"`
	}
	if err := json.Unmarshal([]byte(extractJSONObjectText(rawOut)), &parsed); err != nil {
		return fmt.Errorf("ai.ProcessAutoPreDraft: invalid JSON output: %w", err)
	}
	if !parsed.NeedsReply || strings.TrimSpace(parsed.BodyText) == "" {
		return nil
	}

	unmaskedSubject := strings.TrimSpace(pc.UnmaskText(parsed.Subject))
	if unmaskedSubject == "" {
		unmaskedSubject = ensureReplySubject(cand.Subject)
	}
	unmaskedBody := strings.TrimSpace(pc.UnmaskText(parsed.BodyText))
	if unmaskedBody == "" {
		return nil
	}
	bodyHTML := plainTextToSafeHTMLParagraphs(unmaskedBody)

	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	saved, err := s.persistAIPreDraft(saveCtx, savePreDraftParams{
		UserID:             userID,
		AccountID:          cand.AccountID,
		AccountEmail:       cand.AccountEmail,
		AccountDisplayName: cand.AccountDisplayName,
		ThreadID:           threadID,
		ReplyToName:        replyToName,
		ReplyToEmail:       replyToEmail,
		Subject:            unmaskedSubject,
		BodyText:           unmaskedBody,
		BodyHTML:           bodyHTML,
		InReplyTo:          inReplyTo,
		References:         references,
	})
	if err != nil {
		return err
	}
	if saved && s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_id": threadID,
		})
	}
	return nil
}

// ============================================================
// 2. Twice-Daily & On-Demand AI Briefs (ai_digests)
// ============================================================

// ListDigests returns the user's recent AI briefs (default 10, max 30) and whether twice-daily auto digests are enabled.
func (s *Service) ListDigests(ctx context.Context, userID uuid.UUID, limit int) ([]DigestRecord, bool, error) {
	if limit <= 0 {
		limit = defaultDigestListLimit
	} else if limit > maxDigestListLimit {
		limit = maxDigestListLimit
	}

	if h := s.getProactiveTestHooks(); h != nil && h.listDigests != nil {
		list, enabled, err := h.listDigests(ctx, userID, limit)
		if err != nil {
			return nil, false, err
		}
		if list == nil {
			list = []DigestRecord{}
		}
		for i := range list {
			if list[i].Highlights == nil {
				list[i].Highlights = []DigestHighlight{}
			}
		}
		return list, enabled, nil
	}

	if s == nil || s.db == nil || userID == uuid.Nil {
		return []DigestRecord{}, false, nil
	}
	s.syncUserLocaleAndTimezone(ctx, userID)

	var digestEnabled bool
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(digest_enabled, FALSE)
		FROM user_ai_configs
		WHERE user_id = $1
	`, userID).Scan(&digestEnabled)
	if err != nil && !dbx.IsNoRows(err) {
		return nil, false, fmt.Errorf("ai.ListDigests: load config: %w", err)
	}

	rows, err := s.db.Query(ctx, `
		SELECT id, period_label, window_start, window_end, thread_count, summary_markdown, highlights_json, created_at
		FROM ai_digests
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, false, fmt.Errorf("ai.ListDigests: query: %w", err)
	}
	defer rows.Close()

	out := make([]DigestRecord, 0, limit)
	for rows.Next() {
		var rec DigestRecord
		var rawHighlights []byte
		if err := rows.Scan(
			&rec.ID,
			&rec.PeriodLabel,
			&rec.WindowStart,
			&rec.WindowEnd,
			&rec.ThreadCount,
			&rec.SummaryMarkdown,
			&rawHighlights,
			&rec.CreatedAt,
		); err != nil {
			return nil, false, fmt.Errorf("ai.ListDigests: scan: %w", err)
		}
		if len(rawHighlights) > 0 {
			_ = json.Unmarshal(rawHighlights, &rec.Highlights)
		}
		if rec.Highlights == nil {
			rec.Highlights = []DigestHighlight{}
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("ai.ListDigests: rows: %w", err)
	}
	return out, digestEnabled, nil
}

func (s *Service) queryDigestCandidates(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]digestThreadCandidate, error) {
	if h := s.getProactiveTestHooks(); h != nil && h.loadDigestCandidates != nil {
		return h.loadDigestCandidates(ctx, userID, since, limit)
	}
	if s == nil || s.db == nil || userID == uuid.Nil {
		return nil, nil
	}

	rows, err := s.db.Query(ctx, `
		WITH latest_msgs AS (
			SELECT m.thread_id, m.from_name, m.from_email, m.snippet,
			       ROW_NUMBER() OVER (PARTITION BY m.thread_id ORDER BY m.sent_at DESC, m.id DESC) AS rn
			FROM messages m
			WHERE m.user_id = $1 AND m.is_draft = FALSE
		)
		SELECT t.id,
		       t.subject,
		       COALESCE(lm.from_name, ''),
		       COALESCE(NULLIF(lm.from_email, ''), COALESCE(t.primary_sender, '')),
		       COALESCE(NULLIF(t.ai_category, ''), 'primary'),
		       COALESCE(NULLIF(lm.snippet, ''), t.snippet),
		       t.unread_count,
		       t.last_message_at
		FROM threads t
		LEFT JOIN latest_msgs lm ON lm.thread_id = t.id AND lm.rn = 1
		WHERE t.user_id = $1
		  AND t.primary_role = 'inbox'
		  AND COALESCE(t.screener_status, 'approved') = 'approved'
		  AND t.last_message_at >= $2
		ORDER BY t.last_message_at DESC
		LIMIT $3
	`, userID, since, limit)
	if err != nil {
		return nil, fmt.Errorf("ai.GenerateDigest: query candidates: %w", err)
	}
	defer rows.Close()

	out := make([]digestThreadCandidate, 0, limit)
	for rows.Next() {
		var c digestThreadCandidate
		if err := rows.Scan(
			&c.ThreadID,
			&c.Subject,
			&c.FromName,
			&c.FromEmail,
			&c.Category,
			&c.Snippet,
			&c.UnreadCount,
			&c.LastMessageAt,
		); err != nil {
			return nil, fmt.Errorf("ai.GenerateDigest: scan candidate: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ai.GenerateDigest: iterate candidates: %w", err)
	}
	return out, nil
}

func (s *Service) persistDigestRecord(ctx context.Context, userID uuid.UUID, rec *DigestRecord) error {
	if rec.Highlights == nil {
		rec.Highlights = []DigestHighlight{}
	}
	if h := s.getProactiveTestHooks(); h != nil && h.saveDigest != nil {
		if rec.ID == uuid.Nil {
			rec.ID = uuid.New()
		}
		if rec.CreatedAt.IsZero() {
			rec.CreatedAt = s.proactiveNow().UTC()
		}
		return h.saveDigest(ctx, userID, rec)
	}
	if s == nil || s.db == nil {
		if rec.ID == uuid.Nil {
			rec.ID = uuid.New()
		}
		if rec.CreatedAt.IsZero() {
			rec.CreatedAt = s.proactiveNow().UTC()
		}
		return nil
	}

	highlightsJSON, err := json.Marshal(rec.Highlights)
	if err != nil {
		return fmt.Errorf("ai.GenerateDigest: marshal highlights: %w", err)
	}
	if rec.ID == uuid.Nil {
		rec.ID = uuid.New()
	}
	now := dbx.NowUTC()
	err = s.db.QueryRow(ctx, `
		INSERT INTO ai_digests (
			id, user_id, period_label, window_start, window_end,
			thread_count, summary_markdown, highlights_json, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, created_at
	`,
		rec.ID,
		userID,
		rec.PeriodLabel,
		rec.WindowStart,
		rec.WindowEnd,
		rec.ThreadCount,
		rec.SummaryMarkdown,
		json.RawMessage(highlightsJSON),
		now,
	).Scan(&rec.ID, &rec.CreatedAt)
	if err != nil {
		return fmt.Errorf("ai.GenerateDigest: insert digest: %w", err)
	}
	return nil
}

func calmEmptyDigestMarkdown(ctx context.Context) string {
	if isZH(ctx) {
		return "### 收件箱很安静\n\n当前时间窗口内没有需要汇总的收件箱邮件，请安心专注于手头事务。"
	}
	return "### All quiet in your inbox\n\nNo recent inbox threads needed summarizing during this window. Enjoy your focus time."
}

// GenerateDigest builds and stores a twice-daily ("morning" | "evening") or on-demand ("manual") AI brief.
func (s *Service) GenerateDigest(ctx context.Context, userID uuid.UUID, periodLabel string) (*DigestRecord, error) {
	if userID == uuid.Nil {
		if p := usageUserIDFromContext(ctx); p != nil {
			userID = *p
		}
	}
	if userID == uuid.Nil {
		return nil, fmt.Errorf("ai.GenerateDigest: user_id is required")
	}

	periodLabel = strings.ToLower(strings.TrimSpace(periodLabel))
	switch periodLabel {
	case "morning", "evening", "manual":
	default:
		periodLabel = "manual"
	}

	s.syncUserLocaleAndTimezone(ctx, userID)
	ctx = s.enrichBackgroundUserLocale(ctx, userID)
	ctx = WithUsageUserID(ctx, userID)
	if err := s.checkAIGuards(ctx, userID); err != nil {
		return nil, err
	}

	now := s.proactiveNow().UTC()
	windowEnd := now
	windowStart := now.Add(-digestPrimaryWindow)

	candidates, err := s.queryDigestCandidates(ctx, userID, windowStart, digestPrimaryMaxThreads)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 && periodLabel == "manual" {
		fallbackStart := now.Add(-digestManualFallbackWindow)
		widened, wErr := s.queryDigestCandidates(ctx, userID, fallbackStart, digestManualFallbackThreads)
		if wErr != nil {
			return nil, wErr
		}
		if len(widened) > 0 {
			candidates = widened
			windowStart = fallbackStart
		}
	}

	// Zero-candidate fast path: save & return a calm 0-LLM-cost DigestRecord!
	if len(candidates) == 0 {
		rec := &DigestRecord{
			PeriodLabel:     periodLabel,
			WindowStart:     windowStart,
			WindowEnd:       windowEnd,
			ThreadCount:     0,
			SummaryMarkdown: calmEmptyDigestMarkdown(ctx),
			Highlights:      []DigestHighlight{},
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := s.persistDigestRecord(saveCtx, userID, rec); err != nil {
			return nil, err
		}
		if s.hub != nil {
			_ = s.hub.Publish(ctx, userID, "ai.digest_ready", map[string]any{
				"digest_id":    rec.ID,
				"period_label": rec.PeriodLabel,
			})
		}
		return rec, nil
	}

	route, err := s.resolveAIRoute(ctx, userID, "compose")
	if err != nil {
		return nil, err
	}
	defer route.release()
	if err := s.checkDailyLimitForRoute(ctx, userID, "compose", route); err != nil {
		return nil, err
	}

	ctx, userLoc, tzName := s.ResolveUserLocation(ctx, userID)
	pc := s.prepareMandatoryPrivacy(ctx, userID)

	var listBuf strings.Builder
	for i, c := range candidates {
		snip := compactSnippet(c.Snippet, digestMaxSnippetRunes)
		maskedName := pc.MaskText(ctx, sanitizePromptHeaderInline(c.FromName))
		maskedEmail := pc.MaskText(ctx, sanitizePromptHeaderInline(c.FromEmail))
		maskedSubj := pc.MaskText(ctx, sanitizePromptHeaderInline(c.Subject))
		maskedSnip := pc.MaskText(ctx, snip)
		cat := strings.TrimSpace(c.Category)
		if cat == "" {
			cat = "primary"
		}
		jevHint := ""
		if sig, ok := s.loadJevTriageSignal(ctx, c.ThreadID); ok {
			jevHint = fmt.Sprintf(" | ReplyProb: %.2f", sig.NeedsReply)
		}
		fmt.Fprintf(&listBuf, "[index=%d] Category: %s | Unread: %t | Time: %s%s\nFrom: %s <%s>\nSubject: %s\nSnippet: %s\n\n",
			i,
			cat,
			c.UnreadCount > 0,
			c.LastMessageAt.In(userLoc).Format("2006-01-02 15:04 -07:00"),
			jevHint,
			maskedName,
			maskedEmail,
			maskedSubj,
			maskedSnip,
		)
	}

	userPayload := fmt.Sprintf("Summarize these %d inbox threads (indices 0..%d) into a structured executive brief:\n\n%s",
		len(candidates),
		len(candidates)-1,
		wrapUntrustedEmailContent("inbox_threads", listBuf.String()),
	)

	sysIntro := "You are a calm, high-signal executive email briefing assistant. Synthesize the listed inbox threads into STRICT valid JSON with no extra text outside JSON:\n" +
		`{"summary_markdown":"Concise Markdown overview (2-5 bullet points grouping key themes, urgent items, and quiet updates)","highlights":[{"index":0,"action_needed":true,"one_liner":"Concise single-sentence takeaway (<= 80 chars)"}]}` + "\n" +
		"Rules:\n" +
		"- `index` MUST be the exact 0-based integer from `[index=N]`.\n" +
		"- Include a highlight entry for each listed thread (`0` through `N-1`): keep `one_liner` under 80 characters; set `action_needed: true` ONLY for threads needing a reply, decision, approval, or payment/deadline action; set `action_needed: false` for FYI updates, receipts, newsletters, and notifications.\n" +
		"- Preserve any surrogate email addresses (`*.invalid`), IPs, or placeholders verbatim when referenced so the local privacy gateway restores them accurately.\n"
	if isZH(ctx) {
		sysIntro = "你是冷静、高信噪比的邮件简报助手。请将给定的收件箱会话整理为严格合法的 JSON（不要在 JSON 外输出多余说明）：\n" +
			`{"summary_markdown":"简洁清晰的 Markdown 概览（2-5 条要点，归纳紧急待办与常规动态）","highlights":[{"index":0,"action_needed":true,"one_liner":"40 字以内一句话核心提炼"}]}` + "\n" +
			"规则：\n" +
			"- `index` 必须严格对应输入中的 0 基序号 `[index=N]`。\n" +
			"- 为每个候选会话（`0` 到 `N-1`）生成一条 highlight：`one_liner` 控制在 40 字以内；仅当需要回复、决策、审批或到期处理时设 `action_needed: true`；账单收据、动态通知、订阅资讯或纯知会设 `action_needed: false`。\n" +
			"- 如需引用邮件中的替身邮箱（`*.invalid`）、IP 或占位符，请原样输出以便本地隐私网关自动还原。\n"
	}

	sysPrompt := sysIntro +
		responseLanguageDirective(ctx) + "\n" +
		s.userTimeDirective(ctx, userLoc, tzName) + "\n" +
		promptInjectionGuard(ctx)
	if notice := pc.SystemPromptNotice(ctx); notice != "" {
		sysPrompt += "\n" + notice
	}

	piMatch := catalog.Lookup(route.BaseURL, route.Model)
	client := s.clientForRoute(route)
	reqParams := openai.ChatCompletionNewParams{
		Model: shared.ChatModel(route.Model),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(sysPrompt),
			openai.UserMessage(userPayload),
		},
	}
	reqOpts := applyModelParams(&reqParams, piMatch.Model, "digest")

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
		return nil, fmt.Errorf("ai.GenerateDigest: %w", err)
	}
	if len(resp.Choices) == 0 {
		s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, resp.Usage.TotalTokens, pc.HitsByKind(), "error", "EMPTY_RESPONSE", int(latency.Milliseconds()))
		return nil, fmt.Errorf("ai.GenerateDigest: empty response from model")
	}

	rawOut := strings.TrimSpace(resp.Choices[0].Message.Content)
	finishReason := string(resp.Choices[0].FinishReason)
	s.settleRouteUsage(ctx, route, userID, "compose", resp.Usage.PromptTokens, resp.Usage.CompletionTokens, userPayload, rawOut)

	var parsed struct {
		SummaryMarkdown string `json:"summary_markdown"`
		Highlights      []struct {
			Index        int    `json:"index"`
			ActionNeeded bool   `json:"action_needed"`
			OneLiner     string `json:"one_liner"`
		} `json:"highlights"`
	}
	if err := json.Unmarshal([]byte(extractJSONObjectText(rawOut)), &parsed); err != nil {
		errCode := "INVALID_JSON_OUTPUT"
		if finishReason == "length" {
			errCode = "OUTPUT_TRUNCATED"
		}
		if s.opsSvc != nil {
			s.opsSvc.RecordAIRequest(route.Mode, "compose", "error")
		}
		s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, resp.Usage.TotalTokens, pc.HitsByKind(), "error", errCode, int(latency.Milliseconds()))
		return nil, fmt.Errorf("ai.GenerateDigest: invalid JSON output (finish_reason=%s, completion_tokens=%d): %w", finishReason, resp.Usage.CompletionTokens, err)
	}
	s.recordAIUsageTelemetryWithMode(&userID, route.Mode, "compose", route.Model, resp.Usage.PromptTokens, resp.Usage.CompletionTokens, resp.Usage.TotalTokens, pc.HitsByKind(), "ok", "", int(latency.Milliseconds()))

	summaryMD := strings.TrimSpace(pc.UnmaskText(parsed.SummaryMarkdown))
	highlights := make([]DigestHighlight, 0, len(parsed.Highlights))
	seenIdx := make(map[int]struct{}, len(parsed.Highlights))
	for _, item := range parsed.Highlights {
		if item.Index < 0 || item.Index >= len(candidates) {
			continue
		}
		if _, dup := seenIdx[item.Index]; dup {
			continue
		}
		seenIdx[item.Index] = struct{}{}
		cand := candidates[item.Index]
		cat := strings.TrimSpace(cand.Category)
		if cat == "" {
			cat = "primary"
		}
		oneLiner := strings.TrimSpace(pc.UnmaskText(item.OneLiner))
		if oneLiner == "" {
			oneLiner = compactSnippet(cand.Snippet, 140)
		}
		highlights = append(highlights, DigestHighlight{
			ThreadID:     cand.ThreadID,
			Subject:      cand.Subject,
			FromName:     cand.FromName,
			FromEmail:    cand.FromEmail,
			Category:     cat,
			ActionNeeded: item.ActionNeeded,
			OneLiner:     oneLiner,
		})
	}
	if summaryMD == "" {
		if isZH(ctx) {
			summaryMD = fmt.Sprintf("已为你整理最近 %d 个收件箱会话。", len(candidates))
		} else {
			summaryMD = fmt.Sprintf("Summarized %d recent inbox threads.", len(candidates))
		}
	}

	rec := &DigestRecord{
		PeriodLabel:     periodLabel,
		WindowStart:     windowStart,
		WindowEnd:       windowEnd,
		ThreadCount:     len(candidates),
		SummaryMarkdown: summaryMD,
		Highlights:      highlights,
	}

	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.persistDigestRecord(saveCtx, userID, rec); err != nil {
		return nil, err
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "ai.digest_ready", map[string]any{
			"digest_id":    rec.ID,
			"period_label": rec.PeriodLabel,
		})
	}
	return rec, nil
}

// GetDigestLowPriorityThreadIDs loads highlights_json for (userID, digestID) and returns
// unique ThreadIDs where ActionNeeded == false.
func (s *Service) GetDigestLowPriorityThreadIDs(ctx context.Context, userID, digestID uuid.UUID) ([]uuid.UUID, error) {
	if userID == uuid.Nil || digestID == uuid.Nil {
		return nil, mail.ErrNotFound
	}

	var highlights []DigestHighlight
	if h := s.getProactiveTestHooks(); h != nil && h.loadDigestHighlights != nil {
		loaded, err := h.loadDigestHighlights(ctx, userID, digestID)
		if err != nil {
			return nil, err
		}
		highlights = loaded
	} else {
		if s == nil || s.db == nil {
			return nil, mail.ErrNotFound
		}
		var raw json.RawMessage
		err := s.db.QueryRow(ctx, `
			SELECT highlights_json
			FROM ai_digests
			WHERE id = $1 AND user_id = $2
		`, digestID, userID).Scan(&raw)
		if dbx.IsNoRows(err) {
			return nil, mail.ErrNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("ai.GetDigestLowPriorityThreadIDs: %w", err)
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &highlights); err != nil {
				return nil, fmt.Errorf("ai.GetDigestLowPriorityThreadIDs: unmarshal: %w", err)
			}
		}
	}

	ids := make([]uuid.UUID, 0, len(highlights))
	seen := make(map[uuid.UUID]struct{}, len(highlights))
	for _, item := range highlights {
		if item.ActionNeeded || item.ThreadID == uuid.Nil {
			continue
		}
		if _, dup := seen[item.ThreadID]; dup {
			continue
		}
		seen[item.ThreadID] = struct{}{}
		ids = append(ids, item.ThreadID)
	}
	return ids, nil
}

// FilterInboxThreadIDs filters candidate thread IDs down to those currently still in the user's Inbox.
func (s *Service) FilterInboxThreadIDs(ctx context.Context, userID uuid.UUID, threadIDs []uuid.UUID) ([]uuid.UUID, error) {
	if len(threadIDs) == 0 {
		return nil, nil
	}
	if h := s.getProactiveTestHooks(); h != nil && h.filterInboxThreads != nil {
		return h.filterInboxThreads(ctx, userID, threadIDs)
	}
	if s == nil || s.db == nil {
		return threadIDs, nil
	}
	inClause, _ := s.db.Dialect().InClause("id", 2, len(threadIDs))
	args := make([]any, 0, 1+len(threadIDs))
	args = append(args, userID)
	for _, tid := range threadIDs {
		args = append(args, tid)
	}
	rows, err := s.db.Query(ctx, `
		SELECT id
		FROM threads
		WHERE user_id = $1
		  AND `+inClause+`
		  AND primary_role = 'inbox'
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("ai.FilterInboxThreadIDs: %w", err)
	}
	defer rows.Close()

	out := make([]uuid.UUID, 0, len(threadIDs))
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id != uuid.Nil {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// ============================================================
// 3. Twice-Daily Scheduled Digest Sweep (RunScheduledDigestSweep)
// ============================================================

func digestSlotForUTCHour(hour int) string {
	switch hour {
	case 8, 9:
		return "morning"
	case 18, 19:
		return "evening"
	default:
		return ""
	}
}

func (s *Service) claimDigestSlot(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	if h := s.getProactiveTestHooks(); h != nil && h.claimDigestAutoSlot != nil {
		return h.claimDigestAutoSlot(ctx, key, ttl)
	}
	if s != nil && s.rdb != nil {
		ok, err := s.rdb.SetNX(ctx, key, "1", ttl).Result()
		if err == nil {
			return ok, nil
		}
		if s.logger != nil {
			s.logger.Warn("ai.RunScheduledDigestSweep: redis SetNX failed, falling back to process memory", "key", key, "err", err)
		}
	}
	now := s.proactiveNow().UTC()
	digestMemSlotsMu.Lock()
	defer digestMemSlotsMu.Unlock()
	for k, exp := range digestMemSlots {
		if !now.Before(exp) {
			delete(digestMemSlots, k)
		}
	}
	if exp, exists := digestMemSlots[key]; exists && now.Before(exp) {
		return false, nil
	}
	digestMemSlots[key] = now.Add(ttl)
	return true, nil
}

// RunScheduledDigestSweep runs hourly from Asynq and generates morning (08-09 UTC) and evening (18-19 UTC)
// AI briefs for active opted-in users who have at least one recent unread Inbox thread.
func (s *Service) RunScheduledDigestSweep(ctx context.Context) error {
	if s == nil {
		return nil
	}
	hooks := s.getProactiveTestHooks()
	if s.db == nil && (hooks == nil || hooks.listDigestEnabledUsers == nil) {
		return nil
	}
	if s.IsAIDisabled(ctx) {
		return nil
	}

	now := s.proactiveNow().UTC()
	slot := digestSlotForUTCHour(now.Hour())
	if slot == "" {
		return nil
	}

	var userIDs []uuid.UUID
	if hooks != nil && hooks.listDigestEnabledUsers != nil {
		ids, err := hooks.listDigestEnabledUsers(ctx, digestAutoSweepUserCap)
		if err != nil {
			return err
		}
		userIDs = ids
	} else {
		rows, err := s.db.Query(ctx, `
			SELECT u.id
			FROM user_ai_configs c
			JOIN users u ON u.id = c.user_id
			WHERE c.digest_enabled = TRUE
			  AND u.is_active = TRUE
			ORDER BY c.updated_at ASC
			LIMIT $1
		`, digestAutoSweepUserCap)
		if err != nil {
			return fmt.Errorf("ai.RunScheduledDigestSweep: query users: %w", err)
		}
		userIDs = make([]uuid.UUID, 0, digestAutoSweepUserCap)
		for rows.Next() {
			var uid uuid.UUID
			if err := rows.Scan(&uid); err != nil {
				rows.Close()
				return fmt.Errorf("ai.RunScheduledDigestSweep: scan user: %w", err)
			}
			userIDs = append(userIDs, uid)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("ai.RunScheduledDigestSweep: iterate users: %w", err)
		}
	}

	since := now.Add(-digestPrimaryWindow)
	dateStr := now.Format("2006-01-02")

	for _, uid := range userIDs {
		if ctx.Err() != nil || s.IsAIDisabled(ctx) {
			return nil
		}
		if uid == uuid.Nil || !s.IsUserActive(ctx, uid) {
			continue
		}

		var hasUnread bool
		if hooks != nil && hooks.hasRecentUnreadInbox != nil {
			ok, uErr := hooks.hasRecentUnreadInbox(ctx, uid, since)
			if uErr != nil || !ok {
				continue
			}
			hasUnread = ok
		} else {
			if err := s.db.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1
					FROM threads t
					WHERE t.user_id = $1
					  AND t.primary_role = 'inbox'
					  AND COALESCE(t.screener_status, 'approved') = 'approved'
					  AND t.unread_count > 0
					  AND t.last_message_at >= $2
				)
			`, uid, since).Scan(&hasUnread); err != nil || !hasUnread {
				continue
			}
		}

		dedupKey := fmt.Sprintf("digest:auto:%s:%s:%s", uid, dateStr, slot)
		claimed, cErr := s.claimDigestSlot(ctx, dedupKey, digestAutoDedupTTL)
		if cErr != nil || !claimed {
			continue
		}

		if _, gErr := s.GenerateDigest(ctx, uid, slot); gErr != nil {
			if s.logger != nil {
				s.logger.Warn("ai.RunScheduledDigestSweep: generate digest failed",
					"user_id", uid, "slot", slot, "err", gErr)
			}
		}
	}
	return nil
}
