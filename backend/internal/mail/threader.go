package mail

import (
	"regexp"
	"strings"
)

var (
	subjectPrefixRe = regexp.MustCompile(`(?i)^\s*((re|fwd|fw|回复|转发|答复)\s*[:：]\s*)+`)
	refTokenRe      = regexp.MustCompile(`<[^>]+>`)
)

func NormalizeMessageID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := refTokenRe.FindString(s); m != "" {
		s = m
	}
	s = strings.Trim(s, "<> \t\r\n")
	return strings.ToLower(s)
}

func ParseReferences(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	matches := refTokenRe.FindAllString(raw, -1)
	if len(matches) == 0 {
		fields := strings.Fields(raw)
		matches = fields
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		id := NormalizeMessageID(m)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func NormalizeSubject(subject string) string {
	s := strings.TrimSpace(subject)
	for {
		next := subjectPrefixRe.ReplaceAllString(s, "")
		if next == s {
			break
		}
		s = strings.TrimSpace(next)
	}
	return strings.ToLower(s)
}

// DeriveThreadKey 按 RFC 引用链优先推导稳定的 thread_key；无引用链时用自身 Message-ID，最后回退规范化主题。
func DeriveThreadKey(rfcMessageID, inReplyTo string, references []string, subject string) string {
	if len(references) > 0 {
		return "msg:" + references[0]
	}
	if inReplyTo != "" {
		return "msg:" + inReplyTo
	}
	if rfcMessageID != "" {
		return "msg:" + rfcMessageID
	}
	normSubj := NormalizeSubject(subject)
	if normSubj != "" {
		return "subj:" + normSubj
	}
	return "orphan"
}

func CollectCandidateRefIDs(rfcMessageID, inReplyTo string, references []string) []string {
	seen := make(map[string]struct{})
	var ids []string
	add := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, r := range references {
		add(r)
	}
	add(inReplyTo)
	add(rfcMessageID)
	return ids
}
