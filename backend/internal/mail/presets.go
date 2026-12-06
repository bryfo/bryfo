package mail

import (
	"slices"
	"strings"

	"github.com/emersion/go-imap/v2"
)

type ProviderPreset struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	NameEN          string `json:"name_en,omitempty"`
	IMAPHost        string `json:"imap_host"`
	IMAPPort        int    `json:"imap_port"`
	IMAPSecurity    string `json:"imap_security"`
	SMTPHost        string `json:"smtp_host"`
	SMTPPort        int    `json:"smtp_port"`
	SMTPSecurity    string `json:"smtp_security"`
	ServerSavesSent bool   `json:"server_saves_sent"`
	DefaultColor    string `json:"default_color"`
	Hint            string `json:"hint"`
	HintEN          string `json:"hint_en,omitempty"`
}

var BuiltinPresets = []ProviderPreset{
	{
		ID:              "gmail",
		Name:            "Gmail",
		NameEN:          "Gmail",
		IMAPHost:        "imap.gmail.com",
		IMAPPort:        993,
		IMAPSecurity:    "tls",
		SMTPHost:        "smtp.gmail.com",
		SMTPPort:        465,
		SMTPSecurity:    "tls",
		ServerSavesSent: true,
		DefaultColor:    "#ef4444",
		Hint:            "可使用上方 Google OAuth 一键连接，或在 Google 账号开启两步验证后生成 16 位应用专用密码（App Password）。",
		HintEN:          "Connect via Google OAuth above, or enable 2-Step Verification in your Google Account and generate a 16-character App Password.",
	},
	{
		ID:              "larksuite",
		Name:            "LarkSuite (飞书国际版)",
		NameEN:          "LarkSuite",
		IMAPHost:        "imap.larksuite.com",
		IMAPPort:        993,
		IMAPSecurity:    "tls",
		SMTPHost:        "smtp.larksuite.com",
		SMTPPort:        465,
		SMTPSecurity:    "tls",
		ServerSavesSent: true,
		DefaultColor:    "#3b82f6",
		Hint:            "在飞书邮箱网页设置中开启 IMAP/SMTP 并生成第三方客户端专用密码，用户名填完整企业邮箱。",
		HintEN:          "Enable IMAP/SMTP in Lark Mail web settings, generate a dedicated third-party client password, and use your full work email as username.",
	},
	{
		ID:              "qq",
		Name:            "QQ 邮箱",
		NameEN:          "QQ Mail",
		IMAPHost:        "imap.qq.com",
		IMAPPort:        993,
		IMAPSecurity:    "tls",
		SMTPHost:        "smtp.qq.com",
		SMTPPort:        465,
		SMTPSecurity:    "tls",
		ServerSavesSent: false,
		DefaultColor:    "#f59e0b",
		Hint:            "在 QQ 邮箱网页版 设置 → 账户 中开启 IMAP/SMTP 获取 16 位授权码，并将收取选项设为「全部」。",
		HintEN:          "Enable IMAP/SMTP in QQ Mail web Settings -> Accounts to obtain a 16-character authorization code, and set sync range to All.",
	},
	{
		ID:              "netease163",
		Name:            "网易 163 邮箱",
		NameEN:          "NetEase 163 Mail",
		IMAPHost:        "imap.163.com",
		IMAPPort:        993,
		IMAPSecurity:    "tls",
		SMTPHost:        "smtp.163.com",
		SMTPPort:        465,
		SMTPSecurity:    "tls",
		ServerSavesSent: true,
		DefaultColor:    "#dc2626",
		Hint:            "在 163 网页版 设置 → POP3/SMTP/IMAP 中开启 IMAP/SMTP 获取客户端授权密码，将收取范围设为「全部」；如遇 Unsafe Login 请在网易安全中心解除陌生 IP 拦截。",
		HintEN:          "Enable IMAP/SMTP in NetEase 163 web Settings -> POP3/SMTP/IMAP, use a client authorization password, set sync range to All, and approve new-IP access if Unsafe Login appears.",
	},
	{
		ID:              "icloud",
		Name:            "iCloud Mail",
		NameEN:          "iCloud Mail",
		IMAPHost:        "imap.mail.me.com",
		IMAPPort:        993,
		IMAPSecurity:    "tls",
		SMTPHost:        "smtp.mail.me.com",
		SMTPPort:        587,
		SMTPSecurity:    "starttls",
		ServerSavesSent: true,
		DefaultColor:    "#06b6d4",
		Hint:            "需在 appleid.apple.com 生成 App 专用密码。",
		HintEN:          "Generate an app-specific password at appleid.apple.com.",
	},
	{
		ID:              "outlook",
		Name:            "Outlook / Microsoft 365",
		NameEN:          "Outlook / Microsoft 365",
		IMAPHost:        "outlook.office365.com",
		IMAPPort:        993,
		IMAPSecurity:    "tls",
		SMTPHost:        "smtp.office365.com",
		SMTPPort:        587,
		SMTPSecurity:    "starttls",
		ServerSavesSent: true,
		DefaultColor:    "#2563eb",
		Hint:            "企业或个人 Outlook 邮箱；若已强制开启现代认证，请优先使用上方 Microsoft OAuth 一键连接。",
		HintEN:          "Personal or Microsoft 365 mailbox; if Modern Authentication is enforced, connect via Microsoft OAuth above.",
	},
	{
		ID:              "custom",
		Name:            "自定义 IMAP / SMTP",
		NameEN:          "Custom IMAP / SMTP",
		IMAPHost:        "",
		IMAPPort:        993,
		IMAPSecurity:    "tls",
		SMTPHost:        "",
		SMTPPort:        465,
		SMTPSecurity:    "tls",
		ServerSavesSent: false,
		DefaultColor:    "#8b5cf6",
		Hint:            "手动填写任意标准 IMAP 与 SMTP 服务器地址和端口。",
		HintEN:          "Manually enter any standard IMAP and SMTP server hostnames and ports.",
	},
}

// PresetsForLocale returns a copy of BuiltinPresets with Name and Hint localized for the requested locale.
func PresetsForLocale(locale string) []ProviderPreset {
	useZH := strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "zh")
	out := make([]ProviderPreset, len(BuiltinPresets))
	for i, p := range BuiltinPresets {
		if !useZH {
			if p.NameEN != "" {
				p.Name = p.NameEN
			}
			if p.HintEN != "" {
				p.Hint = p.HintEN
			}
		}
		out[i] = p
	}
	return out
}

func FindPreset(id string) (ProviderPreset, bool) {
	for _, p := range BuiltinPresets {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderPreset{}, false
}

func DetectFolderRole(remotePath string, attrs []imap.MailboxAttr) string {
	for _, attr := range attrs {
		switch attr {
		case imap.MailboxAttrSent:
			return "sent"
		case imap.MailboxAttrDrafts:
			return "drafts"
		case imap.MailboxAttrTrash:
			return "trash"
		case imap.MailboxAttrJunk:
			return "spam"
		case imap.MailboxAttrArchive, imap.MailboxAttrAll:
			return "archive"
		case imap.MailboxAttrFlagged:
			return "starred"
		}
	}

	lower := strings.ToLower(strings.TrimSpace(remotePath))
	switch {
	case lower == "inbox":
		return "inbox"
	case strings.Contains(lower, "sent") || strings.Contains(remotePath, "已发送"):
		return "sent"
	case strings.Contains(lower, "draft") || strings.Contains(remotePath, "草稿"):
		return "drafts"
	case strings.Contains(lower, "trash") || strings.Contains(lower, "deleted") || strings.Contains(lower, "bin") || strings.Contains(remotePath, "已删除") || strings.Contains(remotePath, "废纸篓"):
		return "trash"
	case strings.Contains(lower, "spam") || strings.Contains(lower, "junk") || strings.Contains(remotePath, "垃圾"):
		return "spam"
	case strings.Contains(lower, "archive") || strings.Contains(lower, "all mail") || strings.Contains(remotePath, "归档") || strings.Contains(remotePath, "所有邮件"):
		return "archive"
	case strings.Contains(lower, "starred") || strings.Contains(remotePath, "星标"):
		return "starred"
	default:
		return "custom"
	}
}

// IsAllMailFolder detects virtual "All Mail" superset mailboxes (RFC 6154 \All or Gmail All Mail paths)
// that mirror messages already present in INBOX/Sent/Trash/Spam.
func IsAllMailFolder(remotePath string, attrs []imap.MailboxAttr) bool {
	if slices.Contains(attrs, imap.MailboxAttrAll) {
		return true
	}
	trimmed := strings.TrimSpace(remotePath)
	lower := strings.ToLower(trimmed)
	switch lower {
	case "[gmail]/all mail", "[gmail]/所有邮件", "[google mail]/all mail", "[google mail]/所有邮件":
		return true
	}
	return strings.HasSuffix(lower, "/all mail") || strings.HasSuffix(trimmed, "/所有邮件")
}
