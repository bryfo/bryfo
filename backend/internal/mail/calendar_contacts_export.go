package mail

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	ics "github.com/arran4/golang-ical"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jhillyerd/enmime/v2"
)

const (
	maxImportArchiveBytes    int64 = 256 << 20 // 256 MiB cumulative uncompressed / archive limit
	maxImportEntryBytes      int64 = 35 << 20  // 35 MiB single entry safety cap
	maxImportMessagesPerRun        = 2000
	maxImportZipEntries            = 2000
	zipReaderPageBytes             = 1 << 20 // 1 MiB page size for bounded in-memory zip ReaderAt
	maxConcurrentZipImports        = 2
	maxExportOnDemandFetches       = 50
)

var zipImportSemaphore = make(chan struct{}, maxConcurrentZipImports)

var (
	errImportArchiveTooLarge = errors.New("import archive exceeds 256 MiB cumulative size limit")
	errImportEntryTooLarge   = errors.New("import entry exceeds 35 MiB single-entry limit")
	errImportTooManyEntries  = errors.New("zip archive exceeds 2000 entries limit")
	errImportNestedZip       = errors.New("nested zip archives are not allowed")
)

type CalendarAttendee struct {
	Name   string `json:"name,omitempty"`
	Email  string `json:"email"`
	Status string `json:"status,omitempty"`
	Role   string `json:"role,omitempty"`
}

type CalendarEvent struct {
	UID         string             `json:"uid"`
	Method      string             `json:"method,omitempty"`
	Summary     string             `json:"summary"`
	Description string             `json:"description,omitempty"`
	Location    string             `json:"location,omitempty"`
	StartAt     *time.Time         `json:"start_at,omitempty"`
	EndAt       *time.Time         `json:"end_at,omitempty"`
	AllDay      bool               `json:"all_day,omitempty"`
	Organizer   string             `json:"organizer,omitempty"`
	OrganizerCN string             `json:"organizer_cn,omitempty"`
	Attendees   []CalendarAttendee `json:"attendees,omitempty"`
	Status      string             `json:"status,omitempty"`
	Sequence    int                `json:"sequence,omitempty"`
	RawICS      string             `json:"raw_ics,omitempty"`
}

type Contact struct {
	ID               uuid.UUID `json:"id"`
	Email            string    `json:"email"`
	DisplayName      string    `json:"display_name"`
	InteractionCount int       `json:"interaction_count"`
	LastContactedAt  time.Time `json:"last_contacted_at"`
	Notes            string    `json:"notes"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type UpsertContactInput struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Notes       string `json:"notes"`
}

type ImportResult struct {
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
	Failed   int `json:"failed"`
}

func isCalendarMIMEPart(contentType, filename string) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	if ct == "text/calendar" || ct == "application/ics" {
		return true
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(filename)), ".ics")
}

func extractCalendarEventFromEnvelope(env *enmime.Envelope) *CalendarEvent {
	if env == nil {
		return nil
	}
	var candidates [][]byte
	for _, p := range env.OtherParts {
		if p != nil && len(p.Content) > 0 && isCalendarMIMEPart(p.ContentType, p.FileName) {
			candidates = append(candidates, p.Content)
		}
	}
	for _, p := range env.Attachments {
		if p != nil && len(p.Content) > 0 && isCalendarMIMEPart(p.ContentType, p.FileName) {
			candidates = append(candidates, p.Content)
		}
	}
	for _, p := range env.Inlines {
		if p != nil && len(p.Content) > 0 && isCalendarMIMEPart(p.ContentType, p.FileName) {
			candidates = append(candidates, p.Content)
		}
	}
	if env.Root != nil && len(env.Root.Content) > 0 && isCalendarMIMEPart(env.Root.ContentType, env.Root.FileName) {
		candidates = append(candidates, env.Root.Content)
	}
	for _, raw := range candidates {
		if ev, err := ParseICSBytes(raw); err == nil && ev != nil {
			return ev
		}
	}
	return nil
}

// ParseICSBytes parses an iCalendar (.ics) payload and extracts the primary VEVENT.
func ParseICSBytes(raw []byte) (*CalendarEvent, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("empty calendar data")
	}
	cal, err := ics.ParseCalendarWithOptions(bytes.NewReader(raw), ics.WithWindowsTimezoneMapping())
	if err != nil {
		// Fallback to strict parser without optional options if needed
		cal, err = ics.ParseCalendar(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
	}
	events := cal.Events()
	if len(events) == 0 {
		return nil, fmt.Errorf("no VEVENT found")
	}

	ev := events[0]
	out := &CalendarEvent{
		UID:       strings.TrimSpace(ev.Id()),
		Attendees: []CalendarAttendee{},
	}
	for _, cp := range cal.CalendarProperties {
		if strings.EqualFold(cp.IANAToken, string(ics.PropertyMethod)) {
			out.Method = strings.ToUpper(strings.TrimSpace(cp.Value))
			break
		}
	}
	if p := ev.GetProperty(ics.ComponentPropertySummary); p != nil {
		out.Summary = sanitizeUTF8(strings.TrimSpace(ics.FromText(p.Value)))
	}
	if p := ev.GetProperty(ics.ComponentPropertyDescription); p != nil {
		out.Description = sanitizeUTF8(strings.TrimSpace(ics.FromText(p.Value)))
	}
	if p := ev.GetProperty(ics.ComponentPropertyLocation); p != nil {
		out.Location = sanitizeUTF8(strings.TrimSpace(ics.FromText(p.Value)))
	}
	if p := ev.GetProperty(ics.ComponentPropertyStatus); p != nil {
		out.Status = strings.ToUpper(strings.TrimSpace(p.Value))
	}
	if p := ev.GetProperty(ics.ComponentPropertySequence); p != nil {
		out.Sequence, _ = strconv.Atoi(strings.TrimSpace(p.Value))
	}
	if p := ev.GetProperty(ics.ComponentPropertyOrganizer); p != nil {
		val := strings.TrimSpace(p.Value)
		if len(val) >= len("mailto:") && strings.EqualFold(val[:len("mailto:")], "mailto:") {
			val = val[len("mailto:"):]
		}
		out.Organizer = strings.ToLower(strings.TrimSpace(val))
		if cns := p.ICalParameters[string(ics.ParameterCn)]; len(cns) > 0 {
			out.OrganizerCN = sanitizeUTF8(strings.TrimSpace(cns[0]))
		}
	}

	if p := ev.GetProperty(ics.ComponentPropertyDtStart); p != nil && p.GetValueType() == ics.ValueDataTypeDate {
		out.AllDay = true
	}
	if startAt, err := ev.GetStartAt(); err == nil && !startAt.IsZero() {
		u := startAt.UTC()
		out.StartAt = &u
	}
	if endAt, err := ev.GetEndAt(); err == nil && !endAt.IsZero() {
		u := endAt.UTC()
		out.EndAt = &u
	}

	for _, att := range ev.Attendees() {
		email := strings.ToLower(strings.TrimSpace(att.Email()))
		if email == "" {
			continue
		}
		cn := ""
		if cns := att.ICalParameters[string(ics.ParameterCn)]; len(cns) > 0 {
			cn = sanitizeUTF8(strings.TrimSpace(cns[0]))
		}
		role := ""
		if roles := att.ICalParameters[string(ics.ParameterRole)]; len(roles) > 0 {
			role = strings.ToUpper(strings.TrimSpace(roles[0]))
		}
		out.Attendees = append(out.Attendees, CalendarAttendee{
			Name:   cn,
			Email:  email,
			Status: strings.ToUpper(strings.TrimSpace(string(att.ParticipationStatus()))),
			Role:   role,
		})
	}

	rawICS := sanitizeUTF8(strings.TrimSpace(string(raw)))
	if len(rawICS) <= 128<<10 {
		out.RawICS = rawICS
	}
	return out, nil
}

func normalizeCalendarPartStat(raw string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ACCEPT", "ACCEPTED":
		return string(ics.ParticipationStatusAccepted), nil
	case "DECLINE", "DECLINED":
		return string(ics.ParticipationStatusDeclined), nil
	case "TENTATIVE", "MAYBE":
		return string(ics.ParticipationStatusTentative), nil
	default:
		return "", fmt.Errorf("mail.SendCalendarRSVP: invalid partstat %q (allowed: ACCEPTED, DECLINED, TENTATIVE)", raw)
	}
}

// SendCalendarRSVP sends an RFC 5546 METHOD:REPLY iTIP email to the event organizer and updates stored RSVP status.
func (s *Service) SendCalendarRSVP(ctx context.Context, userID, messageID uuid.UUID, partStat string) error {
	normStat, err := normalizeCalendarPartStat(partStat)
	if err != nil {
		return err
	}

	var (
		accountID  uuid.UUID
		rfcMsgID   string
		subj       string
		fromEmail  string
		calRawJSON []byte
	)
	err = s.db.QueryRow(ctx, `
		SELECT account_id, COALESCE(rfc_message_id, ''), subject, from_email, calendar_event_json
		FROM messages
		WHERE id = $1 AND user_id = $2
	`, messageID, userID).Scan(&accountID, &rfcMsgID, &subj, &fromEmail, &calRawJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("mail.SendCalendarRSVP: query message: %w", err)
	}
	if len(calRawJSON) == 0 {
		return fmt.Errorf("mail.SendCalendarRSVP: message does not contain a calendar event")
	}

	var ce CalendarEvent
	if err := json.Unmarshal(calRawJSON, &ce); err != nil {
		return fmt.Errorf("mail.SendCalendarRSVP: invalid calendar event metadata: %w", err)
	}
	orgEmail := strings.TrimSpace(ce.Organizer)
	if orgEmail == "" {
		orgEmail = strings.TrimSpace(fromEmail)
	}
	if orgEmail == "" {
		return fmt.Errorf("mail.SendCalendarRSVP: organizer email missing")
	}

	acc, _, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		return err
	}

	evUID := ce.UID
	if evUID == "" {
		evUID = messageID.String() + "@bryfo"
	}
	cal := ics.NewCalendarFor("Bryfo")
	cal.SetMethod(ics.MethodReply)
	cal.SetCalscale("GREGORIAN")
	replyEv := cal.AddEvent(evUID)
	replyEv.SetDtStampTime(time.Now().UTC())
	if ce.StartAt != nil {
		if ce.AllDay {
			replyEv.SetAllDayStartAt(*ce.StartAt)
		} else {
			replyEv.SetStartAt(*ce.StartAt)
		}
	}
	if ce.EndAt != nil {
		if ce.AllDay {
			replyEv.SetAllDayEndAt(*ce.EndAt)
		} else {
			replyEv.SetEndAt(*ce.EndAt)
		}
	}
	if ce.Summary != "" {
		replyEv.SetSummary(ce.Summary)
	}
	if ce.Location != "" {
		replyEv.SetLocation(ce.Location)
	}
	if ce.Sequence > 0 {
		replyEv.SetSequence(ce.Sequence)
	}
	if ce.OrganizerCN != "" {
		replyEv.SetOrganizer(orgEmail, ics.WithCN(ce.OrganizerCN))
	} else {
		replyEv.SetOrganizer(orgEmail)
	}
	replyEv.AddAttendee(acc.Email, ics.WithCN(acc.DisplayName), ics.ParticipationStatus(normStat))

	icsText := cal.Serialize(ics.WithNewLine("\r\n"))

	replyTitle := ce.Summary
	if replyTitle == "" {
		replyTitle = subj
	}
	verb := "Accepted"
	switch normStat {
	case string(ics.ParticipationStatusDeclined):
		verb = "Declined"
	case string(ics.ParticipationStatusTentative):
		verb = "Tentative"
	}
	replySubject := fmt.Sprintf("%s: %s", verb, replyTitle)
	replyBody := fmt.Sprintf("%s (%s) responded %s to %q.", acc.DisplayName, acc.Email, verb, replyTitle)

	if _, err := s.SendEmail(ctx, userID, SendRequest{
		AccountID: accountID,
		To:        []string{orgEmail},
		Subject:   replySubject,
		BodyText:  replyBody,
		InReplyTo: rfcMsgID,
		ExtraAttachments: []OutgoingAttachment{
			{
				Filename:    "invite.ics",
				ContentType: "text/calendar; method=REPLY; charset=UTF-8",
				IsInline:    true,
				Data:        []byte(icsText),
			},
		},
	}); err != nil {
		return err
	}

	// Update local attendee status for immediate UI reflection.
	updated := false
	for i := range ce.Attendees {
		if strings.EqualFold(ce.Attendees[i].Email, acc.Email) {
			ce.Attendees[i].Status = normStat
			updated = true
			break
		}
	}
	if !updated {
		ce.Attendees = append(ce.Attendees, CalendarAttendee{
			Name:   acc.DisplayName,
			Email:  strings.ToLower(acc.Email),
			Status: normStat,
		})
	}
	if newJSON, mErr := json.Marshal(&ce); mErr == nil {
		_, _ = s.db.Exec(ctx, `UPDATE messages SET calendar_event_json = $1 WHERE id = $2 AND user_id = $3`, newJSON, messageID, userID)
	}
	return nil
}

// ============================================================
// Custom IMAP Folders & MoveThreadsToFolder
// ============================================================

func sanitizeFolderName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" || strings.ContainsAny(n, "\r\n\x00") {
		return "", fmt.Errorf("invalid folder name")
	}
	return n, nil
}

func (s *Service) CreateCustomFolder(ctx context.Context, userID, accountID uuid.UUID, name string) (*Folder, error) {
	cleanName, err := sanitizeFolderName(name)
	if err != nil {
		return nil, fmt.Errorf("mail.CreateCustomFolder: %w", err)
	}
	acc, sec, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}
	token, err := s.resolveValidSecret(ctx, acc, sec)
	if err != nil {
		return nil, err
	}
	c, err := s.DialAccountIMAP(ctx, acc, token, nil)
	if err != nil {
		return nil, fmt.Errorf("mail.CreateCustomFolder: dial imap: %w", err)
	}
	defer func() { _ = c.Close() }()

	if err := c.Create(cleanName, nil).Wait(); err != nil {
		return nil, fmt.Errorf("mail.CreateCustomFolder: imap create %q: %w", cleanName, err)
	}
	_ = c.Subscribe(cleanName).Wait()

	delim := "/"
	display := cleanName
	if mbs, lErr := c.List("", cleanName, nil).Collect(); lErr == nil && len(mbs) > 0 && mbs[0].Delim != 0 {
		delim = string(mbs[0].Delim)
	}
	if idx := strings.LastIndex(display, delim); idx >= 0 && idx+1 < len(display) {
		display = display[idx+1:]
	}

	var f Folder
	err = s.db.QueryRow(ctx, `
		INSERT INTO folders (user_id, account_id, remote_path, display_name, role, delimiter, synced_at)
		VALUES ($1, $2, $3, $4, 'custom', $5, now())
		ON CONFLICT (account_id, remote_path) DO UPDATE
			SET display_name = EXCLUDED.display_name,
			    delimiter = EXCLUDED.delimiter
		RETURNING id, account_id, remote_path, display_name, role, unread_count, total_count, synced_at
	`, userID, accountID, cleanName, display, delim).Scan(
		&f.ID, &f.AccountID, &f.RemotePath, &f.DisplayName, &f.Role, &f.UnreadCount, &f.TotalCount, &f.SyncedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("mail.CreateCustomFolder: save folder: %w", err)
	}
	return &f, nil
}

func (s *Service) RenameCustomFolder(ctx context.Context, userID, folderID uuid.UUID, newName string) (*Folder, error) {
	cleanNew, err := sanitizeFolderName(newName)
	if err != nil {
		return nil, fmt.Errorf("mail.RenameCustomFolder: %w", err)
	}
	var (
		accountID  uuid.UUID
		remotePath string
		role       string
		delim      string
	)
	err = s.db.QueryRow(ctx, `
		SELECT account_id, remote_path, role, delimiter
		FROM folders
		WHERE id = $1 AND user_id = $2
	`, folderID, userID).Scan(&accountID, &remotePath, &role, &delim)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.RenameCustomFolder: lookup: %w", err)
	}
	if role != "custom" {
		return nil, fmt.Errorf("mail.RenameCustomFolder: system folder %q cannot be renamed", role)
	}

	if delim == "" {
		delim = "/"
	}
	newRemotePath := cleanNew
	display := cleanNew
	if !strings.Contains(cleanNew, delim) {
		if idx := strings.LastIndex(remotePath, delim); idx >= 0 {
			newRemotePath = remotePath[:idx+len(delim)] + cleanNew
		}
	} else if idx := strings.LastIndex(cleanNew, delim); idx >= 0 && idx+1 < len(cleanNew) {
		display = cleanNew[idx+len(delim):]
	}

	acc, sec, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}
	token, err := s.resolveValidSecret(ctx, acc, sec)
	if err != nil {
		return nil, err
	}
	c, err := s.DialAccountIMAP(ctx, acc, token, nil)
	if err != nil {
		return nil, fmt.Errorf("mail.RenameCustomFolder: dial imap: %w", err)
	}
	defer func() { _ = c.Close() }()

	if err := c.Rename(remotePath, newRemotePath, nil).Wait(); err != nil {
		return nil, fmt.Errorf("mail.RenameCustomFolder: imap rename %q -> %q: %w", remotePath, newRemotePath, err)
	}

	var f Folder
	err = s.db.QueryRow(ctx, `
		UPDATE folders
		SET remote_path = $1, display_name = $2, synced_at = now()
		WHERE id = $3 AND user_id = $4
		RETURNING id, account_id, remote_path, display_name, role, unread_count, total_count, synced_at
	`, newRemotePath, display, folderID, userID).Scan(
		&f.ID, &f.AccountID, &f.RemotePath, &f.DisplayName, &f.Role, &f.UnreadCount, &f.TotalCount, &f.SyncedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("mail.RenameCustomFolder: update db: %w", err)
	}
	return &f, nil
}

func (s *Service) DeleteCustomFolder(ctx context.Context, userID, folderID uuid.UUID) error {
	var (
		accountID  uuid.UUID
		remotePath string
		role       string
	)
	err := s.db.QueryRow(ctx, `
		SELECT account_id, remote_path, role
		FROM folders
		WHERE id = $1 AND user_id = $2
	`, folderID, userID).Scan(&accountID, &remotePath, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("mail.DeleteCustomFolder: lookup: %w", err)
	}
	if role != "custom" {
		return fmt.Errorf("mail.DeleteCustomFolder: system folder %q cannot be deleted", role)
	}

	acc, sec, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		return err
	}
	token, err := s.resolveValidSecret(ctx, acc, sec)
	if err != nil {
		return err
	}
	c, err := s.DialAccountIMAP(ctx, acc, token, nil)
	if err != nil {
		return fmt.Errorf("mail.DeleteCustomFolder: dial imap: %w", err)
	}
	if delErr := c.Delete(remotePath).Wait(); delErr != nil {
		_ = c.Close()
		return fmt.Errorf("mail.DeleteCustomFolder: imap delete %q: %w", remotePath, delErr)
	}
	_ = c.Close()

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mail.DeleteCustomFolder: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	msgIDs := make([]uuid.UUID, 0)
	threadIDs := make([]uuid.UUID, 0)
	seenThreads := make(map[uuid.UUID]struct{})
	if mRows, mErr := tx.Query(ctx, `SELECT id, thread_id FROM messages WHERE folder_id = $1 AND user_id = $2`, folderID, userID); mErr == nil {
		for mRows.Next() {
			var mid, tid uuid.UUID
			if mRows.Scan(&mid, &tid) == nil {
				msgIDs = append(msgIDs, mid)
				if _, ok := seenThreads[tid]; !ok {
					seenThreads[tid] = struct{}{}
					threadIDs = append(threadIDs, tid)
				}
			}
		}
		mRows.Close()
	}

	var blobKeys []string
	var freedBytes int64
	if len(msgIDs) > 0 {
		blobKeys, freedBytes = s.snapshotMessageBlobsAndBytesTx(ctx, tx, userID, msgIDs)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM folders WHERE id = $1 AND user_id = $2`, folderID, userID); err != nil {
		return fmt.Errorf("mail.DeleteCustomFolder: delete db folder: %w", err)
	}
	if freedBytes > 0 {
		_, _ = tx.Exec(ctx, `
			UPDATE users
			SET storage_used_bytes = GREATEST(0, COALESCE(storage_used_bytes, 0) - $2)
			WHERE id = $1
		`, userID, freedBytes)
	}
	for _, tid := range threadIDs {
		var remain int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1 AND user_id = $2`, tid, userID).Scan(&remain); err == nil && remain == 0 {
			_, _ = tx.Exec(ctx, `DELETE FROM threads WHERE id = $1 AND user_id = $2`, tid, userID)
		} else {
			_ = recomputeThreadTx(ctx, tx, tid)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("mail.DeleteCustomFolder: commit: %w", err)
	}
	s.deleteBlobKeys(blobKeys)
	return nil
}

func (s *Service) MoveThreadsToFolder(ctx context.Context, userID uuid.UUID, threadIDs []uuid.UUID, targetFolderID uuid.UUID) error {
	if len(threadIDs) == 0 {
		return nil
	}
	var (
		accountID  uuid.UUID
		remotePath string
		role       string
	)
	err := s.db.QueryRow(ctx, `
		SELECT account_id, remote_path, role
		FROM folders
		WHERE id = $1 AND user_id = $2
	`, targetFolderID, userID).Scan(&accountID, &remotePath, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("mail.MoveThreadsToFolder: lookup folder: %w", err)
	}

	var mismatch bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM threads
			WHERE user_id = $1 AND id = ANY($2) AND account_id <> $3
		)
	`, userID, threadIDs, accountID).Scan(&mismatch); err == nil && mismatch {
		return fmt.Errorf("mail.MoveThreadsToFolder: all threads must belong to the target folder's account")
	}

	imapTargets := s.snapshotThreadIMAPTargets(ctx, userID, threadIDs)

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("mail.MoveThreadsToFolder: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		UPDATE messages
		SET folder_id = $1, imap_uid = NULL
		WHERE user_id = $2 AND thread_id = ANY($3) AND account_id = $4 AND is_draft = FALSE AND folder_id <> $1
	`, targetFolderID, userID, threadIDs, accountID); err != nil {
		return fmt.Errorf("mail.MoveThreadsToFolder: update messages: %w", err)
	}

	for _, tid := range threadIDs {
		if err := recomputeThreadTx(ctx, tx, tid); err != nil {
			return err
		}
	}
	if role == "inbox" {
		_, _ = tx.Exec(ctx, `UPDATE threads SET snoozed_until = NULL, primary_role = 'inbox', updated_at = now() WHERE user_id = $1 AND id = ANY($2)`, userID, threadIDs)
	} else {
		_, _ = tx.Exec(ctx, `UPDATE threads SET primary_role = $3, updated_at = now() WHERE user_id = $1 AND id = ANY($2)`, userID, threadIDs, role)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("mail.MoveThreadsToFolder: commit: %w", err)
	}

	if len(imapTargets) > 0 {
		s.dispatchIMAPWriteback(ctx, userID, "move_folder", imapTargets, remotePath)
	}
	if s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "thread.updated", map[string]any{
			"thread_ids":       threadIDs,
			"action":           "move_folder",
			"target_folder_id": targetFolderID,
		})
	}
	return nil
}

// ============================================================
// Contacts Auto-Collection & CRUD
// ============================================================

func (s *Service) recordContactsFromParsedEmail(ctx context.Context, userID uuid.UUID, ownEmail string, parsed *ParsedEmail) {
	if s.db == nil || parsed == nil {
		return
	}
	candidates := make([]Address, 0, 1+len(parsed.To)+len(parsed.Cc))
	if parsed.From.Email != "" {
		candidates = append(candidates, parsed.From)
	}
	candidates = append(candidates, parsed.To...)
	candidates = append(candidates, parsed.Cc...)
	s.upsertCollectedContacts(ctx, userID, ownEmail, candidates)
}

func (s *Service) recordContactsFromSent(ctx context.Context, userID uuid.UUID, ownEmail string, req SendRequest) {
	if s.db == nil {
		return
	}
	candidates := make([]Address, 0, len(req.To)+len(req.Cc)+len(req.Bcc))
	for _, list := range [][]string{req.To, req.Cc, req.Bcc} {
		for _, raw := range list {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			if a, err := netmail.ParseAddress(raw); err == nil && a.Address != "" {
				candidates = append(candidates, Address{Name: sanitizeUTF8(a.Name), Email: strings.ToLower(strings.TrimSpace(a.Address))})
			} else {
				candidates = append(candidates, Address{Email: strings.ToLower(raw)})
			}
		}
	}
	s.upsertCollectedContacts(ctx, userID, ownEmail, candidates)
}

func (s *Service) upsertCollectedContacts(ctx context.Context, userID uuid.UUID, ownEmail string, addrs []Address) {
	seen := make(map[string]struct{}, len(addrs))
	for _, a := range addrs {
		email := strings.ToLower(strings.TrimSpace(a.Email))
		if email == "" || !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\r\n<>") {
			continue
		}
		if ownEmail != "" && strings.EqualFold(email, ownEmail) {
			continue
		}
		if _, dup := seen[email]; dup {
			continue
		}
		seen[email] = struct{}{}
		name := sanitizeUTF8(strings.TrimSpace(a.Name))
		_, _ = s.db.Exec(ctx, `
			INSERT INTO contacts (user_id, email, display_name, interaction_count, last_contacted_at)
			VALUES ($1, $2, $3, 1, now())
			ON CONFLICT (user_id, email) DO UPDATE SET
				interaction_count = contacts.interaction_count + 1,
				display_name = CASE
					WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name
					ELSE contacts.display_name
				END,
				last_contacted_at = now(),
				updated_at = now()
		`, userID, email, name)
	}
}

func (s *Service) ListContacts(ctx context.Context, userID uuid.UUID, query string, limit int) ([]Contact, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := strings.TrimSpace(query)
	var (
		rows pgx.Rows
		err  error
	)
	if q != "" {
		like := "%" + q + "%"
		rows, err = s.db.Query(ctx, `
			SELECT id, email, display_name, interaction_count, last_contacted_at, notes, created_at, updated_at
			FROM contacts
			WHERE user_id = $1 AND (email ILIKE $2 OR display_name ILIKE $2)
			ORDER BY interaction_count DESC, last_contacted_at DESC
			LIMIT $3
		`, userID, like, limit)
	} else {
		rows, err = s.db.Query(ctx, `
			SELECT id, email, display_name, interaction_count, last_contacted_at, notes, created_at, updated_at
			FROM contacts
			WHERE user_id = $1
			ORDER BY interaction_count DESC, last_contacted_at DESC
			LIMIT $2
		`, userID, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("mail.ListContacts: %w", err)
	}
	defer rows.Close()

	out := make([]Contact, 0)
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.ID, &c.Email, &c.DisplayName, &c.InteractionCount, &c.LastContactedAt, &c.Notes, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) UpsertContact(ctx context.Context, userID uuid.UUID, in UpsertContactInput) (*Contact, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email == "" || !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\r\n<>") {
		return nil, fmt.Errorf("mail.UpsertContact: valid email is required")
	}
	name := sanitizeUTF8(strings.TrimSpace(in.DisplayName))
	notes := sanitizeUTF8(strings.TrimSpace(in.Notes))

	var c Contact
	err := s.db.QueryRow(ctx, `
		INSERT INTO contacts (user_id, email, display_name, notes)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, email) DO UPDATE SET
			display_name = EXCLUDED.display_name,
			notes = EXCLUDED.notes,
			updated_at = now()
		RETURNING id, email, display_name, interaction_count, last_contacted_at, notes, created_at, updated_at
	`, userID, email, name, notes).Scan(
		&c.ID, &c.Email, &c.DisplayName, &c.InteractionCount, &c.LastContactedAt, &c.Notes, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("mail.UpsertContact: %w", err)
	}
	return &c, nil
}

func (s *Service) DeleteContact(ctx context.Context, userID, contactID uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM contacts WHERE id = $1 AND user_id = $2`, contactID, userID)
	if err != nil {
		return fmt.Errorf("mail.DeleteContact: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ============================================================
// GDPR / User Data Portability: MBOX + JSON Archive Export & Import
// ============================================================

func (s *Service) listAllContactsForExport(ctx context.Context, userID uuid.UUID) ([]Contact, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, email, display_name, interaction_count, last_contacted_at, notes, created_at, updated_at
		FROM contacts
		WHERE user_id = $1
		ORDER BY interaction_count DESC, last_contacted_at DESC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("mail.ExportUserMailArchive: list contacts: %w", err)
	}
	defer rows.Close()

	out := make([]Contact, 0)
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.ID, &c.Email, &c.DisplayName, &c.InteractionCount, &c.LastContactedAt, &c.Notes, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) loadLocalAttachmentsForExport(ctx context.Context, userID, messageID uuid.UUID, draftUploadIDs []uuid.UUID) []OutgoingAttachment {
	if s.db == nil || s.blobs == nil {
		return nil
	}
	var out []OutgoingAttachment
	var totalBytes int64

	aRows, err := s.db.Query(ctx, `
		SELECT filename, content_type, COALESCE(content_id, ''), is_inline, COALESCE(blob_key, ''), COALESCE(stored_remotely, FALSE), cached_until
		FROM attachments
		WHERE user_id = $1 AND message_id = $2 AND COALESCE(blob_key, '') <> ''
		ORDER BY created_at ASC
	`, userID, messageID)
	if err == nil {
		for aRows.Next() {
			var (
				fname, ctype, cid, bkey string
				isInline, remote        bool
				cachedUntil             *time.Time
			)
			if aRows.Scan(&fname, &ctype, &cid, &isInline, &bkey, &remote, &cachedUntil) != nil || bkey == "" {
				continue
			}
			if remote && cachedUntil != nil && !time.Now().UTC().Before(*cachedUntil) {
				continue
			}
			rc, oErr := s.blobs.Open(bkey)
			if oErr != nil {
				continue
			}
			rem := maxRawEmailBytes - totalBytes
			if rem <= 0 {
				_ = rc.Close()
				break
			}
			data, rErr := io.ReadAll(io.LimitReader(rc, rem+1))
			_ = rc.Close()
			if rErr != nil || int64(len(data)) > rem {
				continue
			}
			totalBytes += int64(len(data))
			out = append(out, OutgoingAttachment{
				Filename:    fname,
				ContentType: ctype,
				ContentID:   cid,
				IsInline:    isInline,
				Data:        data,
			})
		}
		aRows.Close()
	}

	if len(draftUploadIDs) > 0 {
		uRows, uErr := s.db.Query(ctx, `
			SELECT filename, content_type, blob_key
			FROM upload_blobs
			WHERE user_id = $1 AND id = ANY($2)
		`, userID, draftUploadIDs)
		if uErr == nil {
			for uRows.Next() {
				var fname, ctype, bkey string
				if uRows.Scan(&fname, &ctype, &bkey) != nil || bkey == "" {
					continue
				}
				rc, oErr := s.blobs.Open(bkey)
				if oErr != nil {
					continue
				}
				rem := maxRawEmailBytes - totalBytes
				if rem <= 0 {
					_ = rc.Close()
					break
				}
				data, rErr := io.ReadAll(io.LimitReader(rc, rem+1))
				_ = rc.Close()
				if rErr != nil || int64(len(data)) > rem {
					continue
				}
				totalBytes += int64(len(data))
				out = append(out, OutgoingAttachment{
					Filename:    fname,
					ContentType: ctype,
					Data:        data,
				})
			}
			uRows.Close()
		}
	}
	return out
}

func (s *Service) ExportUserMailArchive(ctx context.Context, userID uuid.UUID, w io.Writer) error {
	if s.db == nil {
		return fmt.Errorf("mail.ExportUserMailArchive: db unavailable")
	}

	zw := zip.NewWriter(w)

	accounts, err := s.ListAccounts(ctx, userID)
	if err != nil {
		return err
	}
	folders, err := s.ListFolders(ctx, userID, nil)
	if err != nil {
		return err
	}
	labels, err := s.ListLabels(ctx, userID)
	if err != nil {
		return err
	}
	contacts, err := s.listAllContactsForExport(ctx, userID)
	if err != nil {
		return err
	}

	type exportedMsgMeta struct {
		ID           uuid.UUID      `json:"id"`
		AccountID    uuid.UUID      `json:"account_id"`
		ThreadID     uuid.UUID      `json:"thread_id"`
		FolderPath   string         `json:"folder_path"`
		FolderRole   string         `json:"folder_role"`
		RFCMessageID string         `json:"rfc_message_id,omitempty"`
		FromName     string         `json:"from_name,omitempty"`
		FromEmail    string         `json:"from_email,omitempty"`
		To           []Address      `json:"to,omitempty"`
		Cc           []Address      `json:"cc,omitempty"`
		Subject      string         `json:"subject"`
		IsRead       bool           `json:"is_read"`
		IsStarred    bool           `json:"is_starred"`
		IsDraft      bool           `json:"is_draft"`
		SentAt       time.Time      `json:"sent_at"`
		Calendar     *CalendarEvent `json:"calendar_event,omitempty"`
	}

	rows, err := s.db.Query(ctx, `
		SELECT m.id, m.account_id, m.thread_id, f.remote_path, f.role,
		       COALESCE(m.rfc_message_id, ''), COALESCE(m.in_reply_to, ''), m.references_ids,
		       m.from_name, m.from_email, m.to_json, m.cc_json,
		       m.subject, m.body_text, m.body_html_clean,
		       m.is_read, m.is_starred, m.is_draft, m.sent_at,
		       COALESCE(m.raw_blob_key, ''), COALESCE(m.raw_stored_remotely, FALSE), m.raw_cached_until,
		       m.attachment_ids, m.calendar_event_json
		FROM messages m
		JOIN folders f ON f.id = m.folder_id
		WHERE m.user_id = $1
		ORDER BY m.account_id, m.sent_at ASC
	`, userID)
	if err != nil {
		return fmt.Errorf("mail.ExportUserMailArchive: query messages: %w", err)
	}
	defer rows.Close()

	mboxW, err := zw.Create("mail.mbox")
	if err != nil {
		return err
	}

	nowUTC := time.Now().UTC()
	unreachableAccounts := make(map[uuid.UUID]bool)
	remoteFetchCount := 0

	metas := make([]exportedMsgMeta, 0)
	for rows.Next() {
		var (
			meta              exportedMsgMeta
			inReplyTo         string
			refs              []string
			toRaw             []byte
			ccRaw             []byte
			bodyText          string
			bodyHTML          string
			rawBlobKey        string
			rawStoredRemotely bool
			rawCachedUntil    *time.Time
			draftAttIDs       []uuid.UUID
			calRaw            []byte
		)
		if err := rows.Scan(
			&meta.ID, &meta.AccountID, &meta.ThreadID, &meta.FolderPath, &meta.FolderRole,
			&meta.RFCMessageID, &inReplyTo, &refs,
			&meta.FromName, &meta.FromEmail, &toRaw, &ccRaw,
			&meta.Subject, &bodyText, &bodyHTML,
			&meta.IsRead, &meta.IsStarred, &meta.IsDraft, &meta.SentAt,
			&rawBlobKey, &rawStoredRemotely, &rawCachedUntil,
			&draftAttIDs, &calRaw,
		); err != nil {
			return err
		}
		_ = json.Unmarshal(toRaw, &meta.To)
		_ = json.Unmarshal(ccRaw, &meta.Cc)
		if len(calRaw) > 0 {
			var ce CalendarEvent
			if json.Unmarshal(calRaw, &ce) == nil {
				meta.Calendar = &ce
			}
		}
		metas = append(metas, meta)

		var rawBytes []byte
		if rawBlobKey != "" && s.blobs != nil && (!rawStoredRemotely || rawCachedUntil == nil || nowUTC.Before(*rawCachedUntil)) {
			if rc, openErr := s.blobs.Open(rawBlobKey); openErr == nil {
				rawBytes, _ = io.ReadAll(io.LimitReader(rc, maxRawEmailBytes))
				_ = rc.Close()
			}
		}
		if len(rawBytes) == 0 && rawStoredRemotely && !unreachableAccounts[meta.AccountID] && remoteFetchCount < maxExportOnDemandFetches && ctx.Err() == nil {
			fetchCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			fetched, fErr := s.fetchRawFromIMAP(fetchCtx, userID, meta.ID)
			cancel()
			remoteFetchCount++
			if fErr == nil && len(fetched) > 0 {
				rawBytes = fetched
			} else if fErr != nil && !errors.Is(fErr, ErrNotFound) {
				unreachableAccounts[meta.AccountID] = true
			}
		}
		if len(rawBytes) == 0 {
			localAtts := s.loadLocalAttachmentsForExport(ctx, userID, meta.ID, draftAttIDs)
			rawBytes = synthesizeRichRFC2822Message(
				meta.FromName, meta.FromEmail, meta.To, meta.Cc,
				meta.Subject, meta.RFCMessageID, inReplyTo, refs,
				meta.SentAt, bodyText, bodyHTML, localAtts,
			)
		}

		envSender := strings.TrimSpace(meta.FromEmail)
		if envSender == "" {
			envSender = "MAILER-DAEMON"
		}
		if _, err := fmt.Fprintf(mboxW, "From %s %s\n", envSender, meta.SentAt.UTC().Format(time.ANSIC)); err != nil {
			return err
		}
		if err := writeMboxEscapedMessage(mboxW, rawBytes); err != nil {
			return err
		}
		if _, err := io.WriteString(mboxW, "\n"); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	writeJSONEntry := func(name string, v any) error {
		entryW, err := zw.Create(name)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(entryW)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}

	if err := writeJSONEntry("messages_metadata.json", metas); err != nil {
		return err
	}
	if err := writeJSONEntry("contacts.json", contacts); err != nil {
		return err
	}
	manifest := map[string]any{
		"exported_at":    time.Now().UTC(),
		"user_id":        userID,
		"accounts":       accounts,
		"folders":        folders,
		"labels":         labels,
		"messages_count": len(metas),
		"contacts_count": len(contacts),
	}
	if err := writeJSONEntry("manifest.json", manifest); err != nil {
		return err
	}

	return zw.Close()
}

func synthesizeRFC2822Message(
	fromName, fromEmail string,
	to, cc []Address,
	subject, rfcMsgID string,
	sentAt time.Time,
	bodyText string,
) []byte {
	return synthesizeRichRFC2822Message(fromName, fromEmail, to, cc, subject, rfcMsgID, "", nil, sentAt, bodyText, "", nil)
}

func writeQuotedPrintablePart(mw *multipart.Writer, contentType, body string) {
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Type", contentType)
	hdr.Set("Content-Transfer-Encoding", "quoted-printable")
	pw, err := mw.CreatePart(hdr)
	if err != nil {
		return
	}
	qpw := quotedprintable.NewWriter(pw)
	_, _ = io.WriteString(qpw, body)
	_ = qpw.Close()
}

func writeBase64AttachmentPart(mw *multipart.Writer, att OutgoingAttachment) {
	ctype, _ := sanitizeAttachmentContentType(att.ContentType)
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	cleanName := sanitizeSMTPHeaderParam(att.Filename)
	if cleanName == "" {
		cleanName = "attachment.bin"
	}
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Type", fmt.Sprintf("%s; name=%q", ctype, cleanName))
	hdr.Set("Content-Transfer-Encoding", "base64")
	disp := "attachment"
	if att.IsInline {
		disp = "inline"
	}
	hdr.Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, cleanName))
	if cid := strings.Trim(sanitizeSMTPHeaderParam(att.ContentID), "<>"); cid != "" {
		hdr.Set("Content-ID", "<"+cid+">")
	}
	pw, err := mw.CreatePart(hdr)
	if err != nil {
		return
	}
	encoded := base64.StdEncoding.EncodeToString(att.Data)
	for i := 0; i < len(encoded); i += 76 {
		end := i + 76
		if end > len(encoded) {
			end = len(encoded)
		}
		_, _ = io.WriteString(pw, encoded[i:end]+"\r\n")
	}
}

func synthesizeRichRFC2822Message(
	fromName, fromEmail string,
	to, cc []Address,
	subject, rfcMsgID, inReplyTo string,
	refs []string,
	sentAt time.Time,
	bodyText, bodyHTML string,
	atts []OutgoingAttachment,
) []byte {
	var hdr strings.Builder
	cleanFromName := sanitizeSMTPHeaderParam(fromName)
	cleanFromEmail := sanitizeSMTPHeaderParam(fromEmail)
	if cleanFromName != "" && cleanFromEmail != "" {
		hdr.WriteString(fmt.Sprintf("From: %q <%s>\r\n", cleanFromName, cleanFromEmail))
	} else if cleanFromEmail != "" {
		hdr.WriteString("From: " + cleanFromEmail + "\r\n")
	}
	if len(to) > 0 {
		parts := make([]string, 0, len(to))
		for _, a := range to {
			if e := sanitizeSMTPHeaderParam(a.Email); e != "" {
				parts = append(parts, e)
			}
		}
		if len(parts) > 0 {
			hdr.WriteString("To: " + strings.Join(parts, ", ") + "\r\n")
		}
	}
	if len(cc) > 0 {
		parts := make([]string, 0, len(cc))
		for _, a := range cc {
			if e := sanitizeSMTPHeaderParam(a.Email); e != "" {
				parts = append(parts, e)
			}
		}
		if len(parts) > 0 {
			hdr.WriteString("Cc: " + strings.Join(parts, ", ") + "\r\n")
		}
	}
	hdr.WriteString("Subject: " + sanitizeSMTPHeaderParam(subject) + "\r\n")
	hdr.WriteString("Date: " + sentAt.UTC().Format(time.RFC1123Z) + "\r\n")
	if cleanID := strings.Trim(sanitizeSMTPHeaderParam(rfcMsgID), "<>"); cleanID != "" {
		hdr.WriteString("Message-ID: <" + cleanID + ">\r\n")
	}
	if cleanReply := strings.Trim(sanitizeSMTPHeaderParam(inReplyTo), "<>"); cleanReply != "" {
		hdr.WriteString("In-Reply-To: <" + cleanReply + ">\r\n")
	}
	if len(refs) > 0 {
		cleanRefs := make([]string, 0, len(refs))
		for _, r := range refs {
			if cr := strings.Trim(sanitizeSMTPHeaderParam(r), "<>"); cr != "" {
				cleanRefs = append(cleanRefs, "<"+cr+">")
			}
		}
		if len(cleanRefs) > 0 {
			hdr.WriteString("References: " + strings.Join(cleanRefs, " ") + "\r\n")
		}
	}
	hdr.WriteString("MIME-Version: 1.0\r\n")

	hasHTML := strings.TrimSpace(bodyHTML) != ""
	if !hasHTML && len(atts) == 0 {
		hdr.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\n")
		hdr.WriteString(bodyText)
		return []byte(hdr.String())
	}

	plain := bodyText
	if strings.TrimSpace(plain) == "" && hasHTML {
		plain = extractPlainTextFromHTML(bodyHTML)
	}

	var bodyBuf bytes.Buffer
	if len(atts) == 0 {
		altW := multipart.NewWriter(&bodyBuf)
		hdr.WriteString(fmt.Sprintf("Content-Type: multipart/alternative; boundary=%q\r\n\r\n", altW.Boundary()))
		writeQuotedPrintablePart(altW, "text/plain; charset=utf-8", plain)
		writeQuotedPrintablePart(altW, "text/html; charset=utf-8", bodyHTML)
		_ = altW.Close()
	} else {
		mixW := multipart.NewWriter(&bodyBuf)
		hdr.WriteString(fmt.Sprintf("Content-Type: multipart/mixed; boundary=%q\r\n\r\n", mixW.Boundary()))
		if hasHTML {
			var altBuf bytes.Buffer
			altW := multipart.NewWriter(&altBuf)
			altHdr := make(textproto.MIMEHeader)
			altHdr.Set("Content-Type", fmt.Sprintf("multipart/alternative; boundary=%q", altW.Boundary()))
			if altPart, pErr := mixW.CreatePart(altHdr); pErr == nil {
				writeQuotedPrintablePart(altW, "text/plain; charset=utf-8", plain)
				writeQuotedPrintablePart(altW, "text/html; charset=utf-8", bodyHTML)
				_ = altW.Close()
				_, _ = altPart.Write(altBuf.Bytes())
			}
		} else {
			writeQuotedPrintablePart(mixW, "text/plain; charset=utf-8", plain)
		}
		for _, att := range atts {
			writeBase64AttachmentPart(mixW, att)
		}
		_ = mixW.Close()
	}

	var out bytes.Buffer
	out.WriteString(hdr.String())
	out.Write(bodyBuf.Bytes())
	return out.Bytes()
}

func writeMboxEscapedMessage(w io.Writer, raw []byte) error {
	br := bufio.NewReaderSize(bytes.NewReader(raw), 64*1024)
	for {
		chunk, isPrefix, err := br.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
		if bytes.HasPrefix(chunk, []byte("From ")) {
			if _, wErr := io.WriteString(w, ">"); wErr != nil {
				return wErr
			}
		}
		if _, wErr := w.Write(chunk); wErr != nil {
			return wErr
		}
		for isPrefix {
			chunk, isPrefix, err = br.ReadLine()
			if len(chunk) > 0 {
				if _, wErr := w.Write(chunk); wErr != nil {
					return wErr
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return err
			}
		}
		if _, wErr := io.WriteString(w, "\n"); wErr != nil {
			return wErr
		}
	}
	return nil
}

type cumulativeBudgetReader struct {
	r     io.Reader
	used  *int64
	limit int64
}

func (c *cumulativeBudgetReader) Read(p []byte) (int, error) {
	if *c.used > c.limit {
		return 0, errImportArchiveTooLarge
	}
	rem := c.limit - *c.used + 1
	if int64(len(p)) > rem {
		p = p[:rem]
	}
	n, err := c.r.Read(p)
	*c.used += int64(n)
	if *c.used > c.limit {
		return n, errImportArchiveTooLarge
	}
	return n, err
}

type singleEntryLimitReader struct {
	r     io.Reader
	used  int64
	limit int64
}

func (s *singleEntryLimitReader) Read(p []byte) (int, error) {
	if s.used > s.limit {
		return 0, errImportEntryTooLarge
	}
	rem := s.limit - s.used + 1
	if int64(len(p)) > rem {
		p = p[:rem]
	}
	n, err := s.r.Read(p)
	s.used += int64(n)
	if s.used > s.limit {
		return n, errImportEntryTooLarge
	}
	return n, err
}

func hasZipMagic(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	return (b[0] == 'P' && b[1] == 'K' && b[2] == 0x03 && b[3] == 0x04) ||
		(b[0] == 'P' && b[1] == 'K' && b[2] == 0x05 && b[3] == 0x06) ||
		(b[0] == 'P' && b[1] == 'K' && b[2] == 0x07 && b[3] == 0x08)
}

// ImportUserEMLOrMBOX streams and imports a single .eml message, a multi-message .mbox archive,
// or a .zip archive containing .eml/.mbox files into the account's INBOX (including bounded <= 2 MiB
// attachment text extraction into attachments.extracted_text and messages.search_text via ingestStreamedMessageWithResult).
func (s *Service) ImportUserEMLOrMBOX(
	ctx context.Context,
	userID, accountID uuid.UUID,
	filename string,
	r io.Reader,
) (*ImportResult, error) {
	if r == nil {
		return nil, fmt.Errorf("mail.ImportUserEMLOrMBOX: reader is required")
	}
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return nil, err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return nil, err
	}
	acc, _, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}
	folderID, err := s.ensureLocalFolder(ctx, userID, accountID, "inbox", "INBOX", "Inbox")
	if err != nil {
		return nil, fmt.Errorf("mail.ImportUserEMLOrMBOX: ensure inbox: %w", err)
	}

	res := &ImportResult{}
	err = walkImportStream(ctx, filename, r, maxImportMessagesPerRun, func(msgBytes []byte, totalBytes int64, oversized bool) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(bytes.TrimSpace(msgBytes)) == 0 {
			return nil
		}
		inserted, iErr := s.ingestStreamedMessageWithResult(ctx, acc, folderID, "inbox", 0, msgBytes, totalBytes, oversized, time.Now().UTC(), true, false, false, true)
		if iErr != nil {
			if errors.Is(iErr, ErrStorageQuotaExceeded) || errors.Is(iErr, context.Canceled) || errors.Is(iErr, context.DeadlineExceeded) {
				return iErr
			}
			res.Failed++
			return nil
		}
		if inserted {
			res.Imported++
		} else {
			res.Skipped++
		}
		return nil
	})
	if err != nil {
		return res, err
	}

	if res.Imported > 0 && s.hub != nil {
		_ = s.hub.Publish(ctx, userID, "mail.new", map[string]any{
			"account_id": accountID,
			"count":      res.Imported,
			"imported":   true,
		})
	}
	return res, nil
}

// walkImportStream dispatches .zip, .mbox, or .eml streams to incremental parsers while enforcing
// anti-bomb limits (<=2000 zip entries, reject nested .zip, <=35 MiB per entry, <=256 MiB cumulative).
func walkImportStream(
	ctx context.Context,
	filename string,
	r io.Reader,
	maxMessages int,
	onMessage func(msgBytes []byte, totalBytes int64, oversized bool) error,
) error {
	if maxMessages <= 0 {
		maxMessages = maxImportMessagesPerRun
	}
	lowerName := strings.ToLower(strings.TrimSpace(filename))
	br := bufio.NewReaderSize(r, 64*1024)
	peek, _ := br.Peek(512)
	if len(peek) == 0 {
		return nil
	}

	isZip := strings.HasSuffix(lowerName, ".zip") || hasZipMagic(peek)
	if isZip {
		return walkZipImportStream(ctx, br, maxMessages, onMessage)
	}

	var cumulativeBytes int64
	budgetReader := &cumulativeBudgetReader{
		r:     br,
		used:  &cumulativeBytes,
		limit: maxImportArchiveBytes,
	}

	isMbox := strings.HasSuffix(lowerName, ".mbox")
	if !isMbox && !strings.HasSuffix(lowerName, ".eml") {
		trimmed := bytes.TrimLeft(peek, "\r\n")
		isMbox = bytes.HasPrefix(trimmed, []byte("From "))
	}

	if isMbox {
		return streamMBOXReader(ctx, budgetReader, maxMessages, onMessage)
	}

	return readSingleEMLStream(budgetReader, onMessage)
}

func readSingleEMLStream(
	r io.Reader,
	onMessage func(msgBytes []byte, totalBytes int64, oversized bool) error,
) error {
	raw, err := io.ReadAll(io.LimitReader(r, maxRawEmailBytes+1))
	if err != nil {
		return fmt.Errorf("mail.ImportUserEMLOrMBOX: read eml: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if int64(len(raw)) > maxRawEmailBytes {
		extra, dErr := io.Copy(io.Discard, r)
		if dErr != nil {
			return fmt.Errorf("mail.ImportUserEMLOrMBOX: %w", dErr)
		}
		totalBytes := int64(len(raw)) + extra
		prefix := raw
		if int64(len(prefix)) > oversizedPrefixBytes {
			prefix = append([]byte(nil), prefix[:oversizedPrefixBytes]...)
		}
		return onMessage(prefix, totalBytes, true)
	}
	return onMessage(raw, int64(len(raw)), false)
}

type pagedZipReaderAt struct {
	pages [][]byte
	size  int64
}

func (p *pagedZipReaderAt) ReadAt(b []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative read offset %d", off)
	}
	if len(b) == 0 {
		return 0, nil
	}
	if off >= p.size {
		return 0, io.EOF
	}
	copied := 0
	curOff := off
	for copied < len(b) && curOff < p.size {
		pageIdx := int(curOff / zipReaderPageBytes)
		pageOff := int(curOff % zipReaderPageBytes)
		if pageIdx >= len(p.pages) {
			break
		}
		page := p.pages[pageIdx]
		if pageOff >= len(page) {
			break
		}
		n := copy(b[copied:], page[pageOff:])
		if n == 0 {
			break
		}
		copied += n
		curOff += int64(n)
	}
	if copied < len(b) {
		return copied, io.EOF
	}
	return copied, nil
}

func spoolZipReaderAt(r io.Reader) (io.ReaderAt, int64, func(), error) {
	var pages [][]byte
	var totalSize int64
	limited := io.LimitReader(r, maxImportArchiveBytes+1)
	for {
		page := make([]byte, zipReaderPageBytes)
		n, err := io.ReadFull(limited, page)
		if n > 0 {
			pages = append(pages, page[:n])
			totalSize += int64(n)
			if totalSize > maxImportArchiveBytes {
				return nil, 0, func() {}, fmt.Errorf("mail.ImportUserEMLOrMBOX: %w", errImportArchiveTooLarge)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return nil, 0, func() {}, fmt.Errorf("mail.ImportUserEMLOrMBOX: read zip: %w", err)
		}
	}
	return &pagedZipReaderAt{pages: pages, size: totalSize}, totalSize, func() {}, nil
}

func acquireZipImportSlot(ctx context.Context) (func(), error) {
	if ctx == nil {
		zipImportSemaphore <- struct{}{}
		return func() { <-zipImportSemaphore }, nil
	}
	select {
	case zipImportSemaphore <- struct{}{}:
		return func() { <-zipImportSemaphore }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func walkZipImportStream(
	ctx context.Context,
	r io.Reader,
	maxMessages int,
	onMessage func(msgBytes []byte, totalBytes int64, oversized bool) error,
) error {
	releaseSlot, err := acquireZipImportSlot(ctx)
	if err != nil {
		return err
	}
	defer releaseSlot()

	ra, size, cleanup, err := spoolZipReaderAt(r)
	if err != nil {
		return err
	}
	defer cleanup()

	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return fmt.Errorf("mail.ImportUserEMLOrMBOX: invalid zip archive: %w", err)
	}
	if len(zr.File) > maxImportZipEntries {
		return fmt.Errorf("mail.ImportUserEMLOrMBOX: %w (%d > %d)", errImportTooManyEntries, len(zr.File), maxImportZipEntries)
	}

	var totalDecompressed int64
	emittedMessages := 0

	for _, zf := range zr.File {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		cleanPath := strings.ReplaceAll(strings.TrimSpace(zf.Name), "\\", "/")
		lowerPath := strings.ToLower(cleanPath)
		baseName := path.Base(lowerPath)

		// Layer 2a: explicitly reject nested .zip archives anywhere inside the zip.
		if strings.HasSuffix(lowerPath, ".zip") {
			return fmt.Errorf("mail.ImportUserEMLOrMBOX: %w: %q", errImportNestedZip, zf.Name)
		}
		if zf.FileInfo().IsDir() || zf.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if strings.HasPrefix(lowerPath, "__macosx/") || strings.HasPrefix(baseName, "._") {
			continue
		}

		isEML := strings.HasSuffix(lowerPath, ".eml")
		isMBOX := strings.HasSuffix(lowerPath, ".mbox")
		if !isEML && !isMBOX {
			continue
		}
		if emittedMessages >= maxMessages {
			break
		}

		rc, err := zf.Open()
		if err != nil {
			return fmt.Errorf("mail.ImportUserEMLOrMBOX: open zip entry %q: %w", zf.Name, err)
		}

		// Layer 3 & Layer 4: enforce both <= 35 MiB per entry via io.LimitReader / singleEntryLimitReader
		// AND <= 256 MiB cumulative decompressed bytes across the entire archive.
		cumReader := &cumulativeBudgetReader{
			r:     rc,
			used:  &totalDecompressed,
			limit: maxImportArchiveBytes,
		}
		entryReader := &singleEntryLimitReader{
			r:     io.LimitReader(cumReader, maxImportEntryBytes+1),
			limit: maxImportEntryBytes,
		}
		entryBuf := bufio.NewReaderSize(entryReader, 32*1024)
		magic, _ := entryBuf.Peek(4)
		if hasZipMagic(magic) {
			_ = rc.Close()
			return fmt.Errorf("mail.ImportUserEMLOrMBOX: %w: %q", errImportNestedZip, zf.Name)
		}

		if isEML {
			entryBytes, readErr := io.ReadAll(io.LimitReader(entryBuf, maxImportEntryBytes+1))
			_ = rc.Close()
			if readErr != nil {
				return fmt.Errorf("mail.ImportUserEMLOrMBOX: read zip entry %q: %w", zf.Name, readErr)
			}
			if int64(len(entryBytes)) > maxImportEntryBytes {
				return fmt.Errorf("mail.ImportUserEMLOrMBOX: %w: %q", errImportEntryTooLarge, zf.Name)
			}
			if len(bytes.TrimSpace(entryBytes)) == 0 {
				continue
			}
			if err := onMessage(entryBytes, int64(len(entryBytes)), false); err != nil {
				return err
			}
			emittedMessages++
		} else {
			remMsgs := maxMessages - emittedMessages
			sErr := streamMBOXReader(ctx, entryBuf, remMsgs, func(msgBytes []byte, totalBytes int64, oversized bool) error {
				emittedMessages++
				return onMessage(msgBytes, totalBytes, oversized)
			})
			_ = rc.Close()
			if sErr != nil {
				return fmt.Errorf("mail.ImportUserEMLOrMBOX: read mbox entry %q: %w", zf.Name, sErr)
			}
		}
	}
	return nil
}

// streamMBOXReader scans an MBOX stream line-by-line, emitting one message at a time without
// holding multiple messages in memory simultaneously.
func streamMBOXReader(
	ctx context.Context,
	r io.Reader,
	maxMessages int,
	onMessage func(msgBytes []byte, totalBytes int64, oversized bool) error,
) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var cur bytes.Buffer
	var curTotal int64
	curOversized := false
	inMsg := false
	emitted := 0

	flushCurrent := func() error {
		if !inMsg || curTotal == 0 {
			cur.Reset()
			curTotal = 0
			curOversized = false
			return nil
		}
		payload := append([]byte(nil), cur.Bytes()...)
		total := curTotal
		over := curOversized
		cur.Reset()
		curTotal = 0
		curOversized = false
		emitted++
		return onMessage(payload, total, over)
	}

	appendMsgBytes := func(b []byte) {
		curTotal += int64(len(b))
		if curOversized {
			return
		}
		if int64(cur.Len()+len(b)) > maxRawEmailBytes {
			curOversized = true
			if int64(cur.Len()) < oversizedPrefixBytes {
				need := int(oversizedPrefixBytes) - cur.Len()
				if need > len(b) {
					need = len(b)
				}
				cur.Write(b[:need])
			} else if int64(cur.Len()) > oversizedPrefixBytes {
				cur.Truncate(int(oversizedPrefixBytes))
			}
			return
		}
		cur.Write(b)
	}

	for {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		line, isPrefix, err := br.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}

		// Fast path for normal lines that fit in 64 KiB buffer.
		if !isPrefix {
			lineStr := string(line)
			if strings.HasPrefix(lineStr, "From ") && isMboxSeparatorLine(lineStr) {
				if inMsg && curTotal > 0 {
					if fErr := flushCurrent(); fErr != nil {
						return fErr
					}
					if maxMessages > 0 && emitted >= maxMessages {
						return nil
					}
				}
				inMsg = true
				continue
			}
			if !inMsg {
				inMsg = true
			}
			if bytes.HasPrefix(line, []byte(">From ")) {
				line = line[1:]
			}
			appendMsgBytes(line)
			appendMsgBytes([]byte("\r\n"))
			continue
		}

		// Long line (>64 KiB): cannot be a standard MBOX "From <addr> <ctime>" separator if >4 KiB,
		// so stream chunks directly into the message accumulator without unbounded line allocation.
		if !inMsg {
			inMsg = true
		}
		firstChunk := line
		if bytes.HasPrefix(firstChunk, []byte(">From ")) {
			firstChunk = firstChunk[1:]
		}
		appendMsgBytes(firstChunk)
		for isPrefix {
			var chunk []byte
			chunk, isPrefix, err = br.ReadLine()
			if len(chunk) > 0 {
				appendMsgBytes(chunk)
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return err
			}
		}
		appendMsgBytes([]byte("\r\n"))
	}

	if inMsg && curTotal > 0 && (maxMessages <= 0 || emitted < maxMessages) {
		if err := flushCurrent(); err != nil {
			return err
		}
	}
	return nil
}

func splitMBOXMessages(raw []byte, maxMessages int) [][]byte {
	var messages [][]byte
	_ = streamMBOXReader(context.Background(), bytes.NewReader(raw), maxMessages, func(msgBytes []byte, _ int64, _ bool) error {
		messages = append(messages, msgBytes)
		return nil
	})
	return messages
}

var mboxWeekdays = map[string]bool{
	"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true,
}

var mboxMonths = map[string]bool{
	"jan": true, "feb": true, "mar": true, "apr": true, "may": true, "jun": true,
	"jul": true, "aug": true, "sep": true, "oct": true, "nov": true, "dec": true,
}

func isValidMboxClockToken(tok string) bool {
	parts := strings.Split(tok, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || len(parts[0]) != 2 || len(parts[1]) != 2 || h < 0 || h > 23 || m < 0 || m > 59 {
		return false
	}
	if len(parts) == 3 {
		sec, err3 := strconv.Atoi(parts[2])
		if err3 != nil || len(parts[2]) != 2 || sec < 0 || sec > 60 {
			return false
		}
	}
	return true
}

func isValidMboxYearToken(tok string) bool {
	if len(tok) != 4 {
		return false
	}
	yr, err := strconv.Atoi(tok)
	return err == nil && yr >= 1970 && yr <= 2199
}

func isMboxSeparatorLine(line string) bool {
	if !strings.HasPrefix(line, "From ") || len(line) > 1024 {
		return false
	}
	fields := strings.Fields(line)
	if len(fields) < 3 || fields[0] != "From" {
		return false
	}
	// Support rare RFC3339/ISO8601 timestamp mbox header ("From sender 2026-01-02T15:04:05Z").
	if len(fields) == 3 {
		if _, err := time.Parse(time.RFC3339, fields[2]); err == nil {
			return true
		}
		return false
	}
	// Standard ANSI ctime tail: <Dow> <Mon> <Day> <HH:MM:SS> [TZ] <YYYY> [TZ]
	tail := fields[2:]
	if len(tail) < 5 || len(tail) > 7 {
		return false
	}
	dow := strings.ToLower(strings.TrimSuffix(tail[0], ","))
	mon := strings.ToLower(tail[1])
	if !mboxWeekdays[dow] || !mboxMonths[mon] {
		return false
	}
	day, err := strconv.Atoi(tail[2])
	if err != nil || day < 1 || day > 31 {
		return false
	}
	if !isValidMboxClockToken(tail[3]) {
		return false
	}
	for _, tok := range tail[4:] {
		if isValidMboxYearToken(tok) {
			return true
		}
	}
	return false
}
