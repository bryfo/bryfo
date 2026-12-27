package mail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"bryfo/internal/storage"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"
)

func syntheticOfflineMessageID(raw []byte) string {
	return "import-" + storage.SHA256Hex(raw) + "@bryfo.local"
}

func wrapStorageQuotaError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrStorageQuotaExceeded) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrStorageQuotaExceeded, err)
}

const (
	maxRawEmailBytes        int64 = 35 << 20 // 35 MiB per message safety cap
	oversizedPrefixBytes    int64 = 64 << 10 // 64 KiB header/text summary cap for oversized mail
	defaultMaxCustomFolders       = 100
	reconcileFlagsWindow          = 100
)

var ignoredCustomFolderNames = map[string]bool{
	"contacts":             true,
	"calendar":             true,
	"tasks":                true,
	"notes":                true,
	"journal":              true,
	"outbox":               true,
	"sync issues":          true,
	"conversation history": true,
	"rss feeds":            true,
	"suggested contacts":   true,
	"important":            true,
}

// shouldSyncFolder determines whether an IMAP mailbox should be synced.
// Includes inbox, sent, drafts, archive (e.g. [Gmail]/All Mail, Archive), trash, spam,
// and standard custom folders while skipping \Noselect, \NonExistent, and non-mail noise.
func shouldSyncFolder(remotePath, role string, attrs []imap.MailboxAttr) bool {
	if slices.Contains(attrs, imap.MailboxAttrNoSelect) || slices.Contains(attrs, imap.MailboxAttrNonExistent) {
		return false
	}
	if slices.Contains(attrs, imap.MailboxAttrImportant) {
		return false
	}
	switch role {
	case "inbox", "sent", "drafts", "archive", "trash", "spam":
		return true
	case "starred":
		// Starred is a virtual view in Gmail; flags are already synced per message.
		return false
	case "custom":
		lower := strings.ToLower(strings.TrimSpace(remotePath))
		if strings.HasPrefix(lower, "[gmail]/") || strings.HasPrefix(lower, "[google mail]/") {
			return false
		}
		leaf := lower
		if idx := strings.LastIndexAny(leaf, "/."); idx >= 0 && idx+1 < len(leaf) {
			leaf = leaf[idx+1:]
		}
		if ignoredCustomFolderNames[leaf] || ignoredCustomFolderNames[lower] {
			return false
		}
		return true
	default:
		return false
	}
}

func folderSyncPriority(role string) int {
	switch role {
	case "inbox":
		return 0
	case "sent":
		return 1
	case "drafts":
		return 2
	case "archive":
		return 3
	case "custom":
		return 4
	case "spam":
		return 5
	case "trash":
		return 6
	default:
		return 7
	}
}

type streamedMessage struct {
	UID          imap.UID
	Flags        []imap.Flag
	InternalDate time.Time
	RFC822Size   int64
	Raw          []byte
	Oversized    bool
}

// readStreamedFetchMessage drains one IMAP FETCH message incrementally without buffering
// arbitrarily large payloads in memory. If the body exceeds maxBytes, only the first
// oversizedPrefixBytes are kept for summary parsing and the remainder is discarded.
func readStreamedFetchMessage(msg *imapclient.FetchMessageData, maxBytes int64) (*streamedMessage, error) {
	if maxBytes <= 0 {
		maxBytes = maxRawEmailBytes
	}
	sm := &streamedMessage{}
	for {
		item := msg.Next()
		if item == nil {
			break
		}
		switch data := item.(type) {
		case imapclient.FetchItemDataUID:
			sm.UID = data.UID
		case imapclient.FetchItemDataFlags:
			sm.Flags = data.Flags
		case imapclient.FetchItemDataInternalDate:
			sm.InternalDate = data.Time
		case imapclient.FetchItemDataRFC822Size:
			sm.RFC822Size = data.Size
		case imapclient.FetchItemDataBodySection:
			if data.Literal == nil {
				continue
			}
			litSize := data.Literal.Size()
			if litSize > maxBytes {
				prefix, err := io.ReadAll(io.LimitReader(data.Literal, oversizedPrefixBytes))
				_, _ = io.Copy(io.Discard, data.Literal)
				if err != nil {
					return nil, err
				}
				sm.Raw = prefix
				sm.Oversized = true
				if litSize > sm.RFC822Size {
					sm.RFC822Size = litSize
				}
				continue
			}

			raw, err := io.ReadAll(io.LimitReader(data.Literal, maxBytes+1))
			if err != nil {
				_, _ = io.Copy(io.Discard, data.Literal)
				return nil, err
			}
			if int64(len(raw)) > maxBytes {
				extra, _ := io.Copy(io.Discard, data.Literal)
				sm.Oversized = true
				total := int64(len(raw)) + extra
				if total > sm.RFC822Size {
					sm.RFC822Size = total
				}
				if int64(len(raw)) > oversizedPrefixBytes {
					sm.Raw = append([]byte(nil), raw[:oversizedPrefixBytes]...)
				} else {
					sm.Raw = raw
				}
			} else {
				sm.Raw = raw
				if int64(len(raw)) > sm.RFC822Size {
					sm.RFC822Size = int64(len(raw))
				}
			}
		}
	}
	return sm, nil
}

// reconcileRecentFolderFlags fetches lightweight UID + FLAGS for the latest N known local messages
// in a folder so read/star/delete changes made on other mail clients propagate back into Bryfo DB.
func (s *Service) reconcileRecentFolderFlags(
	ctx context.Context,
	c *imapclient.Client,
	acc *Account,
	folderID uuid.UUID,
	remotePath string,
) error {
	type localMsg struct {
		id         uuid.UUID
		threadID   uuid.UUID
		uid        int64
		isRead     bool
		isStarred  bool
		rawBlobKey string
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, thread_id, imap_uid, is_read, is_starred, COALESCE(raw_blob_key, '')
		FROM messages
		WHERE folder_id = $1 AND imap_uid IS NOT NULL
		ORDER BY imap_uid DESC
		LIMIT $2
	`, folderID, reconcileFlagsWindow)
	if err != nil {
		return err
	}
	defer rows.Close()

	known := make(map[int64]localMsg)
	var uidSet imap.UIDSet
	for rows.Next() {
		var m localMsg
		if err := rows.Scan(&m.id, &m.threadID, &m.uid, &m.isRead, &m.isStarred, &m.rawBlobKey); err == nil && m.uid > 0 {
			known[m.uid] = m
			uidSet.AddNum(imap.UID(m.uid))
		}
	}
	if err := rows.Err(); err != nil || len(known) == 0 {
		return err
	}

	fetchCmd := c.Fetch(uidSet, &imap.FetchOptions{
		UID:   true,
		Flags: true,
	})
	seenOnServer := make(map[int64]struct{}, len(known))
	dirtyThreads := make(map[uuid.UUID]struct{})
	deletedMsgIDs := make([]uuid.UUID, 0)
	deletedThreadIDs := make(map[uuid.UUID]struct{})

	for {
		msg := fetchCmd.Next()
		if msg == nil {
			break
		}
		var uid imap.UID
		var flags []imap.Flag
		for {
			item := msg.Next()
			if item == nil {
				break
			}
			switch d := item.(type) {
			case imapclient.FetchItemDataUID:
				uid = d.UID
			case imapclient.FetchItemDataFlags:
				flags = d.Flags
			}
		}
		if uid == 0 {
			continue
		}
		local, ok := known[int64(uid)]
		if !ok {
			continue
		}
		if slices.Contains(flags, imap.FlagDeleted) {
			deletedMsgIDs = append(deletedMsgIDs, local.id)
			deletedThreadIDs[local.threadID] = struct{}{}
			continue
		}
		seenOnServer[int64(uid)] = struct{}{}
		remoteRead := slices.Contains(flags, imap.FlagSeen)
		remoteStarred := slices.Contains(flags, imap.FlagFlagged)
		if remoteRead != local.isRead || remoteStarred != local.isStarred {
			if _, err := s.db.Exec(ctx, `
				UPDATE messages SET is_read = $1, is_starred = $2 WHERE id = $3
			`, remoteRead, remoteStarred, local.id); err == nil {
				dirtyThreads[local.threadID] = struct{}{}
			}
		}
	}
	if err := fetchCmd.Close(); err != nil {
		// Do not treat missing UIDs as deleted if the FETCH itself errored.
		return fmt.Errorf("reconcile flags fetch %q: %w", remotePath, err)
	}

	// Any UID in the queried window that no longer exists on the IMAP folder was deleted or moved remotely.
	for uid, local := range known {
		if _, exists := seenOnServer[uid]; !exists {
			if !slices.Contains(deletedMsgIDs, local.id) {
				deletedMsgIDs = append(deletedMsgIDs, local.id)
				deletedThreadIDs[local.threadID] = struct{}{}
			}
		}
	}

	if len(deletedMsgIDs) > 0 {
		blobsToDelete := s.collectMessageBlobKeys(ctx, acc.UserID, deletedMsgIDs)
		freedBytes := s.collectMessageLocalBytes(ctx, acc.UserID, deletedMsgIDs)
		inClause, idArgs, _ := inUUIDClause(s.db.Dialect(), "id", 2, deletedMsgIDs)
		delArgs := append([]any{acc.UserID}, idArgs...)
		if tag, err := s.db.Exec(ctx, `DELETE FROM messages WHERE user_id = $1 AND `+inClause, delArgs...); err == nil {
			s.deleteBlobKeys(blobsToDelete)
			if tag.RowsAffected() > 0 && freedBytes > 0 {
				s.addUserStorageBytes(ctx, acc.UserID, -freedBytes)
			}
			for tid := range deletedThreadIDs {
				dirtyThreads[tid] = struct{}{}
			}
		}
	}

	if len(dirtyThreads) > 0 {
		tx, err := s.db.Begin(ctx)
		if err == nil {
			for tid := range dirtyThreads {
				var remain int
				if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE thread_id = $1 AND user_id = $2`, tid, acc.UserID).Scan(&remain); err == nil && remain == 0 {
					_, _ = tx.Exec(ctx, `DELETE FROM threads WHERE id = $1 AND user_id = $2`, tid, acc.UserID)
				} else {
					_ = recomputeThreadTx(ctx, tx, tid)
				}
			}
			_ = tx.Commit(ctx)
		}
	}
	return nil
}

type IMAPSyncTarget struct {
	AccountID  uuid.UUID `json:"account_id"`
	RemotePath string    `json:"remote_path"`
	FolderRole string    `json:"folder_role"`
	UID        int64     `json:"uid"`
	MessageID  uuid.UUID `json:"message_id"`
}

type IMAPWritebackEnqueuer interface {
	EnqueueIMAPWriteback(ctx context.Context, userID uuid.UUID, action string, targets []IMAPSyncTarget, destRemotePath string) error
	EnqueueAppendSent(ctx context.Context, userID, accountID uuid.UUID, sentPath string, rawMIME []byte) error
}

func (s *Service) snapshotThreadIMAPTargets(ctx context.Context, userID uuid.UUID, threadIDs []uuid.UUID) []IMAPSyncTarget {
	if len(threadIDs) == 0 || s.db == nil {
		return nil
	}
	inClause, idArgs, _ := inUUIDClause(s.db.Dialect(), "m.thread_id", 2, threadIDs)
	args := append([]any{userID}, idArgs...)
	rows, err := s.db.Query(ctx, `
		SELECT m.account_id, f.remote_path, f.role, m.imap_uid, m.id
		FROM messages m
		JOIN folders f ON f.id = m.folder_id
		WHERE m.user_id = $1 AND `+inClause+` AND m.imap_uid IS NOT NULL
	`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := make([]IMAPSyncTarget, 0)
	for rows.Next() {
		var t IMAPSyncTarget
		var uid int64
		if err := rows.Scan(&t.AccountID, &t.RemotePath, &t.FolderRole, &uid, &t.MessageID); err == nil && uid > 0 {
			t.UID = uid
			out = append(out, t)
		}
	}
	return out
}

func (s *Service) findRemoteFolderByRole(ctx context.Context, userID, accountID uuid.UUID, role string) string {
	var path string
	err := s.db.QueryRow(ctx, `
		SELECT remote_path FROM folders
		WHERE user_id = $1 AND account_id = $2 AND role = $3
		ORDER BY synced_at DESC NULLS LAST
		LIMIT 1
	`, userID, accountID, role).Scan(&path)
	if err == nil && path != "" {
		return path
	}
	return ""
}

func (s *Service) findFolderIDByRemotePath(ctx context.Context, userID, accountID uuid.UUID, remotePath string) uuid.UUID {
	var id uuid.UUID
	_ = s.db.QueryRow(ctx, `
		SELECT id FROM folders
		WHERE user_id = $1 AND account_id = $2 AND remote_path = $3
		LIMIT 1
	`, userID, accountID, remotePath).Scan(&id)
	return id
}

func isGmailAccount(acc *Account) bool {
	return acc.ProviderPreset == "gmail" || strings.Contains(strings.ToLower(acc.IMAPHost), "gmail")
}

func (s *Service) ensureRemoteArchiveFolder(ctx context.Context, c *imapclient.Client, userID, accountID uuid.UUID) string {
	const archiveName = "Archive"
	createErr := c.Create(archiveName, nil).Wait()
	if createErr != nil {
		// Check whether "Archive" already exists on the server (e.g. case-insensitive or pre-existing).
		mbs, lErr := c.List("", "*", nil).Collect()
		if lErr != nil {
			return ""
		}
		foundPath := ""
		for _, mb := range mbs {
			if strings.EqualFold(strings.TrimSpace(mb.Mailbox), archiveName) {
				foundPath = mb.Mailbox
				break
			}
		}
		if foundPath == "" {
			return ""
		}
		_ = c.Subscribe(foundPath).Wait()
		if s.db != nil {
			_, _ = s.db.Exec(ctx, `
				INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role)
				VALUES ($1, $2, $3, $4, $5, 'archive')
				ON CONFLICT (account_id, remote_path) DO UPDATE SET role = 'archive'
			`, uuid.New(), userID, accountID, foundPath, foundPath)
		}
		return foundPath
	}
	_ = c.Subscribe(archiveName).Wait()
	if s.db != nil {
		_, _ = s.db.Exec(ctx, `
			INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role)
			VALUES ($1, $2, $3, 'Archive', 'Archive', 'archive')
			ON CONFLICT (account_id, remote_path) DO UPDATE SET role = 'archive'
		`, uuid.New(), userID, accountID)
	}
	return archiveName
}

func extractCopyUIDMap(srcSet, dstSet imap.NumSet) map[imap.UID]imap.UID {
	srcUIDs, ok1 := srcSet.(imap.UIDSet)
	dstUIDs, ok2 := dstSet.(imap.UIDSet)
	if !ok1 || !ok2 {
		return nil
	}
	srcs, sok := srcUIDs.Nums()
	dsts, dok := dstUIDs.Nums()
	if !sok || !dok || len(srcs) == 0 || len(srcs) != len(dsts) {
		return nil
	}
	out := make(map[imap.UID]imap.UID, len(srcs))
	for i := range srcs {
		if srcs[i] > 0 && dsts[i] > 0 {
			out[srcs[i]] = dsts[i]
		}
	}
	return out
}

// imapMoveOrCopyDelete moves messages to destPath using RFC 6851 MOVE when supported,
// falling back to COPY + STORE \Deleted + (UID)EXPUNGE on older servers, returning any COPYUID mapping.
func imapMoveOrCopyDelete(c *imapclient.Client, uidSet imap.UIDSet, destPath string) (map[imap.UID]imap.UID, error) {
	if c.Caps().Has(imap.CapMove) || c.Caps().Has(imap.CapIMAP4rev2) {
		if mvData, err := c.Move(uidSet, destPath).Wait(); err == nil {
			if mvData != nil {
				return extractCopyUIDMap(mvData.SourceUIDs, mvData.DestUIDs), nil
			}
			return nil, nil
		}
	}
	cpData, err := c.Copy(uidSet, destPath).Wait()
	if err != nil {
		return nil, fmt.Errorf("imap copy to %q: %w", destPath, err)
	}
	var uidMap map[imap.UID]imap.UID
	if cpData != nil {
		uidMap = extractCopyUIDMap(cpData.SourceUIDs, cpData.DestUIDs)
	}
	if err := imapPermanentDelete(c, uidSet); err != nil {
		return nil, err
	}
	return uidMap, nil
}

// imapPermanentDelete marks messages \Deleted and expunges them (using UID EXPUNGE when available).
func imapPermanentDelete(c *imapclient.Client, uidSet imap.UIDSet) error {
	if err := c.Store(uidSet, &imap.StoreFlags{
		Op:     imap.StoreFlagsAdd,
		Silent: true,
		Flags:  []imap.Flag{imap.FlagDeleted},
	}, nil).Close(); err != nil {
		return fmt.Errorf("imap store \\Deleted: %w", err)
	}
	if c.Caps().Has(imap.CapUIDPlus) || c.Caps().Has(imap.CapIMAP4rev2) {
		return c.UIDExpunge(uidSet).Close()
	}
	return c.Expunge().Close()
}

// ExecuteIMAPWriteback synchronously runs IMAP flag/move/delete writebacks so Asynq workers can retry on transient errors.
func (s *Service) ExecuteIMAPWriteback(ctx context.Context, userID uuid.UUID, action string, targets []IMAPSyncTarget, destRemotePath string) error {
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return err
	}
	return s.runIMAPWriteback(ctx, userID, targets, action, destRemotePath)
}

// ExecuteAppendSent synchronously appends a sent raw MIME message into the account's Sent IMAP folder.
func (s *Service) ExecuteAppendSent(ctx context.Context, userID, accountID uuid.UUID, sentPath string, rawMIME []byte) error {
	if len(rawMIME) == 0 {
		return nil
	}
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return err
	}
	acc, sec, err := s.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrUserDisabled) {
			return nil
		}
		return err
	}
	secret, err := s.resolveValidSecret(ctx, acc, sec)
	if err != nil {
		return err
	}
	return s.appendToSentFolderSync(ctx, userID, acc, secret, sentPath, rawMIME)
}

func (s *Service) syncTargetsBackToIMAP(userID uuid.UUID, targets []IMAPSyncTarget, action string) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	_ = s.runIMAPWriteback(ctx, userID, targets, action, "")
}

func (s *Service) runIMAPWriteback(ctx context.Context, userID uuid.UUID, targets []IMAPSyncTarget, action, destRemotePath string) error {
	if len(targets) == 0 {
		return nil
	}
	if err := s.checkEmergencyReadOnly(ctx); err != nil {
		return err
	}
	if err := s.ensureUserActive(ctx, userID); err != nil {
		return err
	}

	type folderKey struct {
		accountID  uuid.UUID
		remotePath string
		folderRole string
	}
	grouped := make(map[folderKey][]IMAPSyncTarget)
	for _, t := range targets {
		k := folderKey{accountID: t.AccountID, remotePath: t.RemotePath, folderRole: t.FolderRole}
		grouped[k] = append(grouped[k], t)
	}

	byAccount := make(map[uuid.UUID][]folderKey)
	for k := range grouped {
		byAccount[k.accountID] = append(byAccount[k.accountID], k)
	}

	var firstErr error
	for accID, keys := range byAccount {
		acc, sec, err := s.GetAccountWithSecret(ctx, userID, accID)
		if err != nil {
			if !errors.Is(err, ErrNotFound) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		token, err := s.resolveValidSecret(ctx, acc, sec)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		c, err := s.DialAccountIMAP(ctx, acc, token, nil)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		for _, k := range keys {
			items := grouped[k]
			var set imap.UIDSet
			msgIDs := make([]uuid.UUID, 0, len(items))
			for _, it := range items {
				if it.UID <= 0 {
					continue
				}
				set.AddNum(imap.UID(it.UID))
				msgIDs = append(msgIDs, it.MessageID)
			}
			if len(msgIDs) == 0 {
				continue
			}

			if _, err := c.Select(k.remotePath, nil).Wait(); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}

			moveToDest := func(dest string) {
				if dest == "" || dest == k.remotePath {
					return
				}
				uidMap, mErr := imapMoveOrCopyDelete(c, set, dest)
				if mErr != nil {
					if s.logger != nil {
						s.logger.Warn("imap move failed", "account", acc.Email, "action", action, "dest", dest, "err", mErr)
					}
					if firstErr == nil {
						firstErr = mErr
					}
					return
				}
				s.applyMovedUIDMapping(ctx, userID, accID, dest, items, uidMap)
			}

			switch action {
			case "mark_read":
				if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close(); err != nil && firstErr == nil {
					firstErr = err
				}
			case "mark_unread":
				if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsDel, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close(); err != nil && firstErr == nil {
					firstErr = err
				}
			case "star":
				if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagFlagged}}, nil).Close(); err != nil && firstErr == nil {
					firstErr = err
				}
			case "unstar":
				if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsDel, Silent: true, Flags: []imap.Flag{imap.FlagFlagged}}, nil).Close(); err != nil && firstErr == nil {
					firstErr = err
				}
			case "archive":
				if isGmailAccount(acc) && strings.EqualFold(k.remotePath, "INBOX") {
					// On Gmail IMAP, deleting + expunging from INBOX removes the Inbox label while keeping mail in All Mail.
					if err := imapPermanentDelete(c, set); err != nil {
						if s.logger != nil {
							s.logger.Warn("imap gmail archive failed", "account", acc.Email, "err", err)
						}
						if firstErr == nil {
							firstErr = err
						}
					} else {
						s.clearMovedMessageUIDs(ctx, userID, msgIDs)
					}
				} else {
					dest := s.findRemoteFolderByRole(ctx, userID, accID, "archive")
					if dest == "" {
						dest = s.ensureRemoteArchiveFolder(ctx, c, userID, accID)
						// Re-select source mailbox in case Create/List altered server state on quirky servers
						if dest != "" {
							_, _ = c.Select(k.remotePath, nil).Wait()
						}
					}
					moveToDest(dest)
				}
			case "trash":
				moveToDest(s.findRemoteFolderByRole(ctx, userID, accID, "trash"))
			case "spam":
				moveToDest(s.findRemoteFolderByRole(ctx, userID, accID, "spam"))
			case "inbox":
				moveToDest(s.findRemoteFolderByRole(ctx, userID, accID, "inbox"))
			case "move_folder":
				moveToDest(destRemotePath)
			case "delete":
				if err := imapPermanentDelete(c, set); err != nil {
					if s.logger != nil {
						s.logger.Warn("imap permanent delete failed", "account", acc.Email, "folder", k.remotePath, "err", err)
					}
					if firstErr == nil {
						firstErr = err
					}
				}
			}
		}
		_ = c.Close()
	}
	return firstErr
}

func (s *Service) applyMovedUIDMapping(
	ctx context.Context,
	userID, accountID uuid.UUID,
	destPath string,
	items []IMAPSyncTarget,
	uidMap map[imap.UID]imap.UID,
) {
	if len(items) == 0 {
		return
	}
	destFolderID := s.findFolderIDByRemotePath(ctx, userID, accountID, destPath)
	unmapped := make([]uuid.UUID, 0, len(items))
	for _, it := range items {
		newUID, ok := uidMap[imap.UID(it.UID)]
		if ok && newUID > 0 && destFolderID != uuid.Nil {
			tag, err := s.db.Exec(ctx, `
				UPDATE messages
				SET folder_id = $4, imap_uid = $1
				WHERE id = $2 AND user_id = $3 AND (folder_id = $4 OR imap_uid IS NULL OR imap_uid = $5)
			`, int64(newUID), it.MessageID, userID, destFolderID, it.UID)
			if err == nil && tag.RowsAffected() > 0 {
				continue
			}
		} else if destFolderID != uuid.Nil {
			_, _ = s.db.Exec(ctx, `
				UPDATE messages
				SET folder_id = $1, imap_uid = NULL
				WHERE id = $2 AND user_id = $3
			`, destFolderID, it.MessageID, userID)
			continue
		}
		unmapped = append(unmapped, it.MessageID)
	}
	if len(unmapped) > 0 {
		s.clearMovedMessageUIDs(ctx, userID, unmapped)
	}
}

func (s *Service) appendToSentFolderSync(ctx context.Context, userID uuid.UUID, acc *Account, secret, sentPath string, rawMIME []byte) error {
	if strings.TrimSpace(sentPath) == "" {
		err := s.db.QueryRow(ctx, `
			SELECT remote_path FROM folders
			WHERE user_id = $1 AND account_id = $2 AND role = 'sent'
			LIMIT 1
		`, userID, acc.ID).Scan(&sentPath)
		if err != nil || sentPath == "" {
			sentPath = "Sent"
		}
	}

	c, err := s.DialAccountIMAP(ctx, acc, secret, nil)
	if err != nil {
		return fmt.Errorf("append Sent: dial imap: %w", err)
	}
	defer func() {
		_ = c.Close()
	}()

	cmd := c.Append(sentPath, int64(len(rawMIME)), &imap.AppendOptions{
		Flags: []imap.Flag{imap.FlagSeen},
		Time:  time.Now(),
	})
	if _, err := io.Copy(cmd, bytes.NewReader(rawMIME)); err != nil {
		return fmt.Errorf("append Sent: write: %w", err)
	}
	if err := cmd.Close(); err != nil {
		return fmt.Errorf("append Sent: close: %w", err)
	}
	if _, err := cmd.Wait(); err != nil {
		return fmt.Errorf("append Sent: wait: %w", err)
	}
	return nil
}

func (s *Service) clearMovedMessageUIDs(ctx context.Context, userID uuid.UUID, msgIDs []uuid.UUID) {
	if len(msgIDs) == 0 || s.db == nil {
		return
	}
	inClause, idArgs, _ := inUUIDClause(s.db.Dialect(), "id", 2, msgIDs)
	args := append([]any{userID}, idArgs...)
	_, _ = s.db.Exec(ctx, `UPDATE messages SET imap_uid = NULL WHERE user_id = $1 AND `+inClause, args...)
}

func (s *Service) collectMessageLocalBytes(ctx context.Context, userID uuid.UUID, msgIDs []uuid.UUID) int64 {
	if s.db == nil || len(msgIDs) == 0 {
		return 0
	}
	d := s.db.Dialect()
	mClause, mArgs, nextIdx := inUUIDClause(d, "m.id", 2, msgIDs)
	aClause, aArgs, _ := inUUIDClause(d, "a.message_id", nextIdx, msgIDs)
	args := make([]any, 0, 1+len(mArgs)+len(aArgs))
	args = append(args, userID)
	args = append(args, mArgs...)
	args = append(args, aArgs...)
	var freedBytes int64
	_ = s.db.QueryRow(ctx, `
		SELECT
			COALESCE((
				SELECT SUM(m.raw_size_bytes)
				FROM messages m
				WHERE m.user_id = $1 AND `+mClause+`
				  AND m.raw_blob_key IS NOT NULL AND m.raw_blob_key <> ''
				  AND COALESCE(m.raw_stored_remotely, FALSE) = FALSE
			), 0)
			+ COALESCE((
				SELECT SUM(a.size_bytes)
				FROM attachments a
				WHERE a.user_id = $1 AND `+aClause+`
				  AND COALESCE(a.stored_remotely, FALSE) = FALSE
			), 0)
	`, args...).Scan(&freedBytes)
	return freedBytes
}

func (s *Service) collectMessageBlobKeys(ctx context.Context, userID uuid.UUID, msgIDs []uuid.UUID) []string {
	if len(msgIDs) == 0 || s.db == nil {
		return nil
	}
	d := s.db.Dialect()
	keys := make([]string, 0, len(msgIDs)*2)
	mClause, mArgs, _ := inUUIDClause(d, "id", 2, msgIDs)
	if rows, err := s.db.Query(ctx, `
		SELECT raw_blob_key FROM messages
		WHERE user_id = $1 AND `+mClause+` AND raw_blob_key IS NOT NULL AND raw_blob_key != ''
	`, append([]any{userID}, mArgs...)...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
	}
	aClause, aArgs, _ := inUUIDClause(d, "message_id", 2, msgIDs)
	if rows, err := s.db.Query(ctx, `
		SELECT blob_key FROM attachments
		WHERE user_id = $1 AND `+aClause+` AND blob_key != ''
	`, append([]any{userID}, aArgs...)...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

func (s *Service) collectThreadBlobKeys(ctx context.Context, userID uuid.UUID, threadIDs []uuid.UUID) []string {
	if len(threadIDs) == 0 || s.db == nil {
		return nil
	}
	d := s.db.Dialect()
	keys := make([]string, 0, len(threadIDs)*2)
	tClause, tArgs, _ := inUUIDClause(d, "thread_id", 2, threadIDs)
	if rows, err := s.db.Query(ctx, `
		SELECT raw_blob_key FROM messages
		WHERE user_id = $1 AND `+tClause+` AND raw_blob_key IS NOT NULL AND raw_blob_key != ''
	`, append([]any{userID}, tArgs...)...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
	}
	mtClause, mtArgs, _ := inUUIDClause(d, "m.thread_id", 2, threadIDs)
	if rows, err := s.db.Query(ctx, `
		SELECT a.blob_key
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		WHERE a.user_id = $1 AND `+mtClause+` AND a.blob_key != ''
	`, append([]any{userID}, mtArgs...)...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

func (s *Service) collectAccountBlobKeys(ctx context.Context, userID, accountID uuid.UUID) []string {
	keys := make([]string, 0)
	if rows, err := s.db.Query(ctx, `
		SELECT raw_blob_key FROM messages
		WHERE user_id = $1 AND account_id = $2 AND raw_blob_key IS NOT NULL AND raw_blob_key != ''
	`, userID, accountID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
	}
	if rows, err := s.db.Query(ctx, `
		SELECT a.blob_key
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		WHERE a.user_id = $1 AND m.account_id = $2 AND a.blob_key != ''
	`, userID, accountID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil && k != "" {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

func (s *Service) deleteBlobKeys(keys []string) {
	if s.blobs == nil || len(keys) == 0 {
		return
	}
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		// 内容寻址去重 key（sha256/...）每次删除仅扣减 1 次 ref_count，不可在内存里去重跳过；
		// 仅对传统非去重 key 做单批次去重。
		if !strings.HasPrefix(k, "sha256/") {
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
		}
		if err := s.blobs.Delete(k); err != nil && s.logger != nil {
			s.logger.Warn("delete blob failed", "blob_key", k, "err", err)
		}
	}
}
