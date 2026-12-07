package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bryfo/internal/db"
	"bryfo/internal/storage"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestSubscriptionReadRateAndValidation(t *testing.T) {
	if got := ComputeReadRatePct(0, 0); got != 0 {
		t.Fatalf("ComputeReadRatePct(0,0) = %d, want 0", got)
	}
	if got := ComputeReadRatePct(10, 10); got != 0 {
		t.Fatalf("ComputeReadRatePct(10,10) = %d, want 0", got)
	}
	if got := ComputeReadRatePct(10, 0); got != 100 {
		t.Fatalf("ComputeReadRatePct(10,0) = %d, want 100", got)
	}
	if got := ComputeReadRatePct(3, 2); got != 33 {
		t.Fatalf("ComputeReadRatePct(3,2) = %d, want 33", got)
	}
	if got := ComputeReadRatePct(3, 1); got != 67 {
		t.Fatalf("ComputeReadRatePct(3,1) = %d, want 67", got)
	}

	if _, err := normalizeBulkSenderEmails(nil); !errors.Is(err, ErrInvalidBulkUnsubscribeCount) {
		t.Fatalf("expected ErrInvalidBulkUnsubscribeCount for empty slice, got %v", err)
	}
	tooMany := make([]string, 21)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("news%d@example.com", i)
	}
	if _, err := normalizeBulkSenderEmails(tooMany); !errors.Is(err, ErrInvalidBulkUnsubscribeCount) {
		t.Fatalf("expected ErrInvalidBulkUnsubscribeCount for 21 senders, got %v", err)
	}
	cleaned, err := normalizeBulkSenderEmails([]string{" News@Example.com ", "news@example.com", "digest@vendor.example"})
	if err != nil || len(cleaned) != 2 || cleaned[0] != "news@example.com" || cleaned[1] != "digest@vendor.example" {
		t.Fatalf("unexpected normalized sender emails: %v (err=%v)", cleaned, err)
	}
}

func TestBulkUnsubscribeRFC8058ConcurrencyAndSSRFGuard(t *testing.T) {
	var activeInFlight int32
	var maxObservedInFlight int32
	var postCount int32

	mockClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cur := atomic.AddInt32(&activeInFlight, 1)
			for {
				prev := atomic.LoadInt32(&maxObservedInFlight)
				if cur <= prev || atomic.CompareAndSwapInt32(&maxObservedInFlight, prev, cur) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			atomic.AddInt32(&activeInFlight, -1)

			if req.Method != http.MethodPost {
				t.Errorf("expected POST for RFC 8058 One-Click, got %s", req.Method)
			}
			if gotCT := req.Header.Get("Content-Type"); gotCT != "application/x-www-form-urlencoded" {
				t.Errorf("unexpected Content-Type: %q", gotCT)
			}
			body, _ := io.ReadAll(req.Body)
			if string(body) != "List-Unsubscribe=One-Click" {
				t.Errorf("unexpected RFC 8058 POST body: %q", string(body))
			}
			atomic.AddInt32(&postCount, 1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Request:    req,
			}, nil
		}),
	}

	targets := []senderUnsubTarget{
		// 6 valid RFC 8058 HTTPS targets to verify <= 3 concurrency cap
		{SenderEmail: "n1@news.example.com", RawURL: "https://news.example.com/u/1", OneClick: true, Found: true},
		{SenderEmail: "n2@news.example.com", RawURL: "https://news.example.com/u/2", OneClick: true, Found: true},
		{SenderEmail: "n3@news.example.com", RawURL: "https://news.example.com/u/3", OneClick: true, Found: true},
		{SenderEmail: "n4@news.example.com", RawURL: "https://news.example.com/u/4", OneClick: true, Found: true},
		{SenderEmail: "n5@news.example.com", RawURL: "https://news.example.com/u/5", OneClick: true, Found: true},
		{SenderEmail: "n6@news.example.com", RawURL: "https://news.example.com/u/6", OneClick: true, Found: true},
		// SSRF private/loopback/metadata targets must be blocked BEFORE client.Do
		{SenderEmail: "ssrf1@evil.example", RawURL: "https://127.0.0.1/admin", OneClick: true, Found: true},
		{SenderEmail: "ssrf2@evil.example", RawURL: "https://169.254.169.254/latest/meta-data/", OneClick: true, Found: true},
		{SenderEmail: "ssrf3@evil.example", RawURL: "https://localhost/internal", OneClick: true, Found: true},
		// Manual fallbacks (mailto and non-one-click web URL)
		{SenderEmail: "list@oss.example.org", RawURL: "mailto:leave@oss.example.org?subject=unsubscribe", OneClick: false, Found: true},
		{SenderEmail: "promo@shop.example.com", RawURL: "https://shop.example.com/prefs", OneClick: false, Found: true},
	}

	succeeded, failed, manual := executeBulkUnsubscribeTargets(context.Background(), mockClient, targets)
	if len(succeeded) != 6 {
		t.Fatalf("succeeded = %v (len %d), want 6", succeeded, len(succeeded))
	}
	if gotPost := atomic.LoadInt32(&postCount); gotPost != 6 {
		t.Fatalf("HTTP POST count = %d, want 6 (SSRF targets must never reach transport)", gotPost)
	}
	if maxConc := atomic.LoadInt32(&maxObservedInFlight); maxConc > maxBulkUnsubscribeConcurrency {
		t.Fatalf("max concurrent one-click requests = %d, exceeded cap %d", maxConc, maxBulkUnsubscribeConcurrency)
	}
	if len(failed) != 3 {
		t.Fatalf("expected 3 SSRF failures, got %+v", failed)
	}
	if len(manual) != 2 || manual[0].Method != "mailto" || manual[1].Method != "url" {
		t.Fatalf("unexpected manual_required items: %+v", manual)
	}
}

func TestScreenerMatchNormalizationAndDecisionMatrix(t *testing.T) {
	validCases := []struct {
		in       string
		want     string
		isDomain bool
	}{
		{"  Alice@Example.COM ", "alice@example.com", false},
		{"@Vendor.Example.org", "@vendor.example.org", true},
		{"*@ Sub.Domain.Example ", "", false}, // spaces rejected
		{"*@Newsletter.Example.com", "@newsletter.example.com", true},
	}
	for _, tc := range validCases {
		got, dom, err := NormalizeScreenerMatch(tc.in)
		if tc.want == "" {
			if err == nil {
				t.Errorf("NormalizeScreenerMatch(%q) expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want || dom != tc.isDomain {
			t.Errorf("NormalizeScreenerMatch(%q) = (%q, %v, %v), want (%q, %v, nil)", tc.in, got, dom, err, tc.want, tc.isDomain)
		}
	}

	for _, bad := range []string{"", "not-an-email", "@localhost", "@.example.com", "user@example.", "a@b@c.com"} {
		if _, _, err := NormalizeScreenerMatch(bad); !errors.Is(err, ErrInvalidScreenerInput) {
			t.Errorf("NormalizeScreenerMatch(%q) expected ErrInvalidScreenerInput, got %v", bad, err)
		}
	}

	// Decision matrix
	if d := resolveScreenerDecision(false, "inbox", false, false, "stranger@example.com", "", false, false); d != "approved" {
		t.Fatalf("disabled screener must approve, got %q", d)
	}
	if d := resolveScreenerDecision(true, "sent", false, false, "stranger@example.com", "", false, false); d != "approved" {
		t.Fatalf("non-inbox folder must approve, got %q", d)
	}
	if d := resolveScreenerDecision(true, "inbox", false, true, "me@example.com", "", false, false); d != "approved" {
		t.Fatalf("own sender must approve, got %q", d)
	}
	if d := resolveScreenerDecision(true, "inbox", false, false, "stranger@example.com", "block", true, true); d != "blocked" {
		t.Fatalf("explicit block rule must block even known sender, got %q", d)
	}
	if d := resolveScreenerDecision(true, "inbox", false, false, "stranger@example.com", "allow", false, false); d != "approved" {
		t.Fatalf("explicit allow rule must approve stranger, got %q", d)
	}
	if d := resolveScreenerDecision(true, "inbox", false, false, "contact@example.com", "", true, false); d != "approved" {
		t.Fatalf("known recipient/trusted sender must auto-approve, got %q", d)
	}
	if d := resolveScreenerDecision(true, "inbox", false, false, "cold@unknown.example", "", false, false); d != "pending" {
		t.Fatalf("first-time stranger must hold as pending, got %q", d)
	}
}

func TestM5WireContractSerialization(t *testing.T) {
	followupTime := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	ts := ThreadSummary{
		ID:                uuid.New(),
		AccountID:         uuid.New(),
		Subject:           "Proposal Follow-up",
		PrimaryRole:       "inbox",
		FollowupAt:        &followupTime,
		FollowupTriggered: true,
		ScreenerStatus:    "approved",
		Labels:            []Label{},
		LastMessageAt:     followupTime,
	}
	rawTS, err := json.Marshal(ts)
	if err != nil {
		t.Fatalf("marshal ThreadSummary: %v", err)
	}
	for _, key := range []string{`"followup_at"`, `"followup_triggered":true`, `"screener_status":"approved"`} {
		if !strings.Contains(string(rawTS), key) {
			t.Errorf("ThreadSummary JSON missing %s: %s", key, rawTS)
		}
	}

	us := UnreadSummary{
		TotalInbox:       4,
		ByAccount:        map[string]int{},
		ByRole:           map[string]int{"inbox": 4},
		TotalByRole:      map[string]int{"inbox": 10},
		AwaitingCount:    3,
		FollowupDueCount: 1,
		ScreenerCount:    2,
	}
	rawUS, err := json.Marshal(us)
	if err != nil {
		t.Fatalf("marshal UnreadSummary: %v", err)
	}
	for _, key := range []string{`"awaiting_count":3`, `"followup_due_count":1`, `"screener_count":2`} {
		if !strings.Contains(string(rawUS), key) {
			t.Errorf("UnreadSummary JSON missing %s: %s", key, rawUS)
		}
	}
}

type recordingWritebackEnqueuer struct {
	actions []string
}

func (r *recordingWritebackEnqueuer) EnqueueIMAPWriteback(_ context.Context, _ uuid.UUID, action string, _ []IMAPSyncTarget, _ string) error {
	r.actions = append(r.actions, action)
	return nil
}

func (r *recordingWritebackEnqueuer) EnqueueAppendSent(_ context.Context, _, _ uuid.UUID, _ string, _ []byte) error {
	return nil
}

type recordingScheduleEnqueuer struct {
	followupThreadIDs []uuid.UUID
}

func (r *recordingScheduleEnqueuer) EnqueueSnoozeWakeup(_ context.Context, _, _ uuid.UUID, _ time.Time) error {
	return nil
}
func (r *recordingScheduleEnqueuer) EnqueueFollowupWakeup(_ context.Context, _, threadID uuid.UUID, _ time.Time) error {
	r.followupThreadIDs = append(r.followupThreadIDs, threadID)
	return nil
}
func (r *recordingScheduleEnqueuer) EnqueueScheduledSend(_ context.Context, _, _ uuid.UUID, _ time.Time) error {
	return nil
}
func (r *recordingScheduleEnqueuer) EnqueueBackfill(_ context.Context, _, _ uuid.UUID) error {
	return nil
}

func TestM5PostgresIntegrationScreenerFollowupSubscriptionsAndAttachments(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("BRYFO_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("BRYFO_TEST_DATABASE_URL not set; skipping PostgreSQL M5 integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	schemaName := "test_m5_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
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

	if err := db.Migrate(ctx, pool, nil); err != nil {
		t.Fatalf("db.Migrate (including 0018): %v", err)
	}

	blobStore, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	svc := NewService(pool, nil, nil, blobStore, nil, nil)
	wbRec := &recordingWritebackEnqueuer{}
	schedRec := &recordingScheduleEnqueuer{}
	svc.SetIMAPWritebackEnqueuer(wbRec)
	svc.SetScheduleEnqueuer(schedRec)

	var ingestedEvents []IngestEvent
	svc.SetIngestHook(func(_ context.Context, evt IngestEvent) {
		ingestedEvents = append(ingestedEvents, evt)
	})

	// Seed user + mail account + inbox/sent/archive folders
	var userID, accID, inboxFolderID, sentFolderID, archiveFolderID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (email, display_name, role, is_active, screener_enabled)
		VALUES ('owner@example.com', 'Owner', 'member', TRUE, TRUE)
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO mail_accounts (user_id, email, display_name, provider_preset, auth_type, imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security, username, secret_key_version, secret_enc)
		VALUES ($1, 'owner@example.com', 'Owner', 'custom', 'password', 'imap.example.com', 993, 'tls', 'smtp.example.com', 465, 'tls', 'owner@example.com', 1, '\x00')
		RETURNING id
	`, userID).Scan(&accID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	acc := &Account{ID: accID, UserID: userID, Email: "owner@example.com", DisplayName: "Owner"}
	inboxFolderID, _ = svc.ensureLocalFolder(ctx, userID, accID, "inbox", "INBOX", "Inbox")
	sentFolderID, _ = svc.ensureLocalFolder(ctx, userID, accID, "sent", "Sent", "Sent")
	archiveFolderID, _ = svc.ensureLocalFolder(ctx, userID, accID, "archive", "Archive", "Archive")
	_ = archiveFolderID

	// 1. Seed a sent message to known@partner.example with follow-up due in the past
	pastFollowup := time.Now().UTC().Add(-2 * time.Minute)
	var sentThreadID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (user_id, account_id, thread_key, subject, snippet, primary_sender, primary_role, followup_at, followup_triggered, last_message_at)
		VALUES ($1, $2, 'msg:sent-1@example.com', 'Contract Proposal', 'Hi Partner', 'owner@example.com', 'sent', $3, FALSE, now() - interval '1 hour')
		RETURNING id
	`, userID, accID, pastFollowup).Scan(&sentThreadID); err != nil {
		t.Fatalf("insert sent thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (user_id, account_id, thread_id, folder_id, rfc_message_id, from_name, from_email, to_json, subject, snippet, body_text, search_text, is_read, is_draft, sent_at)
		VALUES ($1, $2, $3, $4, 'sent-1@example.com', 'Owner', 'owner@example.com', '[{"name":"Partner","email":"known@partner.example"}]'::jsonb, 'Contract Proposal', 'Hi Partner', 'Hi Partner', 'contract proposal', TRUE, FALSE, now() - interval '1 hour')
	`, userID, accID, sentThreadID, sentFolderID); err != nil {
		t.Fatalf("insert sent message: %v", err)
	}

	// Verify WakeupFollowupThread bumps sent thread to inbox and sets followup_triggered = true
	subj, err := svc.WakeupFollowupThread(ctx, userID, sentThreadID)
	if err != nil || subj != "Contract Proposal" {
		t.Fatalf("WakeupFollowupThread = (%q, %v), want ('Contract Proposal', nil)", subj, err)
	}
	awaitingList, err := svc.ListThreads(ctx, userID, ThreadFilter{Folder: "awaiting"})
	if err != nil || len(awaitingList) != 1 || !awaitingList[0].FollowupTriggered || awaitingList[0].PrimaryRole != "inbox" {
		t.Fatalf("expected triggered awaiting thread bumped to inbox, got %+v (err=%v)", awaitingList, err)
	}

	// 2. Known sender replies with a PDF attachment -> auto-approved by Screener, clears follow-up, indexes PDF text!
	pdfBytes := buildTestFlatePDF(t, "BT (UniqueAttachmentToken7788) Tj ET", false)
	replyRaw := synthesizeRichRFC2822Message(
		"Partner", "known@partner.example",
		[]Address{{Email: "owner@example.com"}}, nil,
		"Re: Contract Proposal", "<reply-1@partner.example>", "<sent-1@example.com>", []string{"<sent-1@example.com>"},
		time.Now().UTC(), "Looks good!", "",
		[]OutgoingAttachment{{Filename: "signed.pdf", ContentType: "application/pdf", Data: pdfBytes}},
	)
	inserted, err := svc.ingestStreamedMessageWithResult(ctx, acc, inboxFolderID, "inbox", 10, replyRaw, int64(len(replyRaw)), false, time.Now().UTC(), false, false, false, false)
	if err != nil || !inserted {
		t.Fatalf("ingest reply: inserted=%v err=%v", inserted, err)
	}

	// Follow-up must be auto-cleared on external reply!
	awaitingAfter, _ := svc.ListThreads(ctx, userID, ThreadFilter{Folder: "awaiting"})
	if len(awaitingAfter) != 0 {
		t.Fatalf("expected follow-up auto-cleared after external reply, still got %+v", awaitingAfter)
	}
	// Keyword search must hit PDF attachment text!
	pdfSearchHits, err := svc.ListThreads(ctx, userID, ThreadFilter{Folder: "all", Query: "UniqueAttachmentToken7788"})
	if err != nil || len(pdfSearchHits) != 1 || pdfSearchHits[0].ID != sentThreadID {
		t.Fatalf("expected PDF attachment text searchable via ListThreads, got %+v (err=%v)", pdfSearchHits, err)
	}

	// 3. First-time stranger email -> held in Screener ('pending'), suppressed from Inbox & AI/Push
	strangerRaw := []byte(strings.Join([]string{
		"From: Cold Caller <cold@stranger.example>",
		"To: owner@example.com",
		"Subject: Quick intro",
		"Message-ID: <stranger-1@stranger.example>",
		"List-Unsubscribe: <https://stranger.example/unsub>",
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Can we hop on a call?",
	}, "\r\n"))
	if _, err := svc.ingestStreamedMessageWithResult(ctx, acc, inboxFolderID, "inbox", 11, strangerRaw, int64(len(strangerRaw)), false, time.Now().UTC(), false, false, false, false); err != nil {
		t.Fatalf("ingest stranger: %v", err)
	}
	lastEvt := ingestedEvents[len(ingestedEvents)-1]
	if lastEvt.FolderRole != "screener" || !lastEvt.SkipAI {
		t.Fatalf("expected stranger IngestEvent to suppress push/AI (FolderRole=screener, SkipAI=true), got %+v", lastEvt)
	}
	unread, err := svc.GetUnreadSummary(ctx, userID, "all")
	if err != nil || unread.ScreenerCount != 1 {
		t.Fatalf("expected ScreenerCount=1, got %+v (err=%v)", unread, err)
	}
	inboxThreads, _ := svc.ListThreads(ctx, userID, ThreadFilter{Folder: "inbox"})
	for _, th := range inboxThreads {
		if th.Subject == "Quick intro" {
			t.Fatal("pending Screener thread leaked into Inbox!")
		}
	}

	// Allow stranger via DecideScreenerSender -> moves into Inbox immediately
	affected, err := svc.DecideScreenerSender(ctx, userID, "cold@stranger.example", "allow")
	if err != nil || affected != 1 {
		t.Fatalf("DecideScreenerSender(allow) = (%d, %v), want (1, nil)", affected, err)
	}
	inboxAfterAllow, _ := svc.ListThreads(ctx, userID, ThreadFilter{Folder: "inbox"})
	foundAllowed := false
	for _, th := range inboxAfterAllow {
		if th.Subject == "Quick intro" && th.ScreenerStatus == "approved" {
			foundAllowed = true
		}
	}
	if !foundAllowed {
		t.Fatalf("expected allowed thread to appear in Inbox, got %+v", inboxAfterAllow)
	}

	// 4. Bulk Unsubscriber lists cold@stranger.example and archives existing threads
	subs, err := svc.ListSubscriptions(ctx, userID)
	if err != nil || len(subs) != 1 || subs[0].SenderEmail != "cold@stranger.example" || !subs[0].SupportsOneClick {
		t.Fatalf("unexpected ListSubscriptions: %+v (err=%v)", subs, err)
	}
	svc.proxyHTTPClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader([]byte("ok"))),
				Request:    req,
			}, nil
		}),
	}
	bulkRes, err := svc.BulkUnsubscribe(ctx, userID, BulkUnsubscribeInput{
		SenderEmails:    []string{"cold@stranger.example"},
		ArchiveExisting: true,
	})
	if err != nil || bulkRes.UnsubscribedCount != 1 || bulkRes.ArchivedThreads != 1 {
		t.Fatalf("BulkUnsubscribe = %+v (err=%v), want UnsubscribedCount=1 ArchivedThreads=1", bulkRes, err)
	}
	subsAfter, _ := svc.ListSubscriptions(ctx, userID)
	if len(subsAfter) != 1 || !subsAfter[0].AlreadyUnsubscribed {
		t.Fatalf("expected AlreadyUnsubscribed=true after BulkUnsubscribe, got %+v", subsAfter)
	}

	// A recent inbox arrival can notify online. Historical arrivals still expose
	// their code in the list, and moving a thread to trash suppresses it there.
	if _, err := svc.ensureLocalFolder(ctx, userID, accID, "trash", "Trash", "Trash"); err != nil {
		t.Fatalf("create trash folder: %v", err)
	}
	for i, historical := range []bool{false, true} {
		raw := []byte(fmt.Sprintf("From: Partner <known@partner.example>\r\n"+
			"To: owner@example.com\r\nSubject: Verification code for device %d\r\n"+
			"Message-ID: <otp-%d@partner.example>\r\n"+
			"OTP-Token: \"482910\"; origin=\"https://partner.example\"\r\n\r\n"+
			"Sign in to your account.", i, i))
		if inserted, err := svc.ingestStreamedMessageWithResult(ctx, acc, inboxFolderID, "inbox", int64(12+i), raw, int64(len(raw)), false, time.Now(), false, false, false, historical); err != nil || !inserted {
			t.Fatalf("ingest OTP (historical=%v): inserted=%v err=%v", historical, inserted, err)
		}
		evt := ingestedEvents[len(ingestedEvents)-1]
		if evt.LiveOTP == historical || !historical && evt.OTPCode != "482910" || historical && evt.OTPCode != "" {
			t.Fatalf("ingest OTP (historical=%v): LiveOTP=%v code=%q", historical, evt.LiveOTP, evt.OTPCode)
		}
		ids := []uuid.UUID{evt.ThreadID}
		codes, err := svc.ThreadOTPs(ctx, userID, ids)
		if err != nil || codes[evt.ThreadID].Code != "482910" || codes[evt.ThreadID].MessageID != evt.MessageID {
			t.Fatalf("stored OTP (historical=%v): %v (err=%v)", historical, codes, err)
		}
		codes, err = svc.ThreadOTPs(ctx, uuid.New(), ids)
		if err != nil || len(codes) != 0 {
			t.Fatalf("other user OTPs: %v (err=%v)", codes, err)
		}
		if _, err := svc.db.Exec(ctx, `UPDATE threads SET ai_category = 'promotions' WHERE id = $1`, evt.ThreadID); err != nil {
			t.Fatalf("set promotions category: %v", err)
		}
		codes, err = svc.ThreadOTPs(ctx, userID, ids)
		if err != nil || len(codes) != 0 {
			t.Fatalf("promotions category OTP should be suppressed: %v (err=%v)", codes, err)
		}
		if _, err := svc.db.Exec(ctx, `UPDATE threads SET ai_category = 'updates' WHERE id = $1`, evt.ThreadID); err != nil {
			t.Fatalf("restore updates category: %v", err)
		}
		codes, err = svc.ThreadOTPs(ctx, userID, ids)
		if err != nil || codes[evt.ThreadID].Code != "482910" {
			t.Fatalf("updates category OTP should be visible: %v (err=%v)", codes, err)
		}
		if err := svc.BatchUpdateThreads(ctx, userID, ids, "trash"); err != nil {
			t.Fatalf("move OTP to trash: %v", err)
		}
		codes, err = svc.ThreadOTPs(ctx, userID, ids)
		if err != nil || len(codes) != 0 {
			t.Fatalf("trashed OTP: %v (err=%v)", codes, err)
		}
	}
}
