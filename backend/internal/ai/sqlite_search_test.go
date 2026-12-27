package ai

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/i18n"
	"bryfo/internal/privacy"
	"bryfo/internal/settings"

	"github.com/google/uuid"
)

func openTestSQLiteAI(t *testing.T) (dbx.DB, *Service, uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	dsn := "sqlite://" + filepath.Join(t.TempDir(), "ai_test.db")
	d, err := dbx.Open(ctx, dsn, dbx.OpenOptions{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := db.MigrateDB(ctx, d, nil); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}

	st := settings.NewStoreWithDB(d, nil, &config.Config{})
	svc := NewServiceWithDB(d, st, nil, nil)

	userID := uuid.New()
	accID := uuid.New()
	folderID := uuid.New()
	now := dbx.NowUTC()

	if _, err := d.Exec(ctx, `
		INSERT INTO users (id, email, password_hash, display_name, role, is_active, created_at)
		VALUES ($1, 'owner@example.com', 'hash', 'Owner', 'admin', 1, $2)
	`, userID, now); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO mail_accounts (
			id, user_id, provider_preset, email, display_name,
			imap_host, imap_port, smtp_host, smtp_port, auth_type,
			username, secret_key_version, secret_enc, created_at, updated_at
		) VALUES (
			$1, $2, 'custom', 'owner@example.com', 'Owner',
			'imap.example.com', 993, 'smtp.example.com', 465, 'password',
			'owner@example.com', 1, $3, $4, $4
		)
	`, accID, userID, []byte("enc"), now); err != nil {
		t.Fatalf("seed mail_account: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role)
		VALUES ($1, $2, $3, 'INBOX', 'Inbox', 'inbox')
	`, folderID, userID, accID); err != nil {
		t.Fatalf("seed folder: %v", err)
	}
	return d, svc, userID, accID, folderID
}

func seedTestMessage(t *testing.T, d dbx.DB, userID, accID, folderID uuid.UUID, subject, fromName, fromEmail, body string, sentAt time.Time) (uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	threadID := uuid.New()
	msgID := uuid.New()
	searchText := strings.ToLower(subject + " " + fromName + " " + fromEmail + " " + body)
	if _, err := d.Exec(ctx, `
		INSERT INTO threads (
			id, user_id, account_id, thread_key, subject, snippet, primary_sender, primary_role,
			last_message_at, message_count, unread_count, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 'inbox', $8, 1, 1, $8, $8)
	`, threadID, userID, accID, "msg:"+msgID.String(), subject, body, fromEmail, sentAt); err != nil {
		t.Fatalf("seed thread: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO messages (
			id, user_id, account_id, thread_id, folder_id,
			from_name, from_email, subject, snippet, body_text, search_text,
			auth_results, sent_at, received_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $13)
	`, msgID, userID, accID, threadID, folderID, fromName, fromEmail, subject, body, body, searchText, json.RawMessage(`{"spf":"pass","dkim":"pass","dmarc":"pass"}`), sentAt); err != nil {
		t.Fatalf("seed message: %v", err)
	}
	return threadID, msgID
}

func TestFloat16EncodingAndCosineSimilarity(t *testing.T) {
	vec := []float32{0.5, -0.25, 0.0, 0.00001, 1.25, -3.5, 0.123456}
	blob := EncodeFloat16Vector(vec)
	if len(blob) != len(vec)*2 {
		t.Fatalf("expected %d bytes, got %d", len(vec)*2, len(blob))
	}
	decoded := DecodeFloat16Vector(blob)
	for i, want := range vec {
		if math.Abs(float64(decoded[i]-want)) > 0.01 {
			t.Fatalf("idx %d: want ~%f, got %f", i, want, decoded[i])
		}
	}

	q := []float32{1, 0, 0, 0}
	qNorm := vectorL2Norm(q)
	sameBlob := EncodeFloat16Vector([]float32{0.9, 0.1, 0, 0})
	orthoBlob := EncodeFloat16Vector([]float32{0, 1, 0, 0})

	simSame, ok := CosineSimilarityFloat16Blob(q, qNorm, sameBlob)
	if !ok || simSame < 0.98 {
		t.Fatalf("expected high cosine similarity, got %v (ok=%v)", simSame, ok)
	}
	simOrtho, ok := CosineSimilarityFloat16Blob(q, qNorm, orthoBlob)
	if !ok || math.Abs(simOrtho) > 0.01 {
		t.Fatalf("expected ~0 cosine similarity, got %v (ok=%v)", simOrtho, ok)
	}
}

func TestSQLiteAIServiceEndToEnd(t *testing.T) {
	ctx := context.Background()
	d, svc, userID, accID, folderID := openTestSQLiteAI(t)
	now := dbx.NowUTC()

	// Seed 3 messages: 3+ char CJK, 2-char CJK, and English semantic target.
	thCloud, msgCloud := seedTestMessage(t, d, userID, accID, folderID,
		"云服务器续费提醒", "CloudOps", "billing@cloud.example",
		"您的华东区云服务器将于月底到期，请及时处理续费与发票开具。", now.Add(-2*time.Hour))
	thReport, msgReport := seedTestMessage(t, d, userID, accID, folderID,
		"Quarterly Revenue Report", "Finance", "cfo@corp.example",
		"Attached is the quarterly-report spreadsheet for board review.", now.Add(-1*time.Hour))
	thTravel, msgTravel := seedTestMessage(t, d, userID, accID, folderID,
		"Flight Itinerary Tokyo", "Airlines", "desk@air.example",
		"Boarding pass and hotel voucher for your upcoming Tokyo trip.", now.Add(-30*time.Minute))

	// 1. Conversations CRUD
	conv, err := svc.CreateConversation(ctx, userID, "My SQLite Chat", &thCloud)
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	convs, err := svc.ListConversations(ctx, userID)
	if err != nil || len(convs) != 1 || convs[0].ID != conv.ID {
		t.Fatalf("ListConversations: got %v, err=%v", convs, err)
	}
	gotConv, msgs, err := svc.GetConversation(ctx, userID, conv.ID)
	if err != nil || gotConv.Title != "My SQLite Chat" || len(msgs) != 0 {
		t.Fatalf("GetConversation: conv=%v msgs=%d err=%v", gotConv, len(msgs), err)
	}
	if err := svc.DeleteConversation(ctx, userID, conv.ID); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}

	// 2. Privacy overlay & writing style & locale/timezone sync
	ov, err := svc.SaveUserPrivacyOverlay(ctx, userID, privacy.UserPrivacyOverlay{
		Enabled:   true,
		Mode:      "obfuscate",
		Allowlist: []string{"public@example.com"},
		CustomRules: []privacy.Rule{{
			Name:    "project_code",
			Pattern: `PRJ-\d{4}`,
			Enabled: true,
		}},
	})
	if err != nil || !ov.Enabled || len(ov.CustomRules) != 1 {
		t.Fatalf("SaveUserPrivacyOverlay: %v, err=%v", ov, err)
	}

	if err := svc.saveLearnedWritingStyle(ctx, userID, "Concise and friendly tone."); err != nil {
		t.Fatalf("saveLearnedWritingStyle: %v", err)
	}
	if gotStyle := svc.loadActiveWritingStyle(ctx, userID); gotStyle != "Concise and friendly tone." {
		t.Fatalf("loadActiveWritingStyle: got %q", gotStyle)
	}

	locCtx := i18n.WithTimezone(i18n.WithLocale(ctx, i18n.LocaleZH), "Asia/Shanghai")
	svc.syncUserLocaleAndTimezone(locCtx, userID)
	_, _, tzName := svc.ResolveUserLocation(ctx, userID)
	if tzName != "Asia/Shanghai" {
		t.Fatalf("expected persisted timezone Asia/Shanghai, got %q", tzName)
	}
	bgCtx := svc.enrichBackgroundUserLocale(ctx, userID)
	if i18n.FromContext(bgCtx) != i18n.LocaleZH {
		t.Fatalf("expected persisted locale zh, got %q", i18n.FromContext(bgCtx))
	}

	// 3. OTP target loader & classification stats
	otpTarget, ok := svc.loadLatestThreadOTPTarget(ctx, userID, thCloud)
	if !ok || otpTarget.ID != msgCloud || otpTarget.Auth.SPF != "pass" {
		t.Fatalf("loadLatestThreadOTPTarget: ok=%v target=%+v", ok, otpTarget)
	}
	if err := svc.saveThreadOTPResolution(ctx, userID, thCloud, msgCloud, "654321"); err != nil {
		t.Fatalf("saveThreadOTPResolution: %v", err)
	}
	stats, err := svc.GetClassificationStats(ctx, userID)
	if err != nil || stats.InboxTotal != 3 || stats.InboxClassified != 0 {
		t.Fatalf("GetClassificationStats: %+v err=%v", stats, err)
	}

	// 4. Digest candidates (ROW_NUMBER CTE replacement for LATERAL) & FilterInboxThreadIDs
	cands, err := svc.queryDigestCandidates(ctx, userID, now.Add(-6*time.Hour), 10)
	if err != nil || len(cands) != 3 {
		t.Fatalf("queryDigestCandidates: len=%d err=%v", len(cands), err)
	}
	filtered, err := svc.FilterInboxThreadIDs(ctx, userID, []uuid.UUID{thCloud, thTravel, uuid.New()})
	if err != nil || len(filtered) != 2 {
		t.Fatalf("FilterInboxThreadIDs: got %v err=%v", filtered, err)
	}
	digestRec := &DigestRecord{
		PeriodLabel:     "manual",
		WindowStart:     now.Add(-6 * time.Hour),
		WindowEnd:       now,
		ThreadCount:     2,
		SummaryMarkdown: "Summary",
		Highlights: []DigestHighlight{
			{ThreadID: thCloud, ActionNeeded: true, OneLiner: "Renew cloud"},
			{ThreadID: thTravel, ActionNeeded: false, OneLiner: "Trip FYI"},
		},
	}
	if err := svc.persistDigestRecord(ctx, userID, digestRec); err != nil {
		t.Fatalf("persistDigestRecord: %v", err)
	}
	lowIDs, err := svc.GetDigestLowPriorityThreadIDs(ctx, userID, digestRec.ID)
	if err != nil || len(lowIDs) != 1 || lowIDs[0] != thTravel {
		t.Fatalf("GetDigestLowPriorityThreadIDs: got %v err=%v", lowIDs, err)
	}

	// 5. Usage stats & privacy stats on SQLite
	if _, err := d.Exec(ctx, `
		INSERT INTO ai_usage_logs (user_id, feature, model, prompt_tokens, completion_tokens, total_tokens, privacy_hits, status, error_code, latency_ms, route_mode, created_at)
		VALUES ($1, 'chat', 'gpt-4o-mini', 100, 50, 150, 2, 'ok', '', 120, 'site', $2),
		       ($1, 'chat', 'gpt-4o-mini', 20, 0, 20, 0, 'error', 'RATE_LIMITED', 80, 'site', $2)
	`, userID, now); err != nil {
		t.Fatalf("seed usage logs: %v", err)
	}
	if _, err := d.Exec(ctx, `
		INSERT INTO privacy_filter_stats (stat_date, kind, feature, hit_count, request_count, updated_at)
		VALUES ($1, 'EMAIL', 'chat', 5, 2, $2)
	`, now.Format("2006-01-02"), now); err != nil {
		t.Fatalf("seed privacy_filter_stats: %v", err)
	}
	uStats, err := svc.GetAIUsageStats(ctx, 7)
	if err != nil || uStats.Totals.Calls != 2 || uStats.Totals.ErrorCalls != 1 || uStats.ByErrorCode["RATE_LIMITED"] != 1 {
		t.Fatalf("GetAIUsageStats: %+v err=%v", uStats, err)
	}
	pStats, err := svc.GetPrivacyStats(ctx, 7)
	if err != nil || pStats.TotalHits != 5 || pStats.ByKind["EMAIL"] != 5 {
		t.Fatalf("GetPrivacyStats: %+v err=%v", pStats, err)
	}

	// 6. SQLite FTS5 trigram keyword search (3+ char CJK + Latin), 2-char CJK fallback, and loose OR fallback
	hitsFTS, err := svc.HybridSearch(ctx, userID, "云服务器", []uuid.UUID{accID}, 10)
	if err != nil || len(hitsFTS) != 1 || hitsFTS[0].ThreadID != thCloud {
		t.Fatalf("FTS5 CJK search: got %+v err=%v", hitsFTS, err)
	}
	hitsShortCJK, err := svc.HybridSearch(ctx, userID, "发票", nil, 10)
	if err != nil || len(hitsShortCJK) != 1 || hitsShortCJK[0].ThreadID != thCloud {
		t.Fatalf("2-char CJK LIKE fallback search: got %+v err=%v", hitsShortCJK, err)
	}
	hitsLatin, err := svc.HybridSearch(ctx, userID, "quarterly-report", nil, 10)
	if err != nil || len(hitsLatin) != 1 || hitsLatin[0].ThreadID != thReport {
		t.Fatalf("FTS5 Latin search: got %+v err=%v", hitsLatin, err)
	}
	hitsLoose, err := svc.HybridSearch(ctx, userID, "不存在关键词、发票", nil, 10)
	if err != nil || len(hitsLoose) != 1 || hitsLoose[0].ThreadID != thCloud {
		t.Fatalf("Loose OR search: got %+v err=%v", hitsLoose, err)
	}

	// 7. Float16 BLOB vector storage + cosine search + RRF HybridSearch with mock embedding server
	mockEmb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{{
				"object":    "embedding",
				"index":     0,
				"embedding": []float64{0.0, 0.0, 1.0, 0.0}, // points directly at thTravel!
			}},
			"model": "test-embed",
			"usage": map[string]any{"prompt_tokens": 5, "total_tokens": 5},
		})
	}))
	defer mockEmb.Close()

	if err := svc.settings.Set(ctx, "ai_embedding_base_url", mockEmb.URL, false); err != nil {
		t.Fatalf("set embedding base url: %v", err)
	}
	if err := svc.settings.Set(ctx, "ai_embedding_api_key", "sk-test-embed", false); err != nil {
		t.Fatalf("set embedding api key: %v", err)
	}
	var modelID int
	if err := d.QueryRow(ctx, `
		INSERT INTO embedding_models (base_url, model_name, dimensions, index_name, status, created_at, updated_at)
		VALUES ($1, 'test-embed', 4, 'idx_msg_emb_hnsw_m1', 'active', $2, $2)
		RETURNING id
	`, mockEmb.URL, now).Scan(&modelID); err != nil {
		t.Fatalf("insert active embedding model: %v", err)
	}

	if err := svc.search.UpsertEmbedding(ctx, userID, accID, msgCloud, modelID, 0, "cloud server", []float32{1, 0, 0, 0}); err != nil {
		t.Fatalf("upsert msgCloud vec: %v", err)
	}
	if err := svc.search.UpsertEmbedding(ctx, userID, accID, msgReport, modelID, 0, "revenue report", []float32{0, 1, 0, 0}); err != nil {
		t.Fatalf("upsert msgReport vec: %v", err)
	}
	if err := svc.search.UpsertEmbedding(ctx, userID, accID, msgTravel, modelID, 0, "japan vacation flight", []float32{0, 0, 1, 0}); err != nil {
		t.Fatalf("upsert msgTravel vec: %v", err)
	}

	// Query has no keyword overlap with thTravel ("aviation itinerary japan"), so semantic vector hit MUST surface thTravel #1!
	hitsHybrid, err := svc.HybridSearch(ctx, userID, "japan vacation", []uuid.UUID{accID}, 5)
	if err != nil {
		t.Fatalf("HybridSearch semantic: %v", err)
	}
	if len(hitsHybrid) == 0 || hitsHybrid[0].ThreadID != thTravel || hitsHybrid[0].MatchSource != "semantic" {
		t.Fatalf("expected thTravel as top semantic hit, got %+v", hitsHybrid)
	}
}
