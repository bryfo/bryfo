package mail

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/storage"

	"github.com/google/uuid"
)

func openTestSQLiteMailService(t *testing.T) (dbx.DB, *Service, uuid.UUID, *Account, uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	dsn := "sqlite://" + filepath.Join(tmp, "mail_test.db")
	d, err := dbx.Open(ctx, dsn, dbx.OpenOptions{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if err := db.MigrateDB(ctx, d, nil); err != nil {
		t.Fatalf("migrate sqlite: %v", err)
	}

	rawKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	kr, err := crypto.NewKeyRing("v1:" + rawKey)
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}
	localStore, err := storage.NewLocalStore(filepath.Join(tmp, "blobs"))
	if err != nil {
		t.Fatalf("local store: %v", err)
	}
	dedup := storage.NewDedupStoreWithDB(localStore, d, nil)
	svc := NewServiceWithDB(d, nil, kr, dedup, nil, slog.Default())

	userID := uuid.New()
	now := dbx.NowUTC()
	if _, err := d.Exec(ctx, `
		INSERT INTO users (id, email, password_hash, display_name, role, is_active, created_at, updated_at)
		VALUES ($1, 'me@example.com', 'hash', 'Me', 'admin', 1, $2, $2)
	`, userID, now); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	secBytes, _ := json.Marshal(AccountSecret{Password: "secret-pass"})
	ver, enc, err := kr.Encrypt(secBytes)
	if err != nil {
		t.Fatalf("encrypt secret: %v", err)
	}
	accID := uuid.New()
	if _, err := d.Exec(ctx, `
		INSERT INTO mail_accounts (
			id, user_id, email, display_name, provider_preset, auth_type,
			imap_host, imap_port, imap_security, smtp_host, smtp_port, smtp_security,
			username, secret_key_version, secret_enc, color_hex, sync_status, created_at, updated_at
		) VALUES (
			$1, $2, 'me@example.com', 'Me', 'custom', 'password',
			'imap.example.com', 993, 'tls', 'smtp.example.com', 465, 'tls',
			'me@example.com', $3, $4, '#6366f1', 'idle', $5, $5
		)
	`, accID, userID, ver, enc, now); err != nil {
		t.Fatalf("seed account: %v", err)
	}

	inboxID := uuid.New()
	archiveID := uuid.New()
	for _, f := range []struct {
		id         uuid.UUID
		remotePath string
		display    string
		role       string
	}{
		{inboxID, "INBOX", "Inbox", "inbox"},
		{archiveID, "Archive", "Archive", "archive"},
		{uuid.New(), "Sent", "Sent", "sent"},
		{uuid.New(), "Drafts", "Drafts", "drafts"},
		{uuid.New(), "Trash", "Trash", "trash"},
	} {
		if _, err := d.Exec(ctx, `
			INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, f.id, userID, accID, f.remotePath, f.display, f.role); err != nil {
			t.Fatalf("seed folder %s: %v", f.role, err)
		}
	}

	acc, _, err := svc.GetAccountWithSecret(ctx, userID, accID)
	if err != nil {
		t.Fatalf("GetAccountWithSecret: %v", err)
	}
	return d, svc, userID, acc, inboxID, archiveID
}

func TestSQLiteMailServiceEndToEnd(t *testing.T) {
	ctx := context.Background()
	d, svc, userID, acc, inboxID, _ := openTestSQLiteMailService(t)
	now := time.Now().UTC().Truncate(time.Second)

	// 1. Ingest two raw MIME emails (one OTP + attachment, one newsletter with List-Unsubscribe).
	rawOTP := []byte("From: Auth Desk <security@bank.example>\r\n" +
		"To: me@example.com\r\n" +
		"Subject: Your login verification code\r\n" +
		"Message-ID: <otp-1@bank.example>\r\n" +
		"Date: " + now.Format(time.RFC1123Z) + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"bnd1\"\r\n\r\n" +
		"--bnd1\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" +
		"Your one-time verification code is 849201. Do not share it.\r\n" +
		"--bnd1\r\nContent-Type: text/plain; name=\"receipt.txt\"\r\nContent-Disposition: attachment; filename=\"receipt.txt\"\r\n\r\n" +
		"Invoice #INV-2026-99\r\n" +
		"--bnd1--\r\n")

	inserted, err := svc.ingestStreamedMessageWithResult(ctx, acc, inboxID, "inbox", 101, rawOTP, int64(len(rawOTP)), false, now, false, false, false, false)
	if err != nil || !inserted {
		t.Fatalf("ingest rawOTP: inserted=%v err=%v", inserted, err)
	}
	// Idempotent repeat UID must not duplicate.
	insertedDup, err := svc.ingestStreamedMessageWithResult(ctx, acc, inboxID, "inbox", 101, rawOTP, int64(len(rawOTP)), false, now, false, false, false, false)
	if err != nil || insertedDup {
		t.Fatalf("repeat UID ingest: inserted=%v err=%v", insertedDup, err)
	}

	rawNews := []byte("From: Weekly Digest <digest@news.example>\r\n" +
		"To: me@example.com\r\n" +
		"Subject: Weekly Tech Dispatch #42\r\n" +
		"Message-ID: <news-42@news.example>\r\n" +
		"List-Unsubscribe: <https://news.example/unsub?u=1>\r\n" +
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
		"Date: " + now.Add(-10*time.Minute).Format(time.RFC1123Z) + "\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"Top stories in distributed databases this week.\r\n")
	insertedNews, err := svc.ingestStreamedMessageWithResult(ctx, acc, inboxID, "inbox", 102, rawNews, int64(len(rawNews)), false, now.Add(-10*time.Minute), false, false, false, false)
	if err != nil || !insertedNews {
		t.Fatalf("ingest rawNews: inserted=%v err=%v", insertedNews, err)
	}

	// 2. ListThreads (default + IncludeOTP + search syntax), GetThread, GetUnreadSummary.
	threads, err := svc.ListThreads(ctx, userID, ThreadFilter{Folder: "inbox", IncludeOTP: true})
	if err != nil || len(threads) != 2 {
		t.Fatalf("ListThreads inbox: len=%d err=%v", len(threads), err)
	}
	var otpThreadID, newsThreadID uuid.UUID
	for _, th := range threads {
		if strings.Contains(th.Subject, "verification code") {
			otpThreadID = th.ID
			if th.OTPCode != "849201" {
				t.Fatalf("expected OTP 849201, got %q", th.OTPCode)
			}
		} else {
			newsThreadID = th.ID
		}
	}
	if otpThreadID == uuid.Nil || newsThreadID == uuid.Nil {
		t.Fatalf("expected both threads found: %+v", threads)
	}

	searchRes, err := svc.ListThreads(ctx, userID, ThreadFilter{Folder: "inbox", Query: "from:bank.example has:attachment INV-2026-99"})
	if err != nil || len(searchRes) != 1 || searchRes[0].ID != otpThreadID {
		t.Fatalf("ListThreads search: got %+v err=%v", searchRes, err)
	}

	detail, err := svc.GetThread(ctx, userID, otpThreadID)
	if err != nil || len(detail.Messages) != 1 || len(detail.Messages[0].Attachments) != 1 {
		t.Fatalf("GetThread: detail=%+v err=%v", detail, err)
	}

	summary, err := svc.GetUnreadSummary(ctx, userID, "all")
	if err != nil || summary.TotalInbox != 2 || summary.ByRole["inbox"] != 2 {
		t.Fatalf("GetUnreadSummary: %+v err=%v", summary, err)
	}

	// 3. Labels add + remove + delete.
	lbl, err := svc.CreateLabel(ctx, userID, "Finance", "#10b981")
	if err != nil {
		t.Fatalf("CreateLabel: %v", err)
	}
	if err := svc.SetThreadLabel(ctx, userID, otpThreadID, lbl.ID, true); err != nil {
		t.Fatalf("SetThreadLabel add: %v", err)
	}
	labeled, err := svc.ListThreads(ctx, userID, ThreadFilter{Folder: "all", LabelID: lbl.ID.String()})
	if err != nil || len(labeled) != 1 || labeled[0].ID != otpThreadID {
		t.Fatalf("ListThreads by label: got %+v err=%v", labeled, err)
	}
	if err := svc.SetThreadLabel(ctx, userID, otpThreadID, lbl.ID, false); err != nil {
		t.Fatalf("SetThreadLabel remove: %v", err)
	}
	if err := svc.DeleteLabel(ctx, userID, lbl.ID); err != nil {
		t.Fatalf("DeleteLabel: %v", err)
	}

	// 4. Drafts + UploadAttachment + UpdateDraft (reclaims removed upload_blob) + DeleteDraft.
	up1, err := svc.UploadAttachment(ctx, userID, "notes.txt", "text/plain", []byte("draft attachment 1"))
	if err != nil {
		t.Fatalf("UploadAttachment 1: %v", err)
	}
	up2, err := svc.UploadAttachment(ctx, userID, "notes2.txt", "text/plain", []byte("draft attachment 2"))
	if err != nil {
		t.Fatalf("UploadAttachment 2: %v", err)
	}
	draft, err := svc.CreateDraft(ctx, userID, DraftInput{
		AccountID:     acc.ID,
		To:            []string{"alice@partner.example"},
		Subject:       "SQLite Draft",
		BodyText:      "Hello draft world",
		AttachmentIDs: []uuid.UUID{up1.ID},
	})
	if err != nil || len(draft.Attachments) != 1 {
		t.Fatalf("CreateDraft: %+v err=%v", draft, err)
	}
	draftUpd, err := svc.UpdateDraft(ctx, userID, draft.ID, DraftInput{
		AccountID:     acc.ID,
		To:            []string{"alice@partner.example"},
		Subject:       "SQLite Draft Updated",
		BodyText:      "Updated body",
		AttachmentIDs: []uuid.UUID{up2.ID},
	})
	if err != nil || draftUpd.Subject != "SQLite Draft Updated" || len(draftUpd.Attachments) != 1 || draftUpd.Attachments[0].ID != up2.ID {
		t.Fatalf("UpdateDraft: %+v err=%v", draftUpd, err)
	}
	var up1Remain int
	_ = d.QueryRow(ctx, `SELECT COUNT(*) FROM upload_blobs WHERE id = $1`, up1.ID).Scan(&up1Remain)
	if up1Remain != 0 {
		t.Fatalf("expected removed upload_blob up1 to be reclaimed, count=%d", up1Remain)
	}
	if err := svc.DeleteDraft(ctx, userID, draft.ID); err != nil {
		t.Fatalf("DeleteDraft: %v", err)
	}

	// 5. BatchUpdateThreads + Snooze + Followup.
	if err := svc.BatchUpdateThreads(ctx, userID, []uuid.UUID{otpThreadID}, "star"); err != nil {
		t.Fatalf("BatchUpdateThreads star: %v", err)
	}
	snoozeTime := time.Now().UTC().Add(-1 * time.Second)
	if err := svc.SnoozeThread(ctx, userID, otpThreadID, &snoozeTime); err != nil {
		t.Fatalf("SnoozeThread: %v", err)
	}
	if wokenSubj, err := svc.WakeupSnoozedThread(ctx, userID, otpThreadID); err != nil || wokenSubj == "" {
		t.Fatalf("WakeupSnoozedThread: subj=%q err=%v", wokenSubj, err)
	}
	followTime := time.Now().UTC().Add(-1 * time.Second)
	if _, err := svc.SetThreadFollowup(ctx, userID, otpThreadID, &followTime); err != nil {
		t.Fatalf("SetThreadFollowup: %v", err)
	}
	if fSubj, err := svc.WakeupFollowupThread(ctx, userID, otpThreadID); err != nil || fSubj == "" {
		t.Fatalf("WakeupFollowupThread: subj=%q err=%v", fSubj, err)
	}

	// 6. Mail rules CRUD.
	rule, err := svc.CreateMailRule(ctx, userID, MailRuleInput{
		Name:       "Auto archive promos",
		MatchMode:  "all",
		Conditions: []RuleCondition{{Field: "from", Operator: "contains", Value: "promo.example"}},
		Actions:    []RuleAction{{Type: "archive"}},
	})
	if err != nil {
		t.Fatalf("CreateMailRule: %v", err)
	}
	if _, err := svc.UpdateMailRule(ctx, userID, rule.ID, MailRuleInput{Name: "Auto archive promos v2"}); err != nil {
		t.Fatalf("UpdateMailRule: %v", err)
	}
	rules, err := svc.ListMailRules(ctx, userID)
	if err != nil || len(rules) != 1 || rules[0].Name != "Auto archive promos v2" {
		t.Fatalf("ListMailRules: %+v err=%v", rules, err)
	}
	if err := svc.DeleteMailRule(ctx, userID, rule.ID); err != nil {
		t.Fatalf("DeleteMailRule: %v", err)
	}

	// 7. Subscriptions, Feed, AI Pre-Draft, Screener, Trusted Senders, Contacts.
	subs, err := svc.ListSubscriptions(ctx, userID)
	if err != nil || len(subs) != 1 || subs[0].SenderEmail != "digest@news.example" || !subs[0].SupportsOneClick {
		t.Fatalf("ListSubscriptions: %+v err=%v", subs, err)
	}
	feed, err := svc.ListFeed(ctx, userID, FeedFilter{Limit: 10})
	if err != nil || len(feed) != 1 || feed[0].ThreadID != newsThreadID {
		t.Fatalf("ListFeed: %+v err=%v", feed, err)
	}
	preDraft, err := svc.SaveAIPreDraft(ctx, userID, acc.ID, otpThreadID, []string{"security@bank.example"}, "Re: Verification", "", "Thanks!", "<otp-1@bank.example>", nil)
	if err != nil || preDraft == nil || !preDraft.IsAIPreDraft {
		t.Fatalf("SaveAIPreDraft: %+v err=%v", preDraft, err)
	}

	if _, err := svc.SetScreenerEnabled(ctx, userID, true); err != nil {
		t.Fatalf("SetScreenerEnabled: %v", err)
	}
	rawUnknown := []byte("From: Stranger <stranger@cold.example>\r\nTo: me@example.com\r\nSubject: Cold Pitch\r\nMessage-ID: <cold-1@cold.example>\r\nDate: " + now.Format(time.RFC1123Z) + "\r\n\r\nHello stranger.\r\n")
	if ins, err := svc.ingestStreamedMessageWithResult(ctx, acc, inboxID, "inbox", 103, rawUnknown, int64(len(rawUnknown)), false, now, false, false, false, false); err != nil || !ins {
		t.Fatalf("ingest unknown sender under screener: ins=%v err=%v", ins, err)
	}
	ov, err := svc.GetScreenerOverview(ctx, userID)
	if err != nil || !ov.Enabled || len(ov.Pending) != 1 || ov.Pending[0].SenderEmail != "stranger@cold.example" {
		t.Fatalf("GetScreenerOverview: %+v err=%v", ov, err)
	}
	if n, err := svc.DecideScreenerSender(ctx, userID, "stranger@cold.example", "allow"); err != nil || n != 1 {
		t.Fatalf("DecideScreenerSender allow: n=%d err=%v", n, err)
	}

	ts, err := svc.AddTrustedSender(ctx, userID, "@trusted.example")
	if err != nil {
		t.Fatalf("AddTrustedSender: %v", err)
	}
	if list, err := svc.ListTrustedSenders(ctx, userID); err != nil || len(list) != 1 || list[0].ID != ts.ID {
		t.Fatalf("ListTrustedSenders: %+v err=%v", list, err)
	}

	c, err := svc.UpsertContact(ctx, userID, UpsertContactInput{Email: "bob@partner.example", DisplayName: "Bob", Notes: "VIP"})
	if err != nil {
		t.Fatalf("UpsertContact: %v", err)
	}
	contacts, err := svc.ListContacts(ctx, userID, "bob", 10)
	if err != nil || len(contacts) != 1 || contacts[0].ID != c.ID {
		t.Fatalf("ListContacts: %+v err=%v", contacts, err)
	}

	// 8. ExportUserMailArchive produces a valid ZIP with mail.mbox + JSON metadata.
	var zipBuf bytes.Buffer
	if err := svc.ExportUserMailArchive(ctx, userID, &zipBuf); err != nil {
		t.Fatalf("ExportUserMailArchive: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("open exported zip: %v", err)
	}
	seenEntries := make(map[string]bool)
	for _, f := range zr.File {
		seenEntries[f.Name] = true
		if f.Name == "mail.mbox" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			if !strings.Contains(string(b), "Weekly Tech Dispatch #42") {
				t.Fatalf("exported mbox missing message content")
			}
		}
	}
	for _, want := range []string{"mail.mbox", "manifest.json", "contacts.json", "messages_metadata.json"} {
		if !seenEntries[want] {
			t.Fatalf("exported zip missing %s", want)
		}
	}
}
