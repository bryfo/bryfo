package mail

import (
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestDeriveThreadKeyAndNormalizeSubject(t *testing.T) {
	emptyRefs := ParseReferences("")
	if emptyRefs == nil || len(emptyRefs) != 0 {
		t.Fatalf("ParseReferences empty must return non-nil empty slice for pgx NOT NULL text[], got %#v", emptyRefs)
	}

	refs := ParseReferences("<root@a.com> <reply1@b.com>")
	if len(refs) != 2 || refs[0] != "root@a.com" {
		t.Fatalf("unexpected refs: %+v", refs)
	}

	key := DeriveThreadKey("reply2@c.com", "reply1@b.com", refs, "Re: 回复：项目排期")
	if key != "msg:root@a.com" {
		t.Fatalf("expected root ref key, got %q", key)
	}

	subjKey := DeriveThreadKey("", "", nil, "Re: 转发: 回复：Q4 预算确认")
	if subjKey != "subj:q4 预算确认" {
		t.Fatalf("expected normalized subject key, got %q", subjKey)
	}
}

func TestDetectFolderRole(t *testing.T) {
	cases := []struct {
		path  string
		attrs []imap.MailboxAttr
		want  string
	}{
		{"INBOX", nil, "inbox"},
		{"[Gmail]/Sent Mail", []imap.MailboxAttr{imap.MailboxAttrSent}, "sent"},
		{"已发送", nil, "sent"},
		{"草稿箱", nil, "drafts"},
		{"垃圾邮件", nil, "spam"},
		{"已删除", nil, "trash"},
		{"Archive", []imap.MailboxAttr{imap.MailboxAttrArchive}, "archive"},
		{"Work/Invoices", nil, "custom"},
	}
	for _, tc := range cases {
		if got := DetectFolderRole(tc.path, tc.attrs); got != tc.want {
			t.Errorf("DetectFolderRole(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
