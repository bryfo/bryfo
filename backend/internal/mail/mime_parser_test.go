package mail

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestParseRawEmailXSSSanitizationAndUTF8(t *testing.T) {
	raw := strings.Join([]string{
		"From: =?UTF-8?B?5byg5LiJ?= <zhangsan@example.com>",
		"To: me@example.com",
		"Subject: =?UTF-8?B?5rWL6K+V56Gu6K6k?=",
		"Message-ID: <msg-001@example.com>",
		"MIME-Version: 1.0",
		"Content-Type: text/html; charset=utf-8",
		"",
		`<p>你好世界</p><script>alert("xss")</script><img src="https://example.com/a.png" onerror="evil()">`,
	}, "\r\n")

	parsed, err := ParseRawEmail([]byte(raw), time.Now())
	if err != nil {
		t.Fatalf("ParseRawEmail: %v", err)
	}
	if parsed.From.Name != "张三" || parsed.From.Email != "zhangsan@example.com" {
		t.Fatalf("unexpected from: %+v", parsed.From)
	}
	if parsed.Subject != "测试确认" {
		t.Fatalf("unexpected subject: %q", parsed.Subject)
	}
	if parsed.RFCMessageID != "msg-001@example.com" {
		t.Fatalf("unexpected message-id: %q", parsed.RFCMessageID)
	}
	if strings.Contains(parsed.BodyHTML, "<script") || strings.Contains(parsed.BodyHTML, "onerror") {
		t.Fatalf("XSS payload leaked in BodyHTML: %s", parsed.BodyHTML)
	}
	if !strings.Contains(parsed.BodyHTML, "你好世界") {
		t.Fatalf("expected Chinese body preserved, got: %s", parsed.BodyHTML)
	}
}

func TestParseRawEmailGBKCharset(t *testing.T) {
	gbkBody, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("来自 QQ 邮箱的中文正文"))
	if err != nil {
		t.Fatalf("encode gbk: %v", err)
	}
	var buf bytes.Buffer
	buf.WriteString("From: qq@qq.com\r\n")
	buf.WriteString("To: me@example.com\r\n")
	buf.WriteString("Subject: GBK Test\r\n")
	buf.WriteString("MIME-Version: 1.0\r\n")
	buf.WriteString("Content-Type: text/plain; charset=gb18030\r\n\r\n")
	buf.Write(gbkBody)

	parsed, err := ParseRawEmail(buf.Bytes(), time.Now())
	if err != nil {
		t.Fatalf("ParseRawEmail gbk: %v", err)
	}
	if !strings.Contains(parsed.BodyText, "来自 QQ 邮箱的中文正文") {
		t.Fatalf("expected decoded GB18030 text, got %q", parsed.BodyText)
	}
}
