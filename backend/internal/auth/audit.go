package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
)

const (
	maxAuditExportLimit = 10000
	alertDedupWindow    = 2 * time.Minute
)

// AuditStore 为 Service 提供审计存储类型别名，便于调用方语义化引用。
type AuditStore = Service

// AuditEntry 为 AuditEvent 的兼容别名。
type AuditEntry = AuditEvent

// StandardAuditActions 定义全站标准审计动作枚举（供前端筛选器下拉补全并与库内历史动作动态合并）。
var StandardAuditActions = []string{
	"account.delete",
	"account.export",
	"admin.ai.embeddings.reindex",
	"admin.ai_config.update",
	"admin.blocklist.add",
	"admin.blocklist.remove",
	"admin.infra.gc",
	"admin.package.upsert",
	"admin.plan.upsert",
	"admin.site_policy.update",
	"admin.smtp_config.update",
	"admin.user.reset_password",
	"admin.user.revoke_sessions",
	"admin.user.role",
	"admin.user.status",
	"admin.user.totp_disable",
	"ai.my_config.update",
	"api_token.create",
	"api_token.privacy_update",
	"api_token.revoke",
	"auth.login",
	"auth.oidc.reclaimed_unverified_account",
	"auth.passkey.clone_warning",
	"auth.passkey.deleted",
	"auth.passkey.registered",
	"auth.passkey.renamed",
	"auth.password.change",
	"auth.password_reset",
	"auth.register",
	"auth.step_up",
	"auth.totp.disable",
	"auth.totp.enable",
	"auth.totp.recovery_regenerated",
	"auth.totp.recovery_used",
	"mail_account.add",
	"mcp.action.approve",
	"mcp.action.reject",
	"mcp.read.burst_detected",
	"security.account.locked",
	"security.admin.new_ip_login",
	"security.blocklist.hit",
	"security.idor_scan.suspected",
	"security.ssrf.blocked",
	"security.vcode.locked",
}

type AuditEvent struct {
	ActorUserID   *uuid.UUID     `json:"actor_user_id,omitempty"`
	ActorEmail    string         `json:"actor_email"`
	Action        string         `json:"action"`
	TargetType    string         `json:"target_type,omitempty"`
	TargetID      string         `json:"target_id,omitempty"`
	IPAddress     string         `json:"ip_address,omitempty"`
	UserAgent     string         `json:"user_agent,omitempty"`
	Status        string         `json:"status"` // success | failure
	RequestID     string         `json:"request_id,omitempty"`
	SessionIDHash string         `json:"session_id_hash,omitempty"`
	TokenID       *uuid.UUID     `json:"token_id,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
}

type AuditLog struct {
	ID            uuid.UUID       `json:"id"`
	ActorUserID   *uuid.UUID      `json:"actor_user_id,omitempty"`
	ActorEmail    string          `json:"actor_email"`
	Action        string          `json:"action"`
	TargetType    string          `json:"target_type"`
	TargetID      string          `json:"target_id"`
	IPAddress     string          `json:"ip_address"`
	UserAgent     string          `json:"user_agent"`
	Status        string          `json:"status"`
	RequestID     string          `json:"request_id"`
	SessionIDHash string          `json:"session_id_hash"`
	TokenID       *uuid.UUID      `json:"token_id,omitempty"`
	Metadata      json.RawMessage `json:"metadata"`
	CreatedAt     time.Time       `json:"created_at"`
}

type AuditLogFilter struct {
	Action        string
	ActorUserID   *uuid.UUID
	Status        string
	IPAddress     string
	Query         string // 模糊匹配 actor_email / target_id / request_id
	SessionIDHash string
	TokenID       *uuid.UUID
	From          *time.Time
	To            *time.Time
	Limit         int
	Offset        int
}

type SecurityPosture24h struct {
	WindowHours             int       `json:"window_hours"`
	GeneratedAt             time.Time `json:"generated_at"`
	FailedLogins24h         int       `json:"failed_logins_24h"`
	SSRFBlocked24h          int       `json:"ssrf_blocked_24h"`
	IDORScanSuspected24h    int       `json:"idor_scan_suspected_24h"`
	VerificationLockouts24h int       `json:"verification_lockouts_24h"`
	ActiveAdminSessions     int       `json:"active_admin_sessions"`
	ActiveBlocklistRules    int       `json:"active_blocklist_rules"`
}

type AuditExportResult struct {
	Data        []byte    `json:"-"`
	SHA256      string    `json:"sha256"`
	Count       int       `json:"count"`
	GeneratedAt time.Time `json:"generated_at"`
}

// SetAlertObserver 注册高危审计告警测试/外部观察钩子。
func (s *Service) SetAlertObserver(fn func(ctx context.Context, evt AuditEvent)) {
	if s == nil {
		return
	}
	s.alertMu.Lock()
	s.alertObserver = fn
	s.alertMu.Unlock()
}

func isHighRiskAlertAction(action string) bool {
	switch strings.TrimSpace(action) {
	case "security.admin.new_ip_login",
		"security.blocklist.hit",
		"security.ssrf.blocked",
		"security.idor_scan.suspected",
		"security.account.locked",
		"security.vcode.locked",
		"auth.passkey.clone_warning",
		"mcp.read.burst_detected",
		"admin.ai.embeddings.reindex",
		"ai.embeddings.reindex",
		"account.export",
		"gdpr.export",
		"mail.export":
		return true
	default:
		return false
	}
}

// checkAdminNewIPLoginBeforeSession 在写入新 user_sessions 行前检查管理员是否从全新 IP 登录，命中则记录审计并触发高危告警。
func (s *Service) checkAdminNewIPLoginBeforeSession(ctx context.Context, u *User, clientIP, method string) {
	if s == nil || s.db == nil || u == nil || u.Role != "admin" || strings.TrimSpace(clientIP) == "" {
		return
	}
	ip := strings.TrimSpace(clientIP)
	var seenOnthisIP bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM user_sessions WHERE user_id = $1 AND ip_address = $2
			UNION ALL
			SELECT 1 FROM security_audit_logs WHERE actor_user_id = $1 AND action = 'auth.login' AND status = 'success' AND ip_address = $2
		)
	`, u.ID, ip).Scan(&seenOnthisIP)
	if err != nil || seenOnthisIP {
		return
	}
	var hasAnyPriorLogin bool
	_ = s.db.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM user_sessions WHERE user_id = $1
			UNION ALL
			SELECT 1 FROM security_audit_logs WHERE actor_user_id = $1 AND action = 'auth.login' AND status = 'success'
		)
	`, u.ID).Scan(&hasAnyPriorLogin)
	if !hasAnyPriorLogin {
		return
	}
	uid := u.ID
	s.RecordAudit(ctx, AuditEvent{
		ActorUserID: &uid,
		ActorEmail:  u.Email,
		Action:      "security.admin.new_ip_login",
		TargetType:  "user",
		TargetID:    u.ID.String(),
		IPAddress:   ip,
		UserAgent:   UserAgentFromContext(ctx),
		Status:      "success",
		Metadata: map[string]any{
			"method": method,
		},
	})
}

func enrichAuditEventFromContext(ctx context.Context, evt *AuditEvent) {
	if ctx == nil || evt == nil {
		return
	}
	if strings.TrimSpace(evt.RequestID) == "" {
		evt.RequestID = strings.TrimSpace(middleware.GetReqID(ctx))
	}
	if strings.TrimSpace(evt.SessionIDHash) == "" {
		if sess := SessionFromContext(ctx); sess != nil {
			if sess.SessionIDHash != "" {
				evt.SessionIDHash = sess.SessionIDHash
			} else if sess.SessionID != "" {
				evt.SessionIDHash = HashSessionID(sess.SessionID)
			}
		}
	}
	if strings.TrimSpace(evt.IPAddress) == "" {
		evt.IPAddress = ClientIPFromContext(ctx)
	}
	if strings.TrimSpace(evt.UserAgent) == "" {
		evt.UserAgent = UserAgentFromContext(ctx)
	}
}

// RecordAudit 持久化一条不可篡改的安全审计日志，并对高危事件异步触发 Webhook / 系统邮件实时告警。
func (s *Service) RecordAudit(ctx context.Context, evt AuditEvent) {
	if s == nil || strings.TrimSpace(evt.Action) == "" {
		return
	}
	enrichAuditEventFromContext(ctx, &evt)
	evt.Action = strings.TrimSpace(evt.Action)
	status := strings.TrimSpace(evt.Status)
	if status == "" {
		status = "success"
	}
	evt.Status = status

	if s.db != nil {
		metaBytes := []byte("{}")
		if len(evt.Metadata) > 0 {
			if b, err := json.Marshal(evt.Metadata); err == nil {
				metaBytes = b
			}
		}
		ua := evt.UserAgent
		if len(ua) > 512 {
			ua = ua[:512]
		}
		var tokenID any
		if evt.TokenID != nil && *evt.TokenID != uuid.Nil {
			tokenID = *evt.TokenID
		}

		_, err := s.db.Exec(ctx, `
			INSERT INTO security_audit_logs
				(actor_user_id, actor_email, action, target_type, target_id, ip_address, user_agent, status, request_id, session_id_hash, token_id, metadata_json)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		`, evt.ActorUserID, strings.TrimSpace(evt.ActorEmail), evt.Action,
			strings.TrimSpace(evt.TargetType), strings.TrimSpace(evt.TargetID),
			strings.TrimSpace(evt.IPAddress), ua, status,
			strings.TrimSpace(evt.RequestID), strings.TrimSpace(evt.SessionIDHash), tokenID, metaBytes)
		if err != nil && s.logger != nil {
			s.logger.Warn("auth.RecordAudit: insert failed", "action", evt.Action, "err", err)
		}
	}

	if isHighRiskAlertAction(evt.Action) {
		s.dispatchHighRiskAlertAsync(evt)
	}
}

func (s *Service) shouldSendAlertNow(dedupKey string) bool {
	if s.rdb != nil {
		ok, err := s.rdb.SetNX(context.Background(), "sec:alert:dedup:"+dedupKey, "1", alertDedupWindow).Result()
		if err == nil {
			return ok
		}
	}
	now := time.Now()
	s.alertDedupMu.Lock()
	defer s.alertDedupMu.Unlock()
	if s.memAlertDedup == nil {
		s.memAlertDedup = make(map[string]time.Time)
	}
	if len(s.memAlertDedup) >= 1024 {
		for k, exp := range s.memAlertDedup {
			if !now.Before(exp) {
				delete(s.memAlertDedup, k)
			}
		}
		if len(s.memAlertDedup) >= 1024 {
			for k := range s.memAlertDedup {
				delete(s.memAlertDedup, k)
				if len(s.memAlertDedup) < 768 {
					break
				}
			}
		}
	}
	if exp, exists := s.memAlertDedup[dedupKey]; exists && now.Before(exp) {
		return false
	}
	s.memAlertDedup[dedupKey] = now.Add(alertDedupWindow)
	return true
}

func (s *Service) dispatchHighRiskAlertAsync(evt AuditEvent) {
	s.alertMu.RLock()
	obs := s.alertObserver
	s.alertMu.RUnlock()
	if obs != nil {
		obs(context.Background(), evt)
	}

	st := s.effectiveSettingsStore()
	if st == nil {
		return
	}
	dedupKey := evt.Action + ":" + evt.IPAddress + ":" + evt.TargetID + ":" + evt.ActorEmail
	if !s.shouldSendAlertNow(dedupKey) {
		return
	}
	if s.alertSem == nil {
		return
	}
	select {
	case s.alertSem <- struct{}{}:
	default:
		// 并发告警队列已满时防内存泄漏丢弃
		return
	}

	go func(alertEvt AuditEvent) {
		defer func() { <-s.alertSem }()
		alertCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		alertCfg, err := st.GetSecurityAlertConfig(alertCtx)
		if err != nil || alertCfg == nil || !alertCfg.Enabled {
			return
		}

		occurredAt := time.Now().UTC().Format(time.RFC3339)
		if alertCfg.WebhookURL != "" {
			payload := map[string]any{
				"event":           "bryfo.security.alert",
				"action":          alertEvt.Action,
				"status":          alertEvt.Status,
				"actor_user_id":   alertEvt.ActorUserID,
				"actor_email":     alertEvt.ActorEmail,
				"target_type":     alertEvt.TargetType,
				"target_id":       alertEvt.TargetID,
				"ip_address":      alertEvt.IPAddress,
				"request_id":      alertEvt.RequestID,
				"session_id_hash": alertEvt.SessionIDHash,
				"token_id":        alertEvt.TokenID,
				"metadata":        alertEvt.Metadata,
				"occurred_at":     occurredAt,
			}
			if bodyBytes, mErr := json.Marshal(payload); mErr == nil {
				cli := s.safeHTTPClient(5 * time.Second)
				if req, rErr := http.NewRequestWithContext(alertCtx, http.MethodPost, alertCfg.WebhookURL, bytes.NewReader(bodyBytes)); rErr == nil {
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("User-Agent", "Bryfo-Security-Alert/1.0")
					if resp, doErr := cli.Do(req); doErr == nil {
						_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
						_ = resp.Body.Close()
					} else if s.logger != nil {
						s.logger.Warn("security alert webhook delivery failed", "action", alertEvt.Action, "err", doErr)
					}
				}
			}
		}

		if alertCfg.AlertEmail != "" {
			subject := fmt.Sprintf("[Bryfo Security Alert] %s", alertEvt.Action)
			metaJSON, _ := json.Marshal(alertEvt.Metadata)
			body := fmt.Sprintf(
				"High-risk security event detected on Bryfo:\n\nAction: %s\nStatus: %s\nActor: %s\nTarget: %s/%s\nClient IP: %s\nRequest ID: %s\nTime (UTC): %s\nMetadata: %s\n",
				alertEvt.Action, alertEvt.Status, alertEvt.ActorEmail,
				alertEvt.TargetType, alertEvt.TargetID, alertEvt.IPAddress,
				alertEvt.RequestID, occurredAt, string(metaJSON),
			)
			for _, rawAddr := range strings.Split(alertCfg.AlertEmail, ",") {
				addr := strings.TrimSpace(rawAddr)
				if addr == "" {
					continue
				}
				if err := s.sendSystemEmail(alertCtx, addr, subject, body); err != nil && s.logger != nil {
					s.logger.Warn("security alert email delivery failed", "action", alertEvt.Action, "err", err)
				}
			}
		}
	}(evt)
}

func buildAuditFilterWhere(filter AuditLogFilter) (string, []any, int) {
	var conds []string
	var args []any
	argIdx := 1

	if action := strings.TrimSpace(filter.Action); action != "" {
		conds = append(conds, fmt.Sprintf("action = $%d", argIdx))
		args = append(args, action)
		argIdx++
	}
	if filter.ActorUserID != nil && *filter.ActorUserID != uuid.Nil {
		conds = append(conds, fmt.Sprintf("actor_user_id = $%d", argIdx))
		args = append(args, *filter.ActorUserID)
		argIdx++
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		conds = append(conds, fmt.Sprintf("status = $%d", argIdx))
		args = append(args, status)
		argIdx++
	}
	if ip := strings.TrimSpace(filter.IPAddress); ip != "" {
		conds = append(conds, fmt.Sprintf("ip_address = $%d", argIdx))
		args = append(args, ip)
		argIdx++
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		conds = append(conds, fmt.Sprintf(`(actor_email ILIKE $%d ESCAPE '\' OR target_id ILIKE $%d ESCAPE '\' OR request_id ILIKE $%d ESCAPE '\')`, argIdx, argIdx, argIdx))
		args = append(args, escapeILIKEPattern(q))
		argIdx++
	}
	if sh := strings.TrimSpace(filter.SessionIDHash); sh != "" {
		conds = append(conds, fmt.Sprintf("session_id_hash = $%d", argIdx))
		args = append(args, sh)
		argIdx++
	}
	if filter.TokenID != nil && *filter.TokenID != uuid.Nil {
		conds = append(conds, fmt.Sprintf("token_id = $%d", argIdx))
		args = append(args, *filter.TokenID)
		argIdx++
	}
	if filter.From != nil && !filter.From.IsZero() {
		conds = append(conds, fmt.Sprintf("created_at >= $%d", argIdx))
		args = append(args, filter.From.UTC())
		argIdx++
	}
	if filter.To != nil && !filter.To.IsZero() {
		conds = append(conds, fmt.Sprintf("created_at <= $%d", argIdx))
		args = append(args, filter.To.UTC())
		argIdx++
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}
	return whereClause, args, argIdx
}

// ListAuditLogs 分页查询安全审计日志（支持按 Action、ActorUserID、Status、IPAddress、Query、SessionIDHash、TokenID、From/To 过滤）。
func (s *Service) ListAuditLogs(ctx context.Context, filter AuditLogFilter) ([]AuditLog, int, error) {
	if s.db == nil {
		return nil, 0, ErrFeatureUnavailableInLocalMode
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	whereClause, args, argIdx := buildAuditFilterWhere(filter)

	var total int
	countSQL := fmt.Sprintf("SELECT COUNT(*) FROM security_audit_logs %s", whereClause)
	if err := s.db.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("auth.ListAuditLogs: count: %w", err)
	}

	querySQL := fmt.Sprintf(`
		SELECT id, actor_user_id, actor_email, action, target_type, target_id,
		       ip_address, user_agent, status, request_id, session_id_hash, token_id,
		       metadata_json, created_at
		FROM security_audit_logs
		%s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIdx, argIdx+1)
	queryArgs := append(args, limit, offset)

	rows, err := s.db.Query(ctx, querySQL, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("auth.ListAuditLogs: query: %w", err)
	}
	defer rows.Close()

	out := make([]AuditLog, 0)
	for rows.Next() {
		var item AuditLog
		if err := rows.Scan(
			&item.ID, &item.ActorUserID, &item.ActorEmail, &item.Action,
			&item.TargetType, &item.TargetID, &item.IPAddress, &item.UserAgent,
			&item.Status, &item.RequestID, &item.SessionIDHash, &item.TokenID,
			&item.Metadata, &item.CreatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("auth.ListAuditLogs: scan: %w", err)
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

// ListAuditActions 动态合并数据库中已发生的所有审计动作码与全量标准动作枚举并按字母升序返回。
func (s *Service) ListAuditActions(ctx context.Context) ([]string, error) {
	seen := make(map[string]struct{}, len(StandardAuditActions)+16)
	for _, act := range StandardAuditActions {
		if a := strings.TrimSpace(act); a != "" {
			seen[a] = struct{}{}
		}
	}
	if s != nil && s.db != nil {
		rows, err := s.db.Query(ctx, `SELECT DISTINCT action FROM security_audit_logs WHERE action <> ''`)
		if err != nil {
			return nil, fmt.Errorf("auth.ListAuditActions: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var act string
			if err := rows.Scan(&act); err == nil {
				if a := strings.TrimSpace(act); a != "" {
					seen[a] = struct{}{}
				}
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	out := make([]string, 0, len(seen))
	for act := range seen {
		out = append(out, act)
	}
	sort.Strings(out)
	return out, nil
}

// GetSecurityPosture24h 汇总近 24 小时蓝队安全态势（失败登录、SSRF 拦截、越权扫描、验证码/账号锁定、活跃管理员会话数与生效封禁数）。
func (s *Service) GetSecurityPosture24h(ctx context.Context) (*SecurityPosture24h, error) {
	if s.db == nil {
		return nil, ErrFeatureUnavailableInLocalMode
	}
	posture := &SecurityPosture24h{
		WindowHours: 24,
		GeneratedAt: time.Now().UTC(),
	}

	var auditLockouts int
	err := s.db.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE action = 'auth.login' AND status = 'failure'),
			COUNT(*) FILTER (WHERE action = 'security.ssrf.blocked'),
			COUNT(*) FILTER (WHERE action = 'security.idor_scan.suspected'),
			COUNT(*) FILTER (WHERE action IN ('security.vcode.locked', 'security.account.locked'))
		FROM security_audit_logs
		WHERE created_at >= now() - INTERVAL '24 hours'
	`).Scan(
		&posture.FailedLogins24h,
		&posture.SSRFBlocked24h,
		&posture.IDORScanSuspected24h,
		&auditLockouts,
	)
	if err != nil {
		return nil, fmt.Errorf("auth.GetSecurityPosture24h: audit stats: %w", err)
	}

	var vcodeTokenLockouts int
	_ = s.db.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM auth_verification_tokens
		WHERE created_at >= now() - INTERVAL '24 hours'
		  AND attempts >= max_attempts
	`).Scan(&vcodeTokenLockouts)
	if vcodeTokenLockouts > auditLockouts {
		posture.VerificationLockouts24h = vcodeTokenLockouts
	} else {
		posture.VerificationLockouts24h = auditLockouts
	}

	_ = s.db.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM user_sessions us
		JOIN users u ON u.id = us.user_id
		WHERE u.role = 'admin'
		  AND u.is_active = TRUE
		  AND us.revoked_at IS NULL
		  AND us.expires_at > now()
		  AND us.last_active_at > now() - INTERVAL '7 days'
	`).Scan(&posture.ActiveAdminSessions)

	_ = s.db.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM security_blocklist
		WHERE expires_at IS NULL OR expires_at > now()
	`).Scan(&posture.ActiveBlocklistRules)

	return posture, nil
}

// StreamAuditLogsJSONL 将符合过滤条件的审计日志流式输出为 JSON Lines，并实时计算返回整体内容的 SHA-256 十六进制摘要与行数。
func (s *Service) StreamAuditLogsJSONL(ctx context.Context, w io.Writer, filter AuditLogFilter) (string, int, error) {
	if s.db == nil {
		return "", 0, ErrFeatureUnavailableInLocalMode
	}
	limit := filter.Limit
	if limit <= 0 || limit > maxAuditExportLimit {
		limit = maxAuditExportLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	whereClause, args, argIdx := buildAuditFilterWhere(filter)
	querySQL := fmt.Sprintf(`
		SELECT id, actor_user_id, actor_email, action, target_type, target_id,
		       ip_address, user_agent, status, request_id, session_id_hash, token_id,
		       metadata_json, created_at
		FROM security_audit_logs
		%s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIdx, argIdx+1)
	queryArgs := append(args, limit, offset)

	rows, err := s.db.Query(ctx, querySQL, queryArgs...)
	if err != nil {
		return "", 0, fmt.Errorf("auth.StreamAuditLogsJSONL: %w", err)
	}
	defer rows.Close()

	hasher := sha256.New()
	mw := io.MultiWriter(w, hasher)
	count := 0
	for rows.Next() {
		var item AuditLog
		if err := rows.Scan(
			&item.ID, &item.ActorUserID, &item.ActorEmail, &item.Action,
			&item.TargetType, &item.TargetID, &item.IPAddress, &item.UserAgent,
			&item.Status, &item.RequestID, &item.SessionIDHash, &item.TokenID,
			&item.Metadata, &item.CreatedAt,
		); err != nil {
			return "", count, fmt.Errorf("auth.StreamAuditLogsJSONL: scan: %w", err)
		}
		line, err := json.Marshal(item)
		if err != nil {
			return "", count, err
		}
		line = append(line, '\n')
		if _, err := mw.Write(line); err != nil {
			return "", count, err
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return "", count, err
	}
	return hex.EncodeToString(hasher.Sum(nil)), count, nil
}

// ExportAuditLogsJSONL 导出 JSONL 格式审计日志并返回字节流、SHA-256 完整性摘要与条数。
func (s *Service) ExportAuditLogsJSONL(ctx context.Context, filter AuditLogFilter) (*AuditExportResult, error) {
	var buf bytes.Buffer
	sum, count, err := s.StreamAuditLogsJSONL(ctx, &buf, filter)
	if err != nil {
		return nil, err
	}
	return &AuditExportResult{
		Data:        buf.Bytes(),
		SHA256:      sum,
		Count:       count,
		GeneratedAt: time.Now().UTC(),
	}, nil
}
