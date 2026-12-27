package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	BlockTypeIP          = "ip"
	BlockTypeEmailDomain = "email_domain"

	blocklistRedisCacheKey = "sec:blocklist:snapshot"
	blocklistRedisCacheTTL = 30 * time.Second
	blocklistMemCacheTTL   = 10 * time.Second
)

var reBlockDomain = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

// UserSession 表示 user_sessions 在线设备与蓝队取证记录（吊销时仅置 revoked_at/revoke_reason，绝不物理删除）。
type UserSession struct {
	SessionIDHash string     `json:"session_id_hash"`
	UserID        uuid.UUID  `json:"user_id"`
	IPAddress     string     `json:"ip_address"`
	LastUsedIP    string     `json:"last_used_ip"`
	UserAgent     string     `json:"user_agent"`
	LoginMethod   string     `json:"login_method"`
	CreatedAt     time.Time  `json:"created_at"`
	LastActiveAt  time.Time  `json:"last_active_at"`
	ExpiresAt     time.Time  `json:"expires_at"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	RevokeReason  string     `json:"revoke_reason,omitempty"`
	IsCurrent     bool       `json:"is_current"`
}

type sessTouchEntry struct {
	lastIP string
	nextAt time.Time
}

// CreateSession 为指定用户签发登录会话并同步写入 user_sessions 取证表（30 天绝对过期上限）。
func (s *Service) CreateSession(ctx context.Context, userID uuid.UUID) (*SessionData, error) {
	return s.CreateSessionWithMeta(ctx, userID, ClientIPFromContext(ctx), UserAgentFromContext(ctx), "password")
}

// CreateSessionWithMeta 为指定用户签发带来源 IP、User-Agent 与登录方式的会话并同步写入 user_sessions。
func (s *Service) CreateSessionWithMeta(ctx context.Context, userID uuid.UUID, ip, ua, loginMethod string) (*SessionData, error) {
	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !u.IsActive {
		return nil, ErrUserDisabled
	}
	return s.createSessionWithMeta(ctx, u, ip, ua, loginMethod)
}

func (s *Service) persistUserSessionRow(ctx context.Context, sidHash string, userID uuid.UUID, ip, ua, method string, createdAt, expiresAt time.Time) {
	if s == nil || s.db == nil || sidHash == "" || userID == uuid.Nil {
		return
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO user_sessions
			(session_id_hash, user_id, ip_address, last_used_ip, user_agent, login_method, created_at, last_active_at, expires_at)
		VALUES ($1, $2, $3, $3, $4, $5, $6, $6, $7)
		ON CONFLICT (session_id_hash) DO UPDATE
			SET last_used_ip = EXCLUDED.last_used_ip,
			    user_agent = EXCLUDED.user_agent,
			    last_active_at = EXCLUDED.last_active_at,
			    expires_at = EXCLUDED.expires_at
	`, sidHash, userID, ip, ua, method, createdAt, expiresAt)
	if err != nil && s.logger != nil {
		s.logger.Warn("auth.persistUserSessionRow: insert failed", "user_id", userID, "err", err)
	}
	_, _ = s.db.Exec(ctx, `UPDATE users SET last_active_at = $2 WHERE id = $1`, userID, createdAt)
}

func (s *Service) touchUserSession(ctx context.Context, sidHash string, userID uuid.UUID, ip, ua string) {
	s.touchSessionForensicsThrottled(ctx, sidHash, userID, ip, ua)
}

func (s *Service) touchSessionForensicsThrottled(ctx context.Context, sidHash string, userID uuid.UUID, ip, ua string) {
	if s == nil || s.db == nil || sidHash == "" || userID == uuid.Nil {
		return
	}
	ip = strings.TrimSpace(ip)
	ua = strings.TrimSpace(ua)
	if len(ua) > 512 {
		ua = ua[:512]
	}

	shouldWrite := false
	if s.rdb != nil {
		touchKey := "sess_touch:" + sidHash
		prevIP, err := s.rdb.Get(ctx, touchKey).Result()
		if errors.Is(err, redis.Nil) || (ip != "" && prevIP != ip) {
			val := ip
			if val == "" {
				val = "1"
			}
			_ = s.rdb.Set(ctx, touchKey, val, sessionTouchInterval).Err()
			shouldWrite = true
		}
	} else {
		now := time.Now()
		s.sessTouchMu.Lock()
		if s.memSessTouch == nil {
			s.memSessTouch = make(map[string]sessTouchEntry)
		}
		if len(s.memSessTouch) >= 2048 {
			for k, item := range s.memSessTouch {
				if !now.Before(item.nextAt) {
					delete(s.memSessTouch, k)
				}
			}
			if len(s.memSessTouch) >= 2048 {
				for k := range s.memSessTouch {
					delete(s.memSessTouch, k)
					if len(s.memSessTouch) < 1536 {
						break
					}
				}
			}
		}
		ent, ok := s.memSessTouch[sidHash]
		if !ok || now.After(ent.nextAt) || (ip != "" && ent.lastIP != ip) {
			s.memSessTouch[sidHash] = sessTouchEntry{lastIP: ip, nextAt: now.Add(sessionTouchInterval)}
			shouldWrite = true
		}
		s.sessTouchMu.Unlock()
	}

	if !shouldWrite {
		return
	}
	_, _ = s.db.Exec(ctx, `
		UPDATE user_sessions
		SET last_active_at = now(),
		    expires_at = LEAST(now() + INTERVAL '7 days', created_at + INTERVAL '30 days'),
		    last_used_ip = CASE WHEN $2 <> '' THEN $2 ELSE last_used_ip END,
		    user_agent = CASE WHEN $3 <> '' THEN $3 ELSE user_agent END
		WHERE session_id_hash = $1 AND revoked_at IS NULL
	`, sidHash, ip, ua)
	_, _ = s.db.Exec(ctx, `UPDATE users SET last_active_at = now() WHERE id = $1`, userID)
}

// RevokeSessionWithReason 吊销单个会话（同步清除该会话绑定的 Step-Up 令牌、掐断对应 SSE 流，并在 user_sessions 写入 revoked_at 与原因保留取证现场）。
func (s *Service) RevokeSessionWithReason(ctx context.Context, sid, reason string) error {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return nil
	}
	sidHash := HashSessionID(sid)
	var ownerID uuid.UUID
	if s.rdb != nil {
		raw, err := s.rdb.Get(ctx, sessionKey(sid)).Bytes()
		if err == nil {
			var sess SessionData
			if json.Unmarshal(raw, &sess) == nil && sess.UserID != uuid.Nil {
				ownerID = sess.UserID
				_ = s.rdb.SRem(ctx, userSessionsKey(sess.UserID), sid).Err()
			}
		}
	} else if uid, ok := s.revokeLocalSession(sid); ok {
		ownerID = uid
	}
	if s.db != nil && sidHash != "" {
		if strings.TrimSpace(reason) == "" {
			reason = "logout"
		}
		var dbUserID uuid.UUID
		if err := s.db.QueryRow(ctx, `
			UPDATE user_sessions
			SET revoked_at = now(),
			    revoke_reason = CASE WHEN revoke_reason = '' THEN $2 ELSE revoke_reason END
			WHERE session_id_hash = $1 AND revoked_at IS NULL
			RETURNING user_id
		`, sidHash, strings.TrimSpace(reason)).Scan(&dbUserID); err == nil && ownerID == uuid.Nil {
			ownerID = dbUserID
		}
	}
	_ = s.revokeStepUpBySessionHash(ctx, ownerID, sidHash)
	if s.sseHub != nil && ownerID != uuid.Nil && sidHash != "" {
		_ = s.sseHub.DisconnectSession(ctx, ownerID, sidHash)
	}
	if s.rdb != nil {
		return s.rdb.Del(ctx, sessionKey(sid), "sess_touch:"+sidHash).Err()
	}
	return nil
}

// RevokeAllUserSessionsWithReason 吊销用户全量会话与全量 Step-Up，并在 user_sessions 保留完整取证现场。
func (s *Service) RevokeAllUserSessionsWithReason(ctx context.Context, userID uuid.UUID, reason string) (int, error) {
	if userID == uuid.Nil {
		return 0, nil
	}
	s.invalidateUserStateCache(ctx, userID)
	_ = s.RevokeStepUpTokens(ctx, userID)
	if strings.TrimSpace(reason) == "" {
		reason = "revoke_all"
	}

	dbRevoked := 0
	if s.db != nil {
		tag, err := s.db.Exec(ctx, `
			UPDATE user_sessions
			SET revoked_at = now(),
			    revoke_reason = CASE WHEN revoke_reason = '' THEN $2 ELSE revoke_reason END
			WHERE user_id = $1 AND revoked_at IS NULL
		`, userID, strings.TrimSpace(reason))
		if err == nil {
			dbRevoked = int(tag.RowsAffected())
		}
	}

	if s.rdb == nil {
		localRevoked := s.revokeAllLocalSessions(userID)
		if localRevoked > dbRevoked {
			return localRevoked, nil
		}
		return dbRevoked, nil
	}
	setKey := userSessionsKey(userID)
	sids, err := s.rdb.SMembers(ctx, setKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return dbRevoked, fmt.Errorf("auth.RevokeAllUserSessions: smembers: %w", err)
	}
	pipe := s.rdb.Pipeline()
	for _, sid := range sids {
		if sid != "" {
			sh := HashSessionID(sid)
			pipe.Del(ctx, sessionKey(sid), "sess_touch:"+sh, "sess_stepup:"+sh)
		}
	}
	pipe.Del(ctx, setKey)
	if _, err := pipe.Exec(ctx); err != nil {
		return dbRevoked, fmt.Errorf("auth.RevokeAllUserSessions: exec: %w", err)
	}
	if len(sids) > dbRevoked {
		return len(sids), nil
	}
	return dbRevoked, nil
}

// RevokeOtherUserSessionsWithReason 吊销除 keepSID 以外的全部会话，清理被踢出会话的 Step-Up 并在 user_sessions 保留取证记录。
func (s *Service) RevokeOtherUserSessionsWithReason(ctx context.Context, userID uuid.UUID, keepSID, reason string) (int, error) {
	if userID == uuid.Nil {
		return 0, nil
	}
	s.invalidateUserStateCache(ctx, userID)
	keepHash := HashSessionID(keepSID)
	if strings.TrimSpace(reason) == "" {
		reason = "revoke_other_sessions"
	}
	if s.db != nil {
		if keepHash != "" {
			_, _ = s.db.Exec(ctx, `
				UPDATE user_sessions
				SET revoked_at = now(),
				    revoke_reason = CASE WHEN revoke_reason = '' THEN $3 ELSE revoke_reason END
				WHERE user_id = $1 AND session_id_hash <> $2 AND revoked_at IS NULL
			`, userID, keepHash, strings.TrimSpace(reason))
		} else {
			_, _ = s.db.Exec(ctx, `
				UPDATE user_sessions
				SET revoked_at = now(),
				    revoke_reason = CASE WHEN revoke_reason = '' THEN $2 ELSE revoke_reason END
				WHERE user_id = $1 AND revoked_at IS NULL
			`, userID, strings.TrimSpace(reason))
		}
	}

	if s.sseHub != nil {
		if keepHash == "" {
			_ = s.sseHub.DisconnectUser(ctx, userID)
		} else {
			_ = s.sseHub.DisconnectOtherSessions(ctx, userID, keepHash)
		}
	}

	if s.rdb == nil {
		revokedHashes, revoked := s.revokeOtherLocalSessions(userID, keepSID)
		for _, sh := range revokedHashes {
			_ = s.revokeStepUpBySessionHash(ctx, userID, sh)
		}
		return revoked, nil
	}
	setKey := userSessionsKey(userID)
	sids, err := s.rdb.SMembers(ctx, setKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return 0, fmt.Errorf("auth.RevokeOtherUserSessions: smembers: %w", err)
	}
	revoked := 0
	var revokedHashes []string
	pipe := s.rdb.Pipeline()
	for _, sid := range sids {
		if sid == "" || sid == keepSID {
			continue
		}
		sh := HashSessionID(sid)
		revokedHashes = append(revokedHashes, sh)
		pipe.Del(ctx, sessionKey(sid), "sess_touch:"+sh)
		pipe.SRem(ctx, setKey, sid)
		revoked++
	}
	if revoked > 0 {
		if _, err := pipe.Exec(ctx); err != nil {
			return 0, fmt.Errorf("auth.RevokeOtherUserSessions: exec: %w", err)
		}
		for _, sh := range revokedHashes {
			_ = s.revokeStepUpBySessionHash(ctx, userID, sh)
		}
	}
	return revoked, nil
}

func (s *Service) pruneExpiredRedisUserSessions(ctx context.Context, userID uuid.UUID) {
	if s == nil || s.rdb == nil || userID == uuid.Nil {
		return
	}
	setKey := userSessionsKey(userID)
	sids, err := s.rdb.SMembers(ctx, setKey).Result()
	if err != nil || len(sids) == 0 {
		return
	}
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.IntCmd, 0, len(sids))
	validCandidates := make([]string, 0, len(sids))
	for _, sid := range sids {
		if sid == "" {
			continue
		}
		validCandidates = append(validCandidates, sid)
		cmds = append(cmds, pipe.Exists(ctx, sessionKey(sid)))
	}
	if len(validCandidates) == 0 {
		return
	}
	_, _ = pipe.Exec(ctx)
	var dead []any
	for i, cmd := range cmds {
		if n, cErr := cmd.Result(); cErr == nil && n == 0 {
			dead = append(dead, validCandidates[i])
		}
	}
	if len(dead) > 0 {
		_ = s.rdb.SRem(ctx, setKey, dead...).Err()
	}
}

// ListUserSessions 查询指定用户的活跃设备会话列表（对齐 7 天滑动窗口、惰性 SREM Redis 失效 sid，并自动标记当前会话 IsCurrent）。
func (s *Service) ListUserSessions(ctx context.Context, userID uuid.UUID) ([]UserSession, error) {
	s.pruneExpiredRedisUserSessions(ctx, userID)
	currentHash := ""
	if cur := SessionFromContext(ctx); cur != nil && cur.UserID == userID {
		if cur.SessionIDHash != "" {
			currentHash = cur.SessionIDHash
		} else {
			currentHash = HashSessionID(cur.SessionID)
		}
	}
	if s.db == nil {
		if s.rdb == nil {
			return s.listLocalSessions(userID, currentHash), nil
		}
		return nil, ErrFeatureUnavailableInLocalMode
	}

	rows, err := s.db.Query(ctx, `
		SELECT session_id_hash, user_id, ip_address, last_used_ip, user_agent, login_method,
		       created_at, last_active_at, expires_at, revoked_at, revoke_reason
		FROM user_sessions
		WHERE user_id = $1
		  AND revoked_at IS NULL
		  AND expires_at > now()
		  AND last_active_at > now() - INTERVAL '7 days'
		ORDER BY last_active_at DESC
		LIMIT 50
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("auth.ListUserSessions: %w", err)
	}
	defer rows.Close()

	out := make([]UserSession, 0)
	for rows.Next() {
		var item UserSession
		if err := rows.Scan(
			&item.SessionIDHash, &item.UserID, &item.IPAddress, &item.LastUsedIP,
			&item.UserAgent, &item.LoginMethod, &item.CreatedAt, &item.LastActiveAt,
			&item.ExpiresAt, &item.RevokedAt, &item.RevokeReason,
		); err != nil {
			return nil, fmt.Errorf("auth.ListUserSessions: scan: %w", err)
		}
		item.IsCurrent = currentHash != "" && item.SessionIDHash == currentHash
		out = append(out, item)
	}
	return out, rows.Err()
}

// AdminListUserSessions 管理员查看目标用户近 7 天活跃设备会话列表（同步惰性清扫 Redis 已过期 sid）。
func (s *Service) AdminListUserSessions(ctx context.Context, targetUserID uuid.UUID) ([]UserSession, error) {
	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, targetUserID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrUserNotFound
	}
	return s.ListUserSessions(ctx, targetUserID)
}

// RevokeUserSessionByHash 按 session_id_hash 精准吊销用户单个设备会话（不物理删除数据库行，同时清理对应 Redis sess:*、Step-Up 与 SSE 连接）。
func (s *Service) RevokeUserSessionByHash(ctx context.Context, userID uuid.UUID, sessionHash string) error {
	return s.RevokeUserSessionByHashWithReason(ctx, userID, sessionHash, "user_revoked_device")
}

// RevokeUserSessionByHashWithReason 带自定义取证原因吊销单个设备会话并联动掐断对应 SSE 流。
func (s *Service) RevokeUserSessionByHashWithReason(ctx context.Context, userID uuid.UUID, sessionHash, reason string) error {
	sessionHash = strings.ToLower(strings.TrimSpace(sessionHash))
	if userID == uuid.Nil || sessionHash == "" {
		return ErrSessionNotFound
	}
	if strings.TrimSpace(reason) == "" {
		reason = "user_revoked_device"
	}

	foundInDB := false
	if s.db != nil {
		tag, err := s.db.Exec(ctx, `
			UPDATE user_sessions
			SET revoked_at = COALESCE(revoked_at, now()),
			    revoke_reason = CASE WHEN revoke_reason = '' THEN $3 ELSE revoke_reason END
			WHERE user_id = $1 AND session_id_hash = $2
		`, userID, sessionHash, strings.TrimSpace(reason))
		if err != nil {
			return fmt.Errorf("auth.RevokeUserSessionByHash: %w", err)
		}
		foundInDB = tag.RowsAffected() > 0
	}

	foundInRedis := false
	if s.rdb != nil {
		setKey := userSessionsKey(userID)
		sids, _ := s.rdb.SMembers(ctx, setKey).Result()
		for _, sid := range sids {
			if sid != "" && HashSessionID(sid) == sessionHash {
				foundInRedis = true
				_ = s.rdb.Del(ctx, sessionKey(sid), "sess_touch:"+sessionHash).Err()
				_ = s.rdb.SRem(ctx, setKey, sid).Err()
			}
		}
	}
	foundInLocal := false
	if s.rdb == nil {
		foundInLocal = s.revokeLocalSessionByHash(userID, sessionHash)
	}
	_ = s.revokeStepUpBySessionHash(ctx, userID, sessionHash)
	if s.sseHub != nil {
		_ = s.sseHub.DisconnectSession(ctx, userID, sessionHash)
	}

	if !foundInDB && !foundInRedis && !foundInLocal {
		return ErrSessionNotFound
	}
	return nil
}

// ============================================================
// 蓝队动态封禁墙（security_blocklist CRUD + 内存 & Redis 双层短缓存）
// ============================================================

type BlocklistEntry struct {
	ID        uuid.UUID  `json:"id"`
	BlockType string     `json:"block_type"` // "ip" | "email_domain"
	Target    string     `json:"target"`
	Reason    string     `json:"reason"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	CreatedBy *uuid.UUID `json:"created_by,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

type AddBlocklistInput struct {
	BlockType string     `json:"block_type"`
	Target    string     `json:"target"`
	Reason    string     `json:"reason"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	CreatedBy *uuid.UUID `json:"created_by,omitempty"`
}

type cidrBlockRule struct {
	prefix netip.Prefix
	reason string
}

type blocklistSnapshot struct {
	exactIPs  map[netip.Addr]string
	cidrs     []cidrBlockRule
	domains   map[string]string
	expiresAt time.Time
}

type serializedBlockRule struct {
	BlockType string `json:"t"`
	Target    string `json:"v"`
	Reason    string `json:"r"`
}

// NormalizeAndValidateBlockTarget 校验并规范化 IP/CIDR（拒绝 /0 全网误封）或邮箱域名。
func NormalizeAndValidateBlockTarget(blockType, rawTarget string) (string, string, error) {
	bt := strings.ToLower(strings.TrimSpace(blockType))
	target := strings.TrimSpace(rawTarget)
	if target == "" {
		return "", "", fmt.Errorf("%w: empty target", ErrInvalidBlockTarget)
	}

	switch bt {
	case BlockTypeIP:
		if strings.Contains(target, "/") {
			pfx, err := netip.ParsePrefix(target)
			if err != nil {
				return "", "", fmt.Errorf("%w: invalid CIDR %q", ErrInvalidBlockTarget, rawTarget)
			}
			masked := pfx.Masked()
			if masked.Bits() == 0 {
				return "", "", fmt.Errorf("%w: /0 prefix is not allowed", ErrInvalidBlockTarget)
			}
			return BlockTypeIP, masked.String(), nil
		}
		addr, err := netip.ParseAddr(strings.Trim(target, "[]"))
		if err != nil {
			return "", "", fmt.Errorf("%w: invalid IP %q", ErrInvalidBlockTarget, rawTarget)
		}
		return BlockTypeIP, addr.Unmap().String(), nil

	case BlockTypeEmailDomain:
		dom := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(target, "@"), "."))
		dom = strings.TrimSuffix(dom, ".")
		if len(dom) < 3 || len(dom) > 253 || !reBlockDomain.MatchString(dom) {
			return "", "", fmt.Errorf("%w: invalid email domain %q", ErrInvalidBlockTarget, rawTarget)
		}
		return BlockTypeEmailDomain, dom, nil

	default:
		return "", "", fmt.Errorf("%w: unsupported block_type %q (expected ip or email_domain)", ErrInvalidBlockTarget, blockType)
	}
}

func (s *Service) invalidateBlocklistCache(ctx context.Context) {
	if s == nil {
		return
	}
	s.blocklistMu.Lock()
	s.cachedBlockSnap = nil
	s.blocklistMu.Unlock()
	if s.rdb != nil {
		_ = s.rdb.Del(ctx, blocklistRedisCacheKey).Err()
	}
}

// ListBlocklist 列出当前生效的动态封禁条目（支持按 blockType 过滤，为空则返回全部生效项）。
func (s *Service) ListBlocklist(ctx context.Context, blockType string) ([]BlocklistEntry, error) {
	if s == nil {
		return nil, nil
	}
	bt := strings.ToLower(strings.TrimSpace(blockType))
	if bt != "" && bt != BlockTypeIP && bt != BlockTypeEmailDomain {
		return nil, ErrInvalidBlockTarget
	}

	if s.db == nil {
		now := time.Now().UTC()
		s.blocklistMu.RLock()
		out := make([]BlocklistEntry, 0, len(s.memBlocklist))
		for _, e := range s.memBlocklist {
			if e.ExpiresAt != nil && !now.Before(*e.ExpiresAt) {
				continue
			}
			if bt != "" && e.BlockType != bt {
				continue
			}
			out = append(out, e)
		}
		s.blocklistMu.RUnlock()
		sort.Slice(out, func(i, j int) bool {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		})
		return out, nil
	}

	var (
		rows pgxRows
		err  error
	)
	if bt != "" {
		rows, err = s.db.Query(ctx, `
			SELECT id, block_type, target, reason, expires_at, created_by, created_at
			FROM security_blocklist
			WHERE block_type = $1 AND (expires_at IS NULL OR expires_at > now())
			ORDER BY created_at DESC
		`, bt)
	} else {
		rows, err = s.db.Query(ctx, `
			SELECT id, block_type, target, reason, expires_at, created_by, created_at
			FROM security_blocklist
			WHERE expires_at IS NULL OR expires_at > now()
			ORDER BY created_at DESC
		`)
	}
	if err != nil {
		return nil, fmt.Errorf("auth.ListBlocklist: %w", err)
	}
	defer rows.Close()

	out := make([]BlocklistEntry, 0)
	for rows.Next() {
		var e BlocklistEntry
		if err := rows.Scan(&e.ID, &e.BlockType, &e.Target, &e.Reason, &e.ExpiresAt, &e.CreatedBy, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("auth.ListBlocklist: scan: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

type pgxRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// AddBlocklistEntry 校验并新增或更新一条 IP/CIDR 或邮箱域名黑名单规则，并立即刷新双层短缓存。
func (s *Service) AddBlocklistEntry(ctx context.Context, in AddBlocklistInput) (*BlocklistEntry, error) {
	bt, normTarget, err := NormalizeAndValidateBlockTarget(in.BlockType, in.Target)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(in.Reason)
	if len(reason) > 500 {
		reason = reason[:500]
	}
	if in.ExpiresAt != nil && !time.Now().Before(*in.ExpiresAt) {
		return nil, fmt.Errorf("%w: expires_at must be in the future", ErrInvalidBlockTarget)
	}

	if s.db == nil {
		now := time.Now().UTC()
		s.blocklistMu.Lock()
		if s.memBlocklist == nil {
			s.memBlocklist = make(map[uuid.UUID]BlocklistEntry)
		}
		var existingID uuid.UUID
		for id, cur := range s.memBlocklist {
			if cur.BlockType == bt && cur.Target == normTarget {
				existingID = id
				break
			}
		}
		if existingID == uuid.Nil {
			existingID = uuid.New()
		}
		entry := BlocklistEntry{
			ID:        existingID,
			BlockType: bt,
			Target:    normTarget,
			Reason:    reason,
			ExpiresAt: in.ExpiresAt,
			CreatedBy: in.CreatedBy,
			CreatedAt: now,
		}
		if len(s.memBlocklist) >= 2048 {
			for id, cur := range s.memBlocklist {
				if cur.ExpiresAt != nil && !now.Before(*cur.ExpiresAt) {
					delete(s.memBlocklist, id)
				}
			}
		}
		s.memBlocklist[existingID] = entry
		s.cachedBlockSnap = nil
		s.blocklistMu.Unlock()
		if s.rdb != nil {
			_ = s.rdb.Del(ctx, blocklistRedisCacheKey).Err()
		}
		if bt == BlockTypeIP && s.sseHub != nil {
			_ = s.sseHub.DisconnectIP(ctx, normTarget)
		}
		return &entry, nil
	}

	var out BlocklistEntry
	err = s.db.QueryRow(ctx, `
		INSERT INTO security_blocklist (block_type, target, reason, expires_at, created_by)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (block_type, target) DO UPDATE
			SET reason = EXCLUDED.reason,
			    expires_at = EXCLUDED.expires_at,
			    created_by = EXCLUDED.created_by,
			    created_at = now()
		RETURNING id, block_type, target, reason, expires_at, created_by, created_at
	`, bt, normTarget, reason, in.ExpiresAt, in.CreatedBy).Scan(
		&out.ID, &out.BlockType, &out.Target, &out.Reason, &out.ExpiresAt, &out.CreatedBy, &out.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("auth.AddBlocklistEntry: %w", err)
	}
	s.invalidateBlocklistCache(ctx)
	if bt == BlockTypeIP && s.sseHub != nil {
		_ = s.sseHub.DisconnectIP(ctx, normTarget)
	}
	return &out, nil
}

// RemoveBlocklistEntry 移除一条动态封禁规则并立即刷新双层短缓存。
func (s *Service) RemoveBlocklistEntry(ctx context.Context, entryID uuid.UUID) error {
	if entryID == uuid.Nil {
		return ErrBlocklistNotFound
	}
	if s.db == nil {
		s.blocklistMu.Lock()
		_, existed := s.memBlocklist[entryID]
		delete(s.memBlocklist, entryID)
		s.cachedBlockSnap = nil
		s.blocklistMu.Unlock()
		if s.rdb != nil {
			_ = s.rdb.Del(ctx, blocklistRedisCacheKey).Err()
		}
		if !existed {
			return ErrBlocklistNotFound
		}
		return nil
	}
	tag, err := s.db.Exec(ctx, `DELETE FROM security_blocklist WHERE id = $1`, entryID)
	if err != nil {
		return fmt.Errorf("auth.RemoveBlocklistEntry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrBlocklistNotFound
	}
	s.invalidateBlocklistCache(ctx)
	return nil
}

func compileBlocklistSnapshot(rules []serializedBlockRule) *blocklistSnapshot {
	snap := &blocklistSnapshot{
		exactIPs:  make(map[netip.Addr]string),
		domains:   make(map[string]string),
		expiresAt: time.Now().Add(blocklistMemCacheTTL),
	}
	for _, r := range rules {
		switch r.BlockType {
		case BlockTypeIP:
			if strings.Contains(r.Target, "/") {
				if pfx, err := netip.ParsePrefix(r.Target); err == nil {
					snap.cidrs = append(snap.cidrs, cidrBlockRule{prefix: pfx.Masked(), reason: r.Reason})
				}
			} else if addr, err := netip.ParseAddr(r.Target); err == nil {
				snap.exactIPs[addr.Unmap()] = r.Reason
			}
		case BlockTypeEmailDomain:
			snap.domains[strings.ToLower(strings.TrimSpace(r.Target))] = r.Reason
		}
	}
	return snap
}

func (s *Service) loadBlocklistSnapshot(ctx context.Context) *blocklistSnapshot {
	if s == nil {
		return nil
	}
	now := time.Now()
	s.blocklistMu.RLock()
	cached := s.cachedBlockSnap
	s.blocklistMu.RUnlock()
	if cached != nil && now.Before(cached.expiresAt) {
		return cached
	}

	var rules []serializedBlockRule
	loadedFromRedis := false
	if s.rdb != nil {
		if raw, err := s.rdb.Get(ctx, blocklistRedisCacheKey).Bytes(); err == nil {
			if json.Unmarshal(raw, &rules) == nil {
				loadedFromRedis = true
			}
		}
	}

	if !loadedFromRedis {
		if s.db != nil {
			rows, err := s.db.Query(ctx, `
				SELECT block_type, target, reason
				FROM security_blocklist
				WHERE expires_at IS NULL OR expires_at > now()
			`)
			if err != nil {
				return nil
			}
			for rows.Next() {
				var r serializedBlockRule
				if rows.Scan(&r.BlockType, &r.Target, &r.Reason) == nil {
					rules = append(rules, r)
				}
			}
			rows.Close()
		} else {
			nowUTC := now.UTC()
			s.blocklistMu.RLock()
			for _, e := range s.memBlocklist {
				if e.ExpiresAt != nil && !nowUTC.Before(*e.ExpiresAt) {
					continue
				}
				rules = append(rules, serializedBlockRule{
					BlockType: e.BlockType,
					Target:    e.Target,
					Reason:    e.Reason,
				})
			}
			s.blocklistMu.RUnlock()
		}
		if s.rdb != nil {
			if b, err := json.Marshal(rules); err == nil {
				_ = s.rdb.Set(ctx, blocklistRedisCacheKey, b, blocklistRedisCacheTTL).Err()
			}
		}
	}

	snap := compileBlocklistSnapshot(rules)
	s.blocklistMu.Lock()
	s.cachedBlockSnap = snap
	s.blocklistMu.Unlock()
	return snap
}

// IsIPBlocked 返回给定客户端 IP 是否命中动态封禁墙（精确 IP 或 CIDR 网段）及原因。
func (s *Service) IsIPBlocked(ctx context.Context, rawIP string) (bool, string) {
	rawIP = strings.Trim(strings.TrimSpace(rawIP), "[]")
	if s == nil || rawIP == "" {
		return false, ""
	}
	addr, err := netip.ParseAddr(rawIP)
	if err != nil {
		return false, ""
	}
	addr = addr.Unmap()
	snap := s.loadBlocklistSnapshot(ctx)
	if snap == nil {
		return false, ""
	}
	if reason, ok := snap.exactIPs[addr]; ok {
		return true, reason
	}
	for _, c := range snap.cidrs {
		if c.prefix.Contains(addr) {
			return true, c.reason
		}
	}
	return false, ""
}

// CheckIPBlocked 校验 IP 是否被封禁；命中时返回包装了原因的 ErrIPBlocked。
func (s *Service) CheckIPBlocked(ctx context.Context, rawIP string) error {
	blocked, reason := s.IsIPBlocked(ctx, rawIP)
	if !blocked {
		return nil
	}
	if reason != "" {
		return fmt.Errorf("%w: %s", ErrIPBlocked, reason)
	}
	return ErrIPBlocked
}

func (s *Service) matchEmailDomainBlocked(ctx context.Context, emailOrDomain string) (bool, string, string) {
	v := strings.ToLower(strings.TrimSpace(emailOrDomain))
	if s == nil || v == "" {
		return false, "", ""
	}
	dom := v
	if _, afterAt, ok := strings.Cut(v, "@"); ok {
		dom = afterAt
	}
	dom = strings.Trim(dom, ".")
	if dom == "" {
		return false, "", ""
	}
	snap := s.loadBlocklistSnapshot(ctx)
	if snap == nil || len(snap.domains) == 0 {
		return false, "", ""
	}
	if reason, ok := snap.domains[dom]; ok {
		return true, dom, reason
	}
	for blockedDom, reason := range snap.domains {
		if strings.HasSuffix(dom, "."+blockedDom) {
			return true, blockedDom, reason
		}
	}
	return false, "", ""
}

// IsEmailDomainBlocked 返回给定邮箱（或域名）是否命中域名黑名单（支持精确域名与子域名匹配）及原因。
func (s *Service) IsEmailDomainBlocked(ctx context.Context, emailOrDomain string) (bool, string) {
	blocked, _, reason := s.matchEmailDomainBlocked(ctx, emailOrDomain)
	return blocked, reason
}

// CheckEmailDomainBlocked 校验注册/发码邮箱域名是否被封禁；命中时限频写入 security.blocklist.hit 审计并返回 ErrEmailDomainBlocked。
func (s *Service) CheckEmailDomainBlocked(ctx context.Context, email string) error {
	blocked, matchedTarget, reason := s.matchEmailDomainBlocked(ctx, email)
	if !blocked {
		return nil
	}
	ip := ClientIPFromContext(ctx)
	dedupKey := "dedup:blocklist:domain:" + ip + ":" + matchedTarget
	if s.rateSetNX(ctx, dedupKey, time.Minute) {
		meta := map[string]any{
			"block_type": BlockTypeEmailDomain,
			"target":     matchedTarget,
		}
		if normEmail := strings.ToLower(strings.TrimSpace(email)); normEmail != "" {
			meta["email"] = normEmail
		}
		if reason != "" {
			meta["reason"] = reason
		}
		s.RecordAudit(ctx, AuditEvent{
			ActorEmail: strings.ToLower(strings.TrimSpace(email)),
			Action:     "security.blocklist.hit",
			TargetType: BlockTypeEmailDomain,
			TargetID:   matchedTarget,
			IPAddress:  ip,
			UserAgent:  UserAgentFromContext(ctx),
			Status:     "blocked",
			Metadata:   meta,
		})
	}
	if reason != "" {
		return fmt.Errorf("%w: %s", ErrEmailDomainBlocked, reason)
	}
	return ErrEmailDomainBlocked
}
