package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/dbx"
	"bryfo/internal/storage"

	"github.com/emersion/go-imap/v2"
	"github.com/google/uuid"
)

type UploadedBlob struct {
	ID          uuid.UUID `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
}

type DraftInput struct {
	AccountID     uuid.UUID   `json:"account_id"`
	ThreadID      *uuid.UUID  `json:"thread_id,omitempty"`
	FromAlias     string      `json:"from_alias,omitempty"`
	To            []string    `json:"to"`
	Cc            []string    `json:"cc"`
	Bcc           []string    `json:"bcc"`
	Subject       string      `json:"subject"`
	BodyHTML      string      `json:"body_html"`
	BodyText      string      `json:"body_text"`
	InReplyTo     string      `json:"in_reply_to"`
	References    []string    `json:"references"`
	AttachmentIDs []uuid.UUID `json:"attachment_ids"`
}

type CreateDraftInput = DraftInput
type UpdateDraftInput = DraftInput

type Draft struct {
	ID            uuid.UUID        `json:"id"`
	AccountID     uuid.UUID        `json:"account_id"`
	ThreadID      uuid.UUID        `json:"thread_id"`
	FromAlias     string           `json:"from_alias,omitempty"`
	To            []Address        `json:"to"`
	Cc            []Address        `json:"cc"`
	Bcc           []Address        `json:"bcc"`
	Subject       string           `json:"subject"`
	BodyHTML      string           `json:"body_html"`
	BodyText      string           `json:"body_text"`
	InReplyTo     string           `json:"in_reply_to,omitempty"`
	References    []string         `json:"references,omitempty"`
	AttachmentIDs []uuid.UUID      `json:"attachment_ids"`
	Attachments   []AttachmentMeta `json:"attachments"`
	SendStatus    string           `json:"send_status"`
	SendError     *string          `json:"send_error,omitempty"`
	IsAIPreDraft  bool             `json:"is_ai_predraft"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

type ScheduledMessage struct {
	ID              uuid.UUID  `json:"id"`
	AccountID       uuid.UUID  `json:"account_id"`
	AccountEmail    string     `json:"account_email"`
	To              []Address  `json:"to"`
	Subject         string     `json:"subject"`
	Snippet         string     `json:"snippet"`
	SendStatus      string     `json:"send_status"`
	ScheduledSendAt *time.Time `json:"scheduled_send_at,omitempty"`
	SendError       *string    `json:"send_error,omitempty"`
}

type UpdateAccountInput struct {
	DisplayName            *string  `json:"display_name,omitempty"`
	ColorHex               *string  `json:"color_hex,omitempty"`
	Password               *string  `json:"password,omitempty"`
	ServerSavesSent        *bool    `json:"server_saves_sent,omitempty"`
	Paused                 *bool    `json:"paused,omitempty"`
	ForbiddenManagedFields []string `json:"-"`
}

type ScheduleEnqueuer interface {
	EnqueueSnoozeWakeup(ctx context.Context, userID, threadID uuid.UUID, wakeupAt time.Time) error
	EnqueueFollowupWakeup(ctx context.Context, userID, threadID uuid.UUID, followupAt time.Time) error
	EnqueueScheduledSend(ctx context.Context, userID, messageID uuid.UUID, sendAt time.Time) error
	EnqueueBackfill(ctx context.Context, userID, accountID uuid.UUID) error
}

func (s *Service) enqueueFollowupWakeupTask(ctx context.Context, userID, threadID uuid.UUID, followupAt time.Time) error {
	if s == nil || s.scheduler == nil || threadID == uuid.Nil || followupAt.IsZero() {
		return nil
	}
	return s.scheduler.EnqueueFollowupWakeup(ctx, userID, threadID, followupAt.UTC())
}

// TokenScheduleEnqueuer is optionally implemented by queue.Client to support unique per-schedule
// TaskIDs ("sched_send:" + scheduleToken) and active cancellation of superseded scheduled tasks.
type TokenScheduleEnqueuer interface {
	EnqueueScheduledSendWithToken(ctx context.Context, userID, messageID uuid.UUID, scheduleToken string, sendAt time.Time) error
	CancelScheduledSendTask(ctx context.Context, scheduleToken string, messageID uuid.UUID) error
}

func (s *Service) enqueueScheduledSendTask(ctx context.Context, userID, messageID uuid.UUID, scheduleToken string, sendAt time.Time) error {
	if s == nil || s.scheduler == nil {
		return nil
	}
	if ts, ok := s.scheduler.(TokenScheduleEnqueuer); ok {
		return ts.EnqueueScheduledSendWithToken(ctx, userID, messageID, scheduleToken, sendAt)
	}
	return s.scheduler.EnqueueScheduledSend(ctx, userID, messageID, sendAt)
}

func (s *Service) cancelScheduledSendTask(ctx context.Context, scheduleToken string, messageID uuid.UUID) {
	if s == nil || s.scheduler == nil {
		return
	}
	if ts, ok := s.scheduler.(TokenScheduleEnqueuer); ok {
		_ = ts.CancelScheduledSendTask(ctx, scheduleToken, messageID)
	}
}

func (s *Service) cancelUndoSendTaskByToken(ctx context.Context, undoToken string) {
	tok := strings.TrimSpace(undoToken)
	if s == nil || tok == "" {
		return
	}
	if s.rdb != nil {
		_ = s.rdb.Del(ctx, "undo_send:"+tok).Err()
	}
	if s.undoEnqueuer != nil {
		_ = s.undoEnqueuer.CancelUndoSendTask(ctx, tok)
	}
}

func (s *Service) SetScheduleEnqueuer(enq ScheduleEnqueuer) {
	s.scheduler = enq
}

func (s *Service) SetIngestHook(fn func(ctx context.Context, evt IngestEvent)) {
	s.onIngested = fn
}

type IngestEvent struct {
	OTPCode    string
	LiveOTP    bool
	UserID     uuid.UUID
	AccountID  uuid.UUID
	ThreadID   uuid.UUID
	MessageID  uuid.UUID
	FolderRole string
	FromEmail  string
	Subject    string
	Snippet    string
	BodyText   string
	IsNew      bool
	IsRead     bool
	SkipAI     bool
}

type BackfillResult struct {
	Fetched    int    `json:"fetched"`
	HasMore    bool   `json:"has_more"`
	FolderRole string `json:"folder_role"`
	OldestUID  int64  `json:"oldest_uid"`
}

func (s *Service) UploadAttachment(ctx context.Context, userID uuid.UUID, filename, contentType string, data []byte) (*UploadedBlob, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("mail.UploadAttachment: empty file")
	}
	if len(data) > 25<<20 {
		return nil, fmt.Errorf("mail.UploadAttachment: file exceeds 25MB limit")
	}
	if strings.TrimSpace(filename) == "" {
		filename = "attachment.bin"
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}

	if s.quotaChecker != nil {
		if err := s.quotaChecker(ctx, userID, int64(len(data))); err != nil {
			return nil, err
		}
	}

	blobKey, err := s.blobs.Put(userID.String(), "upload", data)
	if err != nil {
		return nil, err
	}

	var out UploadedBlob
	err = s.db.QueryRow(ctx, `
		INSERT INTO upload_blobs (id, user_id, filename, content_type, size_bytes, blob_key, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, filename, content_type, size_bytes
	`, uuid.New(), userID, filename, contentType, int64(len(data)), blobKey, dbx.NowUTC()).Scan(
		&out.ID, &out.Filename, &out.ContentType, &out.SizeBytes,
	)
	if err != nil {
		_ = s.blobs.Delete(blobKey)
		return nil, fmt.Errorf("mail.UploadAttachment: db insert: %w", err)
	}
	s.addUserStorageBytes(ctx, userID, int64(len(data)))
	return &out, nil
}

func (s *Service) checkOutgoingAttachmentSize(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) error {
	if s.db == nil || len(ids) == 0 {
		return nil
	}
	inClause, idArgs, _ := inUUIDClause(s.db.Dialect(), "id", 2, ids)
	var totalBytes int64
	if err := s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(size_bytes), 0)
		FROM upload_blobs
		WHERE user_id = $1 AND `+inClause+`
	`, append([]any{userID}, idArgs...)...).Scan(&totalBytes); err != nil {
		return fmt.Errorf("mail.checkOutgoingAttachmentSize: %w", err)
	}
	if totalBytes > maxTotalOutgoingAttachmentBytes {
		return ErrAttachmentTooLarge
	}
	return nil
}

// buildOutgoingSearchText enriches messages.search_text for drafts, undo-send, scheduled-send,
// and instant-sent emails with uploaded attachment filenames and bounded <= 2 MiB extracted text.
func (s *Service) buildOutgoingSearchText(
	ctx context.Context,
	userID uuid.UUID,
	subject string,
	from Address,
	to []Address,
	bodyText string,
	uploadIDs []uuid.UUID,
	extraAtts []OutgoingAttachment,
) string {
	if len(uploadIDs) == 0 && len(extraAtts) == 0 {
		return buildSearchText(subject, from, to, bodyText)
	}
	remaining := MaxAttachmentSearchTextRunes
	var attNames []string
	var attTexts []string

	if s.db != nil && len(uploadIDs) > 0 {
		inClause, idArgs, _ := inUUIDClause(s.db.Dialect(), "id", 2, uploadIDs)
		rows, err := s.db.Query(ctx, `
			SELECT filename, content_type, size_bytes, blob_key
			FROM upload_blobs
			WHERE user_id = $1 AND `+inClause+`
		`, append([]any{userID}, idArgs...)...)
		if err == nil {
			for rows.Next() {
				var fname, ctype, bkey string
				var sz int64
				if rows.Scan(&fname, &ctype, &sz, &bkey) != nil {
					continue
				}
				attNames = append(attNames, fname)
				if s.blobs != nil && bkey != "" && ShouldExtractAttachmentText(false, false, sz) && remaining > 0 {
					if rc, oErr := s.blobs.Open(bkey); oErr == nil {
						data, rErr := io.ReadAll(io.LimitReader(rc, MaxExtractableAttachmentBytes+1))
						_ = rc.Close()
						if rErr == nil && len(data) <= MaxExtractableAttachmentBytes {
							ext := truncateSearchRunes(ExtractAttachmentSearchText(fname, ctype, data), remaining)
							remaining -= utf8.RuneCountInString(ext)
							if ext != "" {
								attTexts = append(attTexts, ext)
							}
						}
					}
				}
			}
			rows.Close()
		}
	}
	for _, ea := range extraAtts {
		if ea.IsInline {
			continue
		}
		attNames = append(attNames, ea.Filename)
		if ShouldExtractAttachmentText(false, false, int64(len(ea.Data))) && remaining > 0 {
			ext := truncateSearchRunes(ExtractAttachmentSearchText(ea.Filename, ea.ContentType, ea.Data), remaining)
			remaining -= utf8.RuneCountInString(ext)
			if ext != "" {
				attTexts = append(attTexts, ext)
			}
		}
	}
	return BuildSearchTextWithAttachments(subject, from, to, bodyText, attNames, attTexts)
}

func (s *Service) loadOutgoingAttachments(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) ([]OutgoingAttachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	inClause, idArgs, _ := inUUIDClause(s.db.Dialect(), "id", 2, ids)
	rows, err := s.db.Query(ctx, `
		SELECT filename, content_type, blob_key, size_bytes
		FROM upload_blobs
		WHERE user_id = $1 AND `+inClause+`
	`, append([]any{userID}, idArgs...)...)
	if err != nil {
		return nil, fmt.Errorf("mail.loadOutgoingAttachments: %w", err)
	}
	defer rows.Close()

	var totalBytes int64
	out := make([]OutgoingAttachment, 0, len(ids))
	for rows.Next() {
		var name, ctype, key string
		var sz int64
		if err := rows.Scan(&name, &ctype, &key, &sz); err != nil {
			return nil, err
		}
		if sz > 0 && totalBytes+sz > maxTotalOutgoingAttachmentBytes {
			return nil, ErrAttachmentTooLarge
		}
		rc, err := s.blobs.Open(key)
		if err != nil {
			return nil, err
		}
		remaining := maxTotalOutgoingAttachmentBytes - totalBytes
		data, err := io.ReadAll(io.LimitReader(rc, remaining+1))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		totalBytes += int64(len(data))
		if totalBytes > maxTotalOutgoingAttachmentBytes {
			return nil, ErrAttachmentTooLarge
		}
		out = append(out, OutgoingAttachment{Filename: name, ContentType: ctype, Data: data})
	}
	return out, rows.Err()
}

func (s *Service) ensureLocalFolder(ctx context.Context, userID, accountID uuid.UUID, role, defaultPath, displayName string) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT id FROM folders
		WHERE user_id = $1 AND account_id = $2 AND role = $3
		LIMIT 1
	`, userID, accountID, role).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !dbx.IsNoRows(err) {
		return uuid.Nil, err
	}
	err = s.db.QueryRow(ctx, `
		INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (account_id, remote_path) DO UPDATE SET role = EXCLUDED.role
		RETURNING id
	`, uuid.New(), userID, accountID, defaultPath, displayName, role).Scan(&id)
	return id, err
}

func toAddressSliceFromStrings(list []string) []Address {
	out := make([]Address, 0, len(list))
	for _, raw := range list {
		raw = strings.TrimSpace(raw)
		if raw != "" {
			out = append(out, Address{Email: strings.ToLower(raw)})
		}
	}
	return out
}

func normalizeOutgoingRefs(inReplyTo string, references []string) (string, []string) {
	normReply := NormalizeMessageID(inReplyTo)
	normRefs := make([]string, 0, len(references))
	seen := make(map[string]struct{}, len(references))
	for _, r := range references {
		nr := NormalizeMessageID(r)
		if nr == "" {
			continue
		}
		if _, dup := seen[nr]; dup {
			continue
		}
		seen[nr] = struct{}{}
		normRefs = append(normRefs, nr)
	}
	return normReply, normRefs
}

// lookupExistingReplyThreadTx finds an existing tenant-owned thread for an outgoing reply
// using In-Reply-To / References message IDs (or derived msg: thread_key).
func lookupExistingReplyThreadTx(ctx context.Context, tx dbx.Tx, userID, accountID uuid.UUID, inReplyTo string, references []string) (uuid.UUID, error) {
	normReply, normRefs := normalizeOutgoingRefs(inReplyTo, references)
	candidates := CollectCandidateRefIDs("", normReply, normRefs)
	if len(candidates) == 0 {
		return uuid.Nil, nil
	}
	inClause, refArgs, _ := inStringClause(tx.Dialect(), "rfc_message_id", 3, candidates)
	qArgs := make([]any, 0, 2+len(refArgs))
	qArgs = append(qArgs, userID, accountID)
	qArgs = append(qArgs, refArgs...)
	var threadID uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT thread_id FROM messages
		WHERE user_id = $1 AND account_id = $2 AND `+inClause+`
		ORDER BY sent_at DESC
		LIMIT 1
	`, qArgs...).Scan(&threadID)
	if err == nil && threadID != uuid.Nil {
		return threadID, nil
	}
	if err != nil && !dbx.IsNoRows(err) {
		return uuid.Nil, err
	}
	derivedKey := DeriveThreadKey("", normReply, normRefs, "")
	if strings.HasPrefix(derivedKey, "msg:") {
		err = tx.QueryRow(ctx, `
			SELECT id FROM threads
			WHERE user_id = $1 AND account_id = $2 AND thread_key = $3
			LIMIT 1
		`, userID, accountID, derivedKey).Scan(&threadID)
		if err == nil && threadID != uuid.Nil {
			return threadID, nil
		}
		if err != nil && !dbx.IsNoRows(err) {
			return uuid.Nil, err
		}
	}
	return uuid.Nil, nil
}

// resolveOutgoingThreadTx links a reply to its existing conversation thread when InReplyTo/References
// match an existing message on the same account, or creates a new thread when starting a new conversation.
func resolveOutgoingThreadTx(
	ctx context.Context,
	tx dbx.Tx,
	userID, accountID uuid.UUID,
	fromName, fromEmail, subject, snippet, inReplyTo string,
	references []string,
	fallbackPrefix string,
) (uuid.UUID, error) {
	existingThreadID, err := lookupExistingReplyThreadTx(ctx, tx, userID, accountID, inReplyTo, references)
	if err != nil {
		return uuid.Nil, err
	}
	if existingThreadID != uuid.Nil {
		return existingThreadID, nil
	}

	normReply, normRefs := normalizeOutgoingRefs(inReplyTo, references)
	threadKey := fallbackPrefix + ":" + uuid.NewString()
	if normReply != "" || len(normRefs) > 0 {
		derived := DeriveThreadKey("", normReply, normRefs, subject)
		if strings.HasPrefix(derived, "msg:") {
			threadKey = derived
		}
	}
	partJSON, _ := json.Marshal([]Address{{Name: fromName, Email: fromEmail}})
	now := dbx.NowUTC()
	var threadID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO threads (
			id, user_id, account_id, thread_key, subject, snippet,
			participants_json, primary_sender, primary_role, last_message_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'drafts', $9, $9, $9)
		ON CONFLICT (account_id, thread_key) DO UPDATE
			SET thread_key = EXCLUDED.thread_key
		RETURNING id
	`, uuid.New(), userID, accountID, threadKey, subject, snippet, json.RawMessage(partJSON), fromEmail, now).Scan(&threadID)
	if err != nil {
		return uuid.Nil, err
	}
	return threadID, nil
}

func validateThreadOwnershipTx(ctx context.Context, tx dbx.Tx, threadID, userID, accountID uuid.UUID) error {
	var one int
	err := tx.QueryRow(ctx, `
		SELECT 1 FROM threads
		WHERE id = $1 AND user_id = $2 AND account_id = $3
	`, threadID, userID, accountID).Scan(&one)
	if dbx.IsNoRows(err) {
		return ErrNotFound
	}
	return err
}

func cleanupOrRecomputeThreadTx(ctx context.Context, tx dbx.Tx, userID, threadID uuid.UUID) error {
	if threadID == uuid.Nil {
		return nil
	}
	var remain int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1 AND user_id = $2`, threadID, userID).Scan(&remain); err == nil && remain == 0 {
		_, _ = tx.Exec(ctx, `DELETE FROM threads WHERE id = $1 AND user_id = $2`, threadID, userID)
		return nil
	}
	return recomputeThreadTx(ctx, tx, threadID)
}

func (s *Service) CreateDraft(ctx context.Context, userID uuid.UUID, in DraftInput) (*Draft, error) {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return nil, err
	}
	acc, _, err := s.GetAccountWithSecret(ctx, userID, in.AccountID)
	if err != nil {
		return nil, err
	}
	fromEmail, err := resolveSendFromEmail(acc, in.FromAlias)
	if err != nil {
		return nil, err
	}
	cleanAlias := strings.ToLower(strings.TrimSpace(in.FromAlias))

	folderID, err := s.ensureLocalFolder(ctx, userID, acc.ID, "drafts", "Drafts", "Drafts")
	if err != nil {
		return nil, fmt.Errorf("mail.CreateDraft: ensure drafts folder: %w", err)
	}

	toAddrs := toAddressSliceFromStrings(in.To)
	ccAddrs := toAddressSliceFromStrings(in.Cc)
	bccAddrs := toAddressSliceFromStrings(in.Bcc)
	toJSON, _ := json.Marshal(toAddrs)
	ccJSON, _ := json.Marshal(ccAddrs)
	bccJSON, _ := json.Marshal(bccAddrs)

	cleanHTML := SanitizeEmailHTML(in.BodyHTML)
	snippet := buildSnippet(in.BodyText, cleanHTML)
	normReply, refs := normalizeOutgoingRefs(in.InReplyTo, in.References)
	attIDs := in.AttachmentIDs
	if attIDs == nil {
		attIDs = []uuid.UUID{}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var threadID uuid.UUID
	if in.ThreadID != nil && *in.ThreadID != uuid.Nil {
		if err := validateThreadOwnershipTx(ctx, tx, *in.ThreadID, userID, acc.ID); err != nil {
			return nil, err
		}
		threadID = *in.ThreadID
	} else {
		threadID, err = resolveOutgoingThreadTx(ctx, tx, userID, acc.ID, acc.DisplayName, fromEmail, in.Subject, snippet, normReply, refs, "draft")
		if err != nil {
			return nil, fmt.Errorf("mail.CreateDraft: resolve thread: %w", err)
		}
	}

	searchBody := effectiveSearchBodyText(in.BodyText, cleanHTML)
	searchText := s.buildOutgoingSearchText(ctx, userID, in.Subject, Address{Name: acc.DisplayName, Email: fromEmail}, toAddrs, searchBody, attIDs, nil)
	var draftID uuid.UUID
	var updatedAt time.Time
	now := dbx.NowUTC()
	err = tx.QueryRow(ctx, `
		INSERT INTO messages (
			id, user_id, account_id, thread_id, folder_id,
			in_reply_to, references_ids,
			from_name, from_email, from_alias, to_json, cc_json, bcc_json,
			subject, snippet, body_text, body_html_clean, search_text,
			is_read, is_draft, send_status, attachment_ids, sent_at, received_at
		)
		VALUES (
			$1,$2,$3,$4,$5,
			$6,$7,
			$8,$9,$10,$11,$12,$13,
			$14,$15,$16,$17,$18,
			TRUE, TRUE, 'draft', $19, $20, $20
		)
		RETURNING id, received_at
	`,
		uuid.New(), userID, acc.ID, threadID, folderID,
		normReply, refs,
		acc.DisplayName, fromEmail, cleanAlias, json.RawMessage(toJSON), json.RawMessage(ccJSON), json.RawMessage(bccJSON),
		in.Subject, snippet, in.BodyText, cleanHTML, searchText,
		attIDs, now,
	).Scan(&draftID, &updatedAt)
	if err != nil {
		return nil, fmt.Errorf("mail.CreateDraft: insert message: %w", err)
	}

	if err := recomputeThreadTx(ctx, tx, threadID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	outSlice := []Draft{{
		ID:            draftID,
		AccountID:     acc.ID,
		ThreadID:      threadID,
		FromAlias:     cleanAlias,
		To:            toAddrs,
		Cc:            ccAddrs,
		Bcc:           bccAddrs,
		Subject:       in.Subject,
		BodyHTML:      cleanHTML,
		BodyText:      in.BodyText,
		InReplyTo:     normReply,
		References:    refs,
		AttachmentIDs: attIDs,
		Attachments:   []AttachmentMeta{},
		SendStatus:    "draft",
		UpdatedAt:     updatedAt,
	}}
	s.hydrateDraftSliceAttachments(ctx, userID, outSlice)
	return &outSlice[0], nil
}

func (s *Service) UpdateDraft(ctx context.Context, userID, draftID uuid.UUID, in DraftInput) (*Draft, error) {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return nil, err
	}
	toAddrs := toAddressSliceFromStrings(in.To)
	ccAddrs := toAddressSliceFromStrings(in.Cc)
	bccAddrs := toAddressSliceFromStrings(in.Bcc)
	toJSON, _ := json.Marshal(toAddrs)
	ccJSON, _ := json.Marshal(ccAddrs)
	bccJSON, _ := json.Marshal(bccAddrs)
	cleanHTML := SanitizeEmailHTML(in.BodyHTML)
	snippet := buildSnippet(in.BodyText, cleanHTML)
	attIDs := in.AttachmentIDs
	if attIDs == nil {
		attIDs = []uuid.UUID{}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var accID, oldThreadID uuid.UUID
	var fromName, fromEmail, curAlias, curInReplyTo, prevSchedToken, prevUndoToken string
	var curRefs []string
	var prevAttIDs []uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT account_id, thread_id, from_name, from_email, COALESCE(from_alias, ''),
		       COALESCE(in_reply_to, ''), references_ids, attachment_ids,
		       COALESCE(schedule_token, ''), COALESCE(undo_token, '')
		FROM messages
		WHERE id = $1 AND user_id = $2 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed')`+tx.Dialect().ForUpdate(),
		draftID, userID).Scan(
		&accID, &oldThreadID, &fromName, &fromEmail, &curAlias,
		&curInReplyTo, &curRefs, &prevAttIDs,
		&prevSchedToken, &prevUndoToken,
	)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.UpdateDraft: lock draft: %w", err)
	}

	cleanAlias := strings.ToLower(strings.TrimSpace(in.FromAlias))
	if acc, _, accErr := s.GetAccountWithSecret(ctx, userID, accID); accErr == nil && acc != nil {
		resolvedFrom, aliasErr := resolveSendFromEmail(acc, in.FromAlias)
		if aliasErr != nil {
			return nil, aliasErr
		}
		fromEmail = resolvedFrom
		fromName = acc.DisplayName
	} else if cleanAlias == "" {
		cleanAlias = curAlias
	}

	targetThreadID := oldThreadID
	if in.ThreadID != nil && *in.ThreadID != uuid.Nil {
		if err := validateThreadOwnershipTx(ctx, tx, *in.ThreadID, userID, accID); err != nil {
			return nil, err
		}
		targetThreadID = *in.ThreadID
	}

	normReply := curInReplyTo
	refs := curRefs
	if in.InReplyTo != "" || in.References != nil {
		normReply, refs = normalizeOutgoingRefs(in.InReplyTo, in.References)
	}
	if refs == nil {
		refs = []string{}
	}

	searchBody := effectiveSearchBodyText(in.BodyText, cleanHTML)
	searchText := s.buildOutgoingSearchText(ctx, userID, in.Subject, Address{Name: fromName, Email: fromEmail}, toAddrs, searchBody, attIDs, nil)
	var updatedAt time.Time
	now := dbx.NowUTC()
	err = tx.QueryRow(ctx, `
		UPDATE messages
		SET thread_id = $1,
		    from_name = $2, from_email = $3, from_alias = $4,
		    to_json = $5, cc_json = $6, bcc_json = $7,
		    in_reply_to = $8, references_ids = $9,
		    subject = $10, snippet = $11, body_text = $12, body_html_clean = $13,
		    search_text = $14, attachment_ids = $15,
		    is_ai_predraft = FALSE,
		    send_status = 'draft', send_error = NULL, scheduled_send_at = NULL, undo_token = NULL, schedule_token = NULL,
		    sent_at = $18
		WHERE id = $16 AND user_id = $17 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed')
		RETURNING sent_at
	`,
		targetThreadID,
		fromName, fromEmail, cleanAlias,
		json.RawMessage(toJSON), json.RawMessage(ccJSON), json.RawMessage(bccJSON),
		normReply, refs,
		in.Subject, snippet, in.BodyText, cleanHTML,
		searchText, attIDs,
		draftID, userID, now,
	).Scan(&updatedAt)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.UpdateDraft: %w", err)
	}

	// Immediately reclaim quota and physical blobs for removed upload_blobs no longer referenced by any message.
	var removedAttIDs []uuid.UUID
	for _, oldID := range prevAttIDs {
		if !slices.Contains(attIDs, oldID) {
			removedAttIDs = append(removedAttIDs, oldID)
		}
	}
	removedBlobKeys, freedBytes := deleteUnreferencedUploadBlobsTx(ctx, tx, userID, removedAttIDs, nil, nil, uuid.Nil)
	if freedBytes > 0 {
		_ = deductUserStorageTx(ctx, tx, userID, freedBytes)
	}

	if oldThreadID != targetThreadID {
		if err := cleanupOrRecomputeThreadTx(ctx, tx, userID, oldThreadID); err != nil {
			return nil, err
		}
	}
	if err := recomputeThreadTx(ctx, tx, targetThreadID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	if len(removedBlobKeys) > 0 {
		s.deleteBlobKeys(removedBlobKeys)
	}
	if prevSchedToken != "" {
		s.cancelScheduledSendTask(ctx, prevSchedToken, draftID)
	}
	if prevUndoToken != "" {
		s.cancelUndoSendTaskByToken(ctx, prevUndoToken)
	}

	if hydrated, hErr := s.loadDraftsByQuery(ctx, userID, `WHERE user_id = $1 AND id = $2 AND is_draft = TRUE`, userID, draftID); hErr == nil && len(hydrated) == 1 {
		return &hydrated[0], nil
	}
	return &Draft{
		ID:            draftID,
		AccountID:     accID,
		ThreadID:      targetThreadID,
		FromAlias:     cleanAlias,
		To:            toAddrs,
		Cc:            ccAddrs,
		Bcc:           bccAddrs,
		Subject:       in.Subject,
		BodyHTML:      cleanHTML,
		BodyText:      in.BodyText,
		InReplyTo:     normReply,
		References:    refs,
		AttachmentIDs: attIDs,
		Attachments:   []AttachmentMeta{},
		SendStatus:    "draft",
		UpdatedAt:     updatedAt,
	}, nil
}

func (s *Service) DeleteDraft(ctx context.Context, userID, draftID uuid.UUID) error {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var threadID uuid.UUID
	var attIDs []uuid.UUID
	var prevSchedToken, prevUndoToken string
	err = tx.QueryRow(ctx, `
		SELECT thread_id, attachment_ids, COALESCE(schedule_token, ''), COALESCE(undo_token, '')
		FROM messages
		WHERE id = $1 AND user_id = $2 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed')`+tx.Dialect().ForUpdate(),
		draftID, userID).Scan(&threadID, &attIDs, &prevSchedToken, &prevUndoToken)
	if dbx.IsNoRows(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("mail.DeleteDraft: lock: %w", err)
	}

	// Collect attachment blobs and freed storage bytes before CASCADE deletes attachment rows.
	blobsToDelete, freedBytes := s.snapshotMessageBlobsAndBytesTx(ctx, tx, userID, []uuid.UUID{draftID})
	tag, err := tx.Exec(ctx, `
		DELETE FROM messages
		WHERE id = $1 AND user_id = $2 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed')
	`, draftID, userID)
	if err != nil {
		return fmt.Errorf("mail.DeleteDraft: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	// Clean up upload_blobs no longer referenced by any remaining message.
	if len(attIDs) > 0 {
		extraKeys, extraFreed := deleteUnreferencedUploadBlobsTx(ctx, tx, userID, attIDs, nil, nil, uuid.Nil)
		blobsToDelete = append(blobsToDelete, extraKeys...)
		freedBytes += extraFreed
	}
	if freedBytes > 0 {
		_ = deductUserStorageTx(ctx, tx, userID, freedBytes)
	}

	// 如果该线程下已无其他消息，一并删除空线程
	var remain int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1 AND user_id = $2`, threadID, userID).Scan(&remain); err == nil && remain == 0 {
		_, _ = tx.Exec(ctx, `DELETE FROM threads WHERE id = $1 AND user_id = $2`, threadID, userID)
	} else {
		_ = recomputeThreadTx(ctx, tx, threadID)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.deleteBlobKeys(blobsToDelete)
	s.cancelScheduledSendTask(ctx, prevSchedToken, draftID)
	if prevUndoToken != "" {
		s.cancelUndoSendTaskByToken(ctx, prevUndoToken)
	}
	return nil
}

func (s *Service) hydrateDraftSliceAttachments(ctx context.Context, userID uuid.UUID, out []Draft) {
	if s == nil || s.db == nil || len(out) == 0 {
		return
	}
	allAttIDs := make([]uuid.UUID, 0)
	seenAtt := make(map[uuid.UUID]struct{})
	draftIDs := make([]uuid.UUID, 0, len(out))
	for i := range out {
		for _, aid := range out[i].AttachmentIDs {
			if _, ok := seenAtt[aid]; !ok {
				seenAtt[aid] = struct{}{}
				allAttIDs = append(allAttIDs, aid)
			}
		}
		draftIDs = append(draftIDs, out[i].ID)
	}

	d := s.db.Dialect()
	if len(allAttIDs) > 0 {
		attByID := make(map[uuid.UUID]AttachmentMeta, len(allAttIDs))
		uClause, uArgs, _ := inUUIDClause(d, "id", 2, allAttIDs)
		if uRows, uErr := s.db.Query(ctx, `
			SELECT id, filename, content_type, size_bytes
			FROM upload_blobs
			WHERE user_id = $1 AND `+uClause+`
		`, append([]any{userID}, uArgs...)...); uErr == nil {
			for uRows.Next() {
				var m AttachmentMeta
				if uRows.Scan(&m.ID, &m.Filename, &m.ContentType, &m.SizeBytes) == nil {
					attByID[m.ID] = m
				}
			}
			uRows.Close()
		}
		for i := range out {
			for _, aid := range out[i].AttachmentIDs {
				if m, ok := attByID[aid]; ok {
					m.MessageID = out[i].ID
					out[i].Attachments = append(out[i].Attachments, m)
				}
			}
		}
	}

	if len(draftIDs) > 0 {
		aClause, aArgs, _ := inUUIDClause(d, "message_id", 2, draftIDs)
		if aRows, aErr := s.db.Query(ctx, `
			SELECT id, message_id, filename, content_type, size_bytes, COALESCE(content_id, ''), is_inline, COALESCE(stored_remotely, FALSE)
			FROM attachments
			WHERE user_id = $1 AND `+aClause+`
			ORDER BY created_at ASC
		`, append([]any{userID}, aArgs...)...); aErr == nil {
			byMsg := make(map[uuid.UUID][]AttachmentMeta)
			for aRows.Next() {
				var a AttachmentMeta
				if aRows.Scan(&a.ID, &a.MessageID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.ContentID, &a.IsInline, &a.StoredRemotely) == nil {
					byMsg[a.MessageID] = append(byMsg[a.MessageID], a)
				}
			}
			aRows.Close()
			for i := range out {
				if extra, ok := byMsg[out[i].ID]; ok {
					out[i].Attachments = append(out[i].Attachments, extra...)
				}
			}
		}
	}
}

func (s *Service) loadDraftsByQuery(ctx context.Context, userID uuid.UUID, tailSQL string, args ...any) ([]Draft, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, account_id, thread_id, COALESCE(from_alias, ''), to_json, cc_json, bcc_json,
		       subject, body_html_clean, body_text,
		       COALESCE(in_reply_to, ''), references_ids,
		       attachment_ids, COALESCE(send_status, 'draft'), send_error, COALESCE(is_ai_predraft, FALSE), sent_at
		FROM messages
		`+tailSQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Draft, 0)
	for rows.Next() {
		var d Draft
		var toRaw, ccRaw, bccRaw []byte
		if err := rows.Scan(
			&d.ID, &d.AccountID, &d.ThreadID, &d.FromAlias, &toRaw, &ccRaw, &bccRaw,
			&d.Subject, &d.BodyHTML, &d.BodyText,
			&d.InReplyTo, &d.References,
			&d.AttachmentIDs, &d.SendStatus, &d.SendError, &d.IsAIPreDraft, &d.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(toRaw, &d.To)
		_ = json.Unmarshal(ccRaw, &d.Cc)
		_ = json.Unmarshal(bccRaw, &d.Bcc)
		if d.To == nil {
			d.To = []Address{}
		}
		if d.Cc == nil {
			d.Cc = []Address{}
		}
		if d.Bcc == nil {
			d.Bcc = []Address{}
		}
		if d.AttachmentIDs == nil {
			d.AttachmentIDs = []uuid.UUID{}
		}
		d.Attachments = make([]AttachmentMeta, 0)
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.hydrateDraftSliceAttachments(ctx, userID, out)
	return out, nil
}

func (s *Service) GetDraft(ctx context.Context, userID, draftID uuid.UUID) (*Draft, error) {
	if s == nil || s.db == nil {
		return nil, ErrNotFound
	}
	out, err := s.loadDraftsByQuery(ctx, userID, `
		WHERE user_id = $1 AND id = $2 AND is_draft = TRUE
	`, userID, draftID)
	if err != nil {
		return nil, fmt.Errorf("mail.GetDraft: %w", err)
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return &out[0], nil
}

func (s *Service) ListDrafts(ctx context.Context, userID uuid.UUID) ([]Draft, error) {
	out, err := s.loadDraftsByQuery(ctx, userID, `
		WHERE user_id = $1 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed')
		ORDER BY sent_at DESC
		LIMIT 100
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ListDrafts: %w", err)
	}
	return out, nil
}

func (s *Service) listThreadDrafts(ctx context.Context, userID, threadID uuid.UUID) ([]Draft, error) {
	return s.loadDraftsByQuery(ctx, userID, `
		WHERE user_id = $1 AND thread_id = $2 AND is_draft = TRUE
		ORDER BY sent_at ASC
	`, userID, threadID)
}

func (s *Service) ScheduleEmail(ctx context.Context, userID uuid.UUID, req SendRequest, sendAt time.Time) (*ScheduledMessage, error) {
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
	scheduleToken := uuid.NewString()

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var msgID, threadID uuid.UUID
	var prevSchedToken, prevUndoToken string
	now := dbx.NowUTC()
	if req.DraftID != nil && *req.DraftID != uuid.Nil {
		var oldThreadID uuid.UUID
		err = tx.QueryRow(ctx, `
			SELECT thread_id, COALESCE(schedule_token, ''), COALESCE(undo_token, '')
			FROM messages
			WHERE id = $1 AND user_id = $2 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed', 'scheduled')`+tx.Dialect().ForUpdate(),
			*req.DraftID, userID).Scan(&oldThreadID, &prevSchedToken, &prevUndoToken)
		if err != nil && !dbx.IsNoRows(err) {
			return nil, fmt.Errorf("mail.ScheduleEmail: lookup draft: %w", err)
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
				    attachment_ids = $17, is_draft = TRUE, is_ai_predraft = FALSE, send_status = 'scheduled',
				    scheduled_send_at = $18, schedule_token = $19, undo_token = NULL, send_error = NULL, sent_at = $22
				WHERE id = $20 AND user_id = $21 AND is_draft = TRUE AND COALESCE(send_status, 'draft') IN ('draft', 'failed', 'scheduled')
				RETURNING id
			`,
				acc.ID, targetThreadID, folderID,
				acc.DisplayName, fromEmail, cleanAlias,
				json.RawMessage(toJSON), json.RawMessage(ccJSON), json.RawMessage(bccJSON),
				normReply, refs,
				req.Subject, snippet, req.BodyText, cleanHTML, searchText,
				attIDs, sendAt.UTC(), scheduleToken, *req.DraftID, userID, now,
			).Scan(&msgID)
			if err != nil && !dbx.IsNoRows(err) {
				return nil, fmt.Errorf("mail.ScheduleEmail: update draft: %w", err)
			}
			if msgID != uuid.Nil {
				threadID = targetThreadID
				if oldThreadID != targetThreadID {
					if err := cleanupOrRecomputeThreadTx(ctx, tx, userID, oldThreadID); err != nil {
						return nil, err
					}
				}
				if err := recomputeThreadTx(ctx, tx, threadID); err != nil {
					return nil, err
				}
			}
		}
	}

	if msgID == uuid.Nil {
		threadID, err = resolveOutgoingThreadTx(ctx, tx, userID, acc.ID, acc.DisplayName, fromEmail, req.Subject, snippet, normReply, refs, "sched")
		if err != nil {
			return nil, fmt.Errorf("mail.ScheduleEmail: resolve thread: %w", err)
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO messages (
				id, user_id, account_id, thread_id, folder_id,
				in_reply_to, references_ids,
				from_name, from_email, from_alias, to_json, cc_json, bcc_json,
				subject, snippet, body_text, body_html_clean, search_text,
				is_read, is_draft, send_status, scheduled_send_at, schedule_token, attachment_ids, sent_at, received_at
			)
			VALUES (
				$1,$2,$3,$4,$5,
				$6,$7,
				$8,$9,$10,$11,$12,$13,
				$14,$15,$16,$17,$18,
				TRUE, TRUE, 'scheduled', $19, $20, $21, $22, $22
			)
			RETURNING id
		`,
			uuid.New(), userID, acc.ID, threadID, folderID,
			normReply, refs,
			acc.DisplayName, fromEmail, cleanAlias, json.RawMessage(toJSON), json.RawMessage(ccJSON), json.RawMessage(bccJSON),
			req.Subject, snippet, req.BodyText, cleanHTML, searchText,
			sendAt.UTC(), scheduleToken, attIDs, now,
		).Scan(&msgID)
		if err != nil {
			return nil, fmt.Errorf("mail.ScheduleEmail: insert message: %w", err)
		}
		if err := recomputeThreadTx(ctx, tx, threadID); err != nil {
			return nil, err
		}
	}
	if req.FollowupAt != nil && !req.FollowupAt.IsZero() && threadID != uuid.Nil {
		if _, err := tx.Exec(ctx, `
			UPDATE threads
			SET followup_at = $1, followup_triggered = FALSE, updated_at = $2
			WHERE id = $3 AND user_id = $4
		`, req.FollowupAt.UTC(), now, threadID, userID); err != nil {
			return nil, fmt.Errorf("mail.ScheduleEmail: set followup: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	if prevSchedToken != "" || (req.DraftID != nil && *req.DraftID == msgID) {
		s.cancelScheduledSendTask(ctx, prevSchedToken, msgID)
	}
	if prevUndoToken != "" {
		s.cancelUndoSendTaskByToken(ctx, prevUndoToken)
	}

	if s.scheduler != nil {
		if err := s.enqueueScheduledSendTask(ctx, userID, msgID, scheduleToken, sendAt); err != nil {
			_, _ = s.db.Exec(ctx, `
				UPDATE messages
				SET send_status = 'draft', scheduled_send_at = NULL, schedule_token = NULL
				WHERE id = $1 AND user_id = $2 AND schedule_token = $3
			`, msgID, userID, scheduleToken)
			return nil, fmt.Errorf("mail.ScheduleEmail: enqueue scheduled send: %w", err)
		}
	}
	if req.FollowupAt != nil && !req.FollowupAt.IsZero() && threadID != uuid.Nil {
		_ = s.enqueueFollowupWakeupTask(ctx, userID, threadID, *req.FollowupAt)
	}

	tUTC := sendAt.UTC()
	return &ScheduledMessage{
		ID:              msgID,
		AccountID:       acc.ID,
		AccountEmail:    acc.Email,
		To:              toAddrs,
		Subject:         req.Subject,
		Snippet:         snippet,
		SendStatus:      "scheduled",
		ScheduledSendAt: &tUTC,
	}, nil
}

func (s *Service) ListScheduledEmails(ctx context.Context, userID uuid.UUID) ([]ScheduledMessage, error) {
	rows, err := s.db.Query(ctx, `
		SELECT m.id, m.account_id, a.email, m.to_json, m.subject, m.snippet,
		       m.send_status, m.scheduled_send_at, m.send_error
		FROM messages m
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE m.user_id = $1 AND m.send_status IN ('scheduled', 'failed')
		ORDER BY m.scheduled_send_at ASC NULLS LAST
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ListScheduledEmails: %w", err)
	}
	defer rows.Close()

	out := make([]ScheduledMessage, 0)
	for rows.Next() {
		var sm ScheduledMessage
		var toRaw []byte
		if err := rows.Scan(&sm.ID, &sm.AccountID, &sm.AccountEmail, &toRaw, &sm.Subject, &sm.Snippet,
			&sm.SendStatus, &sm.ScheduledSendAt, &sm.SendError); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(toRaw, &sm.To)
		out = append(out, sm)
	}
	return out, rows.Err()
}

func (s *Service) CancelScheduledEmail(ctx context.Context, userID, messageID uuid.UUID) error {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	var threadID uuid.UUID
	var prevSchedToken string
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mail.CancelScheduledEmail: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	err = tx.QueryRow(ctx, `
		SELECT thread_id, COALESCE(schedule_token, '')
		FROM messages
		WHERE id = $1 AND user_id = $2 AND send_status = 'scheduled'`+tx.Dialect().ForUpdate(),
		messageID, userID).Scan(&threadID, &prevSchedToken)
	if dbx.IsNoRows(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("mail.CancelScheduledEmail: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE messages
		SET send_status = 'draft', scheduled_send_at = NULL, schedule_token = NULL
		WHERE id = $1 AND user_id = $2
	`, messageID, userID); err != nil {
		return fmt.Errorf("mail.CancelScheduledEmail: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("mail.CancelScheduledEmail: commit: %w", err)
	}

	s.cancelScheduledSendTask(ctx, prevSchedToken, messageID)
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
	if s.hub != nil && threadID != uuid.Nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_ids": []uuid.UUID{threadID},
			"draft_id":   messageID,
			"action":     "schedule_cancelled",
		})
	}
	return nil
}

func (s *Service) handleDeferredSendFailure(ctx context.Context, userID, accID, threadID, messageID uuid.UUID, subject string, sendErr error) {
	now := dbx.NowUTC()
	if errors.Is(sendErr, ErrUserDisabled) {
		const cancelReason = "cancelled: account disabled"
		tx, txErr := s.db.Begin(ctx)
		if txErr == nil {
			tag, uErr := tx.Exec(ctx, `
				UPDATE messages
				SET is_draft = TRUE,
				    send_status = 'draft',
				    scheduled_send_at = NULL,
				    undo_token = NULL,
				    schedule_token = NULL,
				    send_error = $1,
				    sent_at = $4
				WHERE id = $2 AND user_id = $3 AND is_draft = TRUE AND send_status = 'sending'
			`, cancelReason, messageID, userID, now)
			if uErr == nil && tag.RowsAffected() > 0 {
				_ = recomputeThreadTx(ctx, tx, threadID)
			}
			_ = tx.Commit(ctx)
		} else {
			_, _ = s.db.Exec(ctx, `
				UPDATE messages
				SET is_draft = TRUE, send_status = 'draft', scheduled_send_at = NULL, undo_token = NULL, schedule_token = NULL, send_error = $1, sent_at = $4
				WHERE id = $2 AND user_id = $3 AND is_draft = TRUE AND send_status = 'sending'
			`, cancelReason, messageID, userID, now)
		}
		return
	}

	errMsg := sendErr.Error()
	updated := false
	tx, txErr := s.db.Begin(ctx)
	if txErr == nil {
		tag, uErr := tx.Exec(ctx, `
			UPDATE messages
			SET is_draft = TRUE,
			    send_status = 'failed',
			    send_error = $1,
			    undo_token = NULL,
			    schedule_token = NULL,
			    sent_at = $4
			WHERE id = $2 AND user_id = $3 AND is_draft = TRUE AND send_status = 'sending'
		`, errMsg, messageID, userID, now)
		if uErr == nil && tag.RowsAffected() > 0 {
			updated = true
			_ = recomputeThreadTx(ctx, tx, threadID)
		}
		_ = tx.Commit(ctx)
	} else {
		tag, uErr := s.db.Exec(ctx, `
			UPDATE messages
			SET is_draft = TRUE, send_status = 'failed', send_error = $1, undo_token = NULL, schedule_token = NULL, sent_at = $4
			WHERE id = $2 AND user_id = $3 AND is_draft = TRUE AND send_status = 'sending'
		`, errMsg, messageID, userID, now)
		updated = uErr == nil && tag.RowsAffected() > 0
	}
	if updated && s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "mail.send_failed", map[string]any{
			"message_id": messageID,
			"draft_id":   messageID,
			"thread_id":  threadID,
			"account_id": accID,
			"subject":    subject,
			"error":      errMsg,
		})
	}
}

func inferBlobSHAFromKey(blobKey string) string {
	if strings.HasPrefix(blobKey, "sha256/") {
		base := path.Base(blobKey)
		if len(base) == 64 {
			return base
		}
	}
	return ""
}

// handoffUploadBlobsToAttachmentsTx promotes a message's upload_blobs (and any inline ExtraAttachments)
// into permanent rows in `attachments`. Must be called AFTER `messages.attachment_ids` on messageID has
// been cleared to `{}` inside `tx` so unreferenced `upload_blobs` rows can be atomically deleted with
// zero net ref_count or quota drift (`-1 upload_blobs + 1 attachments == 0`).
func (s *Service) handoffUploadBlobsToAttachmentsTx(
	ctx context.Context,
	tx dbx.Tx,
	userID, messageID uuid.UUID,
	uploadIDs []uuid.UUID,
	extraAtts []OutgoingAttachment,
	writtenBlobs *[]string,
) (int64, error) {
	var addedStorageBytes int64
	partIdx := 0
	remainingAttRunes := MaxAttachmentSearchTextRunes
	var attNames []string
	var attTexts []string
	now := dbx.NowUTC()

	if len(uploadIDs) > 0 {
		type ubMeta struct {
			id          uuid.UUID
			filename    string
			contentType string
			sizeBytes   int64
			blobKey     string
		}
		byID := make(map[uuid.UUID]ubMeta, len(uploadIDs))
		uClause, uArgs, _ := inUUIDClause(tx.Dialect(), "id", 2, uploadIDs)
		uRows, err := tx.Query(ctx, `
			SELECT id, filename, content_type, size_bytes, blob_key
			FROM upload_blobs
			WHERE user_id = $1 AND `+uClause+tx.Dialect().ForUpdate(),
			append([]any{userID}, uArgs...)...)
		if err != nil {
			return 0, fmt.Errorf("lookup upload_blobs for attachment handoff: %w", err)
		}
		for uRows.Next() {
			var m ubMeta
			if uRows.Scan(&m.id, &m.filename, &m.contentType, &m.sizeBytes, &m.blobKey) == nil {
				byID[m.id] = m
			}
		}
		uRows.Close()

		stillReferenced := collectReferencedUploadBlobIDsTx(ctx, tx, userID, nil, nil, uuid.Nil)

		seen := make(map[uuid.UUID]struct{}, len(uploadIDs))
		for _, uid := range uploadIDs {
			if _, dup := seen[uid]; dup {
				continue
			}
			seen[uid] = struct{}{}
			ub, ok := byID[uid]
			if !ok || ub.blobKey == "" {
				continue
			}

			// Attempt zero-copy ownership transfer: delete upload_blob if no other message still references it.
			var deletedCount int64
			if _, stillUsed := stillReferenced[ub.id]; !stillUsed {
				delTag, dErr := tx.Exec(ctx, `
					DELETE FROM upload_blobs
					WHERE user_id = $1 AND id = $2
				`, userID, ub.id)
				if dErr != nil {
					return 0, fmt.Errorf("consume upload_blob %s: %w", ub.id, dErr)
				}
				deletedCount = delTag.RowsAffected()
			}

			attBlobKey := ub.blobKey
			attSHA := inferBlobSHAFromKey(ub.blobKey)
			var rawAttBytes []byte
			if deletedCount == 0 {
				// Another draft still references this upload_blob; create an independent reference in blobs.
				if s.blobs != nil {
					rc, oErr := s.blobs.Open(ub.blobKey)
					if oErr != nil {
						return 0, fmt.Errorf("open shared upload_blob %s: %w", ub.id, oErr)
					}
					data, rErr := io.ReadAll(io.LimitReader(rc, maxTotalOutgoingAttachmentBytes+1))
					_ = rc.Close()
					if rErr != nil {
						return 0, fmt.Errorf("read shared upload_blob %s: %w", ub.id, rErr)
					}
					newKey, pErr := s.blobs.Put(userID.String(), "att", data)
					if pErr != nil {
						return 0, fmt.Errorf("duplicate shared upload_blob %s: %w", ub.id, pErr)
					}
					*writtenBlobs = append(*writtenBlobs, newKey)
					attBlobKey = newKey
					attSHA = storage.SHA256Hex(data)
					addedStorageBytes += int64(len(data))
					rawAttBytes = data
				}
			} else if s.blobs != nil && ShouldExtractAttachmentText(false, false, ub.sizeBytes) {
				if rc, oErr := s.blobs.Open(ub.blobKey); oErr == nil {
					data, rErr := io.ReadAll(io.LimitReader(rc, MaxExtractableAttachmentBytes+1))
					_ = rc.Close()
					if rErr == nil && len(data) <= MaxExtractableAttachmentBytes {
						rawAttBytes = data
					}
				}
			}

			extText := ""
			if len(rawAttBytes) > 0 && ShouldExtractAttachmentText(false, false, int64(len(rawAttBytes))) && remainingAttRunes > 0 {
				extText = truncateSearchRunes(ExtractAttachmentSearchText(ub.filename, ub.contentType, rawAttBytes), remainingAttRunes)
				remainingAttRunes -= utf8.RuneCountInString(extText)
			}
			attNames = append(attNames, ub.filename)
			if extText != "" {
				attTexts = append(attTexts, extText)
			}

			partSpec := fmt.Sprintf("idx:%d:%s", partIdx, ub.filename)
			partIdx++
			if _, iErr := tx.Exec(ctx, `
				INSERT INTO attachments (
					id, user_id, message_id, filename, content_type, size_bytes, content_id, is_inline,
					blob_key, blob_sha256, stored_remotely, imap_part_spec, extracted_text, created_at
				)
				VALUES ($1, $2, $3, $4, $5, $6, '', FALSE, $7, NULLIF($8, ''), FALSE, $9, $10, $11)
			`, uuid.New(), userID, messageID, ub.filename, ub.contentType, ub.sizeBytes, attBlobKey, attSHA, partSpec, extText, now); iErr != nil {
				return 0, fmt.Errorf("insert handed-off attachment %q: %w", ub.filename, iErr)
			}
		}
	}

	if s.blobs != nil && len(extraAtts) > 0 {
		for _, ea := range extraAtts {
			if len(ea.Data) == 0 {
				continue
			}
			fname := strings.TrimSpace(ea.Filename)
			if fname == "" {
				fname = "attachment.bin"
			}
			ctype := strings.TrimSpace(ea.ContentType)
			if ctype == "" {
				ctype = "application/octet-stream"
			}
			bKey, pErr := s.blobs.Put(userID.String(), "att", ea.Data)
			if pErr != nil {
				return 0, fmt.Errorf("store extra outgoing attachment %q: %w", fname, pErr)
			}
			*writtenBlobs = append(*writtenBlobs, bKey)
			sz := int64(len(ea.Data))
			addedStorageBytes += sz
			partSpec := fmt.Sprintf("idx:%d:%s", partIdx, fname)
			partIdx++
			cid := strings.Trim(strings.TrimSpace(ea.ContentID), "<>")
			extText := ""
			if !ea.IsInline {
				attNames = append(attNames, fname)
				if ShouldExtractAttachmentText(false, false, sz) && remainingAttRunes > 0 {
					extText = truncateSearchRunes(ExtractAttachmentSearchText(fname, ctype, ea.Data), remainingAttRunes)
					remainingAttRunes -= utf8.RuneCountInString(extText)
					if extText != "" {
						attTexts = append(attTexts, extText)
					}
				}
			}
			if _, iErr := tx.Exec(ctx, `
				INSERT INTO attachments (
					id, user_id, message_id, filename, content_type, size_bytes, content_id, is_inline,
					blob_key, blob_sha256, stored_remotely, imap_part_spec, extracted_text, created_at
				)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, FALSE, $11, $12, $13)
			`, uuid.New(), userID, messageID, fname, ctype, sz, cid, ea.IsInline, bKey, storage.SHA256Hex(ea.Data), partSpec, extText, now); iErr != nil {
				return 0, fmt.Errorf("insert extra outgoing attachment %q: %w", fname, iErr)
			}
		}
	}

	if len(attNames) > 0 || len(attTexts) > 0 {
		var subj, fromName, fromEmail, bodyText, bodyHTML string
		var toRaw []byte
		if qErr := tx.QueryRow(ctx, `
			SELECT subject, from_name, from_email, to_json, body_text, body_html_clean
			FROM messages
			WHERE id = $1 AND user_id = $2
		`, messageID, userID).Scan(&subj, &fromName, &fromEmail, &toRaw, &bodyText, &bodyHTML); qErr == nil {
			var toAddrs []Address
			_ = json.Unmarshal(toRaw, &toAddrs)
			mergedSearch := BuildSearchTextWithAttachments(
				subj,
				Address{Name: fromName, Email: fromEmail},
				toAddrs,
				effectiveSearchBodyText(bodyText, bodyHTML),
				attNames,
				attTexts,
			)
			_, _ = tx.Exec(ctx, `UPDATE messages SET search_text = $1 WHERE id = $2 AND user_id = $3`, mergedSearch, messageID, userID)
		}
	}

	return addedStorageBytes, nil
}

func (s *Service) ensureLocalFolderTx(ctx context.Context, tx dbx.Tx, userID, accountID uuid.UUID, role, defaultPath, displayName string) (uuid.UUID, error) {
	fid := s.resolveTargetFolderIDTx(ctx, tx, userID, accountID, role)
	if fid != uuid.Nil {
		return fid, nil
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (account_id, remote_path) DO UPDATE SET role = EXCLUDED.role
		RETURNING id
	`, uuid.New(), userID, accountID, defaultPath, displayName, role).Scan(&fid)
	return fid, err
}

func (s *Service) finalizeDeferredSendSuccess(
	ctx context.Context,
	userID, accID, threadID, messageID uuid.UUID,
	sendRes *SendResult,
	action string,
) error {
	rfcMessageID := ""
	var rawMIME []byte
	var extraAtts []OutgoingAttachment
	if sendRes != nil {
		rfcMessageID = sendRes.RFCMessageID
		rawMIME = sendRes.RawMIME
	}

	writtenBlobs := make([]string, 0, 2)
	committed := false
	defer func() {
		if !committed {
			s.deleteBlobKeys(writtenBlobs)
		}
	}()

	var rawBlobKey *string
	var rawBlobSHA *string
	var rawSizeBytes int64
	if len(rawMIME) > 0 && s.blobs != nil {
		k, pErr := s.blobs.Put(userID.String(), "raw", rawMIME)
		if pErr != nil {
			if s.logger != nil {
				s.logger.Warn("mail.finalizeDeferredSendSuccess: store raw mime failed after smtp delivery; finalizing sent state without raw blob", "account_id", accID, "message_id", messageID, "err", pErr)
			}
		} else {
			writtenBlobs = append(writtenBlobs, k)
			rawBlobKey = &k
			sha := storage.SHA256Hex(rawMIME)
			rawBlobSHA = &sha
			rawSizeBytes = int64(len(rawMIME))
		}
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevAttIDs []uuid.UUID
	var oldRawKey string
	var oldRawSize int64
	var oldRawRemote bool
	err = tx.QueryRow(ctx, `
		SELECT attachment_ids, COALESCE(raw_blob_key, ''), COALESCE(raw_size_bytes, 0), COALESCE(raw_stored_remotely, FALSE)
		FROM messages
		WHERE id = $1 AND user_id = $2`+tx.Dialect().ForUpdate(),
		messageID, userID).Scan(&prevAttIDs, &oldRawKey, &oldRawSize, &oldRawRemote)
	if dbx.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return err
	}

	sentFolderID, fErr := s.ensureLocalFolderTx(ctx, tx, userID, accID, "sent", "Sent", "Sent")
	if fErr != nil {
		return fErr
	}
	var sentFolderPtr *uuid.UUID
	if sentFolderID != uuid.Nil {
		sentFolderPtr = &sentFolderID
	}

	if _, err := tx.Exec(ctx, `
		UPDATE messages
		SET send_status = 'sent',
		    is_draft = FALSE,
		    is_ai_predraft = FALSE,
		    is_read = TRUE,
		    rfc_message_id = $1,
		    folder_id = COALESCE($2, folder_id),
		    imap_uid = CASE WHEN $2 IS NOT NULL THEN NULL ELSE imap_uid END,
		    raw_blob_key = COALESCE($3, raw_blob_key),
		    raw_blob_sha256 = COALESCE($4, raw_blob_sha256),
		    raw_size_bytes = CASE WHEN $3 IS NOT NULL THEN $5 ELSE raw_size_bytes END,
		    raw_stored_remotely = CASE WHEN $3 IS NOT NULL THEN FALSE ELSE COALESCE(raw_stored_remotely, FALSE) END,
		    raw_cached_until = NULL,
		    size_bytes = CASE WHEN $5 > 0 THEN $5 ELSE size_bytes END,
		    attachment_ids = $6,
		    scheduled_send_at = NULL,
		    undo_token = NULL,
		    schedule_token = NULL,
		    send_error = NULL,
		    sent_at = $7
		WHERE id = $8 AND user_id = $9
	`, rfcMessageID, sentFolderPtr, rawBlobKey, rawBlobSHA, rawSizeBytes, []uuid.UUID{}, dbx.NowUTC(), messageID, userID); err != nil {
		return err
	}

	addedAttBytes, err := s.handoffUploadBlobsToAttachmentsTx(ctx, tx, userID, messageID, prevAttIDs, extraAtts, &writtenBlobs)
	if err != nil {
		return err
	}

	quotaDelta := rawSizeBytes + addedAttBytes
	if rawBlobKey != nil && oldRawKey != "" && !oldRawRemote {
		quotaDelta -= oldRawSize
	}
	if quotaDelta != 0 {
		_, _ = tx.Exec(ctx, `
			UPDATE users
			SET storage_used_bytes = CASE
				WHEN COALESCE(storage_used_bytes, 0) + $2 > 0 THEN COALESCE(storage_used_bytes, 0) + $2
				ELSE 0
			END
			WHERE id = $1
		`, userID, quotaDelta)
	}

	if err := recomputeThreadTx(ctx, tx, threadID); err != nil {
		return err
	}
	var pendingFollowupAt *time.Time
	_ = tx.QueryRow(ctx, `
		SELECT followup_at FROM threads
		WHERE id = $1 AND user_id = $2 AND followup_at IS NOT NULL AND followup_triggered = FALSE
	`, threadID, userID).Scan(&pendingFollowupAt)
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	committed = true

	if pendingFollowupAt != nil {
		_ = s.enqueueFollowupWakeupTask(ctx, userID, threadID, *pendingFollowupAt)
	}

	_, isDedup := s.blobs.(*storage.DedupStore)
	if rawBlobKey != nil && oldRawKey != "" && (oldRawKey != *rawBlobKey || isDedup) {
		s.deleteBlobKeys([]string{oldRawKey})
	}
	if sendRes != nil {
		sendRes.MessageID = messageID
		sendRes.ThreadID = threadID
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_ids": []uuid.UUID{threadID},
			"message_id": messageID,
			"action":     action,
		})
	}
	return nil
}

func (s *Service) ExecuteScheduledEmail(ctx context.Context, userID, messageID uuid.UUID) error {
	return s.ExecuteScheduledEmailWithToken(ctx, userID, messageID, "")
}

func (s *Service) ExecuteScheduledEmailWithToken(ctx context.Context, userID, messageID uuid.UUID, scheduleToken string) error {
	var accID, threadID uuid.UUID
	var toRaw, ccRaw, bccRaw []byte
	var subject, bodyHTML, bodyText, inReplyTo, fromAlias string
	var refs []string
	var attIDs []uuid.UUID

	tok := strings.TrimSpace(scheduleToken)
	now := dbx.NowUTC()
	staleSendingCutoff := now.Add(-2 * time.Minute)
	err := s.db.QueryRow(ctx, `
		UPDATE messages
		SET send_status = 'sending',
		    undo_token = NULL,
		    sent_at = $4
		WHERE id = $1
		  AND user_id = $2
		  AND is_draft = TRUE
		  AND (scheduled_send_at IS NULL OR scheduled_send_at <= $4)
		  AND (
		      (send_status = 'scheduled' AND scheduled_send_at IS NOT NULL AND scheduled_send_at <= $4 AND ($3 = '' OR schedule_token = $3))
		      OR (send_status = 'queued' AND undo_token IS NULL AND (scheduled_send_at IS NULL OR scheduled_send_at <= $4))
		      OR (send_status = 'failed' AND undo_token IS NULL AND ($3 = '' OR schedule_token IS NULL OR schedule_token = $3))
		      OR (send_status = 'sending' AND sent_at < $5)
		  )
		RETURNING account_id, thread_id, to_json, cc_json, bcc_json,
		          subject, body_html_clean, body_text, COALESCE(in_reply_to, ''), references_ids,
		          attachment_ids, COALESCE(from_alias, '')
	`, messageID, userID, tok, now, staleSendingCutoff).Scan(
		&accID, &threadID, &toRaw, &ccRaw, &bccRaw,
		&subject, &bodyHTML, &bodyText, &inReplyTo, &refs,
		&attIDs, &fromAlias,
	)
	if dbx.IsNoRows(err) {
		return nil // 已被取消、尚未到计划时间、已被新 schedule_token 取代、已被并发抢占或已发送
	}
	if err != nil {
		return err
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

	return s.finalizeDeferredSendSuccess(ctx, userID, accID, threadID, messageID, res, "scheduled_sent")
}

func (s *Service) SnoozeThread(ctx context.Context, userID, threadID uuid.UUID, until *time.Time) error {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	now := dbx.NowUTC()
	var tag int64
	if until == nil {
		res, err := s.db.Exec(ctx, `
			UPDATE threads SET snoozed_until = NULL, primary_role = 'inbox', updated_at = $3
			WHERE id = $1 AND user_id = $2
		`, threadID, userID, now)
		if err != nil {
			return fmt.Errorf("mail.SnoozeThread(unsnooze): %w", err)
		}
		tag = res.RowsAffected()
	} else {
		res, err := s.db.Exec(ctx, `
			UPDATE threads SET snoozed_until = $1, updated_at = $4
			WHERE id = $2 AND user_id = $3
		`, until.UTC(), threadID, userID, now)
		if err != nil {
			return fmt.Errorf("mail.SnoozeThread: %w", err)
		}
		tag = res.RowsAffected()
		if tag > 0 && s.scheduler != nil {
			_ = s.scheduler.EnqueueSnoozeWakeup(ctx, userID, threadID, until.UTC())
		}
	}
	if tag == 0 {
		return ErrNotFound
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{"thread_ids": []uuid.UUID{threadID}, "action": "snooze"})
	}
	return nil
}

func (s *Service) WakeupSnoozedThread(ctx context.Context, userID, threadID uuid.UUID) (string, error) {
	now := dbx.NowUTC()
	cutoff := now.Add(5 * time.Second)
	var subject string
	err := s.db.QueryRow(ctx, `
		UPDATE threads
		SET snoozed_until = NULL, primary_role = 'inbox', last_message_at = $3, updated_at = $3
		WHERE id = $1 AND user_id = $2 AND snoozed_until IS NOT NULL AND snoozed_until <= $4
		RETURNING subject
	`, threadID, userID, now, cutoff).Scan(&subject)
	if dbx.IsNoRows(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("mail.WakeupSnoozedThread: %w", err)
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "mail.new", map[string]any{"thread_id": threadID, "reason": "snooze_wakeup"})
	}
	return subject, nil
}

// SetThreadFollowup sets or clears (nil) the no-reply follow-up reminder timestamp on threadID,
// resetting followup_triggered to FALSE and scheduling Asynq wakeup when non-nil.
func (s *Service) SetThreadFollowup(ctx context.Context, userID, threadID uuid.UUID, followupAt *time.Time) (*time.Time, error) {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return nil, err
	}
	if s.db == nil {
		return nil, fmt.Errorf("mail.SetThreadFollowup: database unavailable")
	}

	now := dbx.NowUTC()
	var saved *time.Time
	if followupAt == nil || followupAt.IsZero() {
		tag, err := s.db.Exec(ctx, `
			UPDATE threads
			SET followup_at = NULL, followup_triggered = FALSE, updated_at = $3
			WHERE id = $1 AND user_id = $2
		`, threadID, userID, now)
		if err != nil {
			return nil, fmt.Errorf("mail.SetThreadFollowup(clear): %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil, ErrNotFound
		}
	} else {
		tUTC := followupAt.UTC()
		tag, err := s.db.Exec(ctx, `
			UPDATE threads
			SET followup_at = $1, followup_triggered = FALSE, updated_at = $4
			WHERE id = $2 AND user_id = $3
		`, tUTC, threadID, userID, now)
		if err != nil {
			return nil, fmt.Errorf("mail.SetThreadFollowup(set): %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil, ErrNotFound
		}
		saved = &tUTC
		_ = s.enqueueFollowupWakeupTask(ctx, userID, threadID, tUTC)
	}

	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_ids": []uuid.UUID{threadID},
			"action":     "followup",
		})
	}
	return saved, nil
}

// WakeupFollowupThread marks an expired awaiting-reply thread as followup_triggered = TRUE,
// bumps its primary_role to 'inbox' if currently in 'sent' or 'archive', refreshes last_message_at,
// and emits SSE thread.updated. Returns the thread subject when woken (or "" when already cleared/handled).
func (s *Service) WakeupFollowupThread(ctx context.Context, userID, threadID uuid.UUID) (string, error) {
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return "", err
	}
	if s.db == nil {
		return "", nil
	}
	now := dbx.NowUTC()
	cutoff := now.Add(5 * time.Second)
	var subject string
	err := s.db.QueryRow(ctx, `
		UPDATE threads
		SET followup_triggered = TRUE,
		    primary_role = CASE
		        WHEN primary_role IN ('sent', 'archive') THEN 'inbox'
		        ELSE primary_role
		    END,
		    snoozed_until = CASE
		        WHEN primary_role IN ('sent', 'archive', 'inbox') THEN NULL
		        ELSE snoozed_until
		    END,
		    last_message_at = CASE WHEN last_message_at > $3 THEN last_message_at ELSE $3 END,
		    updated_at = $3
		WHERE id = $1
		  AND user_id = $2
		  AND followup_at IS NOT NULL
		  AND followup_at <= $4
		  AND followup_triggered = FALSE
		  AND primary_role NOT IN ('trash', 'spam')
		RETURNING subject
	`, threadID, userID, now, cutoff).Scan(&subject)
	if dbx.IsNoRows(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("mail.WakeupFollowupThread: %w", err)
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_ids": []uuid.UUID{threadID},
			"action":     "followup_wakeup",
		})
	}
	return subject, nil
}

// ReconcileScheduledWork 在 Worker 启动时扫库补投待执行的定时发信、Undo 发信、超时卡死的 sending 记录及 Snooze 唤醒（仅对活跃用户执行）。
func (s *Service) ReconcileScheduledWork(ctx context.Context) error {
	if s.scheduler == nil {
		return nil
	}

	now := dbx.NowUTC()
	stuckCutoff := now.Add(-10 * time.Minute)

	// 1. 恢复超过 10 分钟仍卡在 'sending' 状态的记录重新入队
	type stuckRow struct {
		uid, mid uuid.UUID
	}
	var stuckList []stuckRow
	if stuckRows, err := s.db.Query(ctx, `
		SELECT m.user_id, m.id
		FROM messages m
		JOIN users u ON u.id = m.user_id
		WHERE u.is_active = TRUE
		  AND m.is_draft = TRUE
		  AND m.send_status = 'sending'
		  AND m.sent_at < $1
	`, stuckCutoff); err == nil {
		for stuckRows.Next() {
			var sr stuckRow
			if stuckRows.Scan(&sr.uid, &sr.mid) == nil {
				stuckList = append(stuckList, sr)
			}
		}
		stuckRows.Close()
	}
	for _, sr := range stuckList {
		newTok := uuid.NewString()
		if tag, uErr := s.db.Exec(ctx, `
			UPDATE messages
			SET send_status = 'scheduled',
			    undo_token = NULL,
			    schedule_token = $1,
			    scheduled_send_at = COALESCE(scheduled_send_at, $2),
			    sent_at = $2
			WHERE id = $3 AND user_id = $4 AND send_status = 'sending' AND sent_at < $5
		`, newTok, now, sr.mid, sr.uid, stuckCutoff); uErr == nil && tag.RowsAffected() > 0 {
			_ = s.enqueueScheduledSendTask(ctx, sr.uid, sr.mid, newTok, now)
		}
	}

	// 2. 补投活跃用户的待发定时邮件
	type schedRow struct {
		uid, mid uuid.UUID
		tok      string
		at       time.Time
	}
	var schedList []schedRow
	if rows, err := s.db.Query(ctx, `
		SELECT m.user_id, m.id, COALESCE(m.schedule_token, ''), m.scheduled_send_at
		FROM messages m
		JOIN users u ON u.id = m.user_id
		WHERE m.send_status = 'scheduled'
		  AND m.scheduled_send_at IS NOT NULL
		  AND u.is_active = TRUE
	`); err == nil {
		for rows.Next() {
			var sr schedRow
			if rows.Scan(&sr.uid, &sr.mid, &sr.tok, &sr.at) == nil {
				schedList = append(schedList, sr)
			}
		}
		rows.Close()
	}
	for _, sr := range schedList {
		tok := sr.tok
		if tok == "" {
			tok = uuid.NewString()
			_, _ = s.db.Exec(ctx, `
				UPDATE messages
				SET schedule_token = $1
				WHERE id = $2 AND user_id = $3 AND COALESCE(schedule_token, '') = ''
			`, tok, sr.mid, sr.uid)
		}
		_ = s.enqueueScheduledSendTask(ctx, sr.uid, sr.mid, tok, sr.at)
	}

	// 3. 补投活跃用户的 Snooze 会话唤醒
	sRows, err := s.db.Query(ctx, `
		SELECT t.user_id, t.id, t.snoozed_until
		FROM threads t
		JOIN users u ON u.id = t.user_id
		WHERE t.snoozed_until IS NOT NULL
		  AND u.is_active = TRUE
	`)
	if err == nil {
		defer sRows.Close()
		for sRows.Next() {
			var uid, tid uuid.UUID
			var at time.Time
			if err := sRows.Scan(&uid, &tid, &at); err == nil {
				_ = s.scheduler.EnqueueSnoozeWakeup(ctx, uid, tid, at)
			}
		}
	}

	// 4. 补投活跃用户的待执行 Undo Send 任务
	if s.undoEnqueuer != nil {
		uRows, err := s.db.Query(ctx, `
			SELECT m.user_id, m.id, m.undo_token, m.scheduled_send_at
			FROM messages m
			JOIN users u ON u.id = m.user_id
			WHERE m.send_status = 'queued'
			  AND m.undo_token IS NOT NULL
			  AND m.scheduled_send_at IS NOT NULL
			  AND u.is_active = TRUE
		`)
		if err == nil {
			defer uRows.Close()
			for uRows.Next() {
				var uid, mid uuid.UUID
				var tok string
				var at time.Time
				if err := uRows.Scan(&uid, &mid, &tok, &at); err == nil {
					delay := time.Until(at)
					if delay < 0 {
						delay = 0
					}
					_ = s.undoEnqueuer.EnqueueUndoSend(ctx, uid, mid, tok, delay)
				}
			}
		}
	}

	// 5. 补投活跃用户的未触发跟进提醒唤醒 (Follow-up Wakeup)
	fRows, err := s.db.Query(ctx, `
		SELECT t.user_id, t.id, t.followup_at
		FROM threads t
		JOIN users u ON u.id = t.user_id
		WHERE t.followup_at IS NOT NULL
		  AND t.followup_triggered = FALSE
		  AND t.primary_role NOT IN ('trash', 'spam')
		  AND u.is_active = TRUE
	`)
	if err == nil {
		defer fRows.Close()
		for fRows.Next() {
			var uid, tid uuid.UUID
			var at time.Time
			if err := fRows.Scan(&uid, &tid, &at); err == nil {
				_ = s.scheduler.EnqueueFollowupWakeup(ctx, uid, tid, at)
			}
		}
	}
	return nil
}

func (s *Service) UpdateAccount(ctx context.Context, userID, accountID uuid.UUID, in UpdateAccountInput) (*Account, error) {
	acc, sec, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}
	if acc.IsManaged {
		if len(in.ForbiddenManagedFields) > 0 {
			return nil, fmt.Errorf("%w: %s", ErrManagedAccountFieldReadOnly, in.ForbiddenManagedFields[0])
		}
		if in.Password != nil {
			return nil, fmt.Errorf("%w: password", ErrManagedAccountFieldReadOnly)
		}
		if in.ServerSavesSent != nil {
			return nil, fmt.Errorf("%w: server_saves_sent", ErrManagedAccountFieldReadOnly)
		}
		if in.Paused != nil && !*in.Paused && s.managedResumeCheck != nil {
			if err := s.managedResumeCheck(ctx, acc); err != nil {
				return nil, err
			}
		}
	}

	if in.DisplayName != nil && strings.TrimSpace(*in.DisplayName) != "" {
		acc.DisplayName = strings.TrimSpace(*in.DisplayName)
	}
	if in.ColorHex != nil && strings.TrimSpace(*in.ColorHex) != "" {
		acc.ColorHex = strings.TrimSpace(*in.ColorHex)
	}
	if in.ServerSavesSent != nil {
		acc.ServerSavesSent = *in.ServerSavesSent
	}
	if in.Paused != nil {
		if *in.Paused {
			acc.SyncStatus = "paused"
		} else if acc.SyncStatus == "paused" {
			acc.SyncStatus = "idle"
		}
	}

	if in.Password != nil && strings.TrimSpace(*in.Password) != "" {
		pwd := strings.TrimSpace(*in.Password)
		if acc.ProviderPreset == "gmail" {
			pwd = strings.ReplaceAll(pwd, " ", "")
		}
		testCli, err := s.DialIMAP(acc.IMAPHost, acc.IMAPPort, acc.IMAPSecurity, "password", acc.Username, pwd, nil)
		if err != nil {
			return nil, fmt.Errorf("mail.UpdateAccount: new password test failed: %w", err)
		}
		_ = testCli.Close()
		sec.Password = pwd
		raw, _ := json.Marshal(sec)
		ver, enc, err := s.keyring.Encrypt(raw)
		if err != nil {
			return nil, err
		}
		_, err = s.db.Exec(ctx, `
			UPDATE mail_accounts
			SET display_name = $1, color_hex = $2, server_saves_sent = $3, sync_status = $4,
			    secret_key_version = $5, secret_enc = $6, last_error = NULL, updated_at = $7
			WHERE id = $8 AND user_id = $9
		`, acc.DisplayName, acc.ColorHex, acc.ServerSavesSent, acc.SyncStatus, ver, enc, dbx.NowUTC(), accountID, userID)
		if err != nil {
			return nil, err
		}
	} else {
		_, err = s.db.Exec(ctx, `
			UPDATE mail_accounts
			SET display_name = $1, color_hex = $2, server_saves_sent = $3, sync_status = $4, updated_at = $5
			WHERE id = $6 AND user_id = $7
		`, acc.DisplayName, acc.ColorHex, acc.ServerSavesSent, acc.SyncStatus, dbx.NowUTC(), accountID, userID)
		if err != nil {
			return nil, err
		}
	}

	if acc.SyncStatus == "paused" {
		s.publishIDLEControl(ctx, "stop", userID, accountID)
		if s.onRemove != nil {
			s.onRemove(accountID)
		}
	} else {
		s.publishIDLEControl(ctx, "watch", userID, accountID)
		if s.onAdded != nil {
			s.onAdded(*acc)
		}
	}
	return acc, nil
}

func normalizeBackfillFolderRole(raw string) (string, error) {
	role := strings.ToLower(strings.TrimSpace(raw))
	if role == "" {
		return "inbox", nil
	}
	switch role {
	case "inbox", "sent", "archive", "spam", "trash", "drafts", "custom", "all":
		return role, nil
	default:
		return "", fmt.Errorf("unsupported folder_role %q (allowed: inbox, sent, archive, spam, trash, drafts, custom, all)", raw)
	}
}

// BackfillAccount 按指定 folder_role（默认 inbox，支持 sent/archive/spam/trash/all）往前补拉历史邮件（每次最多 100 封），
// 使用与 SyncAccount 相同的分布式同步锁防并发竞争，且流式拉取防 OOM。
func (s *Service) BackfillAccount(ctx context.Context, userID, accountID uuid.UUID, folderRole string) (*BackfillResult, error) {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return nil, err
	}
	role, err := normalizeBackfillFolderRole(folderRole)
	if err != nil {
		return nil, err
	}

	// [3.6 P1] Acquire the same account sync lock as SyncAccount (token + Lua CAS unlock).
	unlock, locked, lockErr := acquireAccountSyncLock(ctx, s.rdb, s.localKV, accountID, 1500*time.Millisecond)
	if lockErr != nil {
		return nil, fmt.Errorf("mail.BackfillAccount(%s): acquire lock: %w", accountID, lockErr)
	}
	if !locked {
		return nil, ErrSyncInProgress
	}
	defer unlock()

	acc, sec, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}
	token, err := s.resolveValidSecret(ctx, acc, sec)
	if err != nil {
		return nil, err
	}

	type targetFolder struct {
		id          uuid.UUID
		remotePath  string
		role        string
		uidValidity int64
		minUID      int64
		lastUID     int64
	}
	var rows dbx.Rows
	if role == "all" {
		rows, err = s.db.Query(ctx, `
			SELECT f.id, f.remote_path, f.role, f.uid_validity, COALESCE(MIN(m.imap_uid), 0), f.last_uid
			FROM folders f
			LEFT JOIN messages m ON m.folder_id = f.id AND m.imap_uid IS NOT NULL
			WHERE f.user_id = $1 AND f.account_id = $2
			  AND f.role IN ('inbox', 'sent', 'archive', 'spam', 'trash', 'drafts', 'custom')
			  AND (
				COALESCE(f.is_all_mail, FALSE) = FALSE
				OR NOT EXISTS (
					SELECT 1 FROM folders f2
					WHERE f2.user_id = $1 AND f2.account_id = $2
					  AND COALESCE(f2.is_all_mail, FALSE) = FALSE
					  AND f2.role IN ('inbox', 'sent')
				)
			  )
			GROUP BY f.id, f.remote_path, f.role, f.uid_validity, f.last_uid
			ORDER BY CASE f.role
				WHEN 'inbox' THEN 0
				WHEN 'sent' THEN 1
				WHEN 'archive' THEN 2
				WHEN 'drafts' THEN 3
				WHEN 'custom' THEN 4
				WHEN 'spam' THEN 5
				WHEN 'trash' THEN 6
				ELSE 7
			END, f.remote_path ASC
		`, userID, accountID)
	} else {
		rows, err = s.db.Query(ctx, `
			SELECT f.id, f.remote_path, f.role, f.uid_validity, COALESCE(MIN(m.imap_uid), 0), f.last_uid
			FROM folders f
			LEFT JOIN messages m ON m.folder_id = f.id AND m.imap_uid IS NOT NULL
			WHERE f.user_id = $1 AND f.account_id = $2 AND f.role = $3
			GROUP BY f.id, f.remote_path, f.role, f.uid_validity, f.last_uid
			ORDER BY f.remote_path ASC
		`, userID, accountID, role)
	}
	if err != nil {
		return nil, fmt.Errorf("mail.BackfillAccount: query folders: %w", err)
	}
	targets := make([]targetFolder, 0)
	for rows.Next() {
		var tf targetFolder
		if scanErr := rows.Scan(&tf.id, &tf.remotePath, &tf.role, &tf.uidValidity, &tf.minUID, &tf.lastUID); scanErr == nil {
			targets = append(targets, tf)
		}
	}
	rows.Close()

	res := &BackfillResult{
		FolderRole: role,
	}
	if len(targets) == 0 {
		return res, nil
	}

	c, err := s.DialAccountIMAP(ctx, acc, token, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()

	const batchLimit = 100
	remainingBudget := batchLimit

	for _, tf := range targets {
		if remainingBudget <= 0 {
			res.HasMore = true
			break
		}
		sel, err := c.Select(tf.remotePath, &imap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			s.logger.Warn("backfill select folder failed", "account", acc.Email, "folder", tf.remotePath, "err", err)
			continue
		}
		curUIDValidity := int64(sel.UIDValidity)
		if tf.uidValidity != 0 && curUIDValidity != 0 && tf.uidValidity != curUIDValidity {
			s.logger.Warn("backfill detected IMAP UIDVALIDITY reset, clearing stale local UID mappings",
				"account", acc.Email, "folder", tf.remotePath,
				"old_uid_validity", tf.uidValidity, "new_uid_validity", curUIDValidity)
			_, _ = s.db.Exec(ctx, `UPDATE messages SET imap_uid = NULL WHERE folder_id = $1 AND imap_uid IS NOT NULL`, tf.id)
			_, _ = s.db.Exec(ctx, `UPDATE folders SET uid_validity = $1, last_uid = 0 WHERE id = $2`, curUIDValidity, tf.id)
			tf.uidValidity = curUIDValidity
			tf.minUID = 0
			tf.lastUID = 0
		}
		if tf.minUID == 1 {
			continue // already reached UID 1 in this folder
		}

		var criteria imap.SearchCriteria
		if tf.minUID > 1 {
			var uidSet imap.UIDSet
			uidSet.AddRange(1, imap.UID(tf.minUID-1))
			criteria.UID = []imap.UIDSet{uidSet}
		}

		searchData, err := c.UIDSearch(&criteria, nil).Wait()
		if err != nil {
			s.logger.Warn("backfill uid search failed", "account", acc.Email, "folder", tf.remotePath, "err", err)
			continue
		}
		allUIDs := searchData.AllUIDs()
		// Filter strictly < minUID when minUID > 0 (some IMAP servers ignore upper UID bound edge cases)
		uids := make([]imap.UID, 0, len(allUIDs))
		for _, u := range allUIDs {
			if tf.minUID == 0 || int64(u) < tf.minUID {
				uids = append(uids, u)
			}
		}
		if len(uids) == 0 {
			continue
		}
		if len(uids) > remainingBudget {
			res.HasMore = true
			uids = uids[len(uids)-remainingBudget:]
		}

		var fetchSet imap.UIDSet
		fetchSet.AddNum(uids...)
		bodySection := &imap.FetchItemBodySection{Peek: true}
		fetchCmd := c.Fetch(fetchSet, &imap.FetchOptions{
			UID:          true,
			Flags:        true,
			InternalDate: true,
			RFC822Size:   true,
			BodySection:  []*imap.FetchItemBodySection{bodySection},
		})

		folderMaxUID := tf.lastUID
		for {
			msg := fetchCmd.Next()
			if msg == nil {
				break
			}
			sm, readErr := readStreamedFetchMessage(msg, maxRawEmailBytes)
			if readErr != nil {
				s.logger.Warn("backfill stream read failed", "account", acc.Email, "folder", tf.remotePath, "err", readErr)
				continue
			}
			if len(sm.Raw) == 0 {
				continue
			}
			isRead := slices.Contains(sm.Flags, imap.FlagSeen)
			isStarred := slices.Contains(sm.Flags, imap.FlagFlagged)
			isDraft := tf.role == "drafts" || slices.Contains(sm.Flags, imap.FlagDraft)
			if err := s.ingestStreamedMessage(ctx, acc, tf.id, tf.role, int64(sm.UID), sm.Raw, sm.RFC822Size, sm.Oversized, sm.InternalDate, isRead, isStarred, isDraft, true); err == nil {
				res.Fetched++
				remainingBudget--
				if res.OldestUID == 0 || (int64(sm.UID) > 0 && int64(sm.UID) < res.OldestUID) {
					res.OldestUID = int64(sm.UID)
				}
				if int64(sm.UID) > folderMaxUID {
					folderMaxUID = int64(sm.UID)
				}
			}
			sm.Raw = nil
		}
		if closeErr := fetchCmd.Close(); closeErr != nil {
			s.logger.Warn("backfill fetch close failed", "account", acc.Email, "folder", tf.remotePath, "err", closeErr)
		}

		_, _ = s.db.Exec(ctx, `
			UPDATE folders
			SET uid_validity = CASE WHEN $3 > 0 THEN $3 ELSE uid_validity END,
			    last_uid = CASE WHEN last_uid > $1 THEN last_uid ELSE $1 END,
			    unread_count = (SELECT COUNT(*) FROM messages WHERE folder_id = $2 AND NOT is_read),
			    synced_at = $4
			WHERE id = $2
		`, folderMaxUID, tf.id, curUIDValidity, dbx.NowUTC())
	}

	if res.Fetched > 0 && s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "mail.new", map[string]any{
			"account_id":  accountID,
			"count":       res.Fetched,
			"folder_role": res.FolderRole,
			"has_more":    res.HasMore,
			"oldest_uid":  res.OldestUID,
			"backfill":    true,
		})
	}
	return res, nil
}

func (s *Service) SetThreadLabel(ctx context.Context, userID, threadID, labelID uuid.UUID, add bool) error {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	// 校验标签与线程均归属当前用户
	var ok bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM threads WHERE id = $1 AND user_id = $3)
		   AND EXISTS(SELECT 1 FROM labels WHERE id = $2 AND user_id = $3)
	`, threadID, labelID, userID).Scan(&ok); err != nil || !ok {
		return ErrNotFound
	}
	if add {
		_, err := s.db.Exec(ctx, `
			INSERT INTO message_labels (message_id, label_id)
			SELECT id, $2 FROM messages WHERE thread_id = $1 AND user_id = $3
			ON CONFLICT DO NOTHING
		`, threadID, labelID, userID)
		if err != nil {
			return fmt.Errorf("mail.SetThreadLabel(add): %w", err)
		}
	} else {
		_, err := s.db.Exec(ctx, `
			DELETE FROM message_labels
			WHERE label_id = $2
			  AND message_id IN (SELECT id FROM messages WHERE thread_id = $1 AND user_id = $3)
		`, threadID, labelID, userID)
		if err != nil {
			return fmt.Errorf("mail.SetThreadLabel(del): %w", err)
		}
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{"thread_ids": []uuid.UUID{threadID}, "action": "label"})
	}
	return nil
}

func (s *Service) DeleteThreadPermanent(ctx context.Context, userID, threadID uuid.UUID) error {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	// Snapshot IMAP UIDs before CASCADE deletes messages & attachments.
	imapTargets := s.snapshotThreadIMAPTargets(ctx, userID, []uuid.UUID{threadID})

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mail.DeleteThreadPermanent: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	blobKeys, freedBytes := s.snapshotThreadBlobsAndBytesTx(ctx, tx, userID, []uuid.UUID{threadID})

	tag, err := tx.Exec(ctx, `DELETE FROM threads WHERE id = $1 AND user_id = $2`, threadID, userID)
	if err != nil {
		return fmt.Errorf("mail.DeleteThreadPermanent: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if freedBytes > 0 {
		if err := deductUserStorageTx(ctx, tx, userID, freedBytes); err != nil {
			return fmt.Errorf("mail.DeleteThreadPermanent: deduct quota: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("mail.DeleteThreadPermanent: commit: %w", err)
	}

	s.deleteBlobKeys(blobKeys)
	if len(imapTargets) > 0 {
		s.dispatchIMAPWriteback(ctx, userID, "delete", imapTargets, "")
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{"thread_ids": []uuid.UUID{threadID}, "action": "delete"})
	}
	return nil
}
