package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bryfo/internal/crypto"
	"bryfo/internal/dbx"
	"bryfo/internal/i18n"
	"bryfo/internal/netguard"

	"github.com/google/uuid"
)

const (
	maxProxyImageBytes = 5 << 20 // 5 MiB
	maxUndoSendSeconds = 60
)

var (
	ErrImageTooLarge     = errors.New("remote image exceeds 5MB limit")
	ErrUnsupportedMedia  = errors.New("remote resource is not an image")
	ErrAlreadySentOrGone = errors.New("message already sent or undo window expired")
)

type UndoEnqueuer interface {
	EnqueueUndoSend(ctx context.Context, userID, messageID uuid.UUID, undoToken string, delay time.Duration) error
	CancelUndoSendTask(ctx context.Context, undoToken string) error
}

func (s *Service) SetUndoEnqueuer(enq UndoEnqueuer) {
	s.undoEnqueuer = enq
}

// ============================================================
// 1.7 Trusted Senders & Privacy Image Proxy
// ============================================================

type TrustedSender struct {
	ID            uuid.UUID `json:"id"`
	SenderPattern string    `json:"sender_pattern"`
	CreatedAt     time.Time `json:"created_at"`
}

func normalizeSenderPattern(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" || len(p) > 255 {
		return "", fmt.Errorf("sender_pattern must be 1..255 characters")
	}
	if strings.ContainsAny(p, " \t\r\n<>\"'") {
		return "", fmt.Errorf("sender_pattern contains invalid characters")
	}
	return p, nil
}

func (s *Service) ListTrustedSenders(ctx context.Context, userID uuid.UUID) ([]TrustedSender, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, sender_pattern, created_at
		FROM trusted_senders
		WHERE user_id = $1
		ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ListTrustedSenders: %w", err)
	}
	defer rows.Close()

	out := make([]TrustedSender, 0)
	for rows.Next() {
		var ts TrustedSender
		if err := rows.Scan(&ts.ID, &ts.SenderPattern, &ts.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ts)
	}
	return out, rows.Err()
}

func (s *Service) AddTrustedSender(ctx context.Context, userID uuid.UUID, rawPattern string) (*TrustedSender, error) {
	pattern, err := normalizeSenderPattern(rawPattern)
	if err != nil {
		return nil, err
	}
	var ts TrustedSender
	err = s.db.QueryRow(ctx, `
		INSERT INTO trusted_senders (id, user_id, sender_pattern, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, sender_pattern) DO UPDATE
			SET sender_pattern = EXCLUDED.sender_pattern
		RETURNING id, sender_pattern, created_at
	`, uuid.New(), userID, pattern, dbx.NowUTC()).Scan(&ts.ID, &ts.SenderPattern, &ts.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("mail.AddTrustedSender: %w", err)
	}
	return &ts, nil
}

func (s *Service) DeleteTrustedSender(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM trusted_senders WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("mail.DeleteTrustedSender: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) DeleteTrustedSenderByPattern(ctx context.Context, userID uuid.UUID, rawPattern string) error {
	pattern, err := normalizeSenderPattern(rawPattern)
	if err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx, `DELETE FROM trusted_senders WHERE user_id = $1 AND sender_pattern = $2`, userID, pattern)
	if err != nil {
		return fmt.Errorf("mail.DeleteTrustedSenderByPattern: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

type ProxiedImage struct {
	Data        []byte
	ContentType string
}

// ProxyRemoteImage fetches an external image server-side with strict SSRF protection,
// stripping Referer/Cookie to shield the client IP, enforcing a 5 MiB limit and image/* MIME check.
func (s *Service) ProxyRemoteImage(ctx context.Context, rawURL string) (*ProxiedImage, error) {
	u, err := ValidatePublicHTTPURL(rawURL, false)
	if err != nil {
		return nil, err
	}
	client := s.proxyHTTPClient
	if client == nil {
		client = NewSSRFSafeHTTPClient(12*time.Second, false)
	}
	return fetchProxiedImage(ctx, client, u.String())
}

// IsSafeInlineRasterImage validates via magic-byte sniffing that data is a safe raster bitmap
// (PNG, JPEG, GIF, or WebP) eligible for inline rendering under AGENTS.md §4.1.
// SVG, XML, HTML, JS, PDF, or spoofed MIME headers return false and must force Content-Disposition: attachment.
func IsSafeInlineRasterImage(data []byte, contentType string) bool {
	if len(data) == 0 {
		return false
	}
	sniffed := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	switch sniffed {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return false
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch ct {
	case "", "application/octet-stream", "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	default:
		return false
	}
}

func fetchProxiedImage(ctx context.Context, client *http.Client, targetURL string) (*ProxiedImage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid image request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; BryfoImageProxy/1.0)")
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
	req.Header.Del("Referer")
	req.Header.Del("Cookie")
	req.Header.Del("Origin")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch image failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxProxyImageBytes {
		return nil, ErrImageTooLarge
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxProxyImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read image body: %w", err)
	}
	if len(data) == 0 {
		return nil, ErrUnsupportedMedia
	}
	if len(data) > maxProxyImageBytes {
		return nil, ErrImageTooLarge
	}

	ctype := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	if ctype == "" || ctype == "application/octet-stream" {
		ctype = detected
	}
	switch detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		ctype = detected
	default:
		// Reject HTML/text payloads masquerading under raster MIME headers while allowing SVG
		// to pass through with non-raster Content-Type so HTTP handlers force attachment disposition.
		if ctype != "image/svg+xml" {
			return nil, ErrUnsupportedMedia
		}
	}
	return &ProxiedImage{
		Data:        data,
		ContentType: ctype,
	}, nil
}

// ============================================================
// 1.8 One-Click Unsubscribe (RFC 8058) & Undo Send
// ============================================================

type UnsubscribeResult struct {
	Method     string `json:"method"` // one_click_post | mailto | url
	Executed   bool   `json:"executed"`
	URL        string `json:"url,omitempty"`
	Mailto     string `json:"mailto,omitempty"`
	StatusCode int    `json:"status_code,omitempty"`
	Message    string `json:"message"`
}

func (s *Service) UnsubscribeThread(ctx context.Context, userID, threadID uuid.UUID) (*UnsubscribeResult, error) {
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM threads WHERE id = $1 AND user_id = $2)`, threadID, userID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}

	var rawURL, senderEmail string
	var oneClick bool
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(list_unsubscribe_url, ''), list_unsubscribe_post, LOWER(TRIM(from_email))
		FROM messages
		WHERE thread_id = $1 AND user_id = $2 AND COALESCE(list_unsubscribe_url, '') != ''
		ORDER BY sent_at DESC
		LIMIT 1
	`, threadID, userID).Scan(&rawURL, &oneClick, &senderEmail)
	if dbx.IsNoRows(err) || rawURL == "" {
		return nil, fmt.Errorf("no List-Unsubscribe header found for this thread")
	}
	if err != nil {
		return nil, fmt.Errorf("mail.UnsubscribeThread: %w", err)
	}

	useZH := i18n.FromContext(ctx) == i18n.LocaleZH
	lower := strings.ToLower(rawURL)
	if strings.HasPrefix(lower, "mailto:") {
		msg := "This sender only supports email-based unsubscription. Please send an unsubscribe email to this address."
		if useZH {
			msg = "该发件人仅提供邮件退订方式，请向该地址发送退订邮件。"
		}
		return &UnsubscribeResult{
			Method:   "mailto",
			Executed: false,
			Mailto:   rawURL,
			Message:  msg,
		}, nil
	}

	if oneClick && strings.HasPrefix(lower, "https://") {
		if _, err := ValidatePublicHTTPURL(rawURL, true); err != nil {
			return nil, fmt.Errorf("blocked unsubscribe url: %w", err)
		}
		client := s.proxyHTTPClient
		if client == nil {
			client = NewSSRFSafeHTTPClient(10*time.Second, true)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader("List-Unsubscribe=One-Click"))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", "BryfoMail/1.0")
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("one-click unsubscribe request failed: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("unsubscribe endpoint returned HTTP %d", resp.StatusCode)
		}
		if senderEmail != "" {
			now := dbx.NowUTC()
			_, _ = s.db.Exec(ctx, `
				INSERT INTO unsubscribed_senders (user_id, sender_email, method, unsubscribed_at)
				VALUES ($1, $2, 'one_click_post', $3)
				ON CONFLICT (user_id, sender_email) DO UPDATE
					SET method = EXCLUDED.method,
					    unsubscribed_at = $3
			`, userID, senderEmail, now)
		}
		msg := "Unsubscribe request completed via RFC 8058 One-Click."
		if useZH {
			msg = "已通过 RFC 8058 一键退订完成退订请求。"
		}
		return &UnsubscribeResult{
			Method:     "one_click_post",
			Executed:   true,
			URL:        rawURL,
			StatusCode: resp.StatusCode,
			Message:    msg,
		}, nil
	}

	msg := "Silent one-click unsubscribe is not supported for this email. Please open the unsubscribe link in your browser to confirm."
	if useZH {
		msg = "该邮件不支持静默一键退订，请在浏览器打开退订链接确认。"
	}
	return &UnsubscribeResult{
		Method:   "url",
		Executed: false,
		URL:      rawURL,
		Message:  msg,
	}, nil
}

type UndoSendResult struct {
	Status        string    `json:"status"`
	UndoToken     string    `json:"undo_token"`
	UndoExpiresAt time.Time `json:"undo_expires_at"`
	DraftID       uuid.UUID `json:"draft_id"`
}

func (s *Service) QueueUndoSend(ctx context.Context, userID uuid.UUID, req SendRequest, delay time.Duration) (*UndoSendResult, error) {
	if len(req.To) == 0 && len(req.Cc) == 0 && len(req.Bcc) == 0 {
		return nil, fmt.Errorf("at least one recipient is required")
	}
	if err := s.checkOutboundSendAllowed(ctx, userID, req); err != nil {
		return nil, err
	}
	if err := s.checkOutgoingAttachmentSize(ctx, userID, req.AttachmentIDs); err != nil {
		return nil, err
	}
	acc, _, err := s.GetAccountWithSecret(ctx, userID, req.AccountID)
	if err != nil {
		return nil, err
	}
	fromEmail, err := resolveSendFromEmail(acc, req.FromAlias)
	if err != nil {
		return nil, err
	}
	cleanAlias := strings.ToLower(strings.TrimSpace(req.FromAlias))
	if delay <= 0 {
		delay = 8 * time.Second
	}
	if delay > maxUndoSendSeconds*time.Second {
		delay = maxUndoSendSeconds * time.Second
	}

	token, err := crypto.RandomToken(24)
	if err != nil {
		return nil, fmt.Errorf("mail.QueueUndoSend: generate token: %w", err)
	}
	expiresAt := time.Now().UTC().Add(delay)

	folderID, err := s.ensureLocalFolder(ctx, userID, acc.ID, "drafts", "Drafts", "Drafts")
	if err != nil {
		return nil, err
	}
	toAddrs := toAddressSliceFromStrings(req.To)
	ccAddrs := toAddressSliceFromStrings(req.Cc)
	bccAddrs := toAddressSliceFromStrings(req.Bcc)
	toJSON, _ := json.Marshal(toAddrs)
	ccJSON, _ := json.Marshal(ccAddrs)
	bccJSON, _ := json.Marshal(bccAddrs)
	cleanHTML := SanitizeEmailHTML(req.BodyHTML)
	snippet := buildSnippet(req.BodyText, cleanHTML)
	normReply, refs := normalizeOutgoingRefs(req.InReplyTo, req.References)
	attIDs := req.AttachmentIDs
	if attIDs == nil {
		attIDs = []uuid.UUID{}
	}
	searchBody := effectiveSearchBodyText(req.BodyText, cleanHTML)
	searchText := s.buildOutgoingSearchText(ctx, userID, req.Subject, Address{Name: acc.DisplayName, Email: fromEmail}, toAddrs, searchBody, attIDs, req.ExtraAttachments)

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var msgID, resolvedThreadID uuid.UUID
	var prevSchedToken string
	now := dbx.NowUTC()
	if req.DraftID != nil && *req.DraftID != uuid.Nil {
		var oldThreadID uuid.UUID
		err = tx.QueryRow(ctx, `
			SELECT thread_id, COALESCE(schedule_token, '')
			FROM messages
			WHERE id = $1 AND user_id = $2 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed')`+tx.Dialect().ForUpdate(),
			*req.DraftID, userID).Scan(&oldThreadID, &prevSchedToken)
		if err != nil && !dbx.IsNoRows(err) {
			return nil, fmt.Errorf("mail.QueueUndoSend: lookup draft: %w", err)
		}
		if oldThreadID != uuid.Nil {
			targetThreadID := oldThreadID
			if replyTID, rErr := lookupExistingReplyThreadTx(ctx, tx, userID, acc.ID, normReply, refs); rErr == nil && replyTID != uuid.Nil {
				targetThreadID = replyTID
			}
			err = tx.QueryRow(ctx, `
				UPDATE messages
				SET account_id = $1, thread_id = $2, folder_id = $3,
				    from_name = $4, from_email = $5, from_alias = $6,
				    to_json = $7, cc_json = $8, bcc_json = $9,
				    in_reply_to = $10, references_ids = $11,
				    subject = $12, snippet = $13, body_text = $14, body_html_clean = $15, search_text = $16,
				    attachment_ids = $17, is_draft = TRUE, send_status = 'queued',
				    scheduled_send_at = $18, undo_token = $19, schedule_token = NULL, send_error = NULL, sent_at = $22
				WHERE id = $20 AND user_id = $21 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed')
				RETURNING id
			`,
				acc.ID, targetThreadID, folderID,
				acc.DisplayName, fromEmail, cleanAlias,
				json.RawMessage(toJSON), json.RawMessage(ccJSON), json.RawMessage(bccJSON),
				normReply, refs,
				req.Subject, snippet, req.BodyText, cleanHTML, searchText,
				attIDs, expiresAt, token, *req.DraftID, userID, now,
			).Scan(&msgID)
			if dbx.IsNoRows(err) {
				msgID = uuid.Nil
			} else if err != nil {
				return nil, fmt.Errorf("mail.QueueUndoSend: update draft: %w", err)
			}
			if msgID != uuid.Nil {
				resolvedThreadID = targetThreadID
				if oldThreadID != targetThreadID {
					if err := cleanupOrRecomputeThreadTx(ctx, tx, userID, oldThreadID); err != nil {
						return nil, err
					}
				}
				if err := recomputeThreadTx(ctx, tx, targetThreadID); err != nil {
					return nil, err
				}
			}
		}
	}

	if msgID == uuid.Nil {
		threadID, err := resolveOutgoingThreadTx(ctx, tx, userID, acc.ID, acc.DisplayName, fromEmail, req.Subject, snippet, normReply, refs, "undo")
		if err != nil {
			return nil, fmt.Errorf("mail.QueueUndoSend: resolve thread: %w", err)
		}
		resolvedThreadID = threadID

		err = tx.QueryRow(ctx, `
			INSERT INTO messages (
				id, user_id, account_id, thread_id, folder_id,
				in_reply_to, references_ids,
				from_name, from_email, from_alias, to_json, cc_json, bcc_json,
				subject, snippet, body_text, body_html_clean, search_text,
				is_read, is_draft, send_status, scheduled_send_at, undo_token, schedule_token, attachment_ids, sent_at, received_at
			)
			VALUES (
				$1,$2,$3,$4,$5,
				$6,$7,
				$8,$9,$10,$11,$12,$13,
				$14,$15,$16,$17,$18,
				TRUE, TRUE, 'queued', $19, $20, NULL, $21, $22, $22
			)
			RETURNING id
		`,
			uuid.New(), userID, acc.ID, threadID, folderID,
			normReply, refs,
			acc.DisplayName, fromEmail, cleanAlias, json.RawMessage(toJSON), json.RawMessage(ccJSON), json.RawMessage(bccJSON),
			req.Subject, snippet, req.BodyText, cleanHTML, searchText,
			expiresAt, token, attIDs, now,
		).Scan(&msgID)
		if err != nil {
			return nil, fmt.Errorf("mail.QueueUndoSend: insert message: %w", err)
		}
		if err := recomputeThreadTx(ctx, tx, threadID); err != nil {
			return nil, err
		}
	}

	if req.FollowupAt != nil && !req.FollowupAt.IsZero() && resolvedThreadID != uuid.Nil {
		if _, err := tx.Exec(ctx, `
			UPDATE threads
			SET followup_at = $1, followup_triggered = FALSE, updated_at = $2
			WHERE id = $3 AND user_id = $4
		`, req.FollowupAt.UTC(), now, resolvedThreadID, userID); err != nil {
			return nil, fmt.Errorf("mail.QueueUndoSend: set followup: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	if req.FollowupAt != nil && !req.FollowupAt.IsZero() && resolvedThreadID != uuid.Nil {
		_ = s.enqueueFollowupWakeupTask(ctx, userID, resolvedThreadID, *req.FollowupAt)
	}

	if prevSchedToken != "" {
		s.cancelScheduledSendTask(ctx, prevSchedToken, msgID)
	}

	if s.rdb != nil {
		_ = s.rdb.Set(ctx, "undo_send:"+token, msgID.String(), delay+5*time.Minute).Err()
	}

	if s.undoEnqueuer != nil {
		if err := s.undoEnqueuer.EnqueueUndoSend(ctx, userID, msgID, token, delay); err != nil {
			if s.rdb != nil {
				_ = s.rdb.Del(ctx, "undo_send:"+token).Err()
			}
			// Rollback to draft so message is not stranded in queued state
			_, _ = s.db.Exec(ctx, `UPDATE messages SET send_status = 'draft', undo_token = NULL, scheduled_send_at = NULL WHERE id = $1 AND user_id = $2`, msgID, userID)
			return nil, fmt.Errorf("mail.QueueUndoSend: enqueue delayed send: %w", err)
		}
	} else if s.scheduler != nil {
		if err := s.scheduler.EnqueueScheduledSend(ctx, userID, msgID, expiresAt); err != nil {
			s.logger.Warn("fallback enqueue undo send failed", "msg_id", msgID, "err", err)
		}
	}

	return &UndoSendResult{
		Status:        "queued",
		UndoToken:     token,
		UndoExpiresAt: expiresAt,
		DraftID:       msgID,
	}, nil
}

func (s *Service) CancelUndoSend(ctx context.Context, userID uuid.UUID, token string) (uuid.UUID, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return uuid.Nil, ErrNotFound
	}
	var draftID, threadID uuid.UUID
	err := s.db.QueryRow(ctx, `
		UPDATE messages
		SET send_status = 'draft', scheduled_send_at = NULL, undo_token = NULL
		WHERE user_id = $1 AND undo_token = $2 AND send_status = 'queued'
		RETURNING id, thread_id
	`, userID, token).Scan(&draftID, &threadID)
	if dbx.IsNoRows(err) {
		return uuid.Nil, ErrAlreadySentOrGone
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("mail.CancelUndoSend: %w", err)
	}

	if s.rdb != nil {
		_ = s.rdb.Del(ctx, "undo_send:"+token).Err()
	}
	if s.undoEnqueuer != nil {
		_ = s.undoEnqueuer.CancelUndoSendTask(ctx, token)
	}
	if threadID != uuid.Nil {
		_, _ = s.db.Exec(ctx, `
			UPDATE threads
			SET followup_at = NULL, followup_triggered = FALSE, updated_at = $3
			WHERE id = $1 AND user_id = $2
			  AND followup_at IS NOT NULL
			  AND NOT EXISTS (
			      SELECT 1 FROM messages m WHERE m.thread_id = threads.id AND m.user_id = $2 AND m.is_draft = FALSE
			  )
		`, threadID, userID, dbx.NowUTC())
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_ids": []uuid.UUID{threadID},
			"draft_id":   draftID,
			"action":     "send_cancelled",
		})
	}
	return draftID, nil
}

func (s *Service) ExecuteUndoSend(ctx context.Context, userID, messageID uuid.UUID, undoToken string) error {
	var accID, threadID uuid.UUID
	var toRaw, ccRaw, bccRaw []byte
	var subject, bodyHTML, bodyText, inReplyTo, fromAlias string
	var refs []string
	var attIDs []uuid.UUID

	now := dbx.NowUTC()
	staleSendingCutoff := now.Add(-2 * time.Minute)
	// Atomically claim into 'sending' and clear undo_token so CancelUndoSend cannot race,
	// while allowing Asynq retries on 'failed' (with undo_token cleared) or stale 'sending' (> 2m).
	err := s.db.QueryRow(ctx, `
		UPDATE messages
		SET send_status = 'sending',
		    undo_token = NULL,
		    sent_at = $4
		WHERE id = $1
		  AND user_id = $2
		  AND is_draft = TRUE
		  AND (
		      (send_status = 'queued' AND (undo_token = $3 OR $3 = ''))
		      OR (send_status = 'failed' AND undo_token IS NULL)
		      OR (send_status = 'sending' AND sent_at < $5)
		  )
		RETURNING account_id, thread_id, to_json, cc_json, bcc_json,
		          subject, body_html_clean, body_text, COALESCE(in_reply_to, ''), references_ids,
		          attachment_ids, COALESCE(from_alias, '')
	`, messageID, userID, undoToken, now, staleSendingCutoff).Scan(
		&accID, &threadID, &toRaw, &ccRaw, &bccRaw,
		&subject, &bodyHTML, &bodyText, &inReplyTo, &refs,
		&attIDs, &fromAlias,
	)
	if dbx.IsNoRows(err) {
		return nil // Already cancelled, currently being edited as draft, or already sent
	}
	if err != nil {
		return fmt.Errorf("mail.ExecuteUndoSend: claim: %w", err)
	}
	if s.rdb != nil && undoToken != "" {
		_ = s.rdb.Del(ctx, "undo_send:"+undoToken).Err()
	}

	var toA, ccA, bccA []Address
	_ = json.Unmarshal(toRaw, &toA)
	_ = json.Unmarshal(ccRaw, &ccA)
	_ = json.Unmarshal(bccRaw, &bccA)
	extract := func(in []Address) []string {
		out := make([]string, 0, len(in))
		for _, a := range in {
			if a.Email != "" {
				out = append(out, a.Email)
			}
		}
		return out
	}

	res, err := s.deliverDeferredEmail(ctx, userID, SendRequest{
		AccountID:     accID,
		FromAlias:     fromAlias,
		To:            extract(toA),
		Cc:            extract(ccA),
		Bcc:           extract(bccA),
		Subject:       subject,
		BodyHTML:      bodyHTML,
		BodyText:      bodyText,
		InReplyTo:     inReplyTo,
		References:    refs,
		AttachmentIDs: attIDs,
	})
	if err != nil {
		s.handleDeferredSendFailure(ctx, userID, accID, threadID, messageID, subject, err)
		if errors.Is(err, ErrUserDisabled) {
			return nil
		}
		return err
	}

	return s.finalizeDeferredSendSuccess(ctx, userID, accID, threadID, messageID, res, "undo_send_sent")
}

// ============================================================
// 1.11 Account Profile (Signature, Send-As Aliases, Undo Send)
// ============================================================

type UpdateAccountProfileInput struct {
	SignatureHTML   *string   `json:"signature_html,omitempty"`
	SignatureText   *string   `json:"signature_text,omitempty"`
	SendAsAliases   *[]string `json:"send_as_aliases,omitempty"`
	UndoSendSeconds *int      `json:"undo_send_seconds,omitempty"`
}

func resolveSendFromEmail(acc *Account, fromAlias string) (string, error) {
	alias := strings.ToLower(strings.TrimSpace(fromAlias))
	if alias == "" || strings.EqualFold(alias, acc.Email) {
		return acc.Email, nil
	}
	for _, configured := range acc.SendAsAliases {
		if strings.EqualFold(strings.TrimSpace(configured), alias) {
			return alias, nil
		}
	}
	return "", fmt.Errorf("from_alias %q is not configured in account send_as_aliases", fromAlias)
}

func normalizeSendAsAliases(aliases []string) ([]string, error) {
	out := make([]string, 0, len(aliases))
	seen := make(map[string]struct{}, len(aliases))
	for _, raw := range aliases {
		a := strings.ToLower(strings.TrimSpace(raw))
		if a == "" {
			continue
		}
		if !strings.Contains(a, "@") || strings.ContainsAny(a, " \t\r\n<>") {
			return nil, fmt.Errorf("invalid send_as alias %q", raw)
		}
		if _, ok := seen[a]; !ok {
			seen[a] = struct{}{}
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *Service) UpdateAccountProfile(ctx context.Context, userID, accountID uuid.UUID, in UpdateAccountProfileInput) (*Account, error) {
	acc, _, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}

	if in.SignatureHTML != nil {
		acc.SignatureHTML = SanitizeEmailHTML(*in.SignatureHTML)
	}
	if in.SignatureText != nil {
		acc.SignatureText = sanitizeUTF8(*in.SignatureText)
	}
	if in.SendAsAliases != nil {
		cleaned, err := normalizeSendAsAliases(*in.SendAsAliases)
		if err != nil {
			return nil, err
		}
		if acc.IsManaged {
			primary := strings.ToLower(strings.TrimSpace(acc.Email))
			for _, a := range cleaned {
				if strings.ToLower(strings.TrimSpace(a)) != primary {
					return nil, fmt.Errorf("%w: send_as_aliases", ErrManagedAccountFieldReadOnly)
				}
			}
		}
		acc.SendAsAliases = cleaned
	}
	if in.UndoSendSeconds != nil {
		sec := *in.UndoSendSeconds
		if sec < 0 {
			sec = 0
		}
		if sec > maxUndoSendSeconds {
			sec = maxUndoSendSeconds
		}
		acc.UndoSendSeconds = sec
	}

	aliasesJSON, _ := json.Marshal(acc.SendAsAliases)
	_, err = s.db.Exec(ctx, `
		UPDATE mail_accounts
		SET signature_html = $1, signature_text = $2, send_as_aliases = $3, undo_send_seconds = $4, updated_at = $5
		WHERE id = $6 AND user_id = $7
	`, acc.SignatureHTML, acc.SignatureText, json.RawMessage(aliasesJSON), acc.UndoSendSeconds, dbx.NowUTC(), accountID, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.UpdateAccountProfile: %w", err)
	}
	return acc, nil
}

// ============================================================
// 1.12 Raw Message Source (.eml)
// ============================================================

func (s *Service) OpenRawMessage(ctx context.Context, userID, messageID uuid.UUID) (io.ReadCloser, error) {
	var rawKey *string
	var rawStoredRemotely bool
	var rawCachedUntil *time.Time
	err := s.db.QueryRow(ctx, `
		SELECT raw_blob_key, COALESCE(raw_stored_remotely, FALSE), raw_cached_until
		FROM messages
		WHERE id = $1 AND user_id = $2
	`, messageID, userID).Scan(&rawKey, &rawStoredRemotely, &rawCachedUntil)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.OpenRawMessage: %w", err)
	}
	cacheValid := !rawStoredRemotely || rawCachedUntil == nil || time.Now().UTC().Before(*rawCachedUntil)
	if rawKey != nil && strings.TrimSpace(*rawKey) != "" && cacheValid {
		rc, openErr := s.blobs.Open(*rawKey)
		if openErr == nil {
			if rawStoredRemotely && s.opsSvc != nil {
				s.opsSvc.RecordStorageOnDemandFetch("hit_cache")
			}
			return rc, nil
		}
		if !rawStoredRemotely {
			return nil, openErr
		}
	}
	if rawStoredRemotely {
		raw, fetchErr := s.fetchRawFromIMAP(ctx, userID, messageID)
		if fetchErr != nil {
			if s.opsSvc != nil {
				s.opsSvc.RecordStorageOnDemandFetch("error")
			}
			return nil, fetchErr
		}
		if s.opsSvc != nil {
			s.opsSvc.RecordStorageOnDemandFetch("fetched")
		}
		return io.NopCloser(bytes.NewReader(raw)), nil
	}
	return nil, ErrNotFound
}

// ============================================================
// 1.13 Privacy Alias Provider (SimpleLogin / Addy.io)
// ============================================================

type PrivacyAliasProviderView struct {
	Configured bool       `json:"configured"`
	Provider   string     `json:"provider,omitempty"`
	Endpoint   string     `json:"endpoint,omitempty"`
	HasAPIKey  bool       `json:"has_api_key"`
	UpdatedAt  *time.Time `json:"updated_at,omitempty"`
}

type PrivacyAliasProviderInput struct {
	Provider string `json:"provider"` // simplelogin | addy
	Endpoint string `json:"endpoint"`
	APIKey   string `json:"api_key"`
}

type PrivacyAlias struct {
	ID           string `json:"id"`
	Email        string `json:"email"`
	Enabled      bool   `json:"enabled"`
	Note         string `json:"note"`
	CreatedAt    string `json:"created_at,omitempty"`
	ForwardCount int    `json:"forward_count"`
	BlockCount   int    `json:"block_count"`
}

type CreatePrivacyAliasInput struct {
	Note        string `json:"note"`
	Description string `json:"description"`
	Prefix      string `json:"prefix"`
	Domain      string `json:"domain"`
}

type UpdatePrivacyAliasInput struct {
	Enabled *bool   `json:"enabled,omitempty"`
	Note    *string `json:"note,omitempty"`
}

type privacyAliasCreds struct {
	Provider string
	Endpoint string
	APIKey   string
}

func defaultAliasEndpoint(provider string) string {
	switch provider {
	case "simplelogin":
		return "https://app.simplelogin.io"
	case "addy":
		return "https://app.addy.io"
	default:
		return ""
	}
}

func (s *Service) GetPrivacyAliasProvider(ctx context.Context, userID uuid.UUID) (*PrivacyAliasProviderView, error) {
	var provider, endpoint string
	var enc []byte
	var updatedAt time.Time
	err := s.db.QueryRow(ctx, `
		SELECT provider, endpoint, api_key_enc, updated_at
		FROM privacy_alias_configs
		WHERE user_id = $1
	`, userID).Scan(&provider, &endpoint, &enc, &updatedAt)
	if dbx.IsNoRows(err) {
		return &PrivacyAliasProviderView{Configured: false}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("mail.GetPrivacyAliasProvider: %w", err)
	}
	return &PrivacyAliasProviderView{
		Configured: true,
		Provider:   provider,
		Endpoint:   endpoint,
		HasAPIKey:  len(enc) > 0,
		UpdatedAt:  &updatedAt,
	}, nil
}

func validateAliasEndpointURL(ctx context.Context, rawEndpoint string, allowPrivate bool) (*url.URL, error) {
	u, err := netguard.ValidateEndpointURL(ctx, rawEndpoint, !allowPrivate, allowPrivate)
	if err != nil {
		return nil, fmt.Errorf("invalid alias provider endpoint: %w", err)
	}
	if u.User != nil {
		return nil, fmt.Errorf("invalid alias provider endpoint: userinfo is not allowed")
	}
	return u, nil
}

func (s *Service) SavePrivacyAliasProvider(ctx context.Context, userID uuid.UUID, in PrivacyAliasProviderInput) (*PrivacyAliasProviderView, error) {
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider != "simplelogin" && provider != "addy" {
		return nil, fmt.Errorf("provider must be 'simplelogin' or 'addy'")
	}
	endpoint := strings.TrimRight(strings.TrimSpace(in.Endpoint), "/")
	if endpoint == "" {
		endpoint = defaultAliasEndpoint(provider)
	}
	u, err := validateAliasEndpointURL(ctx, endpoint, s.allowPrivateServers)
	if err != nil {
		return nil, err
	}

	apiKey := strings.TrimSpace(in.APIKey)
	if apiKey == "" {
		// Only allow preserving the existing API key when neither provider nor endpoint origin changed;
		// changing the endpoint domain/origin without supplying a new API key is rejected to prevent
		// exfiltrating stored credentials to an attacker-controlled server.
		var existingProvider, existingEndpoint string
		var existingVer int
		var existingEnc []byte
		err := s.db.QueryRow(ctx, `
			SELECT provider, endpoint, api_key_version, api_key_enc
			FROM privacy_alias_configs
			WHERE user_id = $1
		`, userID).Scan(&existingProvider, &existingEndpoint, &existingVer, &existingEnc)
		if dbx.IsNoRows(err) || len(existingEnc) == 0 {
			return nil, fmt.Errorf("api_key is required")
		}
		if err != nil {
			return nil, err
		}
		existingU, parseErr := url.Parse(strings.TrimRight(strings.TrimSpace(existingEndpoint), "/"))
		if parseErr != nil || !strings.EqualFold(existingProvider, provider) || !isSameHTTPOrigin(existingU, u) {
			return nil, fmt.Errorf("api_key is required when changing alias provider or endpoint domain")
		}
		var updatedAt time.Time
		err = s.db.QueryRow(ctx, `
			UPDATE privacy_alias_configs
			SET provider = $1, endpoint = $2, updated_at = $3
			WHERE user_id = $4
			RETURNING updated_at
		`, provider, endpoint, dbx.NowUTC(), userID).Scan(&updatedAt)
		if err != nil {
			return nil, err
		}
		return &PrivacyAliasProviderView{
			Configured: true,
			Provider:   provider,
			Endpoint:   endpoint,
			HasAPIKey:  true,
			UpdatedAt:  &updatedAt,
		}, nil
	}

	keyVer, enc, err := s.keyring.Encrypt([]byte(apiKey))
	if err != nil {
		return nil, fmt.Errorf("mail.SavePrivacyAliasProvider: encrypt: %w", err)
	}
	var updatedAt time.Time
	now := dbx.NowUTC()
	err = s.db.QueryRow(ctx, `
		INSERT INTO privacy_alias_configs (user_id, provider, endpoint, api_key_version, api_key_enc, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id) DO UPDATE
			SET provider = EXCLUDED.provider,
			    endpoint = EXCLUDED.endpoint,
			    api_key_version = EXCLUDED.api_key_version,
			    api_key_enc = EXCLUDED.api_key_enc,
			    updated_at = $6
		RETURNING updated_at
	`, userID, provider, endpoint, keyVer, enc, now).Scan(&updatedAt)
	if err != nil {
		return nil, fmt.Errorf("mail.SavePrivacyAliasProvider: %w", err)
	}
	return &PrivacyAliasProviderView{
		Configured: true,
		Provider:   provider,
		Endpoint:   endpoint,
		HasAPIKey:  true,
		UpdatedAt:  &updatedAt,
	}, nil
}

func (s *Service) loadPrivacyAliasCreds(ctx context.Context, userID uuid.UUID) (*privacyAliasCreds, error) {
	var provider, endpoint string
	var keyVer int
	var enc []byte
	err := s.db.QueryRow(ctx, `
		SELECT provider, endpoint, api_key_version, api_key_enc
		FROM privacy_alias_configs
		WHERE user_id = $1
	`, userID).Scan(&provider, &endpoint, &keyVer, &enc)
	if dbx.IsNoRows(err) {
		return nil, fmt.Errorf("privacy alias provider is not configured")
	}
	if err != nil {
		return nil, err
	}
	plain, err := s.keyring.Decrypt(keyVer, enc)
	if err != nil {
		return nil, fmt.Errorf("decrypt alias api key: %w", err)
	}
	return &privacyAliasCreds{
		Provider: provider,
		Endpoint: strings.TrimRight(endpoint, "/"),
		APIKey:   string(plain),
	}, nil
}

func (s *Service) aliasClient() *http.Client {
	if s.aliasHTTPClient != nil {
		return s.aliasHTTPClient
	}
	return NewSSRFSafeHTTPClient(15*time.Second, false)
}

func (s *Service) ListPrivacyAliases(ctx context.Context, userID uuid.UUID) ([]PrivacyAlias, error) {
	creds, err := s.loadPrivacyAliasCreds(ctx, userID)
	if err != nil {
		return nil, err
	}
	return listAliasesFromProvider(ctx, s.aliasClient(), creds)
}

func (s *Service) CreatePrivacyAlias(ctx context.Context, userID uuid.UUID, in CreatePrivacyAliasInput) (*PrivacyAlias, error) {
	creds, err := s.loadPrivacyAliasCreds(ctx, userID)
	if err != nil {
		return nil, err
	}
	return createAliasWithProvider(ctx, s.aliasClient(), creds, in)
}

func (s *Service) UpdatePrivacyAlias(ctx context.Context, userID uuid.UUID, aliasID string, in UpdatePrivacyAliasInput) (*PrivacyAlias, error) {
	aliasID = strings.TrimSpace(aliasID)
	if aliasID == "" {
		return nil, fmt.Errorf("alias id is required")
	}
	creds, err := s.loadPrivacyAliasCreds(ctx, userID)
	if err != nil {
		return nil, err
	}
	return updateAliasWithProvider(ctx, s.aliasClient(), creds, aliasID, in)
}

func listAliasesFromProvider(ctx context.Context, client *http.Client, creds *privacyAliasCreds) ([]PrivacyAlias, error) {
	switch creds.Provider {
	case "simplelogin":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, creds.Endpoint+"/api/v2/aliases?page_id=0", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authentication", creds.APIKey)
		body, err := doAliasRequest(client, req)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Aliases []struct {
				ID        json.Number `json:"id"`
				Email     string      `json:"email"`
				Enabled   bool        `json:"enabled"`
				Note      string      `json:"note"`
				Creation  string      `json:"creation_date"`
				NbForward int         `json:"nb_forward"`
				NbBlock   int         `json:"nb_block"`
			} `json:"aliases"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("decode simplelogin aliases: %w", err)
		}
		out := make([]PrivacyAlias, 0, len(resp.Aliases))
		for _, a := range resp.Aliases {
			out = append(out, PrivacyAlias{
				ID:           a.ID.String(),
				Email:        a.Email,
				Enabled:      a.Enabled,
				Note:         a.Note,
				CreatedAt:    a.Creation,
				ForwardCount: a.NbForward,
				BlockCount:   a.NbBlock,
			})
		}
		return out, nil

	case "addy":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, creds.Endpoint+"/api/v1/aliases", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+creds.APIKey)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		body, err := doAliasRequest(client, req)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Data []struct {
				ID              string `json:"id"`
				Email           string `json:"email"`
				Active          bool   `json:"active"`
				Description     string `json:"description"`
				CreatedAt       string `json:"created_at"`
				EmailsForwarded int    `json:"emails_forwarded"`
				EmailsBlocked   int    `json:"emails_blocked"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("decode addy aliases: %w", err)
		}
		out := make([]PrivacyAlias, 0, len(resp.Data))
		for _, a := range resp.Data {
			out = append(out, PrivacyAlias{
				ID:           a.ID,
				Email:        a.Email,
				Enabled:      a.Active,
				Note:         a.Description,
				CreatedAt:    a.CreatedAt,
				ForwardCount: a.EmailsForwarded,
				BlockCount:   a.EmailsBlocked,
			})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported alias provider %q", creds.Provider)
	}
}

func createAliasWithProvider(ctx context.Context, client *http.Client, creds *privacyAliasCreds, in CreatePrivacyAliasInput) (*PrivacyAlias, error) {
	note := strings.TrimSpace(in.Note)
	if note == "" {
		note = strings.TrimSpace(in.Description)
	}
	switch creds.Provider {
	case "simplelogin":
		payload, _ := json.Marshal(map[string]any{"note": note})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, creds.Endpoint+"/api/alias/random/new", bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authentication", creds.APIKey)
		req.Header.Set("Content-Type", "application/json")
		body, err := doAliasRequest(client, req)
		if err != nil {
			return nil, err
		}
		var a struct {
			ID       json.Number `json:"id"`
			Email    string      `json:"email"`
			Enabled  bool        `json:"enabled"`
			Note     string      `json:"note"`
			Creation string      `json:"creation_date"`
		}
		if err := json.Unmarshal(body, &a); err != nil {
			return nil, fmt.Errorf("decode simplelogin created alias: %w", err)
		}
		return &PrivacyAlias{
			ID:        a.ID.String(),
			Email:     a.Email,
			Enabled:   a.Enabled,
			Note:      a.Note,
			CreatedAt: a.Creation,
		}, nil

	case "addy":
		reqBody := map[string]any{"description": note}
		if strings.TrimSpace(in.Domain) != "" {
			reqBody["domain"] = strings.TrimSpace(in.Domain)
		}
		if strings.TrimSpace(in.Prefix) != "" {
			reqBody["local_part"] = strings.TrimSpace(in.Prefix)
			reqBody["format"] = "custom"
		}
		payload, _ := json.Marshal(reqBody)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, creds.Endpoint+"/api/v1/aliases", bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+creds.APIKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		body, err := doAliasRequest(client, req)
		if err != nil {
			return nil, err
		}
		var resp struct {
			Data struct {
				ID          string `json:"id"`
				Email       string `json:"email"`
				Active      bool   `json:"active"`
				Description string `json:"description"`
				CreatedAt   string `json:"created_at"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("decode addy created alias: %w", err)
		}
		return &PrivacyAlias{
			ID:        resp.Data.ID,
			Email:     resp.Data.Email,
			Enabled:   resp.Data.Active,
			Note:      resp.Data.Description,
			CreatedAt: resp.Data.CreatedAt,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported alias provider %q", creds.Provider)
	}
}

func updateAliasWithProvider(ctx context.Context, client *http.Client, creds *privacyAliasCreds, aliasID string, in UpdatePrivacyAliasInput) (*PrivacyAlias, error) {
	safeID := url.PathEscape(aliasID)
	switch creds.Provider {
	case "simplelogin":
		var out PrivacyAlias
		out.ID = aliasID
		if in.Note != nil {
			payload, _ := json.Marshal(map[string]any{"note": strings.TrimSpace(*in.Note)})
			req, err := http.NewRequestWithContext(ctx, http.MethodPatch, creds.Endpoint+"/api/aliases/"+safeID, bytes.NewReader(payload))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authentication", creds.APIKey)
			req.Header.Set("Content-Type", "application/json")
			if _, err := doAliasRequest(client, req); err != nil {
				return nil, err
			}
			out.Note = strings.TrimSpace(*in.Note)
		}
		if in.Enabled != nil {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, creds.Endpoint+"/api/aliases/"+safeID+"/toggle", nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authentication", creds.APIKey)
			body, err := doAliasRequest(client, req)
			if err != nil {
				return nil, err
			}
			var resp struct {
				Enabled bool `json:"enabled"`
			}
			if err := json.Unmarshal(body, &resp); err == nil {
				out.Enabled = resp.Enabled
			} else {
				out.Enabled = *in.Enabled
			}
		}
		return &out, nil

	case "addy":
		var out PrivacyAlias
		out.ID = aliasID
		if in.Note != nil {
			payload, _ := json.Marshal(map[string]any{"description": strings.TrimSpace(*in.Note)})
			req, err := http.NewRequestWithContext(ctx, http.MethodPatch, creds.Endpoint+"/api/v1/aliases/"+safeID, bytes.NewReader(payload))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer "+creds.APIKey)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json")
			req.Header.Set("X-Requested-With", "XMLHttpRequest")
			if _, err := doAliasRequest(client, req); err != nil {
				return nil, err
			}
			out.Note = strings.TrimSpace(*in.Note)
		}
		if in.Enabled != nil {
			var req *http.Request
			var err error
			if *in.Enabled {
				payload, _ := json.Marshal(map[string]any{"id": aliasID})
				req, err = http.NewRequestWithContext(ctx, http.MethodPost, creds.Endpoint+"/api/v1/active-aliases", bytes.NewReader(payload))
				if err == nil {
					req.Header.Set("Content-Type", "application/json")
				}
			} else {
				req, err = http.NewRequestWithContext(ctx, http.MethodDelete, creds.Endpoint+"/api/v1/active-aliases/"+safeID, nil)
			}
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer "+creds.APIKey)
			req.Header.Set("Accept", "application/json")
			req.Header.Set("X-Requested-With", "XMLHttpRequest")
			if _, err := doAliasRequest(client, req); err != nil {
				return nil, err
			}
			out.Enabled = *in.Enabled
		}
		return &out, nil
	default:
		return nil, fmt.Errorf("unsupported alias provider %q", creds.Provider)
	}
}

func doAliasRequest(client *http.Client, req *http.Request) ([]byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("alias provider request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("alias provider HTTP %d: %s", resp.StatusCode, truncateErrorBody(body, 200))
	}
	return body, nil
}
