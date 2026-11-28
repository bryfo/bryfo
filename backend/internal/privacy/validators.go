package privacy

import (
	"encoding/base64"
	"math"
	"net/netip"
	"strings"
	"time"
)

var validCNProvinces = map[string]bool{
	"11": true, "12": true, "13": true, "14": true, "15": true,
	"21": true, "22": true, "23": true,
	"31": true, "32": true, "33": true, "34": true, "35": true, "36": true, "37": true,
	"41": true, "42": true, "43": true, "44": true, "45": true, "46": true,
	"50": true, "51": true, "52": true, "53": true, "54": true,
	"61": true, "62": true, "63": true, "64": true, "65": true,
	"71": true, "81": true, "82": true,
}

var idCardWeights = [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
var idCardCheckMap = [11]byte{'1', '0', 'X', '9', '8', '7', '6', '5', '4', '3', '2'}

// ComputeChineseIDCardCheck 按 GB 11643-1999 计算 17 位本体码对应的第 18 位校验码。
func ComputeChineseIDCardCheck(first17 string) (byte, bool) {
	if len(first17) != 17 {
		return 0, false
	}
	sum := 0
	for i := 0; i < 17; i++ {
		c := first17[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		sum += int(c-'0') * idCardWeights[i]
	}
	return idCardCheckMap[sum%11], true
}

// ValidateChineseIDCard 校验 18 位中国居民身份证（行政区划 + 合法出生日期 + GB 11643-1999 加权校验位）。
func ValidateChineseIDCard(s string) bool {
	if len(s) != 18 {
		return false
	}
	if !validCNProvinces[s[:2]] {
		return false
	}
	dt, err := time.Parse("20060102", s[6:14])
	if err != nil {
		return false
	}
	year := dt.Year()
	if year < 1900 || year > time.Now().Year()+1 {
		return false
	}
	expected, ok := ComputeChineseIDCardCheck(s[:17])
	if !ok {
		return false
	}
	last := s[17]
	if last == 'x' {
		last = 'X'
	}
	return last == expected
}

// ValidateLuhn 使用 Luhn 算法校验 13-19 位银行卡号（支持中间含空格或短横线）。
func ValidateLuhn(raw string) bool {
	digits := extractDigits(raw)
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	// 排除全相同数字（如 0000000000000000）
	allSame := true
	for i := 1; i < len(digits); i++ {
		if digits[i] != digits[0] {
			allSame = false
			break
		}
	}
	if allSame {
		return false
	}
	sum := 0
	alt := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum%10 == 0
}

// ComputeLuhnCheckDigit 计算不含末位校验位的卡号前缀对应的 Luhn 校验数字。
func ComputeLuhnCheckDigit(prefixDigits string) byte {
	sum := 0
	alt := true
	for i := len(prefixDigits) - 1; i >= 0; i-- {
		d := int(prefixDigits[i] - '0')
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	check := (10 - (sum % 10)) % 10
	return byte('0' + check)
}

// ValidateBankCardFormat 检查带分隔符的银行卡分组是否合理（避免将散落数字表误判为卡号）。
func ValidateBankCardFormat(raw string) bool {
	hasSpace := strings.ContainsRune(raw, ' ')
	hasDash := strings.ContainsRune(raw, '-')
	if hasSpace && hasDash {
		return false
	}
	if hasSpace || hasDash {
		sep := " "
		if hasDash {
			sep = "-"
		}
		parts := strings.Split(raw, sep)
		for i, p := range parts {
			if len(p) == 0 {
				return false
			}
			// 中间分段通常 3-6 位，最后一段 1-6 位
			if i < len(parts)-1 && (len(p) < 3 || len(p) > 6) {
				return false
			}
			if i == len(parts)-1 && (len(p) < 1 || len(p) > 6) {
				return false
			}
		}
	}
	return ValidateLuhn(raw)
}

// ShannonEntropy 计算字符串的香农信息熵（bits/byte）。
func ShannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	total := float64(len(s))
	entropy := 0.0
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / total
		entropy -= p * math.Log2(p)
	}
	return entropy
}

var nonEmailAssetTLDs = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true,
	"svg": true, "ico": true, "bmp": true, "tiff": true, "avif": true,
	"css": true, "js": true, "mjs": true, "map": true,
	"woff": true, "woff2": true, "ttf": true, "otf": true, "eot": true,
}

func ValidateEmail(s string) bool {
	local, domain, ok := strings.Cut(s, "@")
	if !ok || len(local) == 0 || len(local) > 64 || len(domain) < 3 || len(domain) > 253 {
		return false
	}
	if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	if strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return false
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	tld := strings.ToLower(labels[len(labels)-1])
	if len(tld) < 2 || len(tld) > 24 || nonEmailAssetTLDs[tld] {
		return false
	}
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 || strings.HasPrefix(lbl, "-") || strings.HasSuffix(lbl, "-") {
			return false
		}
	}
	return true
}

// ValidateIPv4 严格校验合法 IPv4，并排除 0.x.y.z 等常见版本号误报。
func ValidateIPv4(s string) bool {
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.Is4() {
		return false
	}
	b := addr.As4()
	if b[0] == 0 {
		return false
	}
	return true
}

// ValidateIPv6 严格校验合法 IPv6（排除裸 "::" 与时间戳 "12:34:56"）。
func ValidateIPv6(s string) bool {
	if len(s) < 3 || s == "::" || strings.Count(s, ":") < 2 {
		return false
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.Is6() {
		return false
	}
	return true
}

func ValidateJWT(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return false
	}
	if len(parts[0]) < 8 || len(parts[1]) < 8 || len(parts[2]) < 8 {
		return false
	}
	hdr, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || len(hdr) < 2 || hdr[0] != '{' {
		return false
	}
	return ShannonEntropy(parts[2]) >= 2.8
}

// ValidateE164Phone 校验国际 E.164 号码（以 + 开头，国家码 1-3 位，总数字 8-15 位）。
func ValidateE164Phone(raw string) bool {
	if !strings.HasPrefix(raw, "+") {
		return false
	}
	rest := raw[1:]
	if len(rest) == 0 || rest[0] < '1' || rest[0] > '9' {
		return false
	}
	// 如果国家码后面带分隔符，国家码最多 3 位（避免 +2026-11-25 误判）
	if sepIdx := strings.IndexAny(rest, " -("); sepIdx > 3 {
		return false
	}
	digits := extractDigits(rest)
	return len(digits) >= 8 && len(digits) <= 15
}

func extractDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
