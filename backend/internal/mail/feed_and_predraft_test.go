package mail

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bryfo/internal/db"
	"bryfo/internal/storage"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMigration0019EmbeddedAndIdempotentDDL(t *testing.T) {
	names, err := db.ListMigrationNames()
	if err != nil {
		t.Fatalf("db.ListMigrationNames: %v", err)
	}
	if !slices.IsSorted(names) {
		t.Fatalf("migrations not sorted: %v", names)
	}
	if !slices.Contains(names, "0019_proactive_ai_digests_and_feed.sql") {
		t.Fatalf("expected 0019_proactive_ai_digests_and_feed.sql in %v", names)
	}

	raw, err := os.ReadFile(filepath.Join("..", "db", "migrations", "0019_proactive_ai_digests_and_feed.sql"))
	if err != nil {
		t.Fatalf("read 0019 migration: %v", err)
	}
	sqlText := strings.Join(strings.Fields(string(raw)), " ")
	requiredTokens := []string{
		"ALTER TABLE messages ADD COLUMN IF NOT EXISTS is_ai_predraft BOOLEAN NOT NULL DEFAULT FALSE",
		"ALTER TABLE user_ai_configs ADD COLUMN IF NOT EXISTS auto_predraft_enabled BOOLEAN NOT NULL DEFAULT FALSE",
		"ADD COLUMN IF NOT EXISTS digest_enabled BOOLEAN NOT NULL DEFAULT FALSE",
		"CREATE TABLE IF NOT EXISTS ai_digests",
		"period_label TEXT NOT NULL DEFAULT 'manual'",
		"window_start TIMESTAMPTZ NOT NULL",
		"window_end TIMESTAMPTZ NOT NULL",
		"thread_count INT NOT NULL DEFAULT 0",
		"summary_markdown TEXT NOT NULL DEFAULT ''",
		"highlights_json JSONB NOT NULL DEFAULT '[]'::jsonb",
		"CREATE INDEX IF NOT EXISTS idx_ai_digests_user_created ON ai_digests (user_id, created_at DESC)",
		"CREATE INDEX IF NOT EXISTS idx_threads_feed ON threads (user_id, last_message_at DESC) WHERE primary_role NOT IN ('trash', 'spam')",
	}
	for _, tok := range requiredTokens {
		if !strings.Contains(sqlText, tok) {
			t.Errorf("0019 migration missing required token %q", tok)
		}
	}
}

func TestNormalizeFeedFilterAndBounds(t *testing.T) {
	f, accPtr, err := NormalizeFeedFilter(FeedFilter{})
	if err != nil || accPtr != nil || f.Scope != "all" || f.Limit != 20 || f.Offset != 0 {
		t.Fatalf("default NormalizeFeedFilter = (%+v, %v, %v)", f, accPtr, err)
	}

	fMax, _, err := NormalizeFeedFilter(FeedFilter{Scope: " ALL ", Limit: 250, Offset: -15, UnreadOnly: true})
	if err != nil || fMax.Scope != "all" || fMax.Limit != 50 || fMax.Offset != 0 || !fMax.UnreadOnly {
		t.Fatalf("clamped NormalizeFeedFilter = (%+v, %v)", fMax, err)
	}

	validAcc := uuid.New()
	fAcc, accPtr, err := NormalizeFeedFilter(FeedFilter{Scope: " " + validAcc.String() + " ", Limit: 12, Offset: 24})
	if err != nil || accPtr == nil || *accPtr != validAcc || fAcc.Limit != 12 || fAcc.Offset != 24 {
		t.Fatalf("UUID scope NormalizeFeedFilter = (%+v, %v, %v)", fAcc, accPtr, err)
	}

	for _, badScope := range []string{"not-a-uuid", uuid.Nil.String()} {
		if _, _, err := NormalizeFeedFilter(FeedFilter{Scope: badScope}); !errors.Is(err, ErrInvalidFeedScope) {
			t.Errorf("NormalizeFeedFilter(%q) expected ErrInvalidFeedScope, got %v", badScope, err)
		}
	}
}

func TestM6WireContractSerializationFeedItemAndDraft(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	item := FeedItem{
		ThreadID:            uuid.New(),
		MessageID:           uuid.New(),
		AccountID:           uuid.New(),
		AccountEmail:        "reader@example.com",
		AccountName:         "Reader",
		AccountColor:        "#6366f1",
		Subject:             "Weekly Engineering Digest",
		FromName:            "Tech Weekly",
		FromEmail:           "digest@newsletter.example",
		SentAt:              now,
		IsRead:              false,
		IsStarred:           true,
		Snippet:             "Top 5 distributed systems papers",
		BodyHTML:            "<p>Top 5 distributed systems papers</p>",
		BodyText:            "Top 5 distributed systems papers",
		ListUnsubscribeURL:  "https://newsletter.example/unsub",
		ListUnsubscribePost: true,
		Attachments:         []AttachmentMeta{},
	}
	rawItem, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("marshal FeedItem: %v", err)
	}
	for _, key := range []string{
		`"thread_id"`, `"message_id"`, `"account_id"`, `"account_email":"reader@example.com"`,
		`"account_name":"Reader"`, `"account_color":"#6366f1"`, `"subject":"Weekly Engineering Digest"`,
		`"from_name":"Tech Weekly"`, `"from_email":"digest@newsletter.example"`, `"sent_at"`,
		`"is_read":false`, `"is_starred":true`, `"snippet"`, `"body_html"`, `"body_text"`,
		`"list_unsubscribe_url":"https://newsletter.example/unsub"`, `"list_unsubscribe_post":true`,
		`"attachments":[]`,
	} {
		if !strings.Contains(string(rawItem), key) {
			t.Errorf("FeedItem JSON missing %s in %s", key, rawItem)
		}
	}

	draft := Draft{
		ID:            uuid.New(),
		AccountID:     uuid.New(),
		ThreadID:      uuid.New(),
		To:            []Address{{Email: "colleague@example.com"}},
		Cc:            []Address{},
		Bcc:           []Address{},
		Subject:       "Re: Schedule sync",
		BodyHTML:      "<p>Thursday works well for me.</p>",
		BodyText:      "Thursday works well for me.",
		AttachmentIDs: []uuid.UUID{},
		Attachments:   []AttachmentMeta{},
		SendStatus:    "draft",
		IsAIPreDraft:  true,
		UpdatedAt:     now,
	}
	rawDraft, err := json.Marshal(draft)
	if err != nil {
		t.Fatalf("marshal Draft: %v", err)
	}
	if !strings.Contains(string(rawDraft), `"is_ai_predraft":true`) {
		t.Fatalf("Draft JSON missing is_ai_predraft=true: %s", rawDraft)
	}

	// Nil-DB service guards
	svc := NewService(nil, nil, nil, nil, nil, nil)
	items, err := svc.ListFeed(context.Background(), uuid.New(), FeedFilter{})
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("nil-db ListFeed = (%v, %v), want empty non-nil slice", items, err)
	}
	if _, err := svc.ListFeed(context.Background(), uuid.New(), FeedFilter{Scope: "bad"}); !errors.Is(err, ErrInvalidFeedScope) {
		t.Fatalf("expected ErrInvalidFeedScope on bad scope, got %v", err)
	}

	svc.SetEmergencyReadOnlyChecker(func(context.Context) bool { return true })
	if _, err := svc.SaveAIPreDraft(context.Background(), uuid.New(), uuid.New(), uuid.New(), []string{"a@example.com"}, "Re: Hi", "", "Hi", "", nil); !errors.Is(err, ErrEmergencyReadOnly) {
		t.Fatalf("expected ErrEmergencyReadOnly from SaveAIPreDraft, got %v", err)
	}
}

func TestRenderPlainTextAsHTMLParagraphsEscapesUntrustedContent(t *testing.T) {
	got := renderPlainTextAsHTMLParagraphs("Hi <script>alert(1)</script>,\r\nLine 2\r\n\r\nBest,\nAlex")
	if strings.Contains(got, "<script>") {
		t.Fatalf("unescaped script tag in %q", got)
	}
	want := "<p>Hi &lt;script&gt;alert(1)&lt;/script&gt;,<br>Line 2</p><p>Best,<br>Alex</p>"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestM6PostgresIntegrationFeedAndAIPreDraft(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("BRYFO_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("BRYFO_TEST_DATABASE_URL not set; skipping PostgreSQL M6 integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	schemaName := "test_m6_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
	}()

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schemaName + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("open scoped pool: %v", err)
	}
	defer pool.Close()

	// Run Migrate twice to verify 0019 is 100% idempotent too.
	if err := db.Migrate(ctx, pool, nil); err != nil {
		t.Fatalf("db.Migrate #1 (including 0019): %v", err)
	}
	if err := db.Migrate(ctx, pool, nil); err != nil {
		t.Fatalf("db.Migrate #2 (idempotency): %v", err)
	}

	blobStore, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	svc := NewService(pool, nil, nil, blobStore, nil, nil)

	var userID, acc1ID, acc2ID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (email, display_name, role, is_active)
		VALUES ('reader@example.com', 'Reader', 'member', TRUE)
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO mail_accounts (user_id, email, display_name, color_hex, provider_preset, auth_type, imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security, username, secret_key_version, secret_enc)
		VALUES ($1, 'work@example.com', 'Work', '#3b82f6', 'custom', 'password', 'imap.example.com', 993, 'tls', 'smtp.example.com', 465, 'tls', 'work@example.com', 1, '\x00')
		RETURNING id
	`, userID).Scan(&acc1ID); err != nil {
		t.Fatalf("insert acc1: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO mail_accounts (user_id, email, display_name, color_hex, provider_preset, auth_type, imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security, username, secret_key_version, secret_enc)
		VALUES ($1, 'news@example.com', 'Personal', '#10b981', 'custom', 'password', 'imap.example.com', 993, 'tls', 'smtp.example.com', 465, 'tls', 'news@example.com', 1, '\x00')
		RETURNING id
	`, userID).Scan(&acc2ID); err != nil {
		t.Fatalf("insert acc2: %v", err)
	}

	inbox1ID, _ := svc.ensureLocalFolder(ctx, userID, acc1ID, "inbox", "INBOX", "Inbox")
	archive2ID, _ := svc.ensureLocalFolder(ctx, userID, acc2ID, "archive", "Archive", "Archive")
	trash1ID, _ := svc.ensureLocalFolder(ctx, userID, acc1ID, "trash", "Trash", "Trash")

	baseTime := time.Now().UTC().Truncate(time.Second)

	// Thread A (acc1, inbox, unread, ai_category='newsletters', CID inline image + PDF attachment)
	var nlThread1ID, nlMsg1ID, inlineAttID, pdfAttID uuid.UUID
	_ = pool.QueryRow(ctx, `
		INSERT INTO threads (user_id, account_id, thread_key, subject, snippet, primary_sender, primary_role, ai_category, screener_status, unread_count, is_starred, message_count, last_message_at)
		VALUES ($1, $2, 'nl-1', 'Systems Weekly #42', 'Consensus deep dive', 'editor@systems.example', 'inbox', 'newsletters', 'approved', 1, TRUE, 1, $3)
		RETURNING id
	`, userID, acc1ID, baseTime).Scan(&nlThread1ID)
	_ = pool.QueryRow(ctx, `
		INSERT INTO messages (user_id, account_id, thread_id, folder_id, rfc_message_id, from_name, from_email, subject, snippet, body_text, body_html_clean, search_text, is_read, is_starred, is_draft, sent_at)
		VALUES ($1, $2, $3, $4, 'nl-msg-1@systems.example', 'Systems Weekly', 'editor@systems.example', 'Systems Weekly #42', 'Consensus deep dive', 'Plain issue text', '<p><img src="cid:banner-cid@systems.example"></p>', 'systems weekly', FALSE, TRUE, FALSE, $5)
		RETURNING id
	`, userID, acc1ID, nlThread1ID, inbox1ID, baseTime).Scan(&nlMsg1ID)
	_ = pool.QueryRow(ctx, `
		INSERT INTO attachments (user_id, message_id, filename, content_type, size_bytes, content_id, is_inline, blob_key)
		VALUES ($1, $2, 'banner.png', 'image/png', 512, 'banner-cid@systems.example', TRUE, 'k-inline')
		RETURNING id
	`, userID, nlMsg1ID).Scan(&inlineAttID)
	_ = pool.QueryRow(ctx, `
		INSERT INTO attachments (user_id, message_id, filename, content_type, size_bytes, content_id, is_inline, blob_key)
		VALUES ($1, $2, 'slides.pdf', 'application/pdf', 4096, '', FALSE, 'k-pdf')
		RETURNING id
	`, userID, nlMsg1ID).Scan(&pdfAttID)

	// Thread B (acc2, archive, read, ai_category='updates' BUT has list_unsubscribe_url -> included in Feed!)
	var nlThread2ID uuid.UUID
	_ = pool.QueryRow(ctx, `
		INSERT INTO threads (user_id, account_id, thread_key, subject, snippet, primary_sender, primary_role, ai_category, screener_status, unread_count, is_starred, message_count, last_message_at)
		VALUES ($1, $2, 'nl-2', 'Changelog Digest', 'New v3 release', 'news@product.example', 'archive', 'updates', 'approved', 0, FALSE, 1, $3)
		RETURNING id
	`, userID, acc2ID, baseTime.Add(-10*time.Minute)).Scan(&nlThread2ID)
	_, _ = pool.Exec(ctx, `
		INSERT INTO messages (user_id, account_id, thread_id, folder_id, rfc_message_id, from_name, from_email, subject, snippet, body_text, body_html_clean, search_text, is_read, is_starred, is_draft, list_unsubscribe_url, list_unsubscribe_post, sent_at)
		VALUES ($1, $2, $3, $4, 'nl-msg-2@product.example', 'Product News', 'news@product.example', 'Changelog Digest', 'New v3 release', 'New v3 release', '<p>New v3 release</p>', 'changelog', TRUE, FALSE, FALSE, 'https://product.example/unsub', TRUE, $5)
	`, userID, acc2ID, nlThread2ID, archive2ID, baseTime.Add(-10*time.Minute))

	// Excluded threads:
	// 1) Pending Screener newsletter (screener_status='pending')
	var pendingThreadID uuid.UUID
	_ = pool.QueryRow(ctx, `
		INSERT INTO threads (user_id, account_id, thread_key, subject, snippet, primary_sender, primary_role, ai_category, screener_status, unread_count, message_count, last_message_at)
		VALUES ($1, $2, 'nl-screener', 'Unscreened Newsletter', 'Hold me', 'unknown@cold.example', 'inbox', 'newsletters', 'pending', 1, 1, $3)
		RETURNING id
	`, userID, acc1ID, baseTime.Add(time.Minute)).Scan(&pendingThreadID)
	_, _ = pool.Exec(ctx, `
		INSERT INTO messages (user_id, account_id, thread_id, folder_id, from_name, from_email, subject, snippet, body_text, body_html_clean, search_text, is_read, is_draft, list_unsubscribe_url, sent_at)
		VALUES ($1, $2, $3, $4, 'Cold', 'unknown@cold.example', 'Unscreened Newsletter', 'Hold me', 'Hold me', '<p>Hold me</p>', 'hold', FALSE, FALSE, 'https://cold.example/unsub', $5)
	`, userID, acc1ID, pendingThreadID, inbox1ID, baseTime.Add(time.Minute))

	// 2) Trash newsletter (primary_role='trash')
	var trashThreadID uuid.UUID
	_ = pool.QueryRow(ctx, `
		INSERT INTO threads (user_id, account_id, thread_key, subject, snippet, primary_sender, primary_role, ai_category, screener_status, unread_count, message_count, last_message_at)
		VALUES ($1, $2, 'nl-trash', 'Deleted Issue', 'Gone', 'editor@systems.example', 'trash', 'newsletters', 'approved', 0, 1, $3)
		RETURNING id
	`, userID, acc1ID, baseTime.Add(2*time.Minute)).Scan(&trashThreadID)
	_, _ = pool.Exec(ctx, `
		INSERT INTO messages (user_id, account_id, thread_id, folder_id, from_name, from_email, subject, snippet, body_text, body_html_clean, search_text, is_read, is_draft, sent_at)
		VALUES ($1, $2, $3, $4, 'Systems Weekly', 'editor@systems.example', 'Deleted Issue', 'Gone', 'Gone', '<p>Gone</p>', 'gone', TRUE, FALSE, $5)
	`, userID, acc1ID, trashThreadID, trash1ID, baseTime.Add(2*time.Minute))

	// 3) Primary human conversation thread (for AI Pre-Draft persistence testing, NOT in Feed!)
	var humanThreadID uuid.UUID
	_ = pool.QueryRow(ctx, `
		INSERT INTO threads (user_id, account_id, thread_key, subject, snippet, primary_sender, primary_role, ai_category, screener_status, unread_count, message_count, last_message_at)
		VALUES ($1, $2, 'human-1', 'Coffee on Thursday?', 'Are you free at 3pm?', 'alice@partner.example', 'inbox', 'primary', 'approved', 1, 1, $3)
		RETURNING id
	`, userID, acc1ID, baseTime.Add(5*time.Minute)).Scan(&humanThreadID)
	_, _ = pool.Exec(ctx, `
		INSERT INTO messages (user_id, account_id, thread_id, folder_id, rfc_message_id, from_name, from_email, subject, snippet, body_text, body_html_clean, search_text, is_read, is_draft, sent_at)
		VALUES ($1, $2, $3, $4, 'human-msg-1@partner.example', 'Alice', 'alice@partner.example', 'Coffee on Thursday?', 'Are you free at 3pm?', 'Are you free at 3pm?', '<p>Are you free at 3pm?</p>', 'coffee', FALSE, FALSE, $5)
	`, userID, acc1ID, humanThreadID, inbox1ID, baseTime.Add(5*time.Minute))

	// Verify ListFeed ("all")
	allFeed, err := svc.ListFeed(ctx, userID, FeedFilter{Scope: "all"})
	if err != nil {
		t.Fatalf("ListFeed(all): %v", err)
	}
	if len(allFeed) != 2 {
		t.Fatalf("ListFeed(all) len = %d, want 2: %+v", len(allFeed), allFeed)
	}
	if allFeed[0].ThreadID != nlThread1ID || allFeed[1].ThreadID != nlThread2ID {
		t.Fatalf("unexpected Feed order: [%s, %s], want [%s, %s]", allFeed[0].ThreadID, allFeed[1].ThreadID, nlThread1ID, nlThread2ID)
	}
	if !strings.Contains(allFeed[0].BodyHTML, "/api/v1/attachments/"+inlineAttID.String()) {
		t.Fatalf("expected CID reference replaced in Feed BodyHTML, got %q", allFeed[0].BodyHTML)
	}
	if len(allFeed[0].Attachments) != 1 || allFeed[0].Attachments[0].ID != pdfAttID {
		t.Fatalf("expected 1 non-inline PDF attachment on Feed item 0, got %+v", allFeed[0].Attachments)
	}
	if allFeed[1].ListUnsubscribeURL != "https://product.example/unsub" || !allFeed[1].ListUnsubscribePost {
		t.Fatalf("expected List-Unsubscribe metadata on Feed item 1, got %+v", allFeed[1])
	}

	// Verify UnreadOnly filter
	unreadFeed, err := svc.ListFeed(ctx, userID, FeedFilter{Scope: "all", UnreadOnly: true})
	if err != nil || len(unreadFeed) != 1 || unreadFeed[0].ThreadID != nlThread1ID || unreadFeed[0].IsRead {
		t.Fatalf("ListFeed(unread_only) = %+v (err=%v), want [nlThread1ID]", unreadFeed, err)
	}

	// Verify Account Scope filter + Pagination
	acc2Feed, err := svc.ListFeed(ctx, userID, FeedFilter{Scope: acc2ID.String(), Limit: 1, Offset: 0})
	if err != nil || len(acc2Feed) != 1 || acc2Feed[0].ThreadID != nlThread2ID {
		t.Fatalf("ListFeed(acc2) = %+v (err=%v), want [nlThread2ID]", acc2Feed, err)
	}

	// Verify SaveAIPreDraft ownership check (wrong account -> ErrNotFound)
	if _, err := svc.SaveAIPreDraft(ctx, userID, acc2ID, humanThreadID, []string{"alice@partner.example"}, "Re: Coffee on Thursday?", "", "3pm works!", "<human-msg-1@partner.example>", []string{"<human-msg-1@partner.example>"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound when thread does not belong to account, got %v", err)
	}

	// First SaveAIPreDraft creates draft with is_ai_predraft = true and preserves Inbox thread role
	savedDraft, err := svc.SaveAIPreDraft(
		ctx, userID, acc1ID, humanThreadID,
		[]string{"alice@partner.example"},
		"Re: Coffee on Thursday?",
		"",
		"3pm on Thursday works great!",
		"<human-msg-1@partner.example>",
		[]string{"<human-msg-1@partner.example>"},
	)
	if err != nil || savedDraft == nil {
		t.Fatalf("SaveAIPreDraft #1 = (%+v, %v), want non-nil draft", savedDraft, err)
	}
	if !savedDraft.IsAIPreDraft || !strings.Contains(savedDraft.BodyHTML, "3pm on Thursday works great!") {
		t.Fatalf("unexpected savedDraft fields: %+v", savedDraft)
	}

	// Second SaveAIPreDraft on the same thread is idempotent -> (nil, nil), no duplicate!
	dupDraft, err := svc.SaveAIPreDraft(
		ctx, userID, acc1ID, humanThreadID,
		[]string{"alice@partner.example"},
		"Re: Coffee on Thursday?",
		"<p>Duplicate attempt</p>",
		"Duplicate attempt",
		"<human-msg-1@partner.example>",
		nil,
	)
	if err != nil || dupDraft != nil {
		t.Fatalf("SaveAIPreDraft #2 (idempotent) = (%+v, %v), want (nil, nil)", dupDraft, err)
	}

	// Verify GetDraft, ListDrafts, and GetThread all surface IsAIPreDraft == true
	gotSingle, err := svc.GetDraft(ctx, userID, savedDraft.ID)
	if err != nil || !gotSingle.IsAIPreDraft {
		t.Fatalf("GetDraft = (%+v, %v), want IsAIPreDraft=true", gotSingle, err)
	}
	allDrafts, err := svc.ListDrafts(ctx, userID)
	if err != nil || len(allDrafts) != 1 || !allDrafts[0].IsAIPreDraft {
		t.Fatalf("ListDrafts = (%+v, %v), want 1 AI pre-draft", allDrafts, err)
	}
	td, err := svc.GetThread(ctx, userID, humanThreadID)
	if err != nil || td.Thread.PrimaryRole != "inbox" || len(td.Drafts) != 1 || !td.Drafts[0].IsAIPreDraft {
		t.Fatalf("GetThread after SaveAIPreDraft = (%+v, %v)", td, err)
	}

	// Verify UpdateDraft by user clears is_ai_predraft = false
	edited, err := svc.UpdateDraft(ctx, userID, savedDraft.ID, DraftInput{
		AccountID: acc1ID,
		ThreadID:  &humanThreadID,
		To:        []string{"alice@partner.example"},
		Subject:   "Re: Coffee on Thursday?",
		BodyHTML:  "<p>3:30pm works even better!</p>",
		BodyText:  "3:30pm works even better!",
		InReplyTo: "<human-msg-1@partner.example>",
	})
	if err != nil || edited.IsAIPreDraft {
		t.Fatalf("UpdateDraft should clear IsAIPreDraft=false, got (%+v, %v)", edited, err)
	}
	gotAfterEdit, err := svc.GetDraft(ctx, userID, savedDraft.ID)
	if err != nil || gotAfterEdit.IsAIPreDraft {
		t.Fatalf("GetDraft after UpdateDraft should have IsAIPreDraft=false, got (%+v, %v)", gotAfterEdit, err)
	}
}
