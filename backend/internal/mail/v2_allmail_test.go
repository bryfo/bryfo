package mail

import (
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestIsAllMailFolderDetection(t *testing.T) {
	if !IsAllMailFolder("[Gmail]/All Mail", nil) {
		t.Fatal("expected [Gmail]/All Mail to be detected as All Mail")
	}
	if !IsAllMailFolder("[Gmail]/所有邮件", nil) {
		t.Fatal("expected [Gmail]/所有邮件 to be detected as All Mail")
	}
	if !IsAllMailFolder("[Google Mail]/All Mail", nil) {
		t.Fatal("expected [Google Mail]/All Mail to be detected as All Mail")
	}
	if !IsAllMailFolder("CustomAll", []imap.MailboxAttr{imap.MailboxAttrAll}) {
		t.Fatal("expected RFC6154 \\All attribute to be detected as All Mail")
	}
	if IsAllMailFolder("Archive", []imap.MailboxAttr{imap.MailboxAttrArchive}) {
		t.Fatal("standard Archive folder must NOT be marked as All Mail")
	}
	if IsAllMailFolder("INBOX", nil) || IsAllMailFolder("Sent", []imap.MailboxAttr{imap.MailboxAttrSent}) {
		t.Fatal("INBOX/Sent must NOT be marked as All Mail")
	}
}
