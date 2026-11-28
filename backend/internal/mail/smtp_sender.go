package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"mime"
	"net"
	"strings"
	"time"

	"bryfo/internal/netguard"

	"github.com/google/uuid"
	"github.com/microcosm-cc/bluemonday"
	gomail "github.com/wneessen/go-mail"
)

type OutgoingAttachment struct {
	Filename    string
	ContentType string
	ContentID   string
	IsInline    bool
	Data        []byte
}

type OutgoingMessage struct {
	FromName    string
	FromEmail   string
	To          []string
	Cc          []string
	Bcc         []string
	Subject     string
	BodyHTML    string
	BodyText    string
	InReplyTo   string
	References  []string
	Attachments []OutgoingAttachment
}

type SMTPConfig struct {
	Host                string
	Port                int
	Security            string // tls | starttls
	AuthType            string // password | xoauth2_google | xoauth2_microsoft
	Username            string
	Password            string // password 或 XOAUTH2 access_token
	AllowPrivateServers bool
	TLSServerName       string
	DialContext         func(ctx context.Context, network, addr string) (net.Conn, error)
}

type SendResult struct {
	RFCMessageID string
	RawMIME      []byte
	MessageID    uuid.UUID
	ThreadID     uuid.UUID
	Attachments  []OutgoingAttachment
}

const maxTotalOutgoingAttachmentBytes int64 = 25 << 20 // 25 MiB cumulative attachment cap

func sanitizeSMTPHeaderParam(raw string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(raw))
}

func sanitizeAttachmentContentType(raw string) (string, bool) {
	if idx := strings.IndexAny(raw, "\r\n\x00"); idx >= 0 {
		raw = raw[:idx]
	}
	mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil || mediaType == "" {
		return "application/octet-stream", false
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if mediaType == "text/calendar" {
		var extras []string
		hasMethod := false
		if rawMethod := strings.ToUpper(strings.TrimSpace(params["method"])); rawMethod != "" {
			switch rawMethod {
			case "PUBLISH", "REQUEST", "REPLY", "ADD", "CANCEL", "REFRESH", "COUNTER", "DECLINECOUNTER":
				extras = append(extras, "method="+rawMethod)
				hasMethod = true
			}
		}
		charset := strings.TrimSpace(params["charset"])
		if charset == "" && hasMethod {
			charset = "UTF-8"
		}
		if strings.EqualFold(charset, "utf-8") {
			extras = append(extras, "charset=UTF-8")
		}
		if len(extras) > 0 {
			return mediaType + "; " + strings.Join(extras, "; "), hasMethod
		}
	}
	return mediaType, false
}

// BuildSMTPMessage constructs a RFC 2046 compliant MIME message:
// text/plain is placed first and text/html second as the preferred alternative (§5.1.4).
func BuildSMTPMessage(msg OutgoingMessage) (*gomail.Msg, error) {
	if len(msg.To) == 0 && len(msg.Cc) == 0 && len(msg.Bcc) == 0 {
		return nil, fmt.Errorf("mail.SendViaSMTP: at least one recipient is required")
	}

	var totalAttBytes int64
	for _, att := range msg.Attachments {
		totalAttBytes += int64(len(att.Data))
		if totalAttBytes > maxTotalOutgoingAttachmentBytes {
			return nil, ErrAttachmentTooLarge
		}
	}

	m := gomail.NewMsg()
	cleanFromName := sanitizeSMTPHeaderParam(msg.FromName)
	cleanFromEmail := sanitizeSMTPHeaderParam(msg.FromEmail)
	if cleanFromName != "" {
		if err := m.FromFormat(cleanFromName, cleanFromEmail); err != nil {
			return nil, fmt.Errorf("mail.SendViaSMTP: set from: %w", err)
		}
	} else {
		if err := m.From(cleanFromEmail); err != nil {
			return nil, fmt.Errorf("mail.SendViaSMTP: set from: %w", err)
		}
	}

	if len(msg.To) > 0 {
		if err := m.To(msg.To...); err != nil {
			return nil, fmt.Errorf("mail.SendViaSMTP: set to: %w", err)
		}
	}
	if len(msg.Cc) > 0 {
		if err := m.Cc(msg.Cc...); err != nil {
			return nil, fmt.Errorf("mail.SendViaSMTP: set cc: %w", err)
		}
	}
	if len(msg.Bcc) > 0 {
		if err := m.Bcc(msg.Bcc...); err != nil {
			return nil, fmt.Errorf("mail.SendViaSMTP: set bcc: %w", err)
		}
	}

	m.Subject(sanitizeSMTPHeaderParam(msg.Subject))
	m.SetMessageID()
	m.SetDate()

	if msg.InReplyTo != "" {
		m.SetGenHeader("In-Reply-To", "<"+strings.Trim(sanitizeSMTPHeaderParam(msg.InReplyTo), "<>")+">")
	}
	if len(msg.References) > 0 {
		refs := make([]string, 0, len(msg.References))
		for _, r := range msg.References {
			cleanRef := strings.Trim(sanitizeSMTPHeaderParam(r), "<>")
			if cleanRef != "" {
				refs = append(refs, "<"+cleanRef+">")
			}
		}
		if len(refs) > 0 {
			m.SetGenHeader("References", strings.Join(refs, " "))
		}
	}

	// RFC 2046 §5.1.4: alternatives must be ordered from least faithful (text/plain)
	// to most faithful (text/html) so clients display HTML by default.
	if msg.BodyHTML != "" {
		plain := strings.TrimSpace(msg.BodyText)
		if plain == "" {
			plain = strings.TrimSpace(bluemonday.StrictPolicy().Sanitize(styleTagStrip.ReplaceAllString(msg.BodyHTML, " ")))
		}
		if plain != "" {
			m.SetBodyString(gomail.TypeTextPlain, plain)
			m.AddAlternativeString(gomail.TypeTextHTML, msg.BodyHTML)
		} else {
			m.SetBodyString(gomail.TypeTextHTML, msg.BodyHTML)
		}
	} else {
		m.SetBodyString(gomail.TypeTextPlain, msg.BodyText)
	}

	for _, att := range msg.Attachments {
		var fileOpts []gomail.FileOption
		ctype, hasCalendarMethod := sanitizeAttachmentContentType(att.ContentType)
		if ctype != "" {
			fileOpts = append(fileOpts, gomail.WithFileContentType(gomail.ContentType(ctype)))
		}
		if cid := strings.Trim(sanitizeSMTPHeaderParam(att.ContentID), "<>"); cid != "" {
			fileOpts = append(fileOpts, gomail.WithFileContentID("<"+cid+">"))
		}
		cleanFilename := sanitizeSMTPHeaderParam(att.Filename)
		if cleanFilename == "" {
			cleanFilename = "attachment.bin"
		}
		if att.IsInline || hasCalendarMethod {
			if err := m.EmbedReader(cleanFilename, bytes.NewReader(att.Data), fileOpts...); err != nil {
				return nil, fmt.Errorf("mail.SendViaSMTP: embed %q: %w", cleanFilename, err)
			}
		} else {
			if err := m.AttachReader(cleanFilename, bytes.NewReader(att.Data), fileOpts...); err != nil {
				return nil, fmt.Errorf("mail.SendViaSMTP: attach %q: %w", cleanFilename, err)
			}
		}
	}
	return m, nil
}

func SendViaSMTP(ctx context.Context, cfg SMTPConfig, msg OutgoingMessage) (*SendResult, error) {
	m, err := BuildSMTPMessage(msg)
	if err != nil {
		return nil, err
	}

	baseDial := cfg.DialContext
	if baseDial == nil {
		if err := netguard.ValidateHostPort(ctx, cfg.Host, cfg.Port, cfg.AllowPrivateServers); err != nil {
			return nil, fmt.Errorf("mail.SendViaSMTP: invalid smtp target %s:%d: %w", cfg.Host, cfg.Port, err)
		}
		baseDial = netguard.NewSafeDialContext(15*time.Second, cfg.AllowPrivateServers)
	}

	authMethod := gomail.SMTPAuthPlain
	if cfg.AuthType == "xoauth2_google" || cfg.AuthType == "xoauth2_microsoft" {
		authMethod = gomail.SMTPAuthXOAUTH2
	}
	opts := []gomail.Option{
		gomail.WithPort(cfg.Port),
		gomail.WithSMTPAuth(authMethod),
		gomail.WithUsername(cfg.Username),
		gomail.WithPassword(cfg.Password),
		gomail.WithTimeout(30 * time.Second),
	}
	sni := strings.TrimSpace(cfg.TLSServerName)
	if sni == "" {
		sni = cfg.Host
	}
	if cfg.Security == "starttls" {
		opts = append(opts,
			gomail.WithTLSPolicy(gomail.TLSMandatory),
			gomail.WithTLSConfig(&tls.Config{
				ServerName: sni,
				MinVersion: tls.VersionTLS12,
			}),
			gomail.WithDialContextFunc(baseDial),
		)
	} else {
		// go-mail bypasses its internal tls.Dialer when WithDialContextFunc is set,
		// so implicit TLS (port 465) must wrap the safe connection in tls.Client explicitly.
		tlsDial := func(dCtx context.Context, network, addr string) (net.Conn, error) {
			rawConn, err := baseDial(dCtx, network, addr)
			if err != nil {
				return nil, err
			}
			tlsConn := tls.Client(rawConn, &tls.Config{
				ServerName: sni,
				MinVersion: tls.VersionTLS12,
			})
			if err := tlsConn.HandshakeContext(dCtx); err != nil {
				_ = rawConn.Close()
				return nil, err
			}
			return tlsConn, nil
		}
		opts = append(opts,
			gomail.WithSSL(),
			gomail.WithDialContextFunc(tlsDial),
		)
	}

	client, err := gomail.NewClient(cfg.Host, opts...)
	if err != nil {
		return nil, fmt.Errorf("mail.SendViaSMTP: new client %s:%d: %w", cfg.Host, cfg.Port, err)
	}
	if err := client.DialAndSendWithContext(ctx, m); err != nil {
		return nil, fmt.Errorf("mail.SendViaSMTP: send via %s:%d: %w", cfg.Host, cfg.Port, err)
	}

	var raw bytes.Buffer
	if _, err := m.WriteTo(&raw); err != nil {
		return nil, fmt.Errorf("mail.SendViaSMTP: serialize mime: %w", err)
	}
	msgID := ""
	if hdrs := m.GetGenHeader("Message-ID"); len(hdrs) > 0 {
		msgID = NormalizeMessageID(hdrs[0])
	}
	return &SendResult{
		RFCMessageID: msgID,
		RawMIME:      raw.Bytes(),
		Attachments:  msg.Attachments,
	}, nil
}
