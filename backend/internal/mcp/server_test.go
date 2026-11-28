package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bryfo/internal/ai"
	"bryfo/internal/auth"
	"bryfo/internal/billing"
	"bryfo/internal/mail"
	"bryfo/internal/privacy"
	"bryfo/internal/tools"

	"github.com/google/uuid"
)

type stubAuthenticator struct {
	id  *auth.TokenIdentity
	err error
}

func (s stubAuthenticator) AuthenticateAPIToken(_ context.Context, _ string) (*auth.TokenIdentity, error) {
	return s.id, s.err
}

func TestMCPAuthErrorsProduceValidEscapedJSON(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	cases := []struct {
		name       string
		authHeader string
		stubErr    error
		wantStatus int
		wantMsg    string
	}{
		{
			name:       "missing authorization header",
			authHeader: "",
			wantStatus: http.StatusUnauthorized,
			wantMsg:    "missing Authorization Bearer token",
		},
		{
			name:       "error containing quotes newlines and json injection",
			authHeader: "Bearer bad",
			stubErr:    errors.New("bad \"token\"\nline2\\slash\t{\"injected\":true}"),
			wantStatus: http.StatusUnauthorized,
			wantMsg:    "bad \"token\"\nline2\\slash\t{\"injected\":true}",
		},
		{
			name:       "rate limited returns 429 valid json",
			authHeader: "Bearer limited",
			stubErr:    auth.ErrRateLimited,
			wantStatus: http.StatusTooManyRequests,
			wantMsg:    auth.ErrRateLimited.Error(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHTTPHandlerWithAuth(stubAuthenticator{err: tc.stubErr}, nil, nil, logger)
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d want %d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("unexpected Content-Type: %q", ct)
			}
			var payload map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("response is not valid JSON: %v (raw=%q)", err, rec.Body.String())
			}
			if payload["error"] != tc.wantMsg {
				t.Fatalf("error=%q want %q", payload["error"], tc.wantMsg)
			}
		})
	}
}

func TestMCPValidTokenReachesStreamHandler(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := newHTTPHandlerWithAuth(stubAuthenticator{
		id: &auth.TokenIdentity{
			TokenID: uuid.New(),
			UserID:  uuid.New(),
			Scope:   "read_only",
		},
	}, nil, nil, logger)

	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`))
	req.Header.Set("Authorization", "Bearer valid_token")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusTooManyRequests {
		t.Fatalf("valid bearer token should pass auth middleware, got %d body=%s", rec.Code, rec.Body.String())
	}
}

type stubMCPAccessChecker struct {
	err error
}

func (s stubMCPAccessChecker) CheckMCPAllowed(_ context.Context, _ uuid.UUID) error {
	return s.err
}

func TestMCPPlanGateBlockedReturnsForbidden(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := newHTTPHandlerWithAuth(stubAuthenticator{
		id: &auth.TokenIdentity{
			TokenID: uuid.New(),
			UserID:  uuid.New(),
			Scope:   "read_only",
		},
	}, nil, stubMCPAccessChecker{err: billing.ErrMCPNotAllowed}, logger)

	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer valid_token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when MCP disallowed by plan, got %d body=%s", rec.Code, rec.Body.String())
	}
}

type stubMCPToolbox struct {
	markReadCalled    bool
	snoozeCalled      bool
	trashCalled       bool
	emergencyReadOnly bool
}

func (s *stubMCPToolbox) IsEmergencyReadOnly(_ context.Context) bool {
	return s.emergencyReadOnly
}

func (s *stubMCPToolbox) ListAccounts(_ context.Context, _ tools.Caller) ([]mail.Account, error) {
	return []mail.Account{{ID: uuid.New()}}, nil
}

func (s *stubMCPToolbox) ListThreads(_ context.Context, _ tools.Caller, _ tools.ListThreadsInput) ([]tools.ThreadListItem, error) {
	return nil, nil
}

func (s *stubMCPToolbox) SearchEmails(_ context.Context, _ tools.Caller, _ string, _ *uuid.UUID, _ int) ([]ai.SearchHit, error) {
	return nil, nil
}

func (s *stubMCPToolbox) GetThread(_ context.Context, _ tools.Caller, _ uuid.UUID) (*tools.ThreadWithNotes, error) {
	return nil, nil
}

func (s *stubMCPToolbox) CreateDraft(_ context.Context, _ tools.Caller, in mail.DraftInput) (*mail.Draft, error) {
	return &mail.Draft{
		ID:        uuid.New(),
		AccountID: in.AccountID,
		ThreadID:  uuid.New(),
		Subject:   in.Subject,
		BodyText:  in.BodyText,
		BodyHTML:  in.BodyHTML,
	}, nil
}

func (s *stubMCPToolbox) ApplyLabel(_ context.Context, _ tools.Caller, _ uuid.UUID, _ string) (*tools.WriteToolResult, error) {
	return &tools.WriteToolResult{Executed: true}, nil
}

func (s *stubMCPToolbox) ArchiveThread(_ context.Context, _ tools.Caller, _ uuid.UUID) (*tools.WriteToolResult, error) {
	return &tools.WriteToolResult{Executed: true}, nil
}

func (s *stubMCPToolbox) SendEmail(_ context.Context, _ tools.Caller, _ mail.SendRequest) (*tools.WriteToolResult, error) {
	return &tools.WriteToolResult{Executed: true}, nil
}

func (s *stubMCPToolbox) DeleteThread(_ context.Context, _ tools.Caller, _ uuid.UUID) (*tools.WriteToolResult, error) {
	return &tools.WriteToolResult{Executed: true}, nil
}

func (s *stubMCPToolbox) TrashThread(_ context.Context, _ tools.Caller, _ uuid.UUID) (*tools.WriteToolResult, error) {
	s.trashCalled = true
	return &tools.WriteToolResult{Executed: true}, nil
}

func (s *stubMCPToolbox) MarkRead(_ context.Context, _ tools.Caller, _ uuid.UUID, _ bool) (*tools.WriteToolResult, error) {
	s.markReadCalled = true
	return &tools.WriteToolResult{Executed: true}, nil
}

func (s *stubMCPToolbox) SnoozeThread(_ context.Context, _ tools.Caller, _ uuid.UUID, _ *time.Time) (*tools.WriteToolResult, error) {
	s.snoozeCalled = true
	return &tools.WriteToolResult{Executed: true}, nil
}

func (s *stubMCPToolbox) NewMCPPrivacySession(_ context.Context, _ uuid.UUID) (*privacy.Session, error) {
	cfg := privacy.DefaultConfig()
	cfg.Enabled = true
	cfg.ApplyToUpstream = true
	eng, err := privacy.NewEngine(cfg)
	if err != nil {
		return nil, err
	}
	return privacy.NewEphemeralSession(eng), nil
}

func TestMCPTokenPrivacyFilterOnReadOutputs(t *testing.T) {
	ctx := context.Background()
	tokID := uuid.New()
	uid := uuid.New()
	tid := uuid.New()
	mid := uuid.New()
	accID := uuid.New()

	ctxFiltered := withTokenIdentity(ctx, &auth.TokenIdentity{
		TokenID:            tokID,
		UserID:             uid,
		Scope:              "read_only",
		ApplyPrivacyFilter: true,
	})
	callerFiltered, err := callerFromContext(ctxFiltered)
	if err != nil || !callerFiltered.ApplyPrivacyFilter {
		t.Fatalf("expected caller.ApplyPrivacyFilter=true, got %+v err=%v", callerFiltered, err)
	}

	tb := &stubMCPToolbox{}
	threadPayload := &tools.ThreadWithNotes{
		UntrustedContentNotice: tools.UntrustedEmailNotice,
		Detail: &mail.ThreadDetail{
			Thread: mail.ThreadSummary{
				ID:           tid,
				AccountID:    accID,
				AccountEmail: "owner@company.com",
				Subject:      "登录验证码 482-910",
			},
			Messages: []mail.MessageDetail{{
				FromName:  "Alice",
				FromEmail: "alice.ceo@secret-bank.com",
				Subject:   "登录验证码 482-910",
				BodyText:  tools.WrapUntrustedEmailContent("联系 13812345678，密码 password=Tr0ub4dor!9，密钥 ghp_9xK2mP7qR4vW8zL1nB5cT3yJ6hD0fG2s"),
				BodyHTML:  tools.WrapUntrustedEmailContent("<p>mailto:alice.ceo@secret-bank.com</p>"),
				SentAt:    time.Now(),
			}},
		},
	}

	// 1. apply_privacy_filter = true 时，get_thread 与 search_emails 出口必须脱敏，同时保留 UUID 与防注入提示
	maskedThread, err := filterMCPReadOutput(ctxFiltered, callerFiltered, tb, threadPayload)
	if err != nil {
		t.Fatalf("filterMCPReadOutput(get_thread): %v", err)
	}
	var maskedThreadBuf bytes.Buffer
	enc1 := json.NewEncoder(&maskedThreadBuf)
	enc1.SetEscapeHTML(false)
	_ = enc1.Encode(maskedThread)
	maskedThreadStr := maskedThreadBuf.String()
	for _, secret := range []string{"owner@company.com", "alice.ceo@secret-bank.com", "482-910", "13812345678", "Tr0ub4dor!9", "ghp_9xK2mP7qR4vW8zL1nB5cT3yJ6hD0fG2s"} {
		if strings.Contains(maskedThreadStr, secret) {
			t.Fatalf("filtered get_thread output leaked %q: %s", secret, maskedThreadStr)
		}
	}
	if !strings.Contains(maskedThreadStr, tid.String()) || !strings.Contains(maskedThreadStr, accID.String()) {
		t.Fatalf("filtered get_thread output corrupted UUIDs: %s", maskedThreadStr)
	}
	if !strings.Contains(maskedThreadStr, "<untrusted_email_content>") {
		t.Fatalf("filtered get_thread output lost untrusted boundary: %s", maskedThreadStr)
	}

	hitsPayload := map[string]any{
		"hits": []ai.SearchHit{{
			ThreadID:     tid,
			MessageID:    mid,
			AccountID:    accID,
			AccountEmail: "owner@company.com",
			Subject:      "安全通知",
			FromName:     "Bob",
			FromEmail:    "bob@secret-bank.com",
			Snippet:      tools.WrapUntrustedEmailContent("您的验证码是 482-910"),
			SentAt:       time.Now(),
			Score:        0.95,
			MatchSource:  "hybrid",
		}},
	}
	maskedHits, err := filterMCPReadOutput(ctxFiltered, callerFiltered, tb, hitsPayload)
	if err != nil {
		t.Fatalf("filterMCPReadOutput(search_emails): %v", err)
	}
	maskedHitsBytes, _ := json.Marshal(maskedHits)
	maskedHitsStr := string(maskedHitsBytes)
	for _, secret := range []string{"owner@company.com", "bob@secret-bank.com", "482-910"} {
		if strings.Contains(maskedHitsStr, secret) {
			t.Fatalf("filtered search_emails output leaked %q: %s", secret, maskedHitsStr)
		}
	}
	if !strings.Contains(maskedHitsStr, mid.String()) || !strings.Contains(maskedHitsStr, `"hybrid"`) {
		t.Fatalf("filtered search_emails corrupted metadata: %s", maskedHitsStr)
	}

	ts := time.Date(2026, 11, 25, 15, 0, 0, 0, time.UTC)
	threadsPayload := map[string]any{
		"threads": []tools.ThreadListItem{{
			ThreadID:      tid,
			AccountID:     accID,
			AccountEmail:  "owner@company.com",
			Subject:       "重要提醒",
			PrimarySender: "bob@secret-bank.com",
			Snippet:       tools.WrapUntrustedEmailContent("验证码 482-910"),
			MessageCount:  1,
			UnreadCount:   1,
			LastMessageAt: ts,
		}},
	}
	maskedThreads, err := filterMCPReadOutput(ctxFiltered, callerFiltered, tb, threadsPayload)
	if err != nil {
		t.Fatalf("filterMCPReadOutput(list_threads): %v", err)
	}
	maskedThreadsBytes, _ := json.Marshal(maskedThreads)
	maskedThreadsStr := string(maskedThreadsBytes)
	for _, secret := range []string{"owner@company.com", "bob@secret-bank.com", "482-910"} {
		if strings.Contains(maskedThreadsStr, secret) {
			t.Fatalf("filtered list_threads output leaked %q: %s", secret, maskedThreadsStr)
		}
	}
	if !strings.Contains(maskedThreadsStr, tid.String()) || !strings.Contains(maskedThreadsStr, `"2026-11-25T15:00:00Z"`) {
		t.Fatalf("filtered list_threads corrupted UUID or last_message_at: %s", maskedThreadsStr)
	}

	// 2. apply_privacy_filter = false 时，原文透传不脱敏
	ctxUnfiltered := withTokenIdentity(ctx, &auth.TokenIdentity{
		TokenID:            tokID,
		UserID:             uid,
		Scope:              "read_only",
		ApplyPrivacyFilter: false,
	})
	callerUnfiltered, err := callerFromContext(ctxUnfiltered)
	if err != nil || callerUnfiltered.ApplyPrivacyFilter {
		t.Fatalf("expected caller.ApplyPrivacyFilter=false, got %+v err=%v", callerUnfiltered, err)
	}
	unfilteredOut, err := filterMCPReadOutput(ctxUnfiltered, callerUnfiltered, tb, threadPayload)
	if err != nil {
		t.Fatalf("filterMCPReadOutput(unfiltered): %v", err)
	}
	unfilteredBytes, _ := json.Marshal(unfilteredOut)
	if !strings.Contains(string(unfilteredBytes), "alice.ceo@secret-bank.com") {
		t.Fatalf("expected unfiltered MCP output to retain original email, got %s", string(unfilteredBytes))
	}

	// 3. 验证 newHTTPHandlerWithToolbox 正常挂载包括新增工具在内的 MCP Server
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := newHTTPHandlerWithToolbox(stubAuthenticator{
		id: &auth.TokenIdentity{
			TokenID:            tokID,
			UserID:             uid,
			Scope:              "confirm_write",
			ApplyPrivacyFilter: true,
		},
	}, tb, nil, logger)
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`))
	req.Header.Set("Authorization", "Bearer valid_token")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on initialize with toolbox, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 4. SetMCPDisabledChecker 在 /mcp 入口直接返回 503 MCP_DISABLED
	SetMCPDisabledChecker(func(_ context.Context) bool { return true })
	defer SetMCPDisabledChecker(nil)

	recDisabled := httptest.NewRecorder()
	reqDisabled := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	reqDisabled.Header.Set("Authorization", "Bearer valid_token")
	h.ServeHTTP(recDisabled, reqDisabled)
	if recDisabled.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when SetMCPDisabledChecker returns true, got %d body=%s", recDisabled.Code, recDisabled.Body.String())
	}
	if !strings.Contains(recDisabled.Body.String(), "MCP_DISABLED") {
		t.Fatalf("expected MCP_DISABLED code in 503 body, got %s", recDisabled.Body.String())
	}

	// 5. create_draft 返回结果在 ApplyPrivacyFilter=true 时同样经过隐私脱敏且保留 UUID
	draftOut, err := tb.CreateDraft(ctxFiltered, callerFiltered, mail.DraftInput{
		AccountID: accID,
		Subject:   "草稿验证码 482-910",
		BodyText:  "收件人 ceo@secret-bank.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	maskedDraft, err := filterMCPReadOutput(ctxFiltered, callerFiltered, tb, draftOut)
	if err != nil {
		t.Fatal(err)
	}
	rawMaskedDraft, _ := json.Marshal(maskedDraft)
	if strings.Contains(string(rawMaskedDraft), "ceo@secret-bank.com") || strings.Contains(string(rawMaskedDraft), "482-910") {
		t.Fatalf("expected create_draft output to be masked when ApplyPrivacyFilter=true, got %s", string(rawMaskedDraft))
	}
	if !strings.Contains(string(rawMaskedDraft), draftOut.ID.String()) {
		t.Fatalf("expected create_draft UUID preserved after masking, got %s", string(rawMaskedDraft))
	}

	// 6. Two-pass MaskJSON masks bare OTP in Subject (even when Subject has no OTP keyword and comes first)
	// once Pass 1 learns the OTP value from Snippet/BodyText.
	crossFieldPayload := map[string]any{
		"threads": []tools.ThreadListItem{{
			ThreadID:      tid,
			AccountID:     accID,
			AccountEmail:  "owner@company.com",
			Subject:       "739-204",
			PrimarySender: "noreply@service.example",
			Snippet:       tools.WrapUntrustedEmailContent("Your login verification code is 739-204 (valid for 5 minutes)"),
			LastMessageAt: ts,
		}},
	}
	maskedCross, err := filterMCPReadOutput(ctxFiltered, callerFiltered, tb, crossFieldPayload)
	if err != nil {
		t.Fatalf("filterMCPReadOutput(crossField): %v", err)
	}
	rawCross, _ := json.Marshal(maskedCross)
	if strings.Contains(string(rawCross), "739-204") {
		t.Fatalf("expected two-pass MaskJSON to redact bare OTP in Subject using Snippet context, got %s", string(rawCross))
	}

	// 7. Emergency read-only circuit breaker blocks MCP write mutations
	if err := checkMCPEmergencyReadOnly(ctx, tb); err != nil {
		t.Fatalf("expected nil when emergencyReadOnly=false, got %v", err)
	}
	tb.emergencyReadOnly = true
	if err := checkMCPEmergencyReadOnly(ctx, tb); err != mail.ErrEmergencyReadOnly {
		t.Fatalf("expected mail.ErrEmergencyReadOnly when emergencyReadOnly=true, got %v", err)
	}
}
