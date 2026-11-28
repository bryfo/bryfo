package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"bryfo/internal/ai"
	"bryfo/internal/auth"
	"bryfo/internal/billing"
	"bryfo/internal/mail"
	"bryfo/internal/privacy"
	"bryfo/internal/tools"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type tokenCtxKey struct{}

var (
	mcpDisabledMu      sync.RWMutex
	mcpDisabledChecker func(ctx context.Context) bool
)

// SetMCPDisabledChecker 注入全局 mcp_disabled 蓝队熔断检查器，在 /mcp 入口直接拦截外部 Agent 请求。
func SetMCPDisabledChecker(fn func(ctx context.Context) bool) {
	mcpDisabledMu.Lock()
	mcpDisabledChecker = fn
	mcpDisabledMu.Unlock()
}

type mcpDisabledAwareToolbox interface {
	IsMCPDisabled(ctx context.Context) bool
}

type emergencyReadOnlyAwareToolbox interface {
	IsEmergencyReadOnly(ctx context.Context) bool
}

func checkMCPEmergencyReadOnly(ctx context.Context, tb mcpToolbox) error {
	if aware, ok := tb.(emergencyReadOnlyAwareToolbox); ok && aware != nil && aware.IsEmergencyReadOnly(ctx) {
		return mail.ErrEmergencyReadOnly
	}
	return nil
}

func isMCPEndpointDisabled(ctx context.Context, tb mcpToolbox) bool {
	mcpDisabledMu.RLock()
	fn := mcpDisabledChecker
	mcpDisabledMu.RUnlock()
	if fn != nil && fn(ctx) {
		return true
	}
	if aware, ok := tb.(mcpDisabledAwareToolbox); ok && aware != nil && aware.IsMCPDisabled(ctx) {
		return true
	}
	return false
}

func withTokenIdentity(ctx context.Context, id *auth.TokenIdentity) context.Context {
	return context.WithValue(ctx, tokenCtxKey{}, id)
}

func callerFromContext(ctx context.Context) (tools.Caller, error) {
	id, ok := ctx.Value(tokenCtxKey{}).(*auth.TokenIdentity)
	if !ok || id == nil {
		return tools.Caller{}, fmt.Errorf("unauthorized mcp request")
	}
	tid := id.TokenID
	return tools.Caller{
		UserID:             id.UserID,
		TokenID:            &tid,
		Scope:              id.Scope,
		AllowedAccountIDs:  id.AllowedAccountIDs,
		Source:             "mcp",
		ApplyPrivacyFilter: id.ApplyPrivacyFilter,
	}, nil
}

// TokenAuthenticator 抽象 API Token 校验，便于单元测试与鉴权解耦。
type TokenAuthenticator interface {
	AuthenticateAPIToken(ctx context.Context, bearer string) (*auth.TokenIdentity, error)
}

// MCPAccessChecker 在商业计费开启时校验当前用户的套餐是否允许使用 MCP。
type MCPAccessChecker interface {
	CheckMCPAllowed(ctx context.Context, userID uuid.UUID) error
}

type mcpToolbox interface {
	ListAccounts(ctx context.Context, caller tools.Caller) ([]mail.Account, error)
	ListThreads(ctx context.Context, caller tools.Caller, in tools.ListThreadsInput) ([]tools.ThreadListItem, error)
	SearchEmails(ctx context.Context, caller tools.Caller, query string, accountID *uuid.UUID, limit int) ([]ai.SearchHit, error)
	GetThread(ctx context.Context, caller tools.Caller, threadID uuid.UUID) (*tools.ThreadWithNotes, error)
	CreateDraft(ctx context.Context, caller tools.Caller, in mail.DraftInput) (*mail.Draft, error)
	ApplyLabel(ctx context.Context, caller tools.Caller, threadID uuid.UUID, labelName string) (*tools.WriteToolResult, error)
	ArchiveThread(ctx context.Context, caller tools.Caller, threadID uuid.UUID) (*tools.WriteToolResult, error)
	SendEmail(ctx context.Context, caller tools.Caller, req mail.SendRequest) (*tools.WriteToolResult, error)
	DeleteThread(ctx context.Context, caller tools.Caller, threadID uuid.UUID) (*tools.WriteToolResult, error)
	TrashThread(ctx context.Context, caller tools.Caller, threadID uuid.UUID) (*tools.WriteToolResult, error)
	MarkRead(ctx context.Context, caller tools.Caller, threadID uuid.UUID, read bool) (*tools.WriteToolResult, error)
	SnoozeThread(ctx context.Context, caller tools.Caller, threadID uuid.UUID, until *time.Time) (*tools.WriteToolResult, error)
	NewMCPPrivacySession(ctx context.Context, userID uuid.UUID) (*privacy.Session, error)
}

func writeMCPError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":  code,
		"error": msg,
	})
}

// NewHTTPHandler 构建带 Bearer Token 鉴权的 Streamable HTTP MCP 处理器（挂载在 /mcp）。
func NewHTTPHandler(authSvc *auth.Service, toolSvc *tools.Service, logger *slog.Logger) http.Handler {
	return NewHTTPHandlerWithGuard(authSvc, toolSvc, nil, logger)
}

// NewHTTPHandlerWithGuard 构建带 Bearer Token 鉴权与套餐权限门禁的 MCP 处理器（挂载在 /mcp）。
func NewHTTPHandlerWithGuard(authSvc *auth.Service, toolSvc *tools.Service, checker MCPAccessChecker, logger *slog.Logger) http.Handler {
	if authSvc != nil && toolSvc != nil {
		if rdb := authSvc.Redis(); rdb != nil {
			toolSvc.SetRedisIfUnset(rdb)
		}
		toolSvc.SetReadBurstObserverIfUnset(func(ctx context.Context, caller tools.Caller, toolName string, count int) {
			uid := caller.UserID
			authSvc.RecordAudit(ctx, auth.AuditEvent{
				ActorUserID: &uid,
				Action:      "mcp.read.burst_detected",
				TargetType:  "mcp_tool",
				TargetID:    toolName,
				TokenID:     caller.TokenID,
				IPAddress:   auth.ClientIPFromContext(ctx),
				UserAgent:   auth.UserAgentFromContext(ctx),
				Status:      "failure",
				Metadata: map[string]any{
					"hourly_count": count,
					"hourly_limit": tools.MCPHourlyReadLimit,
					"tool_name":    toolName,
				},
			})
		})
	}
	return newHTTPHandlerWithAuth(authSvc, toolSvc, checker, logger)
}

func extractMCPClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
		return strings.Trim(h, "[]")
	}
	return strings.Trim(host, "[]")
}

type localBurstTracker struct {
	mu      sync.Mutex
	buckets map[uuid.UUID]*struct {
		hour    string
		count   int
		alerted bool
	}
	onBurst tools.ReadBurstObserver
}

func (l *localBurstTracker) check(ctx context.Context, caller tools.Caller, toolName string) error {
	if l == nil || caller.UserID == uuid.Nil {
		return nil
	}
	hour := time.Now().UTC().Format("2006010215")
	l.mu.Lock()
	if l.buckets == nil {
		l.buckets = make(map[uuid.UUID]*struct {
			hour    string
			count   int
			alerted bool
		})
	}
	if len(l.buckets) >= 1024 {
		for uid, item := range l.buckets {
			if item == nil || item.hour != hour {
				delete(l.buckets, uid)
			}
		}
	}
	b := l.buckets[caller.UserID]
	if b == nil || b.hour != hour {
		b = &struct {
			hour    string
			count   int
			alerted bool
		}{hour: hour}
		l.buckets[caller.UserID] = b
	}
	b.count++
	cnt := b.count
	alert := false
	if cnt > tools.MCPHourlyReadLimit && !b.alerted {
		b.alerted = true
		alert = true
	}
	obs := l.onBurst
	l.mu.Unlock()

	if cnt > tools.MCPHourlyReadLimit {
		if alert && obs != nil {
			obs(ctx, caller, toolName, cnt)
		}
		return tools.ErrReadBurstLimited
	}
	return nil
}

type mcpReadBurstTracker interface {
	TrackMCPRead(ctx context.Context, caller tools.Caller, toolName string) error
}

func newHTTPHandlerWithAuth(authenticator TokenAuthenticator, toolSvc *tools.Service, checker MCPAccessChecker, logger *slog.Logger) http.Handler {
	var tb mcpToolbox
	if toolSvc != nil {
		tb = toolSvc
	}
	return newHTTPHandlerWithToolbox(authenticator, tb, checker, logger)
}

func newHTTPHandlerWithToolbox(authenticator TokenAuthenticator, tb mcpToolbox, checker MCPAccessChecker, logger *slog.Logger) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "bryfo-mail",
		Version: "0.2.0",
	}, nil)

	registerTools(server, tb)

	streamHandler := mcp.NewStreamableHTTPHandler(
		func(_ *http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			Stateless:                  true,
			JSONResponse:               true,
			DisableLocalhostProtection: true,
			Logger:                     logger,
		},
	)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isMCPEndpointDisabled(r.Context(), tb) {
			writeMCPError(w, http.StatusServiceUnavailable, "MCP_DISABLED", "MCP service is temporarily disabled by administrator")
			return
		}
		authHdr := r.Header.Get("Authorization")
		if authHdr == "" {
			writeMCPError(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing Authorization Bearer token")
			return
		}
		reqCtx := auth.WithClientMeta(r.Context(), extractMCPClientIP(r), r.UserAgent())
		tokID, err := authenticator.AuthenticateAPIToken(reqCtx, authHdr)
		if err != nil {
			status := http.StatusUnauthorized
			code := "UNAUTHORIZED"
			switch {
			case errors.Is(err, auth.ErrIPBlocked):
				status = http.StatusForbidden
				code = "IP_BLOCKED"
			case errors.Is(err, auth.ErrRateLimited):
				status = http.StatusTooManyRequests
				code = "RATE_LIMITED"
			}
			writeMCPError(w, status, code, err.Error())
			return
		}
		if checker != nil {
			if err := checker.CheckMCPAllowed(reqCtx, tokID.UserID); err != nil {
				status := http.StatusServiceUnavailable
				code := "SERVICE_UNAVAILABLE"
				switch {
				case errors.Is(err, billing.ErrMCPNotAllowed):
					status = http.StatusForbidden
					code = "MCP_NOT_ALLOWED"
				case errors.Is(err, billing.ErrGracePeriodReadOnly):
					status = http.StatusForbidden
					code = "GRACE_PERIOD_READ_ONLY"
				}
				writeMCPError(w, status, code, err.Error())
				return
			}
		}
		streamHandler.ServeHTTP(w, r.WithContext(withTokenIdentity(reqCtx, tokID)))
	})
}

func filterMCPReadOutput(ctx context.Context, caller tools.Caller, tb mcpToolbox, payload any) (any, error) {
	if !caller.ApplyPrivacyFilter || payload == nil {
		return payload, nil
	}
	var sess *privacy.Session
	if tb != nil {
		sess, _ = tb.NewMCPPrivacySession(ctx, caller.UserID)
	}
	if sess == nil {
		cfg := privacy.DefaultConfig()
		cfg.Enabled = true
		cfg.ApplyToUpstream = true
		eng, err := privacy.NewEngine(cfg)
		if err != nil {
			return nil, err
		}
		sess = privacy.NewEphemeralSession(eng)
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	maskedRaw := sess.MaskJSON(ctx, string(raw), false)
	var decoded any
	if err := json.Unmarshal([]byte(maskedRaw), &decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

func registerTools(s *mcp.Server, tb mcpToolbox) {
	fallbackBurst := &localBurstTracker{}
	checkReadBurst := func(ctx context.Context, caller tools.Caller, toolName string) (context.Context, error) {
		if tracker, ok := tb.(mcpReadBurstTracker); ok && tracker != nil {
			if err := tracker.TrackMCPRead(ctx, caller, toolName); err != nil {
				return ctx, err
			}
			return tools.WithMCPReadAlreadyTracked(ctx), nil
		}
		return ctx, fallbackBurst.check(ctx, caller, toolName)
	}

	type emptyIn struct{}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_accounts",
		Description: "List all connected mail accounts accessible by the current token (Gmail, Microsoft 365, LarkSuite, QQ Mail, IMAP, etc.)",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyIn) (*mcp.CallToolResult, any, error) {
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		accs, err := tb.ListAccounts(ctx, caller)
		if err != nil {
			return nil, nil, err
		}
		out, err := filterMCPReadOutput(ctx, caller, tb, map[string]any{"accounts": accs})
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})

	type listThreadsIn struct {
		AccountID  string `json:"account_id,omitempty" jsonschema:"Optional: restrict listing to a specific mail account UUID"`
		Folder     string `json:"folder,omitempty" jsonschema:"Optional: inbox (default)|starred|snoozed|sent|drafts|archive|unread|all"`
		Category   string `json:"category,omitempty" jsonschema:"Optional AI category: primary|updates|newsletters|promotions|social|all"`
		UnreadOnly bool   `json:"unread_only,omitempty" jsonschema:"Optional: when true, only return threads with unread messages"`
		Query      string `json:"query,omitempty" jsonschema:"Optional: additional search filter query"`
		Limit      int    `json:"limit,omitempty" jsonschema:"Optional: number of threads to return (default 15, max 30)"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_threads",
		Description: "List recent email threads in reverse chronological order for inbox, starred, unread, or other folders",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listThreadsIn) (*mcp.CallToolResult, any, error) {
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		ctx, err = checkReadBurst(ctx, caller, "list_threads")
		if err != nil {
			return nil, nil, err
		}
		var accPtr *uuid.UUID
		if accStr := strings.TrimSpace(in.AccountID); accStr != "" {
			id, err := uuid.Parse(accStr)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid account_id: %w", err)
			}
			accPtr = &id
		}
		items, err := tb.ListThreads(ctx, caller, tools.ListThreadsInput{
			AccountID:  accPtr,
			Folder:     in.Folder,
			Category:   in.Category,
			UnreadOnly: in.UnreadOnly,
			Query:      in.Query,
			Limit:      in.Limit,
		})
		if err != nil {
			return nil, nil, err
		}
		out, err := filterMCPReadOutput(ctx, caller, tb, map[string]any{"threads": items})
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})

	type searchIn struct {
		Query     string `json:"query" jsonschema:"Search keywords or natural-language query"`
		AccountID string `json:"account_id,omitempty" jsonschema:"Optional: restrict search to a specific mail account UUID"`
		Limit     int    `json:"limit,omitempty" jsonschema:"Optional: number of hits to return (default 10, max 30)"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "search_emails",
		Description: "Search emails across connected accounts using keyword + pgvector semantic hybrid retrieval",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		ctx, err = checkReadBurst(ctx, caller, "search_emails")
		if err != nil {
			return nil, nil, err
		}
		var accPtr *uuid.UUID
		if in.AccountID != "" {
			id, err := uuid.Parse(in.AccountID)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid account_id: %w", err)
			}
			accPtr = &id
		}
		hits, err := tb.SearchEmails(ctx, caller, in.Query, accPtr, in.Limit)
		if err != nil {
			return nil, nil, err
		}
		out, err := filterMCPReadOutput(ctx, caller, tb, map[string]any{"hits": hits})
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})

	type threadIn struct {
		ThreadID string `json:"thread_id" jsonschema:"Thread UUID"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_thread",
		Description: "Read the full messages, attachment metadata, and user private notes of a thread",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in threadIn) (*mcp.CallToolResult, any, error) {
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		ctx, err = checkReadBurst(ctx, caller, "get_thread")
		if err != nil {
			return nil, nil, err
		}
		tid, err := uuid.Parse(in.ThreadID)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid thread_id: %w", err)
		}
		res, err := tb.GetThread(ctx, caller, tid)
		if err != nil {
			return nil, nil, err
		}
		out, err := filterMCPReadOutput(ctx, caller, tb, res)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})

	type draftIn struct {
		AccountID string   `json:"account_id,omitempty" jsonschema:"Sender account UUID (optional, defaults to first allowed account)"`
		To        []string `json:"to" jsonschema:"Recipient email addresses"`
		Cc        []string `json:"cc,omitempty" jsonschema:"CC email addresses"`
		Subject   string   `json:"subject" jsonschema:"Email subject"`
		BodyText  string   `json:"body_text" jsonschema:"Plain-text email body"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "create_draft",
		Description: "Create an email draft under the specified account (saves draft only without sending; requires draft_only scope or higher)",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in draftIn) (*mcp.CallToolResult, any, error) {
		if err := checkMCPEmergencyReadOnly(ctx, tb); err != nil {
			return nil, nil, err
		}
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		var accID uuid.UUID
		if in.AccountID != "" {
			accID, err = uuid.Parse(in.AccountID)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid account_id: %w", err)
			}
		}
		draft, err := tb.CreateDraft(ctx, caller, mail.DraftInput{
			AccountID: accID,
			To:        in.To,
			Cc:        in.Cc,
			Subject:   in.Subject,
			BodyText:  in.BodyText,
			BodyHTML:  "<p>" + strings.ReplaceAll(html.EscapeString(in.BodyText), "\n", "<br/>") + "</p>",
		})
		if err != nil {
			return nil, nil, err
		}
		out, err := filterMCPReadOutput(ctx, caller, tb, draft)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})

	type labelIn struct {
		ThreadID  string `json:"thread_id" jsonschema:"Thread UUID"`
		LabelName string `json:"label_name" jsonschema:"Label name (automatically created if it does not exist)"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "apply_label",
		Description: "Apply a label to a thread (queued for manual approval in web UI under confirm_write scope)",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in labelIn) (*mcp.CallToolResult, any, error) {
		if err := checkMCPEmergencyReadOnly(ctx, tb); err != nil {
			return nil, nil, err
		}
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		tid, err := uuid.Parse(in.ThreadID)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid thread_id: %w", err)
		}
		res, err := tb.ApplyLabel(ctx, caller, tid, in.LabelName)
		if err != nil {
			return nil, nil, err
		}
		return nil, res, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "archive_thread",
		Description: "Archive a thread (queued for manual approval in web UI under confirm_write scope)",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in threadIn) (*mcp.CallToolResult, any, error) {
		if err := checkMCPEmergencyReadOnly(ctx, tb); err != nil {
			return nil, nil, err
		}
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		tid, err := uuid.Parse(in.ThreadID)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid thread_id: %w", err)
		}
		res, err := tb.ArchiveThread(ctx, caller, tid)
		if err != nil {
			return nil, nil, err
		}
		return nil, res, nil
	})

	type markReadIn struct {
		ThreadID string `json:"thread_id" jsonschema:"Thread UUID"`
		Read     *bool  `json:"read,omitempty" jsonschema:"true to mark as read (default), false to mark as unread"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "mark_read",
		Description: "Mark a thread as read or unread (queued for manual approval in web UI under confirm_write scope)",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in markReadIn) (*mcp.CallToolResult, any, error) {
		if err := checkMCPEmergencyReadOnly(ctx, tb); err != nil {
			return nil, nil, err
		}
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		tid, err := uuid.Parse(in.ThreadID)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid thread_id: %w", err)
		}
		read := true
		if in.Read != nil {
			read = *in.Read
		}
		res, err := tb.MarkRead(ctx, caller, tid, read)
		if err != nil {
			return nil, nil, err
		}
		return nil, res, nil
	})

	type snoozeIn struct {
		ThreadID string `json:"thread_id" jsonschema:"Thread UUID"`
		Until    string `json:"until,omitempty" jsonschema:"Optional RFC3339 snooze wake-up timestamp; omit or leave empty to unsnooze back to Inbox"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "snooze_thread",
		Description: "Snooze a thread until a target timestamp (queued for manual approval in web UI under confirm_write scope)",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in snoozeIn) (*mcp.CallToolResult, any, error) {
		if err := checkMCPEmergencyReadOnly(ctx, tb); err != nil {
			return nil, nil, err
		}
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		tid, err := uuid.Parse(in.ThreadID)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid thread_id: %w", err)
		}
		var untilPtr *time.Time
		if rawUntil := strings.TrimSpace(in.Until); rawUntil != "" {
			t, err := time.Parse(time.RFC3339, rawUntil)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid until timestamp (RFC3339 expected): %w", err)
			}
			untilPtr = &t
		}
		res, err := tb.SnoozeThread(ctx, caller, tid, untilPtr)
		if err != nil {
			return nil, nil, err
		}
		return nil, res, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "trash_thread",
		Description: "Move a thread to Trash (requires manual approval in web UI under confirm_write scope)",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in threadIn) (*mcp.CallToolResult, any, error) {
		if err := checkMCPEmergencyReadOnly(ctx, tb); err != nil {
			return nil, nil, err
		}
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		tid, err := uuid.Parse(in.ThreadID)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid thread_id: %w", err)
		}
		res, err := tb.TrashThread(ctx, caller, tid)
		if err != nil {
			return nil, nil, err
		}
		return nil, res, nil
	})

	type sendIn struct {
		AccountID string   `json:"account_id,omitempty" jsonschema:"Sender account UUID (optional)"`
		To        []string `json:"to" jsonschema:"Recipient email addresses"`
		Cc        []string `json:"cc,omitempty" jsonschema:"CC email addresses"`
		Subject   string   `json:"subject" jsonschema:"Email subject"`
		BodyText  string   `json:"body_text" jsonschema:"Plain-text email body"`
		InReplyTo string   `json:"in_reply_to,omitempty" jsonschema:"Optional: Message-ID being replied to"`
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "send_email",
		Description: "Send an email. Under confirm_write scope, queues the email for manual user approval in the web UI before sending",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sendIn) (*mcp.CallToolResult, any, error) {
		if err := checkMCPEmergencyReadOnly(ctx, tb); err != nil {
			return nil, nil, err
		}
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		var accID uuid.UUID
		if in.AccountID != "" {
			accID, err = uuid.Parse(in.AccountID)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid account_id: %w", err)
			}
		}
		res, err := tb.SendEmail(ctx, caller, mail.SendRequest{
			AccountID: accID,
			To:        in.To,
			Cc:        in.Cc,
			Subject:   in.Subject,
			BodyText:  in.BodyText,
			BodyHTML:  "<p>" + strings.ReplaceAll(html.EscapeString(in.BodyText), "\n", "<br/>") + "</p>",
			InReplyTo: in.InReplyTo,
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, res, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "delete_thread",
		Description: "Move a thread to Trash. Under confirm_write scope, requires manual user approval in the web UI",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in threadIn) (*mcp.CallToolResult, any, error) {
		if err := checkMCPEmergencyReadOnly(ctx, tb); err != nil {
			return nil, nil, err
		}
		caller, err := callerFromContext(ctx)
		if err != nil {
			return nil, nil, err
		}
		tid, err := uuid.Parse(in.ThreadID)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid thread_id: %w", err)
		}
		res, err := tb.DeleteThread(ctx, caller, tid)
		if err != nil {
			return nil, nil, err
		}
		return nil, res, nil
	})
}
