package privacy

import (
	"strings"
	"unicode/utf8"
)

// StreamUnmasker 实现流式 SSE 极短尾部缓冲还原器：
// 维护当前会话所有活跃替身的前缀集合；对任意切块（含单字节/单字符切分），
// 仅缓冲可能匹配替身前缀的最短尾部，其余文本零阻塞立即输出，命中完整替身即刻还原，Flush() 吐出残余缓冲。
type StreamUnmasker struct {
	rev            map[string]string
	properPrefixes map[string]struct{}
	firstBytes     [256]bool
	digitGuarded   map[string]bool // 纯数字短替身（如 4-8 位 OTP）需要左右非数字边界检查
	maxLen         int

	buf     string
	hasPrev bool
	prevB   byte
}

func (s *Session) NewStreamUnmasker() *StreamUnmasker {
	if s == nil {
		return NewStreamUnmasker(nil)
	}
	return NewStreamUnmasker(s.ReverseMap())
}

func NewStreamUnmasker(surrogateToOriginal map[string]string) *StreamUnmasker {
	u := &StreamUnmasker{
		rev:            make(map[string]string, len(surrogateToOriginal)),
		properPrefixes: make(map[string]struct{}),
		digitGuarded:   make(map[string]bool),
	}
	for surr, orig := range surrogateToOriginal {
		if surr == "" {
			continue
		}
		u.rev[surr] = orig
		u.firstBytes[surr[0]] = true
		if len(surr) > u.maxLen {
			u.maxLen = len(surr)
		}
		if isDigitBoundaryGuarded(surr) {
			u.digitGuarded[surr] = true
		}
		// 记录所有严格真前缀（字节级，支持跨 chunk 任意切片）
		for i := 1; i < len(surr); i++ {
			u.properPrefixes[surr[:i]] = struct{}{}
		}
	}
	return u
}

func (u *StreamUnmasker) HasMappings() bool {
	return len(u.rev) > 0
}

// Write 输入一段流式增量文本，返回此刻可安全无阻塞吐出的已还原文本。
func (u *StreamUnmasker) Write(chunk string) string {
	if chunk == "" {
		return ""
	}
	if len(u.rev) == 0 {
		u.prevB = chunk[len(chunk)-1]
		u.hasPrev = true
		return chunk
	}
	u.buf += chunk
	return u.drain(false)
}

// Flush 在流结束时调用，安全还原或原样吐出全部残余缓冲。
func (u *StreamUnmasker) Flush() string {
	if u.buf == "" {
		return ""
	}
	if len(u.rev) == 0 {
		out := u.buf
		u.prevB = out[len(out)-1]
		u.hasPrev = true
		u.buf = ""
		return out
	}
	return u.drain(true)
}

func (u *StreamUnmasker) drain(eof bool) string {
	var out strings.Builder

	for len(u.buf) > 0 {
		// 快速跳过不可能作为任何替身起点的连续前缀
		if !u.firstBytes[u.buf[0]] {
			skip := 1
			for skip < len(u.buf) && !u.firstBytes[u.buf[skip]] {
				skip++
			}
			// 保护末尾可能不完整的 UTF-8 字符（仅在非 eof 且最后字节位于多字节序列中间时）
			if !eof {
				skip = trimIncompleteUTF8Tail(u.buf[:skip])
				if skip == 0 {
					break
				}
			}
			seg := u.buf[:skip]
			out.WriteString(seg)
			u.prevB = seg[len(seg)-1]
			u.hasPrev = true
			u.buf = u.buf[skip:]
			continue
		}

		// 如果当前整个 buf 是某个替身的真前缀，且尚未到流尾，继续等待更多字节
		if !eof {
			if _, isPref := u.properPrefixes[u.buf]; isPref {
				break
			}
		}

		// 查找从位置 0 开始的最长完整替身匹配
		limit := len(u.buf)
		if limit > u.maxLen {
			limit = u.maxLen
		}
		matchedSurr := ""
		needMore := false

		for l := limit; l >= 1; l-- {
			cand := u.buf[:l]
			if _, ok := u.rev[cand]; !ok {
				continue
			}
			if u.digitGuarded[cand] {
				// 左侧不能紧贴 ASCII 数字
				if u.hasPrev && isASCIIDigit(u.prevB) {
					continue
				}
				// 右侧如果正好到达 buf 末尾且未 eof，需等 1 个字节确认下一字符不是数字
				if l == len(u.buf) && !eof {
					needMore = true
					break
				}
				if l < len(u.buf) && isASCIIDigit(u.buf[l]) {
					continue
				}
			}
			matchedSurr = cand
			break
		}

		if needMore {
			break
		}

		if matchedSurr != "" {
			orig := u.rev[matchedSurr]
			out.WriteString(orig)
			if len(orig) > 0 {
				u.prevB = orig[len(orig)-1]
				u.hasPrev = true
			}
			u.buf = u.buf[len(matchedSurr):]
			continue
		}

		// 位置 0 无法匹配完整替身且整个 buf 不是真前缀：安全吐出第一个完整字符并前进
		if !eof && !utf8.FullRuneInString(u.buf) {
			break
		}
		_, size := utf8.DecodeRuneInString(u.buf)
		if size <= 0 {
			size = 1
		}
		ch := u.buf[:size]
		out.WriteString(ch)
		u.prevB = ch[len(ch)-1]
		u.hasPrev = true
		u.buf = u.buf[size:]
	}

	return out.String()
}

func isDigitBoundaryGuarded(s string) bool {
	if isShortPureDigits(s) || isGroupedSixDigits(s) {
		return true
	}
	return ValidateIPv4(s)
}

func isGroupedSixDigits(s string) bool {
	if len(s) != 7 || (s[3] != '-' && s[3] != ' ') {
		return false
	}
	for i := 0; i < 7; i++ {
		if i == 3 {
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isShortPureDigits(s string) bool {
	if len(s) < 4 || len(s) > 8 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func trimIncompleteUTF8Tail(s string) int {
	n := len(s)
	if n == 0 {
		return 0
	}
	// 最多回看 3 个字节判断末尾是否是不完整的 UTF-8 序列
	start := n - 1
	for start >= 0 && n-start < 4 && (s[start]&0xC0) == 0x80 {
		start--
	}
	if start < 0 {
		return n
	}
	if s[start] < 0x80 {
		return n
	}
	if utf8.FullRuneInString(s[start:]) {
		return n
	}
	return start
}
