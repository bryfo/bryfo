package privacy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
)

var knownSecretPrefixes = []string{
	"sk-ant-api03-",
	"sk-or-v1-",
	"sk-proj-",
	"github_pat_",
	"sk-live_",
	"sk-test_",
	"pk_live_",
	"pk_test_",
	"rk_live_",
	"rk_test_",
	"glpat-",
	"xoxb-",
	"xoxa-",
	"xoxp-",
	"xoxr-",
	"xoxs-",
	"ghp_",
	"gho_",
	"ghu_",
	"ghs_",
	"ghr_",
	"AKIA",
	"ASIA",
	"AIza",
	"sk-",
	"SG.",
	"re_",
	"hf_",
}

func detectKnownSecretPrefix(s string) string {
	for _, p := range knownSecretPrefixes {
		if strings.HasPrefix(s, p) {
			return p
		}
	}
	return ""
}

func stripKnownSecretPrefix(s string) string {
	if p := detectKnownSecretPrefix(s); p != "" {
		return s[len(p):]
	}
	return s
}

// hmacStream 提供基于 (salt, domain, attempt) 的确定性字节流。
type hmacStream struct {
	salt    []byte
	seed    []byte
	counter uint32
	buf     []byte
	pos     int
}

func newHMACStream(salt []byte, tag, input string, attempt int) *hmacStream {
	seed := []byte(fmt.Sprintf("%s\x00%s\x00%d", tag, input, attempt))
	return &hmacStream{salt: salt, seed: seed}
}

func (hs *hmacStream) nextByte() byte {
	if hs.pos >= len(hs.buf) {
		mac := hmac.New(sha256.New, hs.salt)
		mac.Write(hs.seed)
		var cbuf [4]byte
		binary.BigEndian.PutUint32(cbuf[:], hs.counter)
		mac.Write(cbuf[:])
		hs.buf = mac.Sum(nil)
		hs.pos = 0
		hs.counter++
	}
	b := hs.buf[hs.pos]
	hs.pos++
	return b
}

func (hs *hmacStream) nextInt(n int) int {
	if n <= 1 {
		return 0
	}
	v := uint32(hs.nextByte())<<8 | uint32(hs.nextByte())
	return int(v % uint32(n))
}

const (
	alphabetLower    = "abcdefghijklmnopqrstuvwxyz"
	alphabetUpper    = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	alphabetDigits   = "0123456789"
	alphabetAlnumLow = "abcdefghijklmnopqrstuvwxyz0123456789"
	alphabetBase64   = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	alphabetB64URL   = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
)

func generatePlaceholder(salt []byte, kind, original string, attempt int) string {
	hs := newHMACStream(salt, "placeholder:"+kind, original, attempt)
	var suffix [8]byte
	for i := 0; i < 8; i++ {
		suffix[i] = alphabetAlnumLow[hs.nextInt(len(alphabetAlnumLow))]
	}
	return fmt.Sprintf("{{%s_%s}}", normalizeKind(kind), string(suffix[:]))
}

func generateObfuscated(salt []byte, kind, original string, domainMap map[string]string, attempt int) string {
	switch kind {
	case KindEmail:
		return obfuscateEmail(salt, original, domainMap, attempt)
	case KindPhone:
		return obfuscatePhone(salt, original, attempt)
	case KindIDCard:
		return obfuscateIDCard(salt, original, attempt)
	case KindBankCard:
		return obfuscateBankCard(salt, original, attempt)
	case KindOTP:
		return obfuscateOTP(salt, original, attempt)
	case KindSecret:
		return obfuscateSecret(salt, original, attempt)
	case KindIP:
		return obfuscateIP(salt, original, attempt)
	default:
		return obfuscateCustom(salt, kind, original, attempt)
	}
}

func obfuscateEmail(salt []byte, original string, domainMap map[string]string, attempt int) string {
	local, domain, ok := strings.Cut(original, "@")
	if !ok {
		return generatePlaceholder(salt, KindEmail, original, attempt)
	}
	hs := newHMACStream(salt, "email:local", strings.ToLower(original), attempt)
	var lb strings.Builder
	lb.Grow(len(local))
	for i := 0; i < len(local); i++ {
		c := local[i]
		switch {
		case c >= 'a' && c <= 'z':
			lb.WriteByte(alphabetLower[hs.nextInt(len(alphabetLower))])
		case c >= 'A' && c <= 'Z':
			lb.WriteByte(alphabetLower[hs.nextInt(len(alphabetLower))])
		case c >= '0' && c <= '9':
			lb.WriteByte(alphabetDigits[hs.nextInt(len(alphabetDigits))])
		case c == '.' || c == '_' || c == '-' || c == '+':
			lb.WriteByte(c)
		default:
			lb.WriteByte(alphabetLower[hs.nextInt(len(alphabetLower))])
		}
	}
	obfLocal := lb.String()
	// 防止首尾点或连续点
	obfLocal = strings.Trim(obfLocal, ".")
	if obfLocal == "" {
		obfLocal = "user"
	}

	domKey := strings.ToLower(domain)
	obfDomain, exists := domainMap[domKey]
	if !exists || attempt > 0 {
		dhs := newHMACStream(salt, "email:domain", domKey, attempt)
		labels := strings.Split(domKey, ".")
		// 保留域结构并使用 RFC 2606 保留顶级域 .invalid，杜绝撞真邮箱
		outLabels := make([]string, 0, len(labels))
		count := len(labels) - 1
		if count < 1 {
			count = 1
		}
		for i := 0; i < count; i++ {
			lLen := len(labels[i])
			if lLen < 4 {
				lLen = 5
			}
			if lLen > 10 {
				lLen = 8
			}
			var seg strings.Builder
			for j := 0; j < lLen; j++ {
				seg.WriteByte(alphabetLower[dhs.nextInt(len(alphabetLower))])
			}
			outLabels = append(outLabels, seg.String())
		}
		outLabels = append(outLabels, "invalid")
		obfDomain = strings.Join(outLabels, ".")
		if attempt == 0 && domainMap != nil {
			domainMap[domKey] = obfDomain
		}
	}
	return obfLocal + "@" + obfDomain
}

func obfuscatePhone(salt []byte, original string, attempt int) string {
	hs := newHMACStream(salt, "phone", original, attempt)
	digits := extractDigits(original)

	// 决定保留多少位前缀数字：
	// - 中国大陆 11 位：保留前 3 位号段，替换后 8 位
	// - +86 / 86 开头 13 位：保留 86 + 前 3 位号段（5 位），替换后 8 位
	// - 国际 E.164：保留国家码与区号前段，至少替换后 6 位
	keepDigits := 3
	if strings.HasPrefix(original, "+") {
		if strings.HasPrefix(digits, "86") && len(digits) == 13 {
			keepDigits = 5
		} else {
			keepDigits = len(digits) - 7
			if keepDigits < 2 {
				keepDigits = 2
			}
			if keepDigits > 5 {
				keepDigits = 5
			}
		}
	} else if strings.HasPrefix(digits, "86") && len(digits) == 13 {
		keepDigits = 5
	} else if len(digits) == 11 {
		keepDigits = 3
	}

	var out strings.Builder
	out.Grow(len(original))
	digitIdx := 0
	for i := 0; i < len(original); i++ {
		c := original[i]
		if c >= '0' && c <= '9' {
			if digitIdx < keepDigits {
				out.WriteByte(c)
			} else {
				out.WriteByte(alphabetDigits[hs.nextInt(10)])
			}
			digitIdx++
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}

func obfuscateIDCard(salt []byte, original string, attempt int) string {
	hs := newHMACStream(salt, "id_card", original, attempt)
	province := original[:2]
	if !validCNProvinces[province] {
		province = "11"
	}
	var b strings.Builder
	b.Grow(18)
	b.WriteString(province)
	// 4 位市县码
	for i := 0; i < 4; i++ {
		b.WriteByte(alphabetDigits[hs.nextInt(10)])
	}
	// 合法合成出生日期：1970-2002 年，01-12 月，01-28 日（恒为有效公历日期）
	year := 1970 + hs.nextInt(33)
	month := 1 + hs.nextInt(12)
	day := 1 + hs.nextInt(28)
	fmt.Fprintf(&b, "%04d%02d%02d", year, month, day)
	// 3 位顺序码
	for i := 0; i < 3; i++ {
		b.WriteByte(alphabetDigits[hs.nextInt(10)])
	}
	first17 := b.String()
	check, _ := ComputeChineseIDCardCheck(first17)
	b.WriteByte(check)
	return b.String()
}

func obfuscateBankCard(salt []byte, original string, attempt int) string {
	hs := newHMACStream(salt, "bank_card", original, attempt)
	digits := extractDigits(original)
	if len(digits) < 13 {
		return generatePlaceholder(salt, KindBankCard, original, attempt)
	}
	keepPrefix := 4
	if len(digits) >= 16 {
		keepPrefix = 6
	}
	var newDigits strings.Builder
	newDigits.Grow(len(digits))
	newDigits.WriteString(digits[:keepPrefix])
	for i := keepPrefix; i < len(digits)-1; i++ {
		newDigits.WriteByte(alphabetDigits[hs.nextInt(10)])
	}
	check := ComputeLuhnCheckDigit(newDigits.String())
	newDigits.WriteByte(check)
	finalDigits := newDigits.String()

	// 恢复原有空格/短横线排版
	var out strings.Builder
	out.Grow(len(original))
	dIdx := 0
	for i := 0; i < len(original); i++ {
		c := original[i]
		if c >= '0' && c <= '9' {
			out.WriteByte(finalDigits[dIdx])
			dIdx++
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}

func obfuscateOTP(_ []byte, _ string, attempt int) string {
	return fmt.Sprintf("[OTP_%d]", attempt+1)
}

func obfuscateSecret(salt []byte, original string, attempt int) string {
	// 1. PEM 私钥：保留首尾标记，保形混淆中间 Base64 行
	if strings.HasPrefix(original, "-----BEGIN ") {
		lines := strings.Split(original, "\n")
		hs := newHMACStream(salt, "secret:pem", original, attempt)
		for i := range lines {
			trimmed := strings.TrimSpace(lines[i])
			if strings.HasPrefix(trimmed, "-----BEGIN ") || strings.HasPrefix(trimmed, "-----END ") || trimmed == "" {
				continue
			}
			var lb strings.Builder
			lb.Grow(len(lines[i]))
			for j := 0; j < len(lines[i]); j++ {
				c := lines[i][j]
				if c == '=' || c == '\r' || c == ' ' {
					lb.WriteByte(c)
				} else {
					lb.WriteByte(alphabetBase64[hs.nextInt(len(alphabetBase64))])
				}
			}
			lines[i] = lb.String()
		}
		return strings.Join(lines, "\n")
	}

	// 2. 数据库连接串：保留 scheme://、端口与路径形态，混淆凭据与主机名
	if strings.Contains(original, "://") && strings.Contains(original, "@") {
		if u, err := url.Parse(original); err == nil && u.User != nil {
			hs := newHMACStream(salt, "secret:uri", original, attempt)
			obfUser := obfuscateCharClass(hs, u.User.Username())
			pass, hasPass := u.User.Password()
			obfPass := ""
			if hasPass {
				obfPass = obfuscateCharClass(hs, pass)
			}
			host := u.Hostname()
			port := u.Port()
			obfHost := obfuscateCharClass(hs, host)
			hostPort := obfHost
			if port != "" {
				hostPort += ":" + port
			}
			if hasPass {
				return fmt.Sprintf("%s://%s:%s@%s%s", u.Scheme, obfUser, obfPass, hostPort, u.RequestURI())
			}
			return fmt.Sprintf("%s://%s@%s%s", u.Scheme, obfUser, hostPort, u.RequestURI())
		}
	}

	// 3. JWT：保留 eyJ 前缀与两段点分隔结构
	if strings.HasPrefix(original, "eyJ") && strings.Count(original, ".") == 2 {
		parts := strings.Split(original, ".")
		hs := newHMACStream(salt, "secret:jwt", original, attempt)
		out := make([]string, 3)
		for idx, p := range parts {
			prefix := ""
			body := p
			if idx < 2 && strings.HasPrefix(p, "eyJ") {
				prefix = "eyJ"
				body = p[3:]
			}
			var sb strings.Builder
			sb.Grow(len(p))
			sb.WriteString(prefix)
			for i := 0; i < len(body); i++ {
				sb.WriteByte(alphabetB64URL[hs.nextInt(len(alphabetB64URL))])
			}
			out[idx] = sb.String()
		}
		return strings.Join(out, ".")
	}

	// 4. 知名厂商前缀 Key 或通用密钥：保留前缀，同长度同字符类保形替换
	prefix := detectKnownSecretPrefix(original)
	body := original[len(prefix):]
	hs := newHMACStream(salt, "secret:key", original, attempt)
	return prefix + obfuscateCharClass(hs, body)
}

func obfuscateIP(salt []byte, original string, attempt int) string {
	hs := newHMACStream(salt, "ip", original, attempt)
	addr, err := netip.ParseAddr(original)
	if err == nil && addr.Is6() {
		// RFC 3849 IPv6 文档前缀 2001:db8::/32
		g1 := uint16(hs.nextByte())<<8 | uint16(hs.nextByte())
		g2 := uint16(hs.nextByte())<<8 | uint16(hs.nextByte())
		g3 := uint16(hs.nextByte())<<8 | uint16(hs.nextByte())
		return fmt.Sprintf("2001:db8:%x:%x::%x", g1, g2, g3)
	}
	// RFC 5737 文档网段：198.51.100.x / 203.0.113.x（attempt >= 32 溢出再退回 192.0.2.x）
	idx := hs.nextInt(508)
	if attempt >= 32 {
		octet := 1 + hs.nextInt(254)
		return fmt.Sprintf("192.0.2.%d", octet)
	}
	if idx < 254 {
		return fmt.Sprintf("198.51.100.%d", idx+1)
	}
	return fmt.Sprintf("203.0.113.%d", idx-254+1)
}

func obfuscateCustom(salt []byte, kind, original string, attempt int) string {
	// 对于较短或含非 ASCII（如中文自定义词）的自定义规则，使用清晰可逆的占位符避免误撞普通词语
	if len(original) < 6 {
		return generatePlaceholder(salt, kind, original, attempt)
	}
	for i := 0; i < len(original); i++ {
		if original[i] >= 0x80 {
			return generatePlaceholder(salt, kind, original, attempt)
		}
	}
	hs := newHMACStream(salt, "custom:"+kind, original, attempt)
	return obfuscateCharClass(hs, original)
}

func obfuscateCharClass(hs *hmacStream, s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
			b.WriteByte(alphabetLower[hs.nextInt(len(alphabetLower))])
		case c >= 'A' && c <= 'Z':
			b.WriteByte(alphabetUpper[hs.nextInt(len(alphabetUpper))])
		case c >= '0' && c <= '9':
			b.WriteByte(alphabetDigits[hs.nextInt(len(alphabetDigits))])
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
