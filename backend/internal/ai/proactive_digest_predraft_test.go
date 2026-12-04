package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/i18n"
	"bryfo/internal/mail"
	"bryfo/internal/settings"
	"bryfo/internal/sse"

	"github.com/google/uuid"
)

func extractSurrogateEmailsFromPrompt(text string) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, tok := range strings.FieldsFunc(text, func(r rune) bool {
		return r == ' ' || r == '\n' || r == '\r' || r == '\t' ||
			r == '"' || r == '\'' || r == ',' || r == '，' || r == ';' || r == '；' ||
			r == '<' || r == '>' || r == '(' || r == ')' || r == '[' || r == ']'
	}) {
		tok = strings.TrimRight(tok, ".:!?)")
		if strings.Contains(tok, "@") && strings.HasSuffix(tok, ".invalid") {
			if _, ok := seen[tok]; !ok {
				seen[tok] = struct{}{}
				out = append(out, tok)
			}
		}
	}
	return out
}

func TestProcessAutoPreDraftFastAndEligibilityGatesZeroLLMCost(t *testing.T) {
	var upstreamCalls atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer mockLLM.Close()

	st := settings.NewMemoryStore(&config.Config{
		AIBaseURL:   mockLLM.URL,
		AIAPIKey:    "sk-test",
		AIChatModel: "gpt-4.1-mini",
	}, nil)
	svc := NewService(nil, st, nil, slog.Default())
	defer svc.setProactiveTestHooks(nil)

	uid := uuid.New()
	tid := uuid.New()
	accID := uuid.New()

	baseValidCandidate := func() *preDraftCandidate {
		return &preDraftCandidate{
			AccountID:          accID,
			AccountEmail:       "me@workspace.example",
			AccountDisplayName: "Me",
			OwnAddresses:       []string{"me@workspace.example", "alias@workspace.example"},
			PrimaryRole:        "inbox",
			ScreenerStatus:     "approved",
			AICategory:         "primary",
			HasActiveDraft:     false,
			Subject:            "Contract review timeline",
			Messages: []preDraftMessage{{
				FromName:     "External Partner",
				FromEmail:    "partner@vendor.example",
				Subject:      "Contract review timeline",
				BodyText:     "Could you confirm if Thursday 3pm works to review the MSA?",
				SentAt:       time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC),
				RFCMessageID: "<msg-1@vendor.example>",
			}},
		}
	}

	var savedCount atomic.Int32

	// 1. Fast gate: auto_predraft_enabled = false -> 0 LLM calls
	svc.setProactiveTestHooks(&proactiveTestHooks{
		autoPreDraftEnabled: func(_ context.Context, _ uuid.UUID) (bool, error) {
			return false, nil
		},
		loadPreDraftCandidate: func(_ context.Context, _, _ uuid.UUID) (*preDraftCandidate, error) {
			t.Fatal("loadPreDraftCandidate must not run when auto_predraft_enabled is false")
			return nil, nil
		},
		savePreDraft: func(_ context.Context, _ savePreDraftParams) (bool, error) {
			savedCount.Add(1)
			return true, nil
		},
	})
	if err := svc.ProcessAutoPreDraft(context.Background(), uid, tid); err != nil {
		t.Fatalf("unexpected error on disabled gate: %v", err)
	}

	// 2. Eligibility gates: non-inbox, pending screener, non-primary categories, existing draft, own sender/alias, mailing list
	ineligibleCases := []struct {
		name   string
		mutate func(c *preDraftCandidate)
	}{
		{"non_inbox_archive", func(c *preDraftCandidate) { c.PrimaryRole = "archive" }},
		{"screener_pending", func(c *preDraftCandidate) { c.ScreenerStatus = "pending" }},
		{"screener_blocked", func(c *preDraftCandidate) { c.ScreenerStatus = "blocked" }},
		{"category_newsletters", func(c *preDraftCandidate) { c.AICategory = "newsletters" }},
		{"category_promotions", func(c *preDraftCandidate) { c.AICategory = "promotions" }},
		{"category_social", func(c *preDraftCandidate) { c.AICategory = "social" }},
		{"category_updates", func(c *preDraftCandidate) { c.AICategory = "updates" }},
		{"existing_active_draft", func(c *preDraftCandidate) { c.HasActiveDraft = true }},
		{"sent_by_own_account", func(c *preDraftCandidate) { c.Messages[0].FromEmail = "ME@workspace.example" }},
		{"sent_by_own_alias", func(c *preDraftCandidate) { c.Messages[0].FromEmail = "Alias@workspace.example" }},
		{"mailing_list_unsubscribe_header", func(c *preDraftCandidate) {
			c.Messages[0].ListUnsubscribeURL = "https://list.vendor.example/unsub"
		}},
	}

	for _, tc := range ineligibleCases {
		cand := baseValidCandidate()
		tc.mutate(cand)
		svc.setProactiveTestHooks(&proactiveTestHooks{
			autoPreDraftEnabled: func(_ context.Context, _ uuid.UUID) (bool, error) { return true, nil },
			loadPreDraftCandidate: func(_ context.Context, _, _ uuid.UUID) (*preDraftCandidate, error) {
				return cand, nil
			},
			savePreDraft: func(_ context.Context, _ savePreDraftParams) (bool, error) {
				savedCount.Add(1)
				return true, nil
			},
		})
		if err := svc.ProcessAutoPreDraft(context.Background(), uid, tid); err != nil {
			t.Fatalf("case %s returned unexpected error: %v", tc.name, err)
		}
	}

	if upstreamCalls.Load() != 0 {
		t.Fatalf("expected 0 upstream LLM calls across all ineligible gates, got %d", upstreamCalls.Load())
	}
	if savedCount.Load() != 0 {
		t.Fatalf("expected 0 saved drafts across all ineligible gates, got %d", savedCount.Load())
	}
}

func TestProcessAutoPreDraftNeedsReplyFalseSkipsSave(t *testing.T) {
	const (
		receiptSender = "receipts@payments-vendor.example"
		secretOTP     = "628491"
	)

	var upstreamCalls atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		bodyStr := string(raw)
		for _, pii := range []string{receiptSender, secretOTP} {
			if strings.Contains(bodyStr, pii) {
				t.Errorf("PII leaked upstream during pre-draft evaluation: %q\nbody=%s", pii, bodyStr)
			}
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-predraft-skip",
			"object":  "chat.completion",
			"created": 1700000000,
			"model":   "gpt-4.1-mini",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": `{"needs_reply":false,"subject":"","body_text":""}`,
				},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 120, "completion_tokens": 15, "total_tokens": 135},
		})
	}))
	defer mockLLM.Close()

	st := settings.NewMemoryStore(&config.Config{
		AIBaseURL:   mockLLM.URL,
		AIAPIKey:    "sk-test",
		AIChatModel: "gpt-4.1-mini",
	}, nil)
	svc := NewService(nil, st, nil, slog.Default())
	defer svc.setProactiveTestHooks(nil)

	var saved bool
	svc.setProactiveTestHooks(&proactiveTestHooks{
		autoPreDraftEnabled: func(_ context.Context, _ uuid.UUID) (bool, error) { return true, nil },
		loadPreDraftCandidate: func(_ context.Context, _, _ uuid.UUID) (*preDraftCandidate, error) {
			return &preDraftCandidate{
				AccountID:    uuid.New(),
				AccountEmail: "owner@workspace.example",
				PrimaryRole:  "inbox",
				AICategory:   "",
				Subject:      "Your verification code and receipt",
				Messages: []preDraftMessage{{
					FromName:  "Billing Bot",
					FromEmail: receiptSender,
					BodyText:  "Your verification code is " + secretOTP + " for this payment receipt.",
					SentAt:    time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
				}},
			}, nil
		},
		savePreDraft: func(_ context.Context, _ savePreDraftParams) (bool, error) {
			saved = true
			return true, nil
		},
	})

	if err := svc.ProcessAutoPreDraft(context.Background(), uuid.New(), uuid.New()); err != nil {
		t.Fatalf("ProcessAutoPreDraft failed: %v", err)
	}
	if upstreamCalls.Load() != 1 {
		t.Fatalf("expected 1 LLM evaluation call, got %d", upstreamCalls.Load())
	}
	if saved {
		t.Fatal("expected needs_reply=false to skip draft creation")
	}
}

func TestProcessAutoPreDraftBidirectionalPIIWritingStyleAndHTMLSave(t *testing.T) {
	const (
		senderEmail  = "partner.lead@acme-corp.example"
		replyToEmail = "ops.desk@acme-corp.example"
		ccColleague  = "finance.vp@acme-corp.example"
		secretPhone  = "13812345678"
		secretToken  = "ghp_9xK2mP7qR4vW8zL1nB5cT3yJ6hD0fG2s"
	)

	var capturedSysPrompt string
	var capturedUserMsg string

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		rawStr := string(raw)

		for _, pii := range []string{senderEmail, ccColleague, secretPhone, secretToken} {
			if strings.Contains(rawStr, pii) {
				t.Errorf("PII leaked upstream in ProcessAutoPreDraft: %q\nbody=%s", pii, rawStr)
			}
		}

		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &req)
		for _, m := range req.Messages {
			if m.Role == "system" {
				capturedSysPrompt = m.Content
			} else if m.Role == "user" {
				capturedUserMsg = m.Content
			}
		}

		surrogates := extractSurrogateEmailsFromPrompt(capturedUserMsg)
		if len(surrogates) < 2 {
			t.Errorf("expected surrogate .invalid emails in masked thread context, got: %v\nmsg=%s", surrogates, capturedUserMsg)
		}
		// Pick the surrogate corresponding to ccColleague (last surrogate in body) so we verify UnmaskText restores it!
		colleagueSurr := surrogates[len(surrogates)-1]

		replyObj := map[string]any{
			"needs_reply": true,
			"subject":     "Re: Q1 rollout with " + colleagueSurr,
			"body_text":   "Hi Taylor,\n\nThursday at 2:00 PM works well for me, and I will loop in " + colleagueSurr + " on the agenda <script>alert(1)</script>.\n\nWarm regards,",
		}
		replyBytes, _ := json.Marshal(replyObj)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-predraft-ok",
			"object":  "chat.completion",
			"created": 1700000000,
			"model":   "gpt-4.1-mini",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": "```json\n" + string(replyBytes) + "\n```",
				},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 210, "completion_tokens": 55, "total_tokens": 265},
		})
	}))
	defer mockLLM.Close()

	// Leave default privacy toggle disabled to prove mandatory PII redaction!
	st := settings.NewMemoryStore(&config.Config{
		AIBaseURL:   mockLLM.URL,
		AIAPIKey:    "sk-test",
		AIChatModel: "gpt-4.1-mini",
	}, nil)
	hub := sse.NewHub(nil, slog.Default())
	defer hub.Shutdown()

	svc := NewService(nil, st, hub, slog.Default())
	defer svc.setProactiveTestHooks(nil)

	uid := uuid.New()
	tid := uuid.New()
	accID := uuid.New()

	svc.writingStyleLoad = func(_ context.Context, gotUID uuid.UUID) (bool, string, error) {
		if gotUID != uid {
			return false, "", nil
		}
		return true, "Concise executive style, sign off with Warm regards,", nil
	}

	var savedDraft *savePreDraftParams
	svc.setProactiveTestHooks(&proactiveTestHooks{
		autoPreDraftEnabled: func(_ context.Context, _ uuid.UUID) (bool, error) { return true, nil },
		loadPreDraftCandidate: func(_ context.Context, _, _ uuid.UUID) (*preDraftCandidate, error) {
			return &preDraftCandidate{
				AccountID:          accID,
				AccountEmail:       "founder@workspace.example",
				AccountDisplayName: "Founder",
				PrimaryRole:        "inbox",
				ScreenerStatus:     "approved",
				AICategory:         "primary",
				Subject:            "Q1 rollout schedule",
				Messages: []preDraftMessage{{
					FromName:      "Taylor Lee",
					FromEmail:     senderEmail,
					ReplyTo:       []mail.Address{{Name: "Acme Ops", Email: replyToEmail}},
					Subject:       "Q1 rollout schedule",
					BodyText:      fmt.Sprintf("Hi,\nCan we meet Thursday at 2:00 PM? Call me at %s (token %s) and include %s.", secretPhone, secretToken, ccColleague),
					SentAt:        time.Date(2026, 11, 29, 10, 30, 0, 0, time.UTC),
					RFCMessageID:  "<msg-200@acme-corp.example>",
					ReferencesIDs: []string{"<msg-100@acme-corp.example>"},
				}},
			}, nil
		},
		savePreDraft: func(_ context.Context, in savePreDraftParams) (bool, error) {
			cp := in
			savedDraft = &cp
			return true, nil
		},
	})

	if err := svc.ProcessAutoPreDraft(context.Background(), uid, tid); err != nil {
		t.Fatalf("ProcessAutoPreDraft failed: %v", err)
	}
	if !strings.Contains(capturedUserMsg, `<untrusted_email_data source="thread_messages">`) {
		t.Fatalf("expected thread wrapped in <untrusted_email_data>, got:\n%s", capturedUserMsg)
	}
	if !strings.Contains(capturedSysPrompt, "<user_writing_style>\nConcise executive style, sign off with Warm regards,\n</user_writing_style>") {
		t.Fatalf("expected active writing style injected into pre-draft system prompt, got:\n%s", capturedSysPrompt)
	}
	if savedDraft == nil {
		t.Fatal("expected pre-draft to be persisted")
	}
	if savedDraft.ReplyToEmail != replyToEmail || savedDraft.ReplyToName != "Acme Ops" {
		t.Fatalf("expected Reply-To %s (Acme Ops), got %s (%s)", replyToEmail, savedDraft.ReplyToEmail, savedDraft.ReplyToName)
	}
	if savedDraft.InReplyTo != "msg-200@acme-corp.example" {
		t.Fatalf("unexpected normalized InReplyTo: %q", savedDraft.InReplyTo)
	}
	if len(savedDraft.References) != 2 || savedDraft.References[0] != "msg-100@acme-corp.example" || savedDraft.References[1] != "msg-200@acme-corp.example" {
		t.Fatalf("unexpected normalized References: %+v", savedDraft.References)
	}
	if savedDraft.Subject != "Re: Q1 rollout with "+ccColleague {
		t.Fatalf("expected unmasked Subject with %q, got %q", ccColleague, savedDraft.Subject)
	}
	if !strings.Contains(savedDraft.BodyText, ccColleague) || strings.Contains(savedDraft.BodyText, ".invalid") {
		t.Fatalf("expected unmasked BodyText restoring %q with zero .invalid tokens, got:\n%s", ccColleague, savedDraft.BodyText)
	}
	if strings.Contains(strings.ToLower(savedDraft.BodyHTML), "<script") || !strings.HasPrefix(savedDraft.BodyHTML, "<p>") {
		t.Fatalf("expected XSS-safe paragraph BodyHTML without <script>, got:\n%s", savedDraft.BodyHTML)
	}
}

func TestGenerateDigestZeroCandidatesAndManual72hWidening(t *testing.T) {
	var upstreamCalls atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-digest-wide",
			"object":  "chat.completion",
			"created": 1700000000,
			"model":   "gpt-4.1-mini",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": `{"summary_markdown":"- 1 older inbox thread waiting.","highlights":[{"index":0,"action_needed":false,"one_liner":"Monthly cloud usage statement."}]}`,
				},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 90, "completion_tokens": 30, "total_tokens": 120},
		})
	}))
	defer mockLLM.Close()

	st := settings.NewMemoryStore(&config.Config{
		AIBaseURL:   mockLLM.URL,
		AIAPIKey:    "sk-test",
		AIChatModel: "gpt-4.1-mini",
	}, nil)
	hub := sse.NewHub(nil, slog.Default())
	defer hub.Shutdown()
	svc := NewService(nil, st, hub, slog.Default())
	defer svc.setProactiveTestHooks(nil)

	fixedNow := time.Date(2026, 11, 29, 8, 30, 0, 0, time.UTC)
	uid := uuid.New()
	olderThreadID := uuid.New()

	// (a) Scheduled morning brief with 0 candidates -> 0 LLM calls, calm localized message
	var savedEmpty *DigestRecord
	svc.setProactiveTestHooks(&proactiveTestHooks{
		nowFunc: func() time.Time { return fixedNow },
		loadDigestCandidates: func(_ context.Context, _ uuid.UUID, _ time.Time, _ int) ([]digestThreadCandidate, error) {
			return nil, nil
		},
		saveDigest: func(_ context.Context, _ uuid.UUID, rec *DigestRecord) error {
			savedEmpty = rec
			return nil
		},
	})

	zhCtx := i18n.WithLocale(context.Background(), "zh-CN")
	emptyRec, err := svc.GenerateDigest(zhCtx, uid, "morning")
	if err != nil {
		t.Fatalf("GenerateDigest(empty morning) failed: %v", err)
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("expected 0 LLM calls when candidate threads == 0, got %d", upstreamCalls.Load())
	}
	if emptyRec.ThreadCount != 0 || len(emptyRec.Highlights) != 0 || !strings.Contains(emptyRec.SummaryMarkdown, "收件箱很安静") {
		t.Fatalf("unexpected empty ZH digest record: %+v", emptyRec)
	}
	if savedEmpty == nil || savedEmpty.ID == uuid.Nil {
		t.Fatal("expected empty digest persisted with non-nil UUID")
	}

	// (b) Manual brief with 0 threads in 12h widens to 72h (limit 20)
	var queriedLimits []int
	svc.setProactiveTestHooks(&proactiveTestHooks{
		nowFunc: func() time.Time { return fixedNow },
		loadDigestCandidates: func(_ context.Context, _ uuid.UUID, since time.Time, limit int) ([]digestThreadCandidate, error) {
			queriedLimits = append(queriedLimits, limit)
			if fixedNow.Sub(since) <= 13*time.Hour {
				return nil, nil
			}
			return []digestThreadCandidate{{
				ThreadID:      olderThreadID,
				Subject:       "November Cloud Statement",
				FromName:      "Cloud Billing",
				FromEmail:     "statements@cloud.example",
				Category:      "updates",
				Snippet:       "Your statement for November is ready.",
				UnreadCount:   1,
				LastMessageAt: fixedNow.Add(-36 * time.Hour),
			}}, nil
		},
		saveDigest: func(_ context.Context, _ uuid.UUID, _ *DigestRecord) error { return nil },
	})

	widenedRec, err := svc.GenerateDigest(context.Background(), uid, "manual")
	if err != nil {
		t.Fatalf("GenerateDigest(manual 72h widen) failed: %v", err)
	}
	if len(queriedLimits) != 2 || queriedLimits[0] != 25 || queriedLimits[1] != 20 {
		t.Fatalf("expected 12h (limit 25) then 72h (limit 20) queries, got limits=%v", queriedLimits)
	}
	if upstreamCalls.Load() != 1 || widenedRec.ThreadCount != 1 || len(widenedRec.Highlights) != 1 {
		t.Fatalf("unexpected widened manual digest: calls=%d rec=%+v", upstreamCalls.Load(), widenedRec)
	}
	if widenedRec.WindowEnd.Sub(widenedRec.WindowStart) != 72*time.Hour {
		t.Fatalf("expected WindowStart widened to 72h, got %s -> %s", widenedRec.WindowStart, widenedRec.WindowEnd)
	}
}

func TestGenerateDigestBidirectionalPIIAndLowPriorityExtraction(t *testing.T) {
	const (
		counselEmail = "legal.counsel@firm-partner.example"
		newsletterEm = "digest@tech-weekly.example"
		billingEmail = "invoices@saas-vendor.example"
		secretPhone  = "13987654321"
		secretOTP    = "849201"
	)

	var seenPrompt string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seenPrompt = string(raw)

		for _, pii := range []string{counselEmail, newsletterEm, billingEmail, secretPhone, secretOTP} {
			if strings.Contains(seenPrompt, pii) {
				t.Errorf("PII leaked upstream during GenerateDigest: %q\nbody=%s", pii, seenPrompt)
			}
		}

		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &req)
		userMsg := req.Messages[len(req.Messages)-1].Content
		surrogates := extractSurrogateEmailsFromPrompt(userMsg)
		if len(surrogates) < 3 {
			t.Errorf("expected at least 3 surrogate .invalid emails in digest prompt, got %v", surrogates)
		}
		firstSurr := surrogates[0]

		replyObj := map[string]any{
			"summary_markdown": "### Morning Focus\n- Review redlines from " + firstSurr + " before noon.\n- Two low-priority updates can be archived.",
			"highlights": []map[string]any{
				{"index": 0, "action_needed": true, "one_liner": "Sign off on contract clause requested by " + firstSurr + "."},
				{"index": 1, "action_needed": false, "one_liner": "Weekly engineering newsletter issue."},
				{"index": 1, "action_needed": true, "one_liner": "Duplicate index should be ignored."},
				{"index": 2, "action_needed": false, "one_liner": "Paid invoice receipt for subscription renewal."},
				{"index": 99, "action_needed": false, "one_liner": "Out-of-bounds index should be ignored."},
			},
		}
		b, _ := json.Marshal(replyObj)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-digest-pii",
			"object":  "chat.completion",
			"created": 1700000000,
			"model":   "gpt-4.1-mini",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": string(b),
				},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 260, "completion_tokens": 85, "total_tokens": 345},
		})
	}))
	defer mockLLM.Close()

	st := settings.NewMemoryStore(&config.Config{
		AIBaseURL:   mockLLM.URL,
		AIAPIKey:    "sk-test",
		AIChatModel: "gpt-4.1-mini",
	}, nil)
	svc := NewService(nil, st, nil, slog.Default())
	defer svc.setProactiveTestHooks(nil)

	uid := uuid.New()
	tidAction := uuid.New()
	tidLow1 := uuid.New()
	tidLow2 := uuid.New()
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)

	storedDigests := make(map[uuid.UUID]*DigestRecord)
	svc.setProactiveTestHooks(&proactiveTestHooks{
		nowFunc: func() time.Time { return now },
		loadDigestCandidates: func(_ context.Context, _ uuid.UUID, _ time.Time, _ int) ([]digestThreadCandidate, error) {
			return []digestThreadCandidate{
				{
					ThreadID:      tidAction,
					Subject:       "Urgent MSA Redline",
					FromName:      " Dana Counsel ",
					FromEmail:     counselEmail,
					Category:      "primary",
					Snippet:       fmt.Sprintf("Please approve clause 4.2 or call %s today.", secretPhone),
					UnreadCount:   1,
					LastMessageAt: now.Add(-1 * time.Hour),
				},
				{
					ThreadID:      tidLow1,
					Subject:       "Go 1.26 Weekly Issue #48",
					FromName:      "Tech Weekly",
					FromEmail:     newsletterEm,
					Category:      "newsletters",
					Snippet:       "Top articles this week.",
					UnreadCount:   1,
					LastMessageAt: now.Add(-2 * time.Hour),
				},
				{
					ThreadID:      tidLow2,
					Subject:       "Receipt & security code",
					FromName:      "SaaS Billing",
					FromEmail:     billingEmail,
					Category:      "updates",
					Snippet:       "Receipt paid; your verification code " + secretOTP + " is active for 10 minutes.",
					UnreadCount:   0,
					LastMessageAt: now.Add(-3 * time.Hour),
				},
			}, nil
		},
		saveDigest: func(_ context.Context, _ uuid.UUID, rec *DigestRecord) error {
			storedDigests[rec.ID] = rec
			return nil
		},
		loadDigestHighlights: func(_ context.Context, gotUID, digestID uuid.UUID) ([]DigestHighlight, error) {
			if gotUID != uid {
				return nil, mail.ErrNotFound
			}
			d, ok := storedDigests[digestID]
			if !ok {
				return nil, mail.ErrNotFound
			}
			return d.Highlights, nil
		},
	})

	rec, err := svc.GenerateDigest(context.Background(), uid, "morning")
	if err != nil {
		t.Fatalf("GenerateDigest failed: %v", err)
	}
	if rec.ThreadCount != 3 || len(rec.Highlights) != 3 {
		t.Fatalf("expected ThreadCount=3 and 3 valid deduplicated highlights, got count=%d highlights=%+v", rec.ThreadCount, rec.Highlights)
	}
	if !strings.Contains(rec.SummaryMarkdown, counselEmail) || strings.Contains(rec.SummaryMarkdown, ".invalid") {
		t.Fatalf("expected SummaryMarkdown unmasked to %q, got:\n%s", counselEmail, rec.SummaryMarkdown)
	}
	if rec.Highlights[0].ThreadID != tidAction || !rec.Highlights[0].ActionNeeded || rec.Highlights[0].FromEmail != counselEmail {
		t.Fatalf("unexpected highlight[0] mapping: %+v", rec.Highlights[0])
	}
	if !strings.Contains(rec.Highlights[0].OneLiner, counselEmail) || strings.Contains(rec.Highlights[0].OneLiner, ".invalid") {
		t.Fatalf("expected highlight[0].OneLiner unmasked to %q, got %q", counselEmail, rec.Highlights[0].OneLiner)
	}

	// Verify GetDigestLowPriorityThreadIDs returns ONLY ActionNeeded == false threads
	lowIDs, err := svc.GetDigestLowPriorityThreadIDs(context.Background(), uid, rec.ID)
	if err != nil {
		t.Fatalf("GetDigestLowPriorityThreadIDs failed: %v", err)
	}
	if len(lowIDs) != 2 || lowIDs[0] != tidLow1 || lowIDs[1] != tidLow2 {
		t.Fatalf("expected low-priority IDs [%s, %s], got %v", tidLow1, tidLow2, lowIDs)
	}

	// Cross-tenant lookup must return mail.ErrNotFound
	if _, err := svc.GetDigestLowPriorityThreadIDs(context.Background(), uuid.New(), rec.ID); !errors.Is(err, mail.ErrNotFound) {
		t.Fatalf("expected mail.ErrNotFound for wrong user, got %v", err)
	}
}

func TestRunScheduledDigestSweepWindowsAndSetNXDedup(t *testing.T) {
	var generatedSlots []string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-sweep",
			"object":  "chat.completion",
			"created": 1700000000,
			"model":   "gpt-4.1-mini",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": `{"summary_markdown":"Brief ready.","highlights":[{"index":0,"action_needed":true,"one_liner":"Action item."}]}`,
				},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 50, "completion_tokens": 20, "total_tokens": 70},
		})
	}))
	defer mockLLM.Close()

	st := settings.NewMemoryStore(&config.Config{
		AIBaseURL:   mockLLM.URL,
		AIAPIKey:    "sk-test",
		AIChatModel: "gpt-4.1-mini",
	}, nil)
	svc := NewService(nil, st, nil, slog.Default())
	defer svc.setProactiveTestHooks(nil)

	userUnread := uuid.New()
	userQuiet := uuid.New()
	curTime := time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC) // Outside 08-09 & 18-19 UTC windows
	claimedKeys := make(map[string]time.Duration)

	svc.setProactiveTestHooks(&proactiveTestHooks{
		nowFunc: func() time.Time { return curTime },
		listDigestEnabledUsers: func(_ context.Context, _ int) ([]uuid.UUID, error) {
			return []uuid.UUID{userQuiet, userUnread}, nil
		},
		hasRecentUnreadInbox: func(_ context.Context, uid uuid.UUID, _ time.Time) (bool, error) {
			return uid == userUnread, nil
		},
		claimDigestAutoSlot: func(_ context.Context, key string, ttl time.Duration) (bool, error) {
			if _, exists := claimedKeys[key]; exists {
				return false, nil
			}
			claimedKeys[key] = ttl
			return true, nil
		},
		loadDigestCandidates: func(_ context.Context, uid uuid.UUID, _ time.Time, _ int) ([]digestThreadCandidate, error) {
			return []digestThreadCandidate{{
				ThreadID:      uuid.New(),
				Subject:       "Action item",
				FromName:      "Sender",
				FromEmail:     "sender@partner.example",
				Category:      "primary",
				Snippet:       "Need your sign-off.",
				UnreadCount:   1,
				LastMessageAt: curTime.Add(-30 * time.Minute),
			}}, nil
		},
		saveDigest: func(_ context.Context, uid uuid.UUID, rec *DigestRecord) error {
			generatedSlots = append(generatedSlots, fmt.Sprintf("%s:%s", uid, rec.PeriodLabel))
			return nil
		},
	})

	// 1. Outside window (14:00 UTC) -> no-op
	if err := svc.RunScheduledDigestSweep(context.Background()); err != nil {
		t.Fatalf("sweep outside window failed: %v", err)
	}
	if len(generatedSlots) != 0 {
		t.Fatalf("expected 0 digests outside window, got %v", generatedSlots)
	}

	// 2. Morning window (08:15 UTC) -> generates for userUnread only, skips userQuiet without burning key
	curTime = time.Date(2026, 11, 29, 8, 15, 0, 0, time.UTC)
	if err := svc.RunScheduledDigestSweep(context.Background()); err != nil {
		t.Fatalf("morning sweep failed: %v", err)
	}
	wantKey := fmt.Sprintf("digest:auto:%s:2026-11-29:morning", userUnread)
	if ttl, ok := claimedKeys[wantKey]; !ok || ttl != 36*time.Hour {
		t.Fatalf("expected SetNX key %q with 36h TTL, got keys=%v", wantKey, claimedKeys)
	}
	quietKey := fmt.Sprintf("digest:auto:%s:2026-11-29:morning", userQuiet)
	if _, ok := claimedKeys[quietKey]; ok {
		t.Fatalf("did not expect SetNX key claimed for user with 0 unread threads: %v", claimedKeys)
	}
	if len(generatedSlots) != 1 || generatedSlots[0] != userUnread.String()+":morning" {
		t.Fatalf("expected exactly 1 morning digest for userUnread, got %v", generatedSlots)
	}

	// 3. Second hourly tick in same morning window (09:15 UTC) -> deduplicated by SetNX
	curTime = time.Date(2026, 11, 29, 9, 15, 0, 0, time.UTC)
	if err := svc.RunScheduledDigestSweep(context.Background()); err != nil {
		t.Fatalf("second morning sweep failed: %v", err)
	}
	if len(generatedSlots) != 1 {
		t.Fatalf("expected duplicate morning sweep skipped by SetNX, got %v", generatedSlots)
	}

	// 4. Evening window (18:20 UTC) -> generates "evening" slot
	curTime = time.Date(2026, 11, 29, 18, 20, 0, 0, time.UTC)
	if err := svc.RunScheduledDigestSweep(context.Background()); err != nil {
		t.Fatalf("evening sweep failed: %v", err)
	}
	if len(generatedSlots) != 2 || generatedSlots[1] != userUnread.String()+":evening" {
		t.Fatalf("expected evening digest generated, got %v", generatedSlots)
	}

	// 5. Global AI kill-switch blocks GenerateDigest and sweeps
	svc.SetAIDisabledChecker(func(context.Context) bool { return true })
	if _, err := svc.GenerateDigest(context.Background(), userUnread, "manual"); !errors.Is(err, ErrAIDisabled) {
		t.Fatalf("expected ErrAIDisabled from GenerateDigest when kill-switch active, got %v", err)
	}
}

func TestDigestTokenBudgetAndThinkJSONExtraction(t *testing.T) {
	var seenMaxTokens int64
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			MaxCompletionTokens int64 `json:"max_completion_tokens"`
			MaxTokens           int64 `json:"max_tokens"`
		}
		_ = json.Unmarshal(body, &req)
		if req.MaxCompletionTokens > 0 {
			seenMaxTokens = req.MaxCompletionTokens
		} else {
			seenMaxTokens = req.MaxTokens
		}
		w.Header().Set("Content-Type", "application/json")
		respPayload, _ := json.Marshal(map[string]any{
			"id":     "chatcmpl-think",
			"object": "chat.completion",
			"choices": []map[string]any{{
				"index":         0,
				"finish_reason": "stop",
				"message": map[string]any{
					"role":    "assistant",
					"content": "<think>Drafting {\"temp\":1} first</think>\n```json\n{\"summary_markdown\":\"- **待办**：续期确认\",\"highlights\":[{\"index\":0,\"action_needed\":true,\"one_liner\":\"7 天内确认续期\"}]}\n```",
				},
			}},
			"usage": map[string]any{
				"prompt_tokens":     120,
				"completion_tokens": 80,
				"total_tokens":      200,
			},
		})
		_, _ = w.Write(respPayload)
	}))
	defer mockLLM.Close()

	st := settings.NewMemoryStore(&config.Config{
		AIBaseURL:   mockLLM.URL,
		AIAPIKey:    "sk-test",
		AIChatModel: "deepseek-flash",
	}, nil)
	svc := NewService(nil, st, nil, slog.Default())
	defer svc.setProactiveTestHooks(nil)

	uid := uuid.New()
	tid := uuid.New()
	svc.setProactiveTestHooks(&proactiveTestHooks{
		loadDigestCandidates: func(_ context.Context, _ uuid.UUID, _ time.Time, _ int) ([]digestThreadCandidate, error) {
			return []digestThreadCandidate{{
				ThreadID:      tid,
				Subject:       "续期提醒",
				FromName:      "Ops",
				FromEmail:     "ops@vendor.example",
				Category:      "primary",
				Snippet:       "试用将于 7 天后到期",
				UnreadCount:   1,
				LastMessageAt: time.Now().UTC(),
			}}, nil
		},
		saveDigest: func(_ context.Context, _ uuid.UUID, _ *DigestRecord) error {
			return nil
		},
	})

	rec, err := svc.GenerateDigest(i18n.WithLocale(context.Background(), "zh-CN"), uid, "manual")
	if err != nil {
		t.Fatalf("GenerateDigest with <think> JSON failed: %v", err)
	}
	if seenMaxTokens != 4096 {
		t.Fatalf("expected digest max tokens = 4096, got %d", seenMaxTokens)
	}
	if len(rec.Highlights) != 1 || !rec.Highlights[0].ActionNeeded || rec.Highlights[0].OneLiner != "7 天内确认续期" {
		t.Fatalf("unexpected parsed digest highlights: %+v", rec.Highlights)
	}
}
