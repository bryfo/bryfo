package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"

	"bryfo/internal/dbx"

	"github.com/google/uuid"
)

const (
	DefaultFeedLimit = 20
	MaxFeedLimit     = 50
)

var ErrInvalidFeedScope = errors.New("invalid feed account scope")

// FeedFilter configures pagination and filtering for Newsletter "The Feed" stream.
type FeedFilter struct {
	Scope      string // "all" (or empty) or account UUID
	UnreadOnly bool
	Limit      int // 1..50, default 20
	Offset     int // >= 0
}

// FeedItem represents a hydrated newsletter issue card in The Feed.
type FeedItem struct {
	ThreadID            uuid.UUID        `json:"thread_id"`
	MessageID           uuid.UUID        `json:"message_id"`
	AccountID           uuid.UUID        `json:"account_id"`
	AccountEmail        string           `json:"account_email"`
	AccountName         string           `json:"account_name"`
	AccountColor        string           `json:"account_color"`
	Subject             string           `json:"subject"`
	FromName            string           `json:"from_name"`
	FromEmail           string           `json:"from_email"`
	SentAt              time.Time        `json:"sent_at"`
	IsRead              bool             `json:"is_read"`
	IsStarred           bool             `json:"is_starred"`
	Snippet             string           `json:"snippet"`
	BodyHTML            string           `json:"body_html"`
	BodyText            string           `json:"body_text"`
	ListUnsubscribeURL  string           `json:"list_unsubscribe_url"`
	ListUnsubscribePost bool             `json:"list_unsubscribe_post"`
	Attachments         []AttachmentMeta `json:"attachments"`
}

// NormalizeFeedFilter clamps Limit to [1..50] (default 20), Offset to >= 0,
// and parses Scope ("all"/"" or an account UUID).
func NormalizeFeedFilter(f FeedFilter) (FeedFilter, *uuid.UUID, error) {
	if f.Limit <= 0 {
		f.Limit = DefaultFeedLimit
	} else if f.Limit > MaxFeedLimit {
		f.Limit = MaxFeedLimit
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	scope := strings.TrimSpace(f.Scope)
	if scope == "" || strings.EqualFold(scope, "all") {
		f.Scope = "all"
		return f, nil, nil
	}
	accID, err := uuid.Parse(scope)
	if err != nil || accID == uuid.Nil {
		return f, nil, fmt.Errorf("%w: %q", ErrInvalidFeedScope, f.Scope)
	}
	f.Scope = accID.String()
	return f, &accID, nil
}

// ListFeed returns a chronological magazine stream of approved newsletter threads
// (classified as 'newsletters' or carrying a List-Unsubscribe URL), hydrated with
// each thread's latest non-draft message, rewritten CID inline image URLs, and
// non-inline attachment metadata.
func (s *Service) ListFeed(ctx context.Context, userID uuid.UUID, f FeedFilter) ([]FeedItem, error) {
	normFilter, accIDPtr, err := NormalizeFeedFilter(f)
	if err != nil {
		return nil, err
	}
	if s == nil || s.db == nil || userID == uuid.Nil {
		return []FeedItem{}, nil
	}

	conds := []string{
		"t.user_id = $1",
		"t.primary_role NOT IN ('trash', 'spam', 'drafts', 'sent')",
		"COALESCE(t.screener_status, 'approved') = 'approved'",
		`(t.ai_category = 'newsletters' OR EXISTS (
			SELECT 1 FROM messages mu
			WHERE mu.thread_id = t.id
			  AND mu.user_id = t.user_id
			  AND mu.is_draft = FALSE
			  AND COALESCE(mu.list_unsubscribe_url, '') != ''
		))`,
	}
	args := []any{userID}
	argIdx := 2

	if accIDPtr != nil {
		conds = append(conds, fmt.Sprintf("t.account_id = $%d", argIdx))
		args = append(args, *accIDPtr)
		argIdx++
	}
	if normFilter.UnreadOnly {
		conds = append(conds, "t.unread_count > 0")
	}

	query := fmt.Sprintf(`
		WITH latest_msg AS (
			SELECT
				m.thread_id,
				m.id,
				m.subject,
				m.from_name,
				m.from_email,
				m.sent_at,
				m.is_read,
				m.is_starred,
				m.snippet,
				m.body_html_clean,
				m.body_text,
				COALESCE(m.list_unsubscribe_url, '') AS list_unsubscribe_url,
				COALESCE(m.list_unsubscribe_post, FALSE) AS list_unsubscribe_post,
				ROW_NUMBER() OVER (PARTITION BY m.thread_id ORDER BY m.sent_at DESC, m.received_at DESC, m.id DESC) AS rn
			FROM messages m
			WHERE m.user_id = $1
			  AND m.is_draft = FALSE
		),
		latest_unsub AS (
			SELECT
				mu.thread_id,
				mu.list_unsubscribe_url,
				COALESCE(mu.list_unsubscribe_post, FALSE) AS list_unsubscribe_post,
				ROW_NUMBER() OVER (PARTITION BY mu.thread_id ORDER BY mu.sent_at DESC, mu.received_at DESC, mu.id DESC) AS rn
			FROM messages mu
			WHERE mu.user_id = $1
			  AND mu.is_draft = FALSE
			  AND COALESCE(mu.list_unsubscribe_url, '') != ''
		)
		SELECT
			t.id,
			lm.id,
			t.account_id,
			a.email,
			a.display_name,
			a.color_hex,
			COALESCE(NULLIF(lm.subject, ''), COALESCE(t.subject, '')),
			COALESCE(lm.from_name, ''),
			COALESCE(lm.from_email, ''),
			lm.sent_at,
			(lm.is_read AND t.unread_count = 0) AS is_read,
			(t.is_starred OR lm.is_starred) AS is_starred,
			COALESCE(NULLIF(lm.snippet, ''), COALESCE(t.snippet, '')),
			COALESCE(lm.body_html_clean, ''),
			COALESCE(lm.body_text, ''),
			CASE
				WHEN lm.list_unsubscribe_url != '' THEN lm.list_unsubscribe_url
				ELSE COALESCE(fu.list_unsubscribe_url, '')
			END AS list_unsubscribe_url,
			CASE
				WHEN lm.list_unsubscribe_url != '' THEN lm.list_unsubscribe_post
				ELSE COALESCE(fu.list_unsubscribe_post, FALSE)
			END AS list_unsubscribe_post
		FROM threads t
		JOIN mail_accounts a ON a.id = t.account_id
		JOIN latest_msg lm ON lm.thread_id = t.id AND lm.rn = 1
		LEFT JOIN latest_unsub fu ON fu.thread_id = t.id AND fu.rn = 1 AND lm.list_unsubscribe_url = ''
		WHERE %s
		ORDER BY t.last_message_at DESC
		LIMIT $%d OFFSET $%d
	`, strings.Join(conds, " AND "), argIdx, argIdx+1)
	args = append(args, normFilter.Limit, normFilter.Offset)

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("mail.ListFeed: %w", err)
	}
	defer rows.Close()

	items := make([]FeedItem, 0)
	msgIDs := make([]uuid.UUID, 0)
	for rows.Next() {
		var item FeedItem
		if err := rows.Scan(
			&item.ThreadID,
			&item.MessageID,
			&item.AccountID,
			&item.AccountEmail,
			&item.AccountName,
			&item.AccountColor,
			&item.Subject,
			&item.FromName,
			&item.FromEmail,
			&item.SentAt,
			&item.IsRead,
			&item.IsStarred,
			&item.Snippet,
			&item.BodyHTML,
			&item.BodyText,
			&item.ListUnsubscribeURL,
			&item.ListUnsubscribePost,
		); err != nil {
			return nil, fmt.Errorf("mail.ListFeed: scan: %w", err)
		}
		item.Attachments = make([]AttachmentMeta, 0)
		items = append(items, item)
		msgIDs = append(msgIDs, item.MessageID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(msgIDs) > 0 {
		inClause, idArgs, _ := inUUIDClause(s.db.Dialect(), "message_id", 2, msgIDs)
		attArgs := append([]any{userID}, idArgs...)
		attRows, err := s.db.Query(ctx, `
			SELECT id, message_id, filename, content_type, size_bytes, COALESCE(content_id, ''), is_inline, COALESCE(stored_remotely, FALSE)
			FROM attachments
			WHERE user_id = $1 AND `+inClause+`
			ORDER BY created_at ASC
		`, attArgs...)
		if err != nil {
			return nil, fmt.Errorf("mail.ListFeed: list attachments: %w", err)
		}
		defer attRows.Close()

		byMsg := make(map[uuid.UUID][]AttachmentMeta, len(msgIDs))
		for attRows.Next() {
			var a AttachmentMeta
			if err := attRows.Scan(&a.ID, &a.MessageID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.ContentID, &a.IsInline, &a.StoredRemotely); err != nil {
				return nil, fmt.Errorf("mail.ListFeed: scan attachment: %w", err)
			}
			byMsg[a.MessageID] = append(byMsg[a.MessageID], a)
		}
		if err := attRows.Err(); err != nil {
			return nil, err
		}

		for i := range items {
			atts := byMsg[items[i].MessageID]
			items[i].BodyHTML = ReplaceCIDReferences(items[i].BodyHTML, atts)
			for _, a := range atts {
				if !a.IsInline {
					items[i].Attachments = append(items[i].Attachments, a)
				}
			}
		}
	}

	return items, nil
}

func renderPlainTextAsHTMLParagraphs(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	normalized := strings.ReplaceAll(trimmed, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	blocks := strings.Split(normalized, "\n\n")
	var b strings.Builder
	for _, blk := range blocks {
		blk = strings.TrimSpace(blk)
		if blk == "" {
			continue
		}
		escaped := html.EscapeString(blk)
		escaped = strings.ReplaceAll(escaped, "\n", "<br>")
		b.WriteString("<p>")
		b.WriteString(escaped)
		b.WriteString("</p>")
	}
	return b.String()
}

// SaveAIPreDraft idempotently persists an AI-generated reply pre-draft (`is_ai_predraft = TRUE`)
// on threadID if and only if no active draft ('draft' or 'failed') already exists on that thread.
// When an active draft already exists, SaveAIPreDraft returns (nil, nil) without creating a duplicate.
func (s *Service) SaveAIPreDraft(
	ctx context.Context,
	userID, accountID, threadID uuid.UUID,
	to []string,
	subject, bodyHTML, bodyText, inReplyTo string,
	references []string,
) (*Draft, error) {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return nil, err
	}
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("mail.SaveAIPreDraft: database unavailable")
	}
	if userID == uuid.Nil || accountID == uuid.Nil || threadID == uuid.Nil {
		return nil, ErrNotFound
	}

	var fromEmail, fromName string
	err := s.db.QueryRow(ctx, `
		SELECT email, display_name
		FROM mail_accounts
		WHERE id = $1 AND user_id = $2
	`, accountID, userID).Scan(&fromEmail, &fromName)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.SaveAIPreDraft: lookup account: %w", err)
	}

	folderID, err := s.ensureLocalFolder(ctx, userID, accountID, "drafts", "Drafts", "Drafts")
	if err != nil {
		return nil, fmt.Errorf("mail.SaveAIPreDraft: ensure drafts folder: %w", err)
	}

	toAddrs := toAddressSliceFromStrings(to)
	toJSON, _ := json.Marshal(toAddrs)
	emptyAddrsJSON := json.RawMessage("[]")

	rawHTML := bodyHTML
	if strings.TrimSpace(rawHTML) == "" && strings.TrimSpace(bodyText) != "" {
		rawHTML = renderPlainTextAsHTMLParagraphs(bodyText)
	}
	cleanHTML := SanitizeEmailHTML(rawHTML)
	snippet := buildSnippet(bodyText, cleanHTML)
	normReply, refs := normalizeOutgoingRefs(inReplyTo, references)
	attIDs := []uuid.UUID{}

	searchBody := effectiveSearchBodyText(bodyText, cleanHTML)
	searchText := buildSearchText(subject, Address{Name: fromName, Email: fromEmail}, toAddrs, searchBody)

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var one int
	err = tx.QueryRow(ctx, `
		SELECT 1 FROM threads
		WHERE id = $1 AND user_id = $2 AND account_id = $3`+tx.Dialect().ForUpdate(),
		threadID, userID, accountID).Scan(&one)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.SaveAIPreDraft: lock thread: %w", err)
	}

	var activeDraftExists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM messages
			WHERE thread_id = $1
			  AND user_id = $2
			  AND is_draft = TRUE
			  AND COALESCE(send_status, 'draft') IN ('draft', 'failed')
		)
	`, threadID, userID).Scan(&activeDraftExists); err != nil {
		return nil, fmt.Errorf("mail.SaveAIPreDraft: check existing draft: %w", err)
	}
	if activeDraftExists {
		return nil, nil
	}

	var draftID uuid.UUID
	var updatedAt time.Time
	now := dbx.NowUTC()
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (
			id, user_id, account_id, thread_id, folder_id,
			in_reply_to, references_ids,
			from_name, from_email, from_alias, to_json, cc_json, bcc_json,
			subject, snippet, body_text, body_html_clean, search_text,
			is_read, is_draft, is_ai_predraft, send_status, attachment_ids, sent_at, received_at
		)
		VALUES (
			$1, $2, $3, $4, $5,
			$6, $7,
			$8, $9, '', $10, $11, $12,
			$13, $14, $15, $16, $17,
			TRUE, TRUE, TRUE, 'draft', $18, $19, $19
		)
		RETURNING id, sent_at
	`,
		uuid.New(), userID, accountID, threadID, folderID,
		normReply, refs,
		fromName, fromEmail, json.RawMessage(toJSON), emptyAddrsJSON, emptyAddrsJSON,
		subject, snippet, bodyText, cleanHTML, searchText,
		attIDs, now,
	).Scan(&draftID, &updatedAt)
	if err != nil {
		return nil, fmt.Errorf("mail.SaveAIPreDraft: insert message: %w", err)
	}

	if err := recomputeThreadTx(ctx, tx, threadID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_id":  threadID,
			"thread_ids": []uuid.UUID{threadID},
			"draft_id":   draftID,
			"action":     "ai_predraft",
		})
	}

	return &Draft{
		ID:            draftID,
		AccountID:     accountID,
		ThreadID:      threadID,
		To:            toAddrs,
		Cc:            []Address{},
		Bcc:           []Address{},
		Subject:       subject,
		BodyHTML:      cleanHTML,
		BodyText:      bodyText,
		InReplyTo:     normReply,
		References:    refs,
		AttachmentIDs: attIDs,
		Attachments:   []AttachmentMeta{},
		SendStatus:    "draft",
		IsAIPreDraft:  true,
		UpdatedAt:     updatedAt,
	}, nil
}
