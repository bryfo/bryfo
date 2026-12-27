package mail

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"bryfo/internal/dbx"
	"bryfo/internal/ops"
	"bryfo/internal/settings"
	"bryfo/internal/storage"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"
)

const (
	ephemeralCacheTTL       = 7 * 24 * time.Hour
	onDemandMaxMessageBytes = 35 << 20
	onDemandFetchTimeout    = 60 * time.Second
)

type inFlightBytesCall struct {
	done chan struct{}
	val  []byte
	err  error
}

// inFlightBytesGroup coalesces concurrent in-process fetches for the same key so multiple
// parallel requests for a 35 MiB message or attachment share a single IMAP download.
type inFlightBytesGroup struct {
	mu    sync.Mutex
	calls map[string]*inFlightBytesCall
}

func (g *inFlightBytesGroup) Do(ctx context.Context, key string, fn func(ctx context.Context) ([]byte, error)) ([]byte, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*inFlightBytesCall)
	}
	if existing, ok := g.calls[key]; ok {
		g.mu.Unlock()
		if ctx == nil {
			<-existing.done
			return bytes.Clone(existing.val), existing.err
		}
		select {
		case <-existing.done:
			return bytes.Clone(existing.val), existing.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	c := &inFlightBytesCall{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()

	go func() {
		baseCtx := context.Background()
		if ctx != nil {
			baseCtx = context.WithoutCancel(ctx)
		}
		leaderCtx, cancel := context.WithTimeout(baseCtx, onDemandFetchTimeout)
		defer cancel()
		c.val, c.err = fn(leaderCtx)
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()

	if ctx == nil {
		<-c.done
		return bytes.Clone(c.val), c.err
	}
	select {
	case <-c.done:
		return bytes.Clone(c.val), c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// SetStorageGovernance 注入按需拉取阈值、每用户存储配额校验回调与运维指标记录器。
func (s *Service) SetStorageGovernance(
	onDemandThresholdBytes int64,
	quotaChecker func(ctx context.Context, userID uuid.UUID, addBytes int64) error,
	opsSvc *ops.Service,
) {
	s.onDemandThresholdBytes = onDemandThresholdBytes
	s.quotaChecker = quotaChecker
	s.opsSvc = opsSvc
}

func (s *Service) effectiveOnDemandThresholdBytes() int64 {
	if s == nil {
		return 0
	}
	if s.settingsStore != nil {
		seed := settings.ObjectStorageSeed{
			OnDemandThresholdBytes: s.onDemandThresholdBytes,
		}
		if s.oauthCfg != nil {
			seed.Backend = s.oauthCfg.StorageBackend
			seed.S3Endpoint = s.oauthCfg.S3Endpoint
			seed.S3Bucket = s.oauthCfg.S3Bucket
			seed.S3Region = s.oauthCfg.S3Region
			seed.S3AccessKeyID = s.oauthCfg.S3AccessKeyID
			seed.S3SecretAccessKey = s.oauthCfg.S3SecretAccessKey
			seed.S3ForcePathStyle = s.oauthCfg.S3ForcePathStyle
			seed.S3PresignDownload = s.oauthCfg.S3PresignDownload
			if seed.OnDemandThresholdBytes <= 0 {
				seed.OnDemandThresholdBytes = s.oauthCfg.StorageOnDemandThresholdBytes
			}
		}
		if resolved, err := s.settingsStore.ResolveObjectStorageConfig(context.Background(), seed); err == nil {
			return resolved.OnDemandThresholdBytes
		}
	}
	return s.onDemandThresholdBytes
}

func (s *Service) shouldStoreRemotely(sizeBytes int64) bool {
	threshold := s.effectiveOnDemandThresholdBytes()
	return threshold > 0 && sizeBytes > threshold
}

// PresignAttachmentURL 在底层对象存储支持预签名且附件实体已在对象存储就绪时返回临时签名下载链接。
func (s *Service) PresignAttachmentURL(ctx context.Context, userID, attachmentID uuid.UUID, ttl time.Duration) (string, error) {
	if s.db == nil || s.blobs == nil {
		return "", nil
	}
	ps, ok := s.blobs.(storage.PresignableStore)
	if !ok {
		return "", nil
	}
	var (
		blobKey        string
		storedRemotely bool
		cachedUntil    *time.Time
		filename       string
		contentType    string
	)
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(blob_key, ''), COALESCE(stored_remotely, FALSE), cached_until,
		       COALESCE(filename, ''), COALESCE(content_type, '')
		FROM attachments
		WHERE id = $1 AND user_id = $2
	`, attachmentID, userID).Scan(&blobKey, &storedRemotely, &cachedUntil, &filename, &contentType)
	if dbx.IsNoRows(err) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("mail.PresignAttachmentURL(%s): %w", attachmentID, err)
	}
	if blobKey == "" {
		return "", nil
	}
	if storedRemotely && cachedUntil != nil && !time.Now().UTC().Before(*cachedUntil) {
		return "", nil
	}
	if psh, ok := s.blobs.(storage.PresignWithHeadersStore); ok {
		return psh.PresignGetURLWithHeaders(ctx, blobKey, ttl, filename, contentType, false)
	}
	return ps.PresignGetURL(ctx, blobKey, ttl)
}

func (s *Service) addUserStorageBytes(ctx context.Context, userID uuid.UUID, delta int64) {
	if s.db == nil || userID == uuid.Nil || delta == 0 {
		return
	}
	_, _ = s.db.Exec(ctx, `
		UPDATE users
		SET storage_used_bytes = CASE
			WHEN COALESCE(storage_used_bytes, 0) + $2 > 0 THEN COALESCE(storage_used_bytes, 0) + $2
			ELSE 0
		END
		WHERE id = $1
	`, userID, delta)
}

// fetchRawFromIMAP 按需从远端 IMAP 拉取单封邮件的完整 RFC 822 原文（带 35 MiB 内存上限、7 天本地临时缓存与进程内 singleflight 合并保护）。
func (s *Service) fetchRawFromIMAP(ctx context.Context, userID, messageID uuid.UUID) ([]byte, error) {
	flightKey := userID.String() + ":" + messageID.String()
	return s.rawFetchGroup.Do(ctx, flightKey, func(fCtx context.Context) ([]byte, error) {
		if s.db != nil && s.blobs != nil {
			var existingKey string
			var rawStoredRemotely bool
			var rawCachedUntil *time.Time
			if qErr := s.db.QueryRow(fCtx, `
				SELECT COALESCE(raw_blob_key, ''), COALESCE(raw_stored_remotely, FALSE), raw_cached_until
				FROM messages
				WHERE id = $1 AND user_id = $2
			`, messageID, userID).Scan(&existingKey, &rawStoredRemotely, &rawCachedUntil); qErr == nil && existingKey != "" {
				if !rawStoredRemotely || rawCachedUntil == nil || time.Now().UTC().Before(*rawCachedUntil) {
					if rc, oErr := s.blobs.Open(existingKey); oErr == nil {
						cachedBytes, rErr := io.ReadAll(io.LimitReader(rc, onDemandMaxMessageBytes+1))
						_ = rc.Close()
						if rErr == nil && len(cachedBytes) > 0 && int64(len(cachedBytes)) <= onDemandMaxMessageBytes {
							if s.opsSvc != nil {
								s.opsSvc.RecordStorageOnDemandFetch("hit_cache")
							}
							return cachedBytes, nil
						}
					}
				}
			}
		}

		raw, err := s.fetchRawFromIMAPUncached(fCtx, userID, messageID)
		if err != nil {
			return nil, err
		}

		// 将远程拉取的完整 RFC822 原文写入 7 天短期缓存（raw_cached_until = now() + 7 days），
		// 避免同一封多附件大邮件在解析/预览多个附件时重复回源下载 30+ MiB 原文。
		if s.blobs != nil && s.db != nil && len(raw) > 0 {
			var cacheKey string
			if ds, ok := s.blobs.(*storage.DedupStore); ok {
				cacheKey, _ = ds.PutEphemeral(userID.String(), "raw_cache", raw)
			} else {
				cacheKey, _ = s.blobs.Put(userID.String(), "raw_cache", raw)
			}
			if cacheKey != "" {
				until := time.Now().UTC().Add(ephemeralCacheTTL)
				var oldKey string
				uErr := func() error {
					tx, txErr := s.db.Begin(fCtx)
					if txErr != nil {
						return txErr
					}
					defer func() { _ = tx.Rollback(fCtx) }()
					if qErr := tx.QueryRow(fCtx, `
						SELECT COALESCE(raw_blob_key, '')
						FROM messages
						WHERE id = $1 AND user_id = $2`+tx.Dialect().ForUpdate(),
						messageID, userID).Scan(&oldKey); qErr != nil {
						return qErr
					}
					if _, eErr := tx.Exec(fCtx, `
						UPDATE messages
						SET raw_blob_key = $1,
						    raw_blob_sha256 = $2,
						    raw_cached_until = $3,
						    raw_stored_remotely = TRUE
						WHERE id = $4 AND user_id = $5
					`, cacheKey, storage.SHA256Hex(raw), until, messageID, userID); eErr != nil {
						return eErr
					}
					return tx.Commit(fCtx)
				}()
				if uErr != nil {
					_ = s.blobs.Delete(cacheKey)
				} else if oldKey != "" {
					_, isDedup := s.blobs.(*storage.DedupStore)
					if oldKey != cacheKey || isDedup {
						_ = s.blobs.Delete(oldKey)
					}
				}
			}
		}
		return raw, nil
	})
}

func fetchUIDBodyFromSelectedMailbox(c *imapclient.Client, uid imap.UID) ([]byte, error) {
	var uidSet imap.UIDSet
	uidSet.AddNum(uid)
	bodySection := &imap.FetchItemBodySection{Peek: true}
	fetchCmd := c.Fetch(uidSet, &imap.FetchOptions{
		UID:         true,
		BodySection: []*imap.FetchItemBodySection{bodySection},
	})
	defer fetchCmd.Close()

	var raw []byte
	for {
		msgData := fetchCmd.Next()
		if msgData == nil {
			break
		}
		for {
			item := msgData.Next()
			if item == nil {
				break
			}
			if bodyItem, ok := item.(imapclient.FetchItemDataBodySection); ok && bodyItem.Literal != nil {
				data, rerr := io.ReadAll(io.LimitReader(bodyItem.Literal, onDemandMaxMessageBytes+1))
				if rerr != nil {
					return nil, fmt.Errorf("mail.fetchRawFromIMAP: read literal: %w", rerr)
				}
				if int64(len(data)) > onDemandMaxMessageBytes {
					return nil, fmt.Errorf("mail.fetchRawFromIMAP: message exceeds %d bytes safety cap", onDemandMaxMessageBytes)
				}
				raw = data
			}
		}
	}
	if err := fetchCmd.Close(); err != nil {
		return nil, fmt.Errorf("mail.fetchRawFromIMAP: close fetch: %w", err)
	}
	return raw, nil
}

func searchUIDByMessageIDHeader(c *imapclient.Client, cleanRFCID string) (imap.UID, bool) {
	candidates := []string{"<" + cleanRFCID + ">", cleanRFCID}
	for _, needle := range candidates {
		searchData, err := c.UIDSearch(&imap.SearchCriteria{
			Header: []imap.SearchCriteriaHeaderField{
				{Key: "Message-ID", Value: needle},
			},
		}, nil).Wait()
		if err != nil || searchData == nil {
			continue
		}
		uids := searchData.AllUIDs()
		if len(uids) > 0 {
			return uids[len(uids)-1], true
		}
	}
	return 0, false
}

func (s *Service) fetchRawFromIMAPUncached(ctx context.Context, userID, messageID uuid.UUID) ([]byte, error) {
	var (
		accountID  uuid.UUID
		folderID   uuid.UUID
		remotePath string
		imapUID    *int64
		rfcMsgID   string
	)
	err := s.db.QueryRow(ctx, `
		SELECT m.account_id, m.folder_id, f.remote_path, m.imap_uid, COALESCE(m.rfc_message_id, '')
		FROM messages m
		JOIN folders f ON f.id = m.folder_id
		WHERE m.id = $1 AND m.user_id = $2
	`, messageID, userID).Scan(&accountID, &folderID, &remotePath, &imapUID, &rfcMsgID)
	if dbx.IsNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail.fetchRawFromIMAP: lookup: %w", err)
	}

	cleanRFCID := strings.Trim(strings.TrimSpace(rfcMsgID), "<>")
	if (imapUID == nil || *imapUID <= 0) && cleanRFCID == "" {
		return nil, ErrNotFound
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
		return nil, fmt.Errorf("mail.fetchRawFromIMAP: dial: %w", err)
	}
	defer func() { _ = c.Close() }()

	if imapUID != nil && *imapUID > 0 {
		if _, selErr := c.Select(remotePath, &imap.SelectOptions{ReadOnly: true}).Wait(); selErr == nil {
			raw, fErr := fetchUIDBodyFromSelectedMailbox(c, imap.UID(*imapUID))
			if fErr != nil && strings.Contains(fErr.Error(), "safety cap") {
				return nil, fErr
			}
			if len(raw) > 0 {
				return raw, nil
			}
		} else if cleanRFCID == "" {
			return nil, fmt.Errorf("mail.fetchRawFromIMAP: select %q: %w", remotePath, selErr)
		}
	}

	if cleanRFCID == "" {
		return nil, ErrNotFound
	}

	// Fallback: search by RFC 5322 Message-ID header across current folder and archive/\All/inbox/sent folders,
	// persisting the recovered UID back to PostgreSQL so subsequent fetches hit UID directly.
	type folderCandidate struct {
		id   uuid.UUID
		path string
	}
	candidates := []folderCandidate{{id: folderID, path: remotePath}}
	seenPaths := map[string]bool{remotePath: true}
	if fRows, fErr := s.db.Query(ctx, `
		SELECT id, remote_path
		FROM folders
		WHERE user_id = $1
		  AND account_id = $2
		  AND id <> $3
		  AND (COALESCE(is_all_mail, FALSE) = TRUE OR role IN ('archive', 'inbox', 'sent'))
		ORDER BY COALESCE(is_all_mail, FALSE) DESC,
		         CASE role WHEN 'archive' THEN 0 WHEN 'inbox' THEN 1 WHEN 'sent' THEN 2 ELSE 3 END,
		         synced_at DESC NULLS LAST
	`, userID, accountID, folderID); fErr == nil {
		for fRows.Next() {
			var fc folderCandidate
			if fRows.Scan(&fc.id, &fc.path) == nil && fc.path != "" && !seenPaths[fc.path] {
				seenPaths[fc.path] = true
				candidates = append(candidates, fc)
			}
		}
		fRows.Close()
	}

	for _, fc := range candidates {
		if _, selErr := c.Select(fc.path, &imap.SelectOptions{ReadOnly: true}).Wait(); selErr != nil {
			continue
		}
		foundUID, ok := searchUIDByMessageIDHeader(c, cleanRFCID)
		if !ok || foundUID == 0 {
			continue
		}
		raw, fErr := fetchUIDBodyFromSelectedMailbox(c, foundUID)
		if fErr != nil {
			return nil, fErr
		}
		if len(raw) == 0 {
			continue
		}
		_, _ = s.db.Exec(ctx, `
			UPDATE messages
			SET folder_id = $1, imap_uid = $2
			WHERE id = $3 AND user_id = $4
			  AND NOT EXISTS (
				SELECT 1 FROM messages m2
				WHERE m2.folder_id = $1 AND m2.imap_uid = $2 AND m2.id <> $3
			  )
		`, fc.id, int64(foundUID), messageID, userID)
		return raw, nil
	}
	return nil, ErrNotFound
}

// matchAttachmentFromParsed 按 imap_part_spec（idx:<n>）、Content-ID、文件名与大小精准定位按需拉取出的附件。
func matchAttachmentFromParsed(parsed *ParsedEmail, partSpec, filename, contentID string, sizeBytes int64) *ParsedAttachment {
	if parsed == nil || len(parsed.Attachments) == 0 {
		return nil
	}
	if strings.HasPrefix(partSpec, "idx:") {
		idxStr := strings.TrimPrefix(partSpec, "idx:")
		if colon := strings.IndexByte(idxStr, ':'); colon >= 0 {
			idxStr = idxStr[:colon]
		}
		if idx, err := strconv.Atoi(idxStr); err == nil && idx >= 0 && idx < len(parsed.Attachments) {
			return &parsed.Attachments[idx]
		}
	}
	if contentID != "" {
		for i := range parsed.Attachments {
			if strings.EqualFold(parsed.Attachments[i].ContentID, contentID) {
				return &parsed.Attachments[i]
			}
		}
	}
	for i := range parsed.Attachments {
		if parsed.Attachments[i].Filename == filename && (sizeBytes <= 0 || int64(len(parsed.Attachments[i].Content)) == sizeBytes) {
			return &parsed.Attachments[i]
		}
	}
	for i := range parsed.Attachments {
		if parsed.Attachments[i].Filename == filename {
			return &parsed.Attachments[i]
		}
	}
	return nil
}

// fetchAttachmentOnDemand 在附件处于 stored_remotely 且未命中有效缓存时，使用进程内 singleflight 锁合并并发请求，
// 从 IMAP 实时拉取并写入 7 天短期缓存，同时在覆盖过期缓存前原子释放旧 blob_key 引用。
func (s *Service) fetchAttachmentOnDemand(
	ctx context.Context,
	userID, attachmentID, messageID uuid.UUID,
	partSpec, filename, contentID string,
	sizeBytes int64,
) (io.ReadCloser, error) {
	flightKey := userID.String() + ":" + attachmentID.String()
	data, err := s.attFetchGroup.Do(ctx, flightKey, func(fCtx context.Context) ([]byte, error) {
		// Re-check DB inside singleflight leader in case an immediately preceding flight just populated the cache.
		if s.db != nil && s.blobs != nil {
			var existingKey string
			var cachedUntil *time.Time
			if qErr := s.db.QueryRow(fCtx, `
				SELECT COALESCE(blob_key, ''), cached_until
				FROM attachments
				WHERE id = $1 AND user_id = $2
			`, attachmentID, userID).Scan(&existingKey, &cachedUntil); qErr == nil && existingKey != "" {
				if cachedUntil == nil || time.Now().UTC().Before(*cachedUntil) {
					if rc, oErr := s.blobs.Open(existingKey); oErr == nil {
						cachedBytes, rErr := io.ReadAll(io.LimitReader(rc, onDemandMaxMessageBytes+1))
						_ = rc.Close()
						if rErr == nil && int64(len(cachedBytes)) <= onDemandMaxMessageBytes {
							if s.opsSvc != nil {
								s.opsSvc.RecordStorageOnDemandFetch("hit_cache")
							}
							return cachedBytes, nil
						}
					}
				}
			}
		}

		raw, err := s.fetchRawFromIMAP(fCtx, userID, messageID)
		if err != nil {
			if s.opsSvc != nil {
				s.opsSvc.RecordStorageOnDemandFetch("error")
			}
			return nil, err
		}
		parsed, err := ParseRawEmail(raw, time.Now().UTC())
		if err != nil {
			if s.opsSvc != nil {
				s.opsSvc.RecordStorageOnDemandFetch("error")
			}
			return nil, fmt.Errorf("mail.fetchAttachmentOnDemand: parse mime: %w", err)
		}
		att := matchAttachmentFromParsed(parsed, partSpec, filename, contentID, sizeBytes)
		if att == nil {
			if s.opsSvc != nil {
				s.opsSvc.RecordStorageOnDemandFetch("error")
			}
			return nil, ErrNotFound
		}

		// 写入 7 天短期临时缓存，避免同一附件短时间内反复回源 IMAP
		var cacheKey string
		if ds, ok := s.blobs.(*storage.DedupStore); ok {
			cacheKey, _ = ds.PutEphemeral(userID.String(), "att_cache", att.Content)
		} else if s.blobs != nil {
			cacheKey, _ = s.blobs.Put(userID.String(), "att_cache", att.Content)
		}
		if cacheKey != "" {
			if s.db != nil {
				until := time.Now().UTC().Add(ephemeralCacheTTL)
				var oldKey string
				uErr := func() error {
					tx, txErr := s.db.Begin(fCtx)
					if txErr != nil {
						return txErr
					}
					defer func() { _ = tx.Rollback(fCtx) }()
					if qErr := tx.QueryRow(fCtx, `
						SELECT COALESCE(blob_key, '')
						FROM attachments
						WHERE id = $1 AND user_id = $2`+tx.Dialect().ForUpdate(),
						attachmentID, userID).Scan(&oldKey); qErr != nil {
						return qErr
					}
					if _, eErr := tx.Exec(fCtx, `
						UPDATE attachments
						SET blob_key = $1, blob_sha256 = $2, cached_until = $3
						WHERE id = $4 AND user_id = $5
					`, cacheKey, storage.SHA256Hex(att.Content), until, attachmentID, userID); eErr != nil {
						return eErr
					}
					return tx.Commit(fCtx)
				}()
				if uErr != nil {
					// Attachment row was deleted concurrently; release the newly written cache blob immediately.
					if s.blobs != nil {
						_ = s.blobs.Delete(cacheKey)
					}
				} else if oldKey != "" && s.blobs != nil {
					_, isDedup := s.blobs.(*storage.DedupStore)
					if oldKey != cacheKey || isDedup {
						_ = s.blobs.Delete(oldKey)
					}
				}
			}
		}
		if s.opsSvc != nil {
			s.opsSvc.RecordStorageOnDemandFetch("fetched")
		}
		return att.Content, nil
	})
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}
