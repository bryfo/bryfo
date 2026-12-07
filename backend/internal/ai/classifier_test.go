package ai

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/privacy"
	"bryfo/internal/settings"
	"bryfo/internal/sse"

	"github.com/google/uuid"
)

func TestParseCategory(t *testing.T) {
	cases := []struct {
		in      string
		wantCat string
		wantOK  bool
	}{
		{"primary", "primary", true},
		{"  Updates. \n", "updates", true},
		{"`newsletters`", "newsletters", true},
		{"Category: **promotions**", "promotions", true},
		{"social!", "social", true},
		{"unknown-bucket", "primary", false},
		{"", "primary", false},
	}

	for _, tc := range cases {
		got, ok := parseCategory(tc.in)
		if got != tc.wantCat || ok != tc.wantOK {
			t.Errorf("parseCategory(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.wantCat, tc.wantOK)
		}
	}
}

func TestParseClassifyAndOTP(t *testing.T) {
	cases := []struct {
		in         string
		maxSlot    int
		wantCat    string
		wantCatOK  bool
		wantSlot   int
		wantParsed bool
	}{
		{`{"cat":"updates","otp":1}`, 2, "updates", true, 1, true},
		{"```json\n{\"cat\":\"primary\",\"otp\":0}\n```", 2, "primary", true, 0, true},
		{`{"category":"promotions","otp":2}`, 2, "promotions", true, 2, true},
		{`{"cat":"updates","otp":9}`, 2, "updates", true, 0, false},
		{"updates", 2, "updates", true, 0, false},
	}
	for _, tc := range cases {
		cat, catOK, slot, parsed := parseClassifyAndOTP(tc.in, tc.maxSlot)
		if cat != tc.wantCat || catOK != tc.wantCatOK || slot != tc.wantSlot || parsed != tc.wantParsed {
			t.Fatalf("parseClassifyAndOTP(%q, %d) = (%q, %v, %d, %v), want (%q, %v, %d, %v)",
				tc.in, tc.maxSlot, cat, catOK, slot, parsed, tc.wantCat, tc.wantCatOK, tc.wantSlot, tc.wantParsed)
		}
	}
}

func TestClassifyThreadSlotMaskedArbitrationZeroLeak(t *testing.T) {
	var mu sync.Mutex
	var lastPrompt string
	var nextReply string

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		lastPrompt = string(body)
		reply := nextReply
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-test",
			"object":  "chat.completion",
			"created": 1700000000,
			"model":   "gpt-4.1-mini",
			"choices": []map[string]any{{
				"index":         0,
				"finish_reason": "stop",
				"message": map[string]any{
					"role":    "assistant",
					"content": reply,
				},
			}},
			"usage": map[string]any{
				"prompt_tokens":     80,
				"completion_tokens": 8,
				"total_tokens":      88,
			},
		})
	}))
	defer mockLLM.Close()

	st := settings.NewMemoryStore(&config.Config{
		AIBaseURL:   mockLLM.URL,
		AIAPIKey:    "sk-test",
		AIChatModel: "gpt-4.1-mini",
	}, nil)
	pcfg := privacy.DefaultConfig()
	pcfg.Enabled = true
	pcfg.Mode = privacy.ModeObfuscate
	pcfg.Scopes = privacy.Scopes{Chat: true, Classify: true, EmbeddingMode: privacy.EmbeddingModeHighRiskOnly}
	_, _ = st.SavePrivacyConfig(context.Background(), pcfg)

	hub := sse.NewHub(nil, slog.Default())
	userID := uuid.New()
	subCh, unsub := hub.Subscribe(userID)
	defer unsub()

	svc := NewService(nil, st, hub, slog.Default())

	saved := make(map[uuid.UUID]string)
	targets := make(map[uuid.UUID]*pendingOTPTarget)
	svc.otpTargetLoader = func(_ context.Context, _, threadID uuid.UUID) (*pendingOTPTarget, bool) {
		t, ok := targets[threadID]
		return t, ok
	}
	svc.otpTargetSaver = func(_ context.Context, _, msgID uuid.UUID, code string) error {
		saved[msgID] = code
		return nil
	}

	// 1. Rescue unseen novel OTP template + verify zero plaintext leak + verify rescued live mail.otp SSE
	threadRescue := uuid.New()
	msgRescue := uuid.New()
	emptyStored := ""
	targets[threadRescue] = &pendingOTPTarget{
		ID:         msgRescue,
		Subject:    "Workspace Access",
		BodyText:   "Here is the secret magic key you requested:\n\n829-104\n\nContact owner@example.com if needed.",
		StoredCode: &emptyStored,
		SentAt:     time.Now().Add(-30 * time.Second),
		IsRead:     false,
	}
	mu.Lock()
	nextReply = `{"cat":"updates","otp":1}`
	mu.Unlock()

	cat, err := svc.ClassifyThread(context.Background(), userID, threadRescue, "Workspace Access", "auth@service.example", "Here is the secret magic key you requested: 829-104")
	if err != nil || cat != "updates" {
		t.Fatalf("ClassifyThread rescue: cat=%q err=%v", cat, err)
	}
	mu.Lock()
	promptRescue := lastPrompt
	mu.Unlock()
	if strings.Contains(promptRescue, "829-104") || strings.Contains(promptRescue, "829104") || strings.Contains(promptRescue, "owner@example.com") {
		t.Fatalf("raw OTP or email leaked to upstream LLM: %s", promptRescue)
	}
	if !strings.Contains(promptRescue, "[[CAND_1]]") {
		t.Fatalf("expected [[CAND_1]] slot in upstream prompt: %s", promptRescue)
	}
	if saved[msgRescue] != "829104" {
		t.Fatalf("saved rescued OTP = %q, want 829104", saved[msgRescue])
	}
	sawLiveOTP := false
	deadline := time.After(500 * time.Millisecond)
	for !sawLiveOTP {
		select {
		case frame := <-subCh:
			if strings.Contains(frame, `"type":"mail.otp"`) && strings.Contains(frame, "829104") {
				sawLiveOTP = true
			}
		case <-deadline:
			t.Fatal("expected rescued live mail.otp SSE event")
		}
	}

	// 2. Reject semantic lookalike decoy (itinerary confirmation code)
	threadDecoy := uuid.New()
	msgDecoy := uuid.New()
	initialFalsePos := "X3A92B"
	targets[threadDecoy] = &pendingOTPTarget{
		ID:         msgDecoy,
		Subject:    "Trip Summary",
		BodyText:   "Your confirmation code is X3A92B for Seat 14A.",
		StoredCode: &initialFalsePos,
		SentAt:     time.Now().Add(-1 * time.Minute),
		IsRead:     false,
	}
	mu.Lock()
	nextReply = `{"cat":"updates","otp":0}`
	mu.Unlock()

	cat2, err := svc.ClassifyThread(context.Background(), userID, threadDecoy, "Trip Summary", "air@carrier.example", "Your confirmation code is X3A92B for Seat 14A.")
	if err != nil || cat2 != "updates" {
		t.Fatalf("ClassifyThread decoy: cat=%q err=%v", cat2, err)
	}
	mu.Lock()
	promptDecoy := lastPrompt
	mu.Unlock()
	if strings.Contains(promptDecoy, "X3A92B") {
		t.Fatalf("raw decoy candidate leaked to upstream LLM: %s", promptDecoy)
	}
	if got, exists := saved[msgDecoy]; !exists || got != "" {
		t.Fatalf("saved decoy OTP = %q (exists=%v), want empty string revocation", got, exists)
	}
}
