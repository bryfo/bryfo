package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"bryfo/internal/dbx"

	"github.com/google/uuid"
)

const (
	MaxBulkUnsubscribeSenders     = 20
	maxBulkUnsubscribeConcurrency = 3
	bulkUnsubscribePerReqTimeout  = 5 * time.Second
)

var (
	ErrInvalidBulkUnsubscribeCount = errors.New("sender_emails must contain between 1 and 20 valid sender addresses")
	ErrInvalidScreenerInput        = errors.New("invalid screener sender_match or decision")
)

// ============================================================
// Bulk Unsubscriber (Audit & RFC 8058 One-Click)
// ============================================================

type SubscriptionItem struct {
	SenderEmail         string    `json:"sender_email"`
	SenderName          string    `json:"sender_name"`
	TotalMessages       int       `json:"total_messages"`
	UnreadMessages      int       `json:"unread_messages"`
	ReadRatePct         int       `json:"read_rate_pct"`
	LatestSentAt        time.Time `json:"latest_sent_at"`
	LatestThreadID      uuid.UUID `json:"latest_thread_id"`
	SupportsOneClick    bool      `json:"supports_one_click"`
	UnsubscribeURL      string    `json:"unsubscribe_url"`
	AlreadyUnsubscribed bool      `json:"already_unsubscribed"`
}

type BulkUnsubscribeInput struct {
	SenderEmails    []string `json:"sender_emails"`
	ArchiveExisting bool     `json:"archive_existing"`
}

type BulkUnsubscribeFailure struct {
	SenderEmail string `json:"sender_email"`
	Error       string `json:"error"`
}

type BulkUnsubscribeManual struct {
	SenderEmail string `json:"sender_email"`
	Method      string `json:"method"` // "mailto" | "url"
	Target      string `json:"target"`
}

type BulkUnsubscribeResult struct {
	UnsubscribedCount int                      `json:"unsubscribed_count"`
	ArchivedThreads   int                      `json:"archived_threads"`
	Failed            []BulkUnsubscribeFailure `json:"failed"`
	ManualRequired    []BulkUnsubscribeManual  `json:"manual_required"`
}

type senderUnsubTarget struct {
	SenderEmail string
	RawURL      string
	OneClick    bool
	Found       bool
}

// ComputeReadRatePct returns the rounded read rate percentage [0..100].
func ComputeReadRatePct(total, unread int) int {
	if total <= 0 {
		return 0
	}
	read := total - unread
	if read <= 0 {
		return 0
	}
	if read >= total {
		return 100
	}
	pct := (read*100 + total/2) / total
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func normalizeBulkSenderEmails(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, ErrInvalidBulkUnsubscribeCount
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		e := strings.ToLower(strings.TrimSpace(item))
		if e == "" {
			continue
		}
		if len(e) > 255 || !strings.Contains(e, "@") || strings.ContainsAny(e, " \t\r\n<>\"'") {
			return nil, ErrInvalidBulkUnsubscribeCount
		}
		if _, dup := seen[e]; dup {
			continue
		}
		seen[e] = struct{}{}
		out = append(out, e)
	}
	if len(out) == 0 || len(out) > MaxBulkUnsubscribeSenders {
		return nil, ErrInvalidBulkUnsubscribeCount
	}
	return out, nil
}

// ClassifyUnsubscribeMechanism inspects a List-Unsubscribe URL and RFC 8058 post flag,
// returning whether one-click POST applies or whether manual mailto/url fallback is needed.
func ClassifyUnsubscribeMechanism(rawURL string, oneClickFlag bool) (supportsOneClick bool, fallbackMethod, fallbackTarget string, err error) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return false, "", "", fmt.Errorf("no List-Unsubscribe header found")
	}
	lower := strings.ToLower(u)
	if oneClickFlag && strings.HasPrefix(lower, "https://") {
		return true, "", u, nil
	}
	if strings.HasPrefix(lower, "mailto:") {
		return false, "mailto", u, nil
	}
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		if _, vErr := ValidatePublicHTTPURL(u, false); vErr != nil {
			return false, "", "", fmt.Errorf("blocked unsubscribe url: %w", vErr)
		}
		return false, "url", u, nil
	}
	return false, "", "", fmt.Errorf("unsupported unsubscribe url scheme")
}

func executeOneClickUnsubscribeRequest(ctx context.Context, client *http.Client, rawURL string) error {
	if _, err := ValidatePublicHTTPURL(rawURL, true); err != nil {
		return fmt.Errorf("blocked unsubscribe url: %w", err)
	}
	if client == nil {
		client = NewSSRFSafeHTTPClient(bulkUnsubscribePerReqTimeout, true)
	}
	reqCtx, cancel := context.WithTimeout(ctx, bulkUnsubscribePerReqTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, rawURL, strings.NewReader("List-Unsubscribe=One-Click"))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "BryfoMail/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("one-click unsubscribe request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.Request != nil && resp.Request.URL != nil && !strings.EqualFold(resp.Request.URL.Scheme, "https") {
		return fmt.Errorf("redirected to insecure non-https url")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("unsubscribe endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func executeBulkUnsubscribeTargets(
	ctx context.Context,
	client *http.Client,
	targets []senderUnsubTarget,
) (succeededEmails []string, failed []BulkUnsubscribeFailure, manual []BulkUnsubscribeManual) {
	type itemOutcome struct {
		unsubscribed bool
		failed       *BulkUnsubscribeFailure
		manual       *BulkUnsubscribeManual
	}
	outcomes := make([]itemOutcome, len(targets))
	sem := make(chan struct{}, maxBulkUnsubscribeConcurrency)
	var wg sync.WaitGroup

	for idx, tgt := range targets {
		if !tgt.Found || strings.TrimSpace(tgt.RawURL) == "" {
			outcomes[idx].failed = &BulkUnsubscribeFailure{
				SenderEmail: tgt.SenderEmail,
				Error:       "no List-Unsubscribe header found for sender",
			}
			continue
		}
		oneClick, method, fallbackTarget, cErr := ClassifyUnsubscribeMechanism(tgt.RawURL, tgt.OneClick)
		if cErr != nil {
			outcomes[idx].failed = &BulkUnsubscribeFailure{
				SenderEmail: tgt.SenderEmail,
				Error:       cErr.Error(),
			}
			continue
		}
		if !oneClick {
			outcomes[idx].manual = &BulkUnsubscribeManual{
				SenderEmail: tgt.SenderEmail,
				Method:      method,
				Target:      fallbackTarget,
			}
			continue
		}

		wg.Add(1)
		go func(i int, target senderUnsubTarget) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				outcomes[i].failed = &BulkUnsubscribeFailure{
					SenderEmail: target.SenderEmail,
					Error:       ctx.Err().Error(),
				}
				return
			}

			if err := executeOneClickUnsubscribeRequest(ctx, client, target.RawURL); err != nil {
				outcomes[i].failed = &BulkUnsubscribeFailure{
					SenderEmail: target.SenderEmail,
					Error:       err.Error(),
				}
				return
			}
			outcomes[i].unsubscribed = true
		}(idx, tgt)
	}

	wg.Wait()

	succeededEmails = make([]string, 0, len(targets))
	failed = make([]BulkUnsubscribeFailure, 0)
	manual = make([]BulkUnsubscribeManual, 0)
	for i, o := range outcomes {
		if o.unsubscribed {
			succeededEmails = append(succeededEmails, targets[i].SenderEmail)
		}
		if o.failed != nil {
			failed = append(failed, *o.failed)
		}
		if o.manual != nil {
			manual = append(manual, *o.manual)
		}
	}
	return succeededEmails, failed, manual
}

// ListSubscriptions aggregates mailing-list and marketing senders with List-Unsubscribe headers
// for userID, returning message counts, read rate percentage, one-click capability, and unsubscribe state.
func (s *Service) ListSubscriptions(ctx context.Context, userID uuid.UUID) ([]SubscriptionItem, error) {
	if s.db == nil {
		return []SubscriptionItem{}, nil
	}
	rows, err := s.db.Query(ctx, `
		WITH latest_per_sender AS (
			SELECT
				LOWER(TRIM(m.from_email)) AS sender_email,
				m.from_name,
				m.thread_id,
				m.list_unsubscribe_url,
				m.list_unsubscribe_post,
				ROW_NUMBER() OVER (PARTITION BY LOWER(TRIM(m.from_email)) ORDER BY m.sent_at DESC, m.id DESC) AS rn
			FROM messages m
			JOIN folders f ON f.id = m.folder_id
			JOIN threads t ON t.id = m.thread_id
			WHERE m.user_id = $1
			  AND m.is_draft = FALSE
			  AND TRIM(m.from_email) <> ''
			  AND m.list_unsubscribe_url IS NOT NULL
			  AND m.list_unsubscribe_url <> ''
			  AND f.role NOT IN ('trash', 'spam', 'drafts', 'sent')
			  AND t.primary_role NOT IN ('trash', 'spam')
		),
		counts_per_sender AS (
			SELECT
				LOWER(TRIM(m.from_email)) AS sender_email,
				COUNT(*) AS total_messages,
				COALESCE(SUM(CASE WHEN NOT m.is_read THEN 1 ELSE 0 END), 0) AS unread_messages,
				MAX(m.sent_at) AS latest_sent_at
			FROM messages m
			JOIN folders f ON f.id = m.folder_id
			JOIN threads t ON t.id = m.thread_id
			WHERE m.user_id = $1
			  AND m.is_draft = FALSE
			  AND TRIM(m.from_email) <> ''
			  AND m.list_unsubscribe_url IS NOT NULL
			  AND m.list_unsubscribe_url <> ''
			  AND f.role NOT IN ('trash', 'spam', 'drafts', 'sent')
			  AND t.primary_role NOT IN ('trash', 'spam')
			GROUP BY LOWER(TRIM(m.from_email))
		)
		SELECT
			c.sender_email,
			COALESCE(l.from_name, ''),
			c.total_messages,
			c.unread_messages,
			c.latest_sent_at,
			l.thread_id,
			COALESCE(l.list_unsubscribe_url, ''),
			COALESCE(l.list_unsubscribe_post, FALSE),
			(us.sender_email IS NOT NULL) AS already_unsubscribed
		FROM counts_per_sender c
		JOIN latest_per_sender l ON l.sender_email = c.sender_email AND l.rn = 1
		LEFT JOIN unsubscribed_senders us
			ON us.user_id = $1 AND us.sender_email = c.sender_email
		ORDER BY CASE WHEN us.sender_email IS NOT NULL THEN 1 ELSE 0 END ASC, c.total_messages DESC, c.latest_sent_at DESC
		LIMIT 200
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ListSubscriptions: %w", err)
	}
	defer rows.Close()

	out := make([]SubscriptionItem, 0)
	for rows.Next() {
		var item SubscriptionItem
		var rawPost bool
		if err := rows.Scan(
			&item.SenderEmail,
			&item.SenderName,
			&item.TotalMessages,
			&item.UnreadMessages,
			&item.LatestSentAt,
			&item.LatestThreadID,
			&item.UnsubscribeURL,
			&rawPost,
			&item.AlreadyUnsubscribed,
		); err != nil {
			return nil, fmt.Errorf("mail.ListSubscriptions: scan: %w", err)
		}
		item.ReadRatePct = ComputeReadRatePct(item.TotalMessages, item.UnreadMessages)
		item.SupportsOneClick = rawPost && strings.HasPrefix(strings.ToLower(strings.TrimSpace(item.UnsubscribeURL)), "https://")
		out = append(out, item)
	}
	return out, rows.Err()
}

// BulkUnsubscribe executes bounded RFC 8058 One-Click unsubscribes via netguard, records
// unsubscribed senders, surfaces manual mailto/url fallbacks, and optionally archives inbox threads.
func (s *Service) BulkUnsubscribe(ctx context.Context, userID uuid.UUID, in BulkUnsubscribeInput) (*BulkUnsubscribeResult, error) {
	cleanedEmails, err := normalizeBulkSenderEmails(in.SenderEmails)
	if err != nil {
		return nil, err
	}
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return nil, err
	}
	if s.db == nil {
		return nil, fmt.Errorf("mail.BulkUnsubscribe: database unavailable")
	}

	inSenderClause, senderArgs, _ := inStringClause(s.db.Dialect(), "LOWER(TRIM(from_email))", 2, cleanedEmails)
	qArgs := append([]any{userID}, senderArgs...)
	rows, err := s.db.Query(ctx, `
		WITH ranked AS (
			SELECT
				LOWER(TRIM(from_email)) AS sender_email,
				COALESCE(list_unsubscribe_url, '') AS unsub_url,
				COALESCE(list_unsubscribe_post, FALSE) AS unsub_post,
				ROW_NUMBER() OVER (PARTITION BY LOWER(TRIM(from_email)) ORDER BY sent_at DESC, id DESC) AS rn
			FROM messages
			WHERE user_id = $1
			  AND is_draft = FALSE
			  AND `+inSenderClause+`
			  AND COALESCE(list_unsubscribe_url, '') <> ''
		)
		SELECT sender_email, unsub_url, unsub_post
		FROM ranked
		WHERE rn = 1
	`, qArgs...)
	if err != nil {
		return nil, fmt.Errorf("mail.BulkUnsubscribe: query senders: %w", err)
	}
	bySender := make(map[string]senderUnsubTarget, len(cleanedEmails))
	for rows.Next() {
		var se, u string
		var post bool
		if scanErr := rows.Scan(&se, &u, &post); scanErr == nil {
			bySender[se] = senderUnsubTarget{
				SenderEmail: se,
				RawURL:      u,
				OneClick:    post,
				Found:       true,
			}
		}
	}
	rows.Close()

	targets := make([]senderUnsubTarget, 0, len(cleanedEmails))
	for _, se := range cleanedEmails {
		if t, ok := bySender[se]; ok {
			targets = append(targets, t)
		} else {
			targets = append(targets, senderUnsubTarget{SenderEmail: se, Found: false})
		}
	}

	succeeded, failed, manual := executeBulkUnsubscribeTargets(ctx, s.proxyHTTPClient, targets)
	now := dbx.NowUTC()
	for _, se := range succeeded {
		_, _ = s.db.Exec(ctx, `
			INSERT INTO unsubscribed_senders (user_id, sender_email, method, unsubscribed_at)
			VALUES ($1, $2, 'one_click_post', $3)
			ON CONFLICT (user_id, sender_email) DO UPDATE
				SET method = EXCLUDED.method,
				    unsubscribed_at = $3
		`, userID, se, now)
	}

	archivedThreads := 0
	if in.ArchiveExisting {
		mInClause, mSenderArgs, _ := inStringClause(s.db.Dialect(), "LOWER(TRIM(m.from_email))", 2, cleanedEmails)
		tArgs := append([]any{userID}, mSenderArgs...)
		tRows, tErr := s.db.Query(ctx, `
			SELECT DISTINCT t.id
			FROM threads t
			JOIN messages m ON m.thread_id = t.id
			WHERE t.user_id = $1
			  AND t.primary_role = 'inbox'
			  AND m.user_id = $1
			  AND m.is_draft = FALSE
			  AND `+mInClause+`
		`, tArgs...)
		if tErr == nil {
			threadIDs := make([]uuid.UUID, 0)
			for tRows.Next() {
				var tid uuid.UUID
				if tRows.Scan(&tid) == nil && tid != uuid.Nil {
					threadIDs = append(threadIDs, tid)
				}
			}
			tRows.Close()
			if len(threadIDs) > 0 {
				if bErr := s.BatchUpdateThreads(ctx, userID, threadIDs, "archive"); bErr == nil {
					archivedThreads = len(threadIDs)
				}
			}
		}
	}

	return &BulkUnsubscribeResult{
		UnsubscribedCount: len(succeeded),
		ArchivedThreads:   archivedThreads,
		Failed:            failed,
		ManualRequired:    manual,
	}, nil
}

// ============================================================
// The Screener Gatekeeper (First-Time Sender Screening)
// ============================================================

type ScreenerPendingItem struct {
	SenderEmail    string    `json:"sender_email"`
	SenderName     string    `json:"sender_name"`
	ThreadCount    int       `json:"thread_count"`
	LatestSubject  string    `json:"latest_subject"`
	LatestSnippet  string    `json:"latest_snippet"`
	LatestAt       time.Time `json:"latest_at"`
	LatestThreadID uuid.UUID `json:"latest_thread_id"`
}

type ScreenerRuleItem struct {
	ID          uuid.UUID `json:"id"`
	SenderMatch string    `json:"sender_match"`
	Decision    string    `json:"decision"` // "allow" | "block"
	DisplayName string    `json:"display_name"`
	SampleSubj  string    `json:"sample_subj"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ScreenerOverview struct {
	Enabled bool                  `json:"enabled"`
	Pending []ScreenerPendingItem `json:"pending"`
	Rules   []ScreenerRuleItem    `json:"rules"`
}

// NormalizeScreenerMatch validates and normalizes an exact email ("alice@example.com")
// or domain suffix ("@example.com", also accepting "*@example.com").
func NormalizeScreenerMatch(raw string) (normalized string, isDomain bool, err error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(s, "*@") {
		s = s[1:]
	}
	if s == "" || len(s) > 255 || strings.ContainsAny(s, " \t\r\n<>\"'/\\\x00") {
		return "", false, ErrInvalidScreenerInput
	}
	if strings.HasPrefix(s, "@") {
		dom := s[1:]
		if len(dom) < 3 || strings.Contains(dom, "@") || !strings.Contains(dom, ".") ||
			strings.HasPrefix(dom, ".") || strings.HasSuffix(dom, ".") {
			return "", false, ErrInvalidScreenerInput
		}
		return s, true, nil
	}
	local, dom, ok := strings.Cut(s, "@")
	if !ok || local == "" || len(dom) < 3 || strings.Contains(dom, "@") ||
		!strings.Contains(dom, ".") || strings.HasPrefix(dom, ".") || strings.HasSuffix(dom, ".") {
		return "", false, ErrInvalidScreenerInput
	}
	return s, false, nil
}

func resolveScreenerDecision(
	screenerEnabled bool,
	folderRole string,
	isDraft bool,
	isOwnSender bool,
	senderEmail string,
	ruleDecision string,
	isKnownSender bool,
	threadAlreadyApproved bool,
) string {
	if isDraft || folderRole != "inbox" || isOwnSender || strings.TrimSpace(senderEmail) == "" || !screenerEnabled {
		return "approved"
	}
	switch ruleDecision {
	case "allow":
		return "approved"
	case "block":
		return "blocked"
	}
	if isKnownSender || threadAlreadyApproved {
		return "approved"
	}
	return "pending"
}

func (s *Service) GetScreenerOverview(ctx context.Context, userID uuid.UUID) (*ScreenerOverview, error) {
	out := &ScreenerOverview{
		Pending: []ScreenerPendingItem{},
		Rules:   []ScreenerRuleItem{},
	}
	if s.db == nil {
		return out, nil
	}
	err := s.db.QueryRow(ctx, `SELECT COALESCE(screener_enabled, FALSE) FROM users WHERE id = $1`, userID).Scan(&out.Enabled)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.GetScreenerOverview: load user: %w", err)
	}

	pRows, err := s.db.Query(ctx, `
		WITH latest_msg AS (
			SELECT
				m.thread_id,
				m.from_email,
				m.from_name,
				ROW_NUMBER() OVER (PARTITION BY m.thread_id ORDER BY m.sent_at DESC, m.id DESC) AS rn
			FROM messages m
			WHERE m.user_id = $1 AND m.is_draft = FALSE
		),
		pending_threads AS (
			SELECT
				t.id AS thread_id,
				COALESCE(NULLIF(LOWER(TRIM(lm.from_email)), ''), LOWER(TRIM(t.primary_sender))) AS sender_email,
				COALESCE(lm.from_name, '') AS sender_name,
				t.subject,
				t.snippet,
				t.last_message_at
			FROM threads t
			LEFT JOIN latest_msg lm ON lm.thread_id = t.id AND lm.rn = 1
			WHERE t.user_id = $1
			  AND t.screener_status = 'pending'
			  AND t.primary_role NOT IN ('trash', 'spam')
		),
		latest_per_sender AS (
			SELECT
				sender_email,
				sender_name,
				subject,
				snippet,
				last_message_at,
				thread_id,
				ROW_NUMBER() OVER (PARTITION BY sender_email ORDER BY last_message_at DESC, thread_id DESC) AS rn
			FROM pending_threads
			WHERE sender_email <> ''
		),
		counts_per_sender AS (
			SELECT sender_email, COUNT(*) AS thread_count, MAX(last_message_at) AS latest_at
			FROM pending_threads
			WHERE sender_email <> ''
			GROUP BY sender_email
		)
		SELECT
			c.sender_email,
			l.sender_name,
			c.thread_count,
			l.subject,
			l.snippet,
			c.latest_at,
			l.thread_id
		FROM counts_per_sender c
		JOIN latest_per_sender l ON l.sender_email = c.sender_email AND l.rn = 1
		ORDER BY c.latest_at DESC
		LIMIT 200
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.GetScreenerOverview: list pending: %w", err)
	}
	defer pRows.Close()

	for pRows.Next() {
		var p ScreenerPendingItem
		if err := pRows.Scan(
			&p.SenderEmail,
			&p.SenderName,
			&p.ThreadCount,
			&p.LatestSubject,
			&p.LatestSnippet,
			&p.LatestAt,
			&p.LatestThreadID,
		); err != nil {
			return nil, fmt.Errorf("mail.GetScreenerOverview: scan pending: %w", err)
		}
		out.Pending = append(out.Pending, p)
	}
	if err := pRows.Err(); err != nil {
		return nil, err
	}

	rRows, err := s.db.Query(ctx, `
		SELECT id, sender_match, decision, display_name, sample_subj, updated_at
		FROM screener_senders
		WHERE user_id = $1
		ORDER BY updated_at DESC, created_at DESC
		LIMIT 500
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.GetScreenerOverview: list rules: %w", err)
	}
	defer rRows.Close()

	for rRows.Next() {
		var r ScreenerRuleItem
		if err := rRows.Scan(&r.ID, &r.SenderMatch, &r.Decision, &r.DisplayName, &r.SampleSubj, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("mail.GetScreenerOverview: scan rule: %w", err)
		}
		out.Rules = append(out.Rules, r)
	}
	return out, rRows.Err()
}

func (s *Service) SetScreenerEnabled(ctx context.Context, userID uuid.UUID, enabled bool) (bool, error) {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return false, err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return false, err
	}
	if s.db == nil {
		return false, fmt.Errorf("mail.SetScreenerEnabled: database unavailable")
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE users
		SET screener_enabled = $1, updated_at = $2
		WHERE id = $3
	`, enabled, dbx.NowUTC(), userID)
	if err != nil {
		return false, fmt.Errorf("mail.SetScreenerEnabled: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, ErrNotFound
	}
	return enabled, nil
}

func (s *Service) DecideScreenerSender(ctx context.Context, userID uuid.UUID, rawMatch, rawDecision string) (int, error) {
	senderMatch, isDomain, err := NormalizeScreenerMatch(rawMatch)
	if err != nil {
		return 0, err
	}
	decision := strings.ToLower(strings.TrimSpace(rawDecision))
	if decision != "allow" && decision != "block" {
		return 0, ErrInvalidScreenerInput
	}
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return 0, err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return 0, err
	}
	if s.db == nil {
		return 0, fmt.Errorf("mail.DecideScreenerSender: database unavailable")
	}

	matchArg := senderMatch
	matchCond := func(col string, argIdx int) string {
		if isDomain {
			return fmt.Sprintf(`LOWER(TRIM(%s)) LIKE $%d ESCAPE '\'`, col, argIdx)
		}
		return fmt.Sprintf(`LOWER(TRIM(%s)) = $%d`, col, argIdx)
	}
	if isDomain {
		matchArg = "%" + escapeLikeValue(senderMatch)
	}

	var displayName, sampleSubj string
	_ = s.db.QueryRow(ctx, `
		SELECT COALESCE(from_name, ''), COALESCE(subject, '')
		FROM messages
		WHERE user_id = $1
		  AND is_draft = FALSE
		  AND `+matchCond("from_email", 2)+`
		ORDER BY sent_at DESC
		LIMIT 1
	`, userID, matchArg).Scan(&displayName, &sampleSubj)

	now := dbx.NowUTC()
	_, err = s.db.Exec(ctx, `
		INSERT INTO screener_senders (id, user_id, sender_match, decision, display_name, sample_subj, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT (user_id, sender_match) DO UPDATE SET
			decision = EXCLUDED.decision,
			display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE screener_senders.display_name END,
			sample_subj = CASE WHEN EXCLUDED.sample_subj <> '' THEN EXCLUDED.sample_subj ELSE screener_senders.sample_subj END,
			updated_at = $7
	`, uuid.New(), userID, senderMatch, decision, sanitizeUTF8(strings.TrimSpace(displayName)), sanitizeUTF8(strings.TrimSpace(sampleSubj)), now)
	if err != nil {
		return 0, fmt.Errorf("mail.DecideScreenerSender: upsert rule: %w", err)
	}

	if decision == "allow" {
		rows, err := s.db.Query(ctx, `
			UPDATE threads
			SET screener_status = 'approved',
			    updated_at = $3
			WHERE user_id = $1
			  AND screener_status = 'pending'
			  AND primary_role NOT IN ('trash', 'spam')
			  AND (
			      `+matchCond("primary_sender", 2)+`
			      OR EXISTS (
			          SELECT 1 FROM messages m
			          WHERE m.thread_id = threads.id AND m.user_id = $1 AND m.is_draft = FALSE
			            AND `+matchCond("m.from_email", 2)+`
			      )
			  )
			RETURNING id
		`, userID, matchArg, now)
		if err != nil {
			return 0, fmt.Errorf("mail.DecideScreenerSender(allow): %w", err)
		}
		threadIDs := make([]uuid.UUID, 0)
		for rows.Next() {
			var tid uuid.UUID
			if rows.Scan(&tid) == nil && tid != uuid.Nil {
				threadIDs = append(threadIDs, tid)
			}
		}
		rows.Close()

		if len(threadIDs) > 0 && s.hub != nil {
			_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
				"thread_ids": threadIDs,
				"action":     "screener_allow",
			})
		}
		return len(threadIDs), nil
	}

	// decision == "block": find matching pending/inbox threads, mark read, move to archive (+ IMAP writeback), and mark screener_status = 'blocked'.
	tRows, err := s.db.Query(ctx, `
		SELECT t.id
		FROM threads t
		WHERE t.user_id = $1
		  AND t.primary_role NOT IN ('trash', 'spam')
		  AND (t.screener_status = 'pending' OR t.primary_role = 'inbox')
		  AND (
		      `+matchCond("t.primary_sender", 2)+`
		      OR EXISTS (
		          SELECT 1 FROM messages m
		          WHERE m.thread_id = t.id AND m.user_id = $1 AND m.is_draft = FALSE
		            AND `+matchCond("m.from_email", 2)+`
		      )
		  )
	`, userID, matchArg)
	if err != nil {
		return 0, fmt.Errorf("mail.DecideScreenerSender(block lookup): %w", err)
	}
	threadIDs := make([]uuid.UUID, 0)
	for tRows.Next() {
		var tid uuid.UUID
		if tRows.Scan(&tid) == nil && tid != uuid.Nil {
			threadIDs = append(threadIDs, tid)
		}
	}
	tRows.Close()
	if len(threadIDs) == 0 {
		return 0, nil
	}

	imapTargets := s.snapshotThreadIMAPTargets(ctx, userID, threadIDs)

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("mail.DecideScreenerSender(block tx): %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	d := tx.Dialect()
	mThreadClause, tArgs, _ := inUUIDClause(d, "thread_id", 2, threadIDs)
	if _, err := tx.Exec(ctx, `UPDATE messages SET is_read = TRUE WHERE user_id = $1 AND `+mThreadClause, append([]any{userID}, tArgs...)...); err != nil {
		return 0, err
	}

	tIDClause, tIDArgs, _ := inUUIDClause(d, "id", 2, threadIDs)
	accRows, err := tx.Query(ctx, `SELECT DISTINCT account_id FROM threads WHERE user_id = $1 AND `+tIDClause, append([]any{userID}, tIDArgs...)...)
	if err != nil {
		return 0, err
	}
	accIDs := make([]uuid.UUID, 0, 4)
	for accRows.Next() {
		var aid uuid.UUID
		if accRows.Scan(&aid) == nil {
			accIDs = append(accIDs, aid)
		}
	}
	accRows.Close()

	for _, aid := range accIDs {
		destFolderID := s.resolveTargetFolderIDTx(ctx, tx, userID, aid, "archive")
		if destFolderID != uuid.Nil {
			mtClause, mtArgs, nextIdx := inUUIDClause(d, "thread_id", 3, threadIDs)
			uArgs := make([]any, 0, 3+len(mtArgs))
			uArgs = append(uArgs, destFolderID, userID)
			uArgs = append(uArgs, mtArgs...)
			uArgs = append(uArgs, aid)
			if _, err := tx.Exec(ctx, fmt.Sprintf(`
				UPDATE messages
				SET folder_id = $1, imap_uid = NULL
				WHERE user_id = $2 AND %s AND account_id = $%d AND is_draft = FALSE AND folder_id <> $1
			`, mtClause, nextIdx), uArgs...); err != nil {
				return 0, err
			}
		}
	}

	for _, tid := range threadIDs {
		if err := recomputeThreadTx(ctx, tx, tid); err != nil {
			return 0, err
		}
	}
	blkIDClause, blkIDArgs, nextIdx := inUUIDClause(d, "id", 2, threadIDs)
	blkArgs := make([]any, 0, 2+len(blkIDArgs))
	blkArgs = append(blkArgs, userID)
	blkArgs = append(blkArgs, blkIDArgs...)
	blkArgs = append(blkArgs, dbx.NowUTC())
	if _, err := tx.Exec(ctx, fmt.Sprintf(`
		UPDATE threads
		SET screener_status = 'blocked',
		    primary_role = 'archive',
		    unread_count = 0,
		    updated_at = $%d
		WHERE user_id = $1 AND %s
	`, nextIdx, blkIDClause), blkArgs...); err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}

	if len(imapTargets) > 0 {
		s.dispatchIMAPWriteback(ctx, userID, "mark_read", imapTargets, "")
		s.dispatchIMAPWriteback(ctx, userID, "archive", imapTargets, "")
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_ids": threadIDs,
			"action":     "screener_block",
		})
	}
	return len(threadIDs), nil
}

func (s *Service) DeleteScreenerSender(ctx context.Context, userID, ruleID uuid.UUID) error {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	if s.db == nil {
		return fmt.Errorf("mail.DeleteScreenerSender: database unavailable")
	}
	tag, err := s.db.Exec(ctx, `DELETE FROM screener_senders WHERE id = $1 AND user_id = $2`, ruleID, userID)
	if err != nil {
		return fmt.Errorf("mail.DeleteScreenerSender: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func loadUserOwnAddressesTx(ctx context.Context, tx dbx.Tx, userID uuid.UUID) map[string]struct{} {
	own := make(map[string]struct{})
	rows, err := tx.Query(ctx, `SELECT email, send_as_aliases FROM mail_accounts WHERE user_id = $1`, userID)
	if err != nil {
		return own
	}
	defer rows.Close()
	for rows.Next() {
		var em string
		var aliasesRaw []byte
		if rows.Scan(&em, &aliasesRaw) == nil {
			if clean := strings.ToLower(strings.TrimSpace(em)); clean != "" {
				own[clean] = struct{}{}
			}
			for _, a := range decodeStringSliceJSON(aliasesRaw) {
				if clean := strings.ToLower(strings.TrimSpace(a)); clean != "" {
					own[clean] = struct{}{}
				}
			}
		}
	}
	return own
}

// isOwnSenderAddressTx reports whether rawFromEmail belongs to acc or any mail account / send_as_alias of acc.UserID.
func isOwnSenderAddressTx(ctx context.Context, tx dbx.Tx, acc *Account, rawFromEmail string) bool {
	sender := strings.ToLower(strings.TrimSpace(rawFromEmail))
	if sender == "" || acc == nil {
		return false
	}
	if strings.EqualFold(sender, strings.TrimSpace(acc.Email)) {
		return true
	}
	for _, alias := range acc.SendAsAliases {
		if strings.EqualFold(sender, strings.TrimSpace(alias)) {
			return true
		}
	}
	own := loadUserOwnAddressesTx(ctx, tx, acc.UserID)
	_, matched := own[sender]
	return matched
}

func jsonAddressesContainEmail(raw []byte, target string) bool {
	if len(raw) == 0 {
		return false
	}
	var addrs []Address
	if json.Unmarshal(raw, &addrs) != nil {
		return false
	}
	for _, a := range addrs {
		if strings.ToLower(strings.TrimSpace(a.Email)) == target {
			return true
		}
	}
	return false
}

// evaluateScreenerOnIngestTx computes the Screener verdict ('approved', 'pending', or 'blocked')
// inside the message ingest transaction.
func (s *Service) evaluateScreenerOnIngestTx(
	ctx context.Context,
	tx dbx.Tx,
	acc *Account,
	currentMsgID uuid.UUID,
	folderRole string,
	isDraft bool,
	isOwnSender bool,
	rawSenderEmail string,
	threadAlreadyApproved bool,
) string {
	senderEmail := strings.ToLower(strings.TrimSpace(rawSenderEmail))
	if isDraft || folderRole != "inbox" || isOwnSender || senderEmail == "" {
		return "approved"
	}

	var screenerEnabled bool
	if err := tx.QueryRow(ctx, `SELECT COALESCE(screener_enabled, FALSE) FROM users WHERE id = $1`, acc.UserID).Scan(&screenerEnabled); err != nil || !screenerEnabled {
		return "approved"
	}

	atDomain := ""
	bareDomain := ""
	starDomain := ""
	if atIdx := strings.LastIndexByte(senderEmail, '@'); atIdx >= 0 && atIdx+1 < len(senderEmail) {
		bareDomain = senderEmail[atIdx+1:]
		atDomain = "@" + bareDomain
		starDomain = "*@" + bareDomain
	}

	var ruleDecision string
	_ = tx.QueryRow(ctx, `
		SELECT decision
		FROM screener_senders
		WHERE user_id = $1
		  AND (sender_match = $2 OR ($3 <> '' AND sender_match = $3))
		ORDER BY CASE WHEN sender_match = $2 THEN 0 ELSE 1 END ASC
		LIMIT 1
	`, acc.UserID, senderEmail, atDomain).Scan(&ruleDecision)

	if ruleDecision == "allow" || ruleDecision == "block" {
		return resolveScreenerDecision(screenerEnabled, folderRole, isDraft, isOwnSender, senderEmail, ruleDecision, false, threadAlreadyApproved)
	}

	var isTrusted bool
	_ = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM trusted_senders
			WHERE user_id = $1
			  AND LOWER(TRIM(sender_pattern)) IN ($2, $3, $4, $5)
		)
	`, acc.UserID, senderEmail, atDomain, starDomain, bareDomain).Scan(&isTrusted)

	isKnown := isTrusted
	if !isKnown {
		ownAddrs := loadUserOwnAddressesTx(ctx, tx, acc.UserID)
		needle := "%" + escapeLikeValue(senderEmail) + "%"
		d := tx.Dialect()
		mRows, mErr := tx.Query(ctx, fmt.Sprintf(`
			SELECT fs.role, ms.from_email, ms.to_json, ms.cc_json, ms.bcc_json
			FROM messages ms
			JOIN folders fs ON fs.id = ms.folder_id
			WHERE ms.user_id = $1
			  AND ms.is_draft = FALSE
			  AND ms.id <> $2
			  AND (%s OR %s OR %s)
		`, d.ILike("CAST(ms.to_json AS TEXT)", 3), d.ILike("CAST(ms.cc_json AS TEXT)", 3), d.ILike("CAST(ms.bcc_json AS TEXT)", 3)),
			acc.UserID, currentMsgID, needle)
		if mErr == nil {
			for mRows.Next() {
				var role, fromEm string
				var toRaw, ccRaw, bccRaw []byte
				if mRows.Scan(&role, &fromEm, &toRaw, &ccRaw, &bccRaw) != nil {
					continue
				}
				fromNorm := strings.ToLower(strings.TrimSpace(fromEm))
				if role != "sent" {
					if _, isOwn := ownAddrs[fromNorm]; !isOwn {
						continue
					}
				}
				if jsonAddressesContainEmail(toRaw, senderEmail) ||
					jsonAddressesContainEmail(ccRaw, senderEmail) ||
					jsonAddressesContainEmail(bccRaw, senderEmail) {
					isKnown = true
					break
				}
			}
			mRows.Close()
		}
	}

	return resolveScreenerDecision(screenerEnabled, folderRole, isDraft, isOwnSender, senderEmail, "", isKnown, threadAlreadyApproved)
}
