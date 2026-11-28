package mail

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/emersion/go-imap/v2"
	"github.com/google/uuid"
)

func TestBuildSMTPMessageAttachmentContentTypeAndInlineCID(t *testing.T) {
	m, err := BuildSMTPMessage(OutgoingMessage{
		FromName:  "Alice",
		FromEmail: "alice@example.com",
		To:        []string{"bob@example.com"},
		Subject:   "Inline and PDF",
		BodyHTML:  `<p>Hi <img src="cid:logo@bryfo"></p>`,
		Attachments: []OutgoingAttachment{
			{
				Filename:    "logo.png",
				ContentType: "image/png",
				ContentID:   "<logo@bryfo>",
				IsInline:    true,
				Data:        []byte("fakepng"),
			},
			{
				Filename:    "report.pdf",
				ContentType: "application/pdf\r\nX-Inject: bad",
				IsInline:    false,
				Data:        []byte("%PDF-1.4"),
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildSMTPMessage: %v", err)
	}
	var buf bytes.Buffer
	if _, err := m.WriteTo(&buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	raw := buf.String()
	lower := strings.ToLower(raw)
	if !strings.Contains(lower, "content-type: image/png") {
		t.Fatalf("expected inline image/png Content-Type in MIME:\n%s", raw)
	}
	if !strings.Contains(lower, "content-id: <logo@bryfo>") {
		t.Fatalf("expected Content-ID <logo@bryfo> in MIME:\n%s", raw)
	}
	if !strings.Contains(lower, "content-type: application/pdf") || strings.Contains(lower, "x-inject:") {
		t.Fatalf("expected sanitized application/pdf Content-Type without header injection:\n%s", raw)
	}
}

func TestParseRawEmailExtractsCalendarEventFromOtherPartsAndICS(t *testing.T) {
	icsBody := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//Test//Test//EN",
		"METHOD:REQUEST",
		"BEGIN:VEVENT",
		"UID:evt-12345@example.com",
		"DTSTAMP:20261125T090000Z",
		"DTSTART:20261126T100000Z",
		"DTEND:20261126T110000Z",
		"SUMMARY:Architecture Review",
		"LOCATION:Room 42",
		"ORGANIZER;CN=Alice Boss:mailto:alice@example.com",
		"ATTENDEE;CN=Bob Dev;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION:mailto:bob@example.com",
		"STATUS:CONFIRMED",
		"SEQUENCE:2",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	raw := strings.Join([]string{
		"From: Alice <alice@example.com>",
		"To: bob@example.com",
		"Subject: Invitation: Architecture Review",
		"Message-ID: <cal-msg-1@example.com>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/alternative; boundary="calbound"`,
		"",
		"--calbound",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Please join the review.",
		"--calbound",
		`Content-Type: text/calendar; charset=utf-8; method=REQUEST; name="invite.ics"`,
		"Content-Transfer-Encoding: 7bit",
		"",
		icsBody,
		"--calbound--",
	}, "\r\n")

	parsed, err := ParseRawEmail([]byte(raw), time.Now().UTC())
	if err != nil {
		t.Fatalf("ParseRawEmail: %v", err)
	}
	if parsed.CalendarEvent == nil {
		t.Fatal("expected CalendarEvent extracted from text/calendar MIME part")
	}
	ce := parsed.CalendarEvent
	if ce.UID != "evt-12345@example.com" || ce.Method != "REQUEST" || ce.Summary != "Architecture Review" {
		t.Fatalf("unexpected CalendarEvent metadata: %+v", ce)
	}
	if ce.Location != "Room 42" || ce.Organizer != "alice@example.com" || ce.OrganizerCN != "Alice Boss" || ce.Sequence != 2 {
		t.Fatalf("unexpected CalendarEvent organizer/location/seq: %+v", ce)
	}
	if ce.StartAt == nil || ce.EndAt == nil || !ce.EndAt.After(*ce.StartAt) {
		t.Fatalf("expected valid StartAt/EndAt, got start=%v end=%v", ce.StartAt, ce.EndAt)
	}
	if len(ce.Attendees) != 1 || ce.Attendees[0].Email != "bob@example.com" || ce.Attendees[0].Status != "NEEDS-ACTION" {
		t.Fatalf("unexpected CalendarEvent attendees: %+v", ce.Attendees)
	}
}

func TestRecipientLimitAndNormalizePartStat(t *testing.T) {
	svc := &Service{}
	uid := uuid.New()
	if got := svc.effectiveMaxRecipients(context.Background(), uid); got != defaultMaxRecipientsPerMail {
		t.Fatalf("default max recipients = %d, want %d", got, defaultMaxRecipientsPerMail)
	}
	svc.SetDefaultMaxRecipients(10)
	if got := svc.effectiveMaxRecipients(context.Background(), uid); got != 10 {
		t.Fatalf("custom default max recipients = %d, want 10", got)
	}
	svc.SetRecipientLimitChecker(func(_ context.Context, _ uuid.UUID) int { return 3 })

	err := svc.checkRecipientLimit(context.Background(), uid, SendRequest{
		To:  []string{"a@x.com", "b@x.com"},
		Cc:  []string{"c@x.com"},
		Bcc: []string{"d@x.com"},
	})
	if !errors.Is(err, ErrTooManyRecipients) {
		t.Fatalf("expected ErrTooManyRecipients for 4 recipients > 3, got %v", err)
	}

	if st, err := normalizeCalendarPartStat("accept"); err != nil || st != "ACCEPTED" {
		t.Fatalf("normalizeCalendarPartStat(accept) = (%q, %v)", st, err)
	}
	if _, err := normalizeCalendarPartStat("bogus"); err == nil {
		t.Fatal("expected invalid partstat to return error")
	}
}

func TestDeleteBlobKeysPreservesSHA256RefCountCalls(t *testing.T) {
	rec := &recordingBlobStore{}
	svc := &Service{blobs: rec}
	shaKey := "sha256/ab/cd/abcdef"
	legacyKey := "u1/att/old"
	svc.deleteBlobKeys([]string{shaKey, shaKey, legacyKey, legacyKey, ""})
	if len(rec.deleted) != 3 {
		t.Fatalf("expected 3 Delete calls (2 sha256 + 1 deduped legacy), got %v", rec.deleted)
	}
}

type recordingBlobStore struct {
	deleted []string
}

func (r *recordingBlobStore) Put(_, _ string, _ []byte) (string, error) { return "", nil }
func (r *recordingBlobStore) Open(_ string) (io.ReadCloser, error)      { return nil, nil }
func (r *recordingBlobStore) Delete(key string) error {
	r.deleted = append(r.deleted, key)
	return nil
}

func TestExtractCopyUIDMapAndMboxSplitting(t *testing.T) {
	var src, dst imap.UIDSet
	src.AddNum(10, 12)
	dst.AddNum(101, 102)
	m := extractCopyUIDMap(src, dst)
	if len(m) != 2 || m[10] != 101 || m[12] != 102 {
		t.Fatalf("unexpected COPYUID mapping: %+v", m)
	}

	var buf bytes.Buffer
	_, _ = buf.WriteString("From alice@example.com Mon Jan  1 00:00:00 2026\n")
	_, _ = buf.WriteString("Subject: One\n\nHello\n>From escaped line\n\n")
	_, _ = buf.WriteString("From bob@example.com Tue Jan  2 00:00:00 2026\n")
	_, _ = buf.WriteString("Subject: Two\n\nWorld\n")

	msgs := splitMBOXMessages(buf.Bytes(), 100)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 split mbox messages, got %d", len(msgs))
	}
	if !strings.Contains(string(msgs[0]), "\nFrom escaped line\r\n") {
		t.Fatalf("expected >From unescaped in message 1, got:\n%s", string(msgs[0]))
	}

	// IDLEControlEvent JSON roundtrip
	evt := IDLEControlEvent{Action: "watch", UserID: uuid.New(), AccountID: uuid.New()}
	raw, _ := json.Marshal(evt)
	var decoded IDLEControlEvent
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded != evt {
		t.Fatalf("IDLEControlEvent roundtrip failed: %+v err=%v", decoded, err)
	}
}

func TestSendViaSMTPBlocksPrivateServersByDefault(t *testing.T) {
	_, err := SendViaSMTP(context.Background(), SMTPConfig{
		Host:                "127.0.0.1",
		Port:                465,
		Security:            "tls",
		Username:            "u",
		Password:            "p",
		AllowPrivateServers: false,
	}, OutgoingMessage{
		FromEmail: "a@example.com",
		To:        []string{"b@example.com"},
		Subject:   "Test",
		BodyText:  "Hi",
	})
	if err == nil {
		t.Fatal("expected SendViaSMTP to block loopback IP when AllowPrivateServers=false")
	}
}

func TestPureHTMLEmailPopulatesSearchTextAndSanitizesImageSetAndUnclosedURL(t *testing.T) {
	rawHTMLMail := strings.Join([]string{
		"From: Billing Team <billing@example.com>",
		"To: user@example.com",
		"Reply-To: Support Desk <support@example.com>",
		"Subject: Invoice Update",
		"Message-ID: <html-only-1@example.com>",
		"MIME-Version: 1.0",
		"Content-Type: text/html; charset=utf-8",
		"",
		`<html><head><style>` +
			`.hero { background-image: image-set("https://tracker.example/1x.png" 1x, "https://tracker.example/2x.png" 2x); }` +
			`.wk { background: -webkit-image-set(url("javascript:alert(1)") 1x); }` +
			`.eof1 { background: url("https://tracker.example/unclosed-quote; color: red; }` +
			`.eof2 { background: url(javascript:alert(2) }` +
			`</style></head><body>` +
			`<div style="background-image: image-set('https://tracker.example/inline.png' 1x)">Quarterly Revenue Milestone Achieved</div>` +
			`<p style="background: url('https://tracker.example/unclosed">Invoice #INV-99881 is paid.</p>` +
			`</body></html>`,
	}, "\r\n")

	parsed, err := ParseRawEmail([]byte(rawHTMLMail), time.Now().UTC())
	if err != nil {
		t.Fatalf("ParseRawEmail: %v", err)
	}
	lowerSearch := strings.ToLower(parsed.SearchText)
	if !strings.Contains(lowerSearch, "quarterly revenue milestone achieved") || !strings.Contains(lowerSearch, "inv-99881") {
		t.Fatalf("expected HTML-only body indexed in SearchText, got: %q", parsed.SearchText)
	}
	if len(parsed.ReplyTo) != 1 || parsed.ReplyTo[0].Email != "support@example.com" {
		t.Fatalf("expected Reply-To parsed, got: %+v", parsed.ReplyTo)
	}
	lowerHTML := strings.ToLower(parsed.BodyHTML)
	for _, forbidden := range []string{"image-set", "javascript:", "unclosed-quote", "tracker.example/inline.png", "tracker.example/unclosed"} {
		if strings.Contains(lowerHTML, forbidden) {
			t.Fatalf("expected %q stripped from sanitized HTML:\n%s", forbidden, parsed.BodyHTML)
		}
	}
}

func TestBuildSMTPMessageCalendarReplyInlineHeaderSanitizationAndSizeCap(t *testing.T) {
	m, err := BuildSMTPMessage(OutgoingMessage{
		FromName:  "Bob\r\nBcc: attacker@example.com",
		FromEmail: "bob@example.com",
		To:        []string{"alice@example.com"},
		Subject:   "Accepted: Sync\r\nX-Evil: 1",
		BodyText:  "Accepted.",
		Attachments: []OutgoingAttachment{
			{
				Filename:    "invite\r\n.ics",
				ContentType: "text/calendar; method=REPLY; charset=UTF-8",
				Data:        []byte("BEGIN:VCALENDAR\r\nMETHOD:REPLY\r\nEND:VCALENDAR\r\n"),
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildSMTPMessage calendar reply: %v", err)
	}
	var buf bytes.Buffer
	if _, err := m.WriteTo(&buf); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	raw := buf.String()
	lower := strings.ToLower(raw)
	if !strings.Contains(lower, "text/calendar") || !strings.Contains(lower, "method=reply") {
		t.Fatalf("expected text/calendar with method=REPLY preserved in MIME:\n%s", raw)
	}
	if !strings.Contains(lower, "content-disposition: inline") {
		t.Fatalf("expected inline Content-Disposition for iMIP method=REPLY:\n%s", raw)
	}
	if strings.Contains(lower, "\nx-evil:") || strings.Contains(lower, "\nbcc: attacker@example.com") {
		t.Fatalf("expected CRLF control characters stripped from headers:\n%s", raw)
	}

	_, err = BuildSMTPMessage(OutgoingMessage{
		FromEmail: "bob@example.com",
		To:        []string{"alice@example.com"},
		Subject:   "Too big",
		BodyText:  "Oversized attachment",
		Attachments: []OutgoingAttachment{
			{Filename: "part1.bin", ContentType: "application/octet-stream", Data: make([]byte, 15<<20)},
			{Filename: "part2.bin", ContentType: "application/octet-stream", Data: make([]byte, (10<<20)+1)},
		},
	})
	if !errors.Is(err, ErrAttachmentTooLarge) {
		t.Fatalf("expected ErrAttachmentTooLarge when >25 MiB, got %v", err)
	}
}

func TestWalkImportStreamZipAndAntiBombProtections(t *testing.T) {
	// 1. Valid .zip with .eml + .mbox + ignored files
	var validZip bytes.Buffer
	zw := zip.NewWriter(&validZip)
	w1, _ := zw.Create("folder/one.eml")
	_, _ = io.WriteString(w1, "From: a@example.com\r\nTo: b@example.com\r\nSubject: Zip EML\r\n\r\nHello 1\r\n")
	w2, _ := zw.Create("archive/two.mbox")
	_, _ = io.WriteString(w2, "From a@example.com Mon Jan  1 00:00:00 2026\nSubject: M1\n\nBody 1\n\nFrom c@example.com Tue Jan  2 00:00:00 2026\nSubject: M2\n\nBody 2\n")
	wIgnored, _ := zw.Create("notes.txt")
	_, _ = io.WriteString(wIgnored, "ignored metadata")
	wMac, _ := zw.Create("__MACOSX/._one.eml")
	_, _ = io.WriteString(wMac, "appledouble")
	_ = zw.Close()

	count := 0
	if err := walkImportStream(context.Background(), "backup.zip", bytes.NewReader(validZip.Bytes()), 100, func(msgBytes []byte, _ int64, _ bool) error {
		if len(msgBytes) > 0 {
			count++
		}
		return nil
	}); err != nil {
		t.Fatalf("walkImportStream valid zip: %v", err)
	}
	if count != 3 {
		t.Fatalf("expected 3 messages imported from zip (1 eml + 2 mbox), got %d", count)
	}

	// 2. Reject nested .zip by filename
	var nestedZip bytes.Buffer
	nzw := zip.NewWriter(&nestedZip)
	nw, _ := nzw.Create("inner/bomb.zip")
	_, _ = nw.Write([]byte("PK\x03\x04fake"))
	_ = nzw.Close()
	if err := walkImportStream(context.Background(), "nested.zip", bytes.NewReader(nestedZip.Bytes()), 100, func([]byte, int64, bool) error {
		return nil
	}); !errors.Is(err, errImportNestedZip) {
		t.Fatalf("expected errImportNestedZip for nested .zip entry, got %v", err)
	}

	// 3. Reject disguised nested zip by PK magic inside .eml
	var magicZip bytes.Buffer
	mzw := zip.NewWriter(&magicZip)
	mw, _ := mzw.Create("disguised.eml")
	_, _ = mw.Write(validZip.Bytes())
	_ = mzw.Close()
	if err := walkImportStream(context.Background(), "disguised.zip", bytes.NewReader(magicZip.Bytes()), 100, func([]byte, int64, bool) error {
		return nil
	}); !errors.Is(err, errImportNestedZip) {
		t.Fatalf("expected errImportNestedZip for PK magic inside .eml, got %v", err)
	}

	// 4. Reject > 2000 zip entries
	var manyEntriesZip bytes.Buffer
	ezw := zip.NewWriter(&manyEntriesZip)
	for i := 0; i <= maxImportZipEntries; i++ {
		_, _ = ezw.Create(fmt.Sprintf("msg-%04d.txt", i))
	}
	_ = ezw.Close()
	if err := walkImportStream(context.Background(), "too-many.zip", bytes.NewReader(manyEntriesZip.Bytes()), 100, func([]byte, int64, bool) error {
		return nil
	}); !errors.Is(err, errImportTooManyEntries) {
		t.Fatalf("expected errImportTooManyEntries, got %v", err)
	}

	// 5. Deterministic synthetic Message-ID for offline imports lacking Message-ID
	id1 := syntheticOfflineMessageID([]byte("Subject: No ID\r\n\r\nBody"))
	id2 := syntheticOfflineMessageID([]byte("Subject: No ID\r\n\r\nBody"))
	id3 := syntheticOfflineMessageID([]byte("Subject: Different\r\n\r\nBody"))
	if id1 == "" || id1 != id2 || id1 == id3 {
		t.Fatalf("unexpected syntheticOfflineMessageID values: %q vs %q vs %q", id1, id2, id3)
	}
}

func TestInFlightBytesGroupCoalescesConcurrentCalls(t *testing.T) {
	var group inFlightBytesGroup
	var calls atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := group.Do(context.Background(), "att:1", func(_ context.Context) ([]byte, error) {
				calls.Add(1)
				time.Sleep(25 * time.Millisecond)
				return bytes.Repeat([]byte("A"), 64), nil
			})
			if err != nil || len(got) != 64 {
				t.Errorf("unexpected singleflight result len=%d err=%v", len(got), err)
			}
		}()
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 underlying IMAP fetch for 8 concurrent callers, got %d", got)
	}
}

func TestPresetsForLocaleAndSSRFHelpers(t *testing.T) {
	enPresets := PresetsForLocale("en-US")
	if len(enPresets) == 0 {
		t.Fatal("expected non-empty presets")
	}
	for _, p := range enPresets {
		for _, r := range p.Name + p.Hint {
			if unicode.Is(unicode.Han, r) {
				t.Fatalf("expected pure English Name/Hint for locale en-US in preset %q, got Name=%q Hint=%q", p.ID, p.Name, p.Hint)
			}
		}
	}
	zhPresets := PresetsForLocale("zh-CN")
	foundHan := false
	for _, p := range zhPresets {
		for _, r := range p.Hint {
			if unicode.Is(unicode.Han, r) {
				foundHan = true
				break
			}
		}
	}
	if !foundHan {
		t.Fatal("expected Chinese hint text for zh-CN locale")
	}

	u1, _ := url.Parse("https://api.simplelogin.io:443/api/aliases")
	u2, _ := url.Parse("https://api.simplelogin.io/api/v2")
	u3, _ := url.Parse("https://evil.example.com/steal")
	if !isSameHTTPOrigin(u1, u2) {
		t.Fatal("expected implicit :443 and https default port to match same origin")
	}
	if isSameHTTPOrigin(u1, u3) {
		t.Fatal("expected different hostnames not to match origin")
	}

	longBody := []byte(strings.Repeat("secret-error-detail ", 30))
	trunc := truncateErrorBody(longBody, 50)
	if len([]rune(trunc)) > 53 || !strings.HasSuffix(trunc, "...") {
		t.Fatalf("expected truncated error body <= 53 runes, got %q", trunc)
	}
}

func TestMboxSeparatorCtimeValidationAndUltraLongLineEscape(t *testing.T) {
	validSeparators := []string{
		"From alice@example.com Mon Jan  1 00:00:00 2026",
		"From 18293819283@xxx Tue Nov 25 09:30:12 +0000 2026",
		"From MAILER-DAEMON Fri Jul  8 12:08:34 2011 -0700",
		"From bot@example.com 2026-11-26T08:00:00Z",
	}
	for _, line := range validSeparators {
		if !isMboxSeparatorLine(line) {
			t.Errorf("expected valid mbox separator %q", line)
		}
	}

	falsePositives := []string{
		"From next Monday we will ship v2 to production",
		"From Mon to Fri the office is open",
		"From user@example.com hello world",
		"From time to time",
		"From: alice@example.com",
	}
	for _, line := range falsePositives {
		if isMboxSeparatorLine(line) {
			t.Errorf("expected non-separator prose line %q to return false", line)
		}
	}

	// Ensure unescaped prose "From next Monday..." inside body does NOT split one message into two.
	var mboxBuf bytes.Buffer
	_, _ = mboxBuf.WriteString("From alice@example.com Mon Jan  1 00:00:00 2026\n")
	_, _ = mboxBuf.WriteString("Subject: Prose From Test\n\nHi team,\nFrom next Monday we start the rollout.\nThanks!\n")
	msgs := splitMBOXMessages(mboxBuf.Bytes(), 10)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message (no false split on 'From next Monday...'), got %d", len(msgs))
	}
	if !strings.Contains(string(msgs[0]), "From next Monday we start the rollout.") {
		t.Fatalf("expected prose line intact in message body, got:\n%s", string(msgs[0]))
	}

	// Ultra-long single line (>128 KiB, exceeding 64 KiB ReadLine buffer) must be written once without duplication.
	longLine := "From " + strings.Repeat("X", 150*1024)
	rawMsg := "Subject: Long\r\n\r\nHeader ok\r\n" + longLine + "\r\nTail line"
	var escaped bytes.Buffer
	if err := writeMboxEscapedMessage(&escaped, []byte(rawMsg)); err != nil {
		t.Fatalf("writeMboxEscapedMessage ultra-long line: %v", err)
	}
	outStr := escaped.String()
	if strings.Count(outStr, "Subject: Long") != 1 {
		t.Fatalf("expected header written exactly once, got %d copies", strings.Count(outStr, "Subject: Long"))
	}
	if !strings.Contains(outStr, "\n>"+longLine+"\nTail line\n") {
		t.Fatalf("expected >From escaped ultra-long line intact (len=%d)", len(outStr))
	}
}

func TestSynthesizeRichRFC2822MessageAndAllMailGuards(t *testing.T) {
	raw := synthesizeRichRFC2822Message(
		"Alice", "alice@example.com",
		[]Address{{Email: "bob@example.com"}},
		[]Address{{Email: "cc@example.com"}},
		"GDPR Export Multipart",
		"gdpr-1@example.com",
		"parent-1@example.com",
		[]string{"root-1@example.com", "parent-1@example.com"},
		time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC),
		"Plain fallback",
		"<p>Rich <b>HTML</b> body</p>",
		[]OutgoingAttachment{
			{Filename: "spec.txt", ContentType: "text/plain", Data: []byte("Spec attachment payload")},
		},
	)
	parsed, err := ParseRawEmail(raw, time.Now().UTC())
	if err != nil {
		t.Fatalf("ParseRawEmail on synthesized multipart MIME: %v", err)
	}
	if parsed.Subject != "GDPR Export Multipart" || !strings.Contains(parsed.BodyHTML, "<b>HTML</b>") {
		t.Fatalf("unexpected parsed synthesized email: subj=%q html=%q", parsed.Subject, parsed.BodyHTML)
	}
	if len(parsed.Attachments) != 1 || parsed.Attachments[0].Filename != "spec.txt" || string(parsed.Attachments[0].Content) != "Spec attachment payload" {
		t.Fatalf("unexpected parsed synthesized attachments: %+v", parsed.Attachments)
	}

	// Virtual \All detection vs regular Archive folder
	if !IsAllMailFolder("[Gmail]/All Mail", nil) || !IsAllMailFolder("[Gmail]/所有邮件", nil) || !IsAllMailFolder("Anything", []imap.MailboxAttr{imap.MailboxAttrAll}) {
		t.Fatal("expected Gmail All Mail / \\All attribute detected as IsAllMailFolder")
	}
	if IsAllMailFolder("Archive", []imap.MailboxAttr{imap.MailboxAttrArchive}) {
		t.Fatal("regular Archive mailbox must not be marked IsAllMailFolder")
	}

	// Outbound guard & emergency read-only checks
	svc := NewService(nil, nil, nil, nil, nil, nil)
	svc.SetEmergencyReadOnlyChecker(func(_ context.Context) bool { return true })
	if err := svc.ExecuteIMAPWriteback(context.Background(), uuid.New(), "mark_read", []IMAPSyncTarget{{UID: 1}}, ""); !errors.Is(err, ErrEmergencyReadOnly) {
		t.Fatalf("expected ErrEmergencyReadOnly from ExecuteIMAPWriteback, got %v", err)
	}
	svc.SetEmergencyReadOnlyChecker(func(_ context.Context) bool { return false })
	svc.SetOutboundSendGuard(func(_ context.Context, _ uuid.UUID, rcpt int) error {
		if rcpt > 0 {
			return ErrOutboundSMTPPaused
		}
		return nil
	})
	if _, err := svc.SendEmail(context.Background(), uuid.New(), SendRequest{To: []string{"a@b.com"}}); !errors.Is(err, ErrOutboundSMTPPaused) {
		t.Fatalf("expected ErrOutboundSMTPPaused from SendEmail guard, got %v", err)
	}

	// inFlightBytesGroup defensive slice clone check
	var grp inFlightBytesGroup
	b1, _ := grp.Do(context.Background(), "k", func(_ context.Context) ([]byte, error) { return []byte("immutable"), nil })
	b1[0] = 'X'
	b2, _ := grp.Do(context.Background(), "k", func(_ context.Context) ([]byte, error) { return []byte("immutable"), nil })
	if string(b2) != "immutable" {
		t.Fatalf("expected defensive byte slice clone, got %q", string(b2))
	}

	// Concurrent .zip import semaphore caps at 2 slots and honors context cancellation
	rel1, err1 := acquireZipImportSlot(context.Background())
	rel2, err2 := acquireZipImportSlot(context.Background())
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected error acquiring 2 zip slots: %v %v", err1, err2)
	}
	defer rel1()
	defer rel2()
	shortCtx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()
	if _, err3 := acquireZipImportSlot(shortCtx); !errors.Is(err3, context.DeadlineExceeded) {
		t.Fatalf("expected 3rd concurrent zip slot to block until context deadline, got %v", err3)
	}
}
