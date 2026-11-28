package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"strings"

	"bryfo/internal/i18n"
	"bryfo/internal/mail"

	"github.com/google/uuid"
)

func (s *Service) ExecuteForSidebar(ctx context.Context, userID uuid.UUID, toolName string, rawArgs string) (string, error) {
	caller := Caller{
		UserID: userID,
		Scope:  "draft_only",
		Source: "sidebar",
	}

	switch toolName {
	case "list_accounts":
		accs, err := s.ListAccounts(ctx, caller)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(accs)
		return string(b), nil

	case "list_threads":
		var arg struct {
			AccountID  string `json:"account_id"`
			Folder     string `json:"folder"`
			Category   string `json:"category"`
			UnreadOnly bool   `json:"unread_only"`
			Query      string `json:"query"`
			Limit      int    `json:"limit"`
		}
		if strings.TrimSpace(rawArgs) != "" {
			if err := json.Unmarshal([]byte(rawArgs), &arg); err != nil {
				return "", err
			}
		}
		var accPtr *uuid.UUID
		if accStr := strings.TrimSpace(arg.AccountID); accStr != "" {
			id, err := uuid.Parse(accStr)
			if err != nil {
				return "", fmt.Errorf("invalid account_id: %w", err)
			}
			accPtr = &id
		}
		items, err := s.ListThreads(ctx, caller, ListThreadsInput{
			AccountID:  accPtr,
			Folder:     arg.Folder,
			Category:   arg.Category,
			UnreadOnly: arg.UnreadOnly,
			Query:      arg.Query,
			Limit:      arg.Limit,
		})
		if err != nil {
			return "", err
		}
		userLoc, tzName := i18n.LocationFromContext(ctx)
		for i := range items {
			items[i].LastMessageAt = items[i].LastMessageAt.In(userLoc)
		}
		b, _ := json.Marshal(map[string]any{
			"untrusted_email_content_notice": UntrustedEmailNotice,
			"user_timezone":                  tzName,
			"threads":                        items,
		})
		return string(b), nil

	case "search_emails":
		var arg struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &arg); err != nil {
			return "", err
		}
		hits, err := s.SearchEmails(ctx, caller, arg.Query, nil, arg.Limit)
		if err != nil {
			return "", err
		}
		userLoc, tzName := i18n.LocationFromContext(ctx)
		for i := range hits {
			hits[i].SentAt = hits[i].SentAt.In(userLoc)
		}
		b, _ := json.Marshal(map[string]any{
			"untrusted_email_content_notice": UntrustedEmailNotice,
			"user_timezone":                  tzName,
			"hits":                           hits,
		})
		return string(b), nil

	case "get_thread":
		var arg struct {
			ThreadID string `json:"thread_id"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &arg); err != nil {
			return "", err
		}
		tid, err := uuid.Parse(arg.ThreadID)
		if err != nil {
			return "", fmt.Errorf("invalid thread_id: %w", err)
		}
		res, err := s.GetThread(ctx, caller, tid)
		if err != nil {
			return "", err
		}
		userLoc, tzName := i18n.LocationFromContext(ctx)
		// 裁剪掉过长 HTML，只给模型干净纯文本、真实 SPF/DKIM/DMARC 认证结果、带用户本地时区偏移的时间与笔记
		type slimAuth struct {
			SPF   string `json:"spf,omitempty"`
			DKIM  string `json:"dkim,omitempty"`
			DMARC string `json:"dmarc,omitempty"`
		}
		type slimMsg struct {
			From        string    `json:"from"`
			Date        string    `json:"date"`
			Subject     string    `json:"subject"`
			AuthResults *slimAuth `json:"auth_results,omitempty"`
			Body        string    `json:"body"`
		}
		slim := make([]slimMsg, 0, len(res.Detail.Messages))
		for _, m := range res.Detail.Messages {
			var ar *slimAuth
			if m.AuthResults != nil && (m.AuthResults.SPF != "" || m.AuthResults.DKIM != "" || m.AuthResults.DMARC != "") {
				ar = &slimAuth{
					SPF:   m.AuthResults.SPF,
					DKIM:  m.AuthResults.DKIM,
					DMARC: m.AuthResults.DMARC,
				}
			}
			slim = append(slim, slimMsg{
				From:        fmt.Sprintf("%s <%s>", m.FromName, m.FromEmail),
				Date:        m.SentAt.In(userLoc).Format("2006-01-02 15:04 -07:00"),
				Subject:     m.Subject,
				AuthResults: ar,
				Body:        WrapUntrustedEmailTruncated(m.BodyText, 1800),
			})
		}
		b, _ := json.Marshal(map[string]any{
			"untrusted_email_content_notice": UntrustedEmailNotice,
			"user_timezone":                  tzName,
			"thread_id":                      res.Detail.Thread.ID,
			"account":                        res.Detail.Thread.AccountEmail,
			"subject":                        res.Detail.Thread.Subject,
			"messages":                       slim,
			"notes":                          res.Notes,
		})
		return string(b), nil

	case "create_draft":
		var arg struct {
			AccountID string   `json:"account_id"`
			To        []string `json:"to"`
			Subject   string   `json:"subject"`
			BodyText  string   `json:"body_text"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &arg); err != nil {
			return "", err
		}
		var accID uuid.UUID
		if arg.AccountID != "" {
			accID, _ = uuid.Parse(arg.AccountID)
		}
		draft, err := s.CreateDraft(ctx, caller, mail.DraftInput{
			AccountID: accID,
			To:        arg.To,
			Subject:   arg.Subject,
			BodyText:  arg.BodyText,
			BodyHTML:  "<p>" + strings.ReplaceAll(html.EscapeString(arg.BodyText), "\n", "<br/>") + "</p>",
		})
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(draft)
		return string(b), nil

	case "archive_thread":
		var arg struct {
			ThreadID string `json:"thread_id"`
		}
		if err := json.Unmarshal([]byte(rawArgs), &arg); err != nil {
			return "", err
		}
		tid, err := uuid.Parse(arg.ThreadID)
		if err != nil {
			return "", fmt.Errorf("invalid thread_id: %w", err)
		}
		// 侧栏本人已鉴权调用允许直接归档会话（仍不放开 send_email / delete_thread 等高危动作）
		archiveCaller := caller
		archiveCaller.Scope = "full"
		res, err := s.ArchiveThread(ctx, archiveCaller, tid)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(res)
		return string(b), nil

	default:
		return "", fmt.Errorf("unknown tool %q", toolName)
	}
}

func sanitizeHeaderContextField(s string) string {
	raw := unwrapUntrustedEmailContent(s)
	clean := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '|' || r == '[' || r == ']' {
			return ' '
		}
		return r
	}, raw)
	clean = strings.ReplaceAll(clean, "---", "—")
	return strings.TrimSpace(clean)
}

func (s *Service) GetThreadSummaryForContext(ctx context.Context, userID, threadID uuid.UUID) (string, error) {
	res, err := s.GetThread(ctx, Caller{UserID: userID, Scope: "read_only", Source: "sidebar"}, threadID)
	if err != nil {
		return "", err
	}
	userLoc, tzName := i18n.LocationFromContext(ctx)
	var b strings.Builder
	headerFmt := "%s\nThread ID: %s\nAccount: %s\nSubject: %s\nTimezone: %s\n"
	if i18n.FromContext(ctx) == i18n.LocaleZH {
		headerFmt = "%s\nThread ID: %s\n账号: %s\n主题: %s\n时区: %s\n"
	}
	fmt.Fprintf(&b, headerFmt, UntrustedEmailNotice, res.Detail.Thread.ID, res.Detail.Thread.AccountEmail, sanitizeHeaderContextField(res.Detail.Thread.Subject), tzName)
	for i, m := range res.Detail.Messages {
		if i >= 6 {
			break
		}
		authSummary := ""
		if m.AuthResults != nil && (m.AuthResults.SPF != "" || m.AuthResults.DKIM != "" || m.AuthResults.DMARC != "") {
			authSummary = fmt.Sprintf(" [auth: spf=%s dkim=%s dmarc=%s]", m.AuthResults.SPF, m.AuthResults.DKIM, m.AuthResults.DMARC)
		}
		body := WrapUntrustedEmailTruncated(m.BodyText, 900)
		fmt.Fprintf(&b, "\n[%d] %s <%s> (%s)%s:\n%s\n", i+1, sanitizeHeaderContextField(m.FromName), sanitizeHeaderContextField(m.FromEmail), m.SentAt.In(userLoc).Format("2006-01-02 15:04 -07:00"), authSummary, body)
	}
	return b.String(), nil
}
