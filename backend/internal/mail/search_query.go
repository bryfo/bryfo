package mail

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/dbx"
)

// ParsedSearchQuery represents structured search operators combined with free-text keywords.
type ParsedSearchQuery struct {
	From          []string
	To            []string
	Subject       []string
	HasAttachment *bool
	IsUnread      *bool
	IsStarred     *bool
	After         *time.Time
	Before        *time.Time
	FreeText      []string
}

func (p ParsedSearchQuery) IsEmpty() bool {
	return len(p.From) == 0 &&
		len(p.To) == 0 &&
		len(p.Subject) == 0 &&
		p.HasAttachment == nil &&
		p.IsUnread == nil &&
		p.IsStarred == nil &&
		p.After == nil &&
		p.Before == nil &&
		len(p.FreeText) == 0
}

// ParseSearchQuery parses Gmail/Proton-style search syntax:
// from:, to:, subject:, has:attachment, is:unread, is:read, is:starred, is:unstarred,
// after:YYYY-MM-DD, before:YYYY-MM-DD, plus quoted phrases and free-text terms.
func ParseSearchQuery(raw string) ParsedSearchQuery {
	tokens := tokenizeSearchQuery(raw)
	var out ParsedSearchQuery

	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		colonIdx := strings.IndexByte(tok, ':')
		if colonIdx <= 0 || colonIdx == len(tok)-1 {
			unquoted := strings.Trim(tok, `"`)
			if unquoted != "" {
				out.FreeText = append(out.FreeText, unquoted)
			}
			continue
		}

		key := strings.ToLower(tok[:colonIdx])
		val := strings.Trim(tok[colonIdx+1:], `"`)
		val = strings.TrimSpace(val)
		if val == "" {
			continue
		}

		switch key {
		case "from":
			out.From = append(out.From, val)
		case "to":
			out.To = append(out.To, val)
		case "subject":
			out.Subject = append(out.Subject, val)
		case "has":
			switch strings.ToLower(val) {
			case "attachment", "attachments", "file", "files":
				v := true
				out.HasAttachment = &v
			default:
				out.FreeText = append(out.FreeText, tok)
			}
		case "is":
			switch strings.ToLower(val) {
			case "unread":
				v := true
				out.IsUnread = &v
			case "read":
				v := false
				out.IsUnread = &v
			case "starred":
				v := true
				out.IsStarred = &v
			case "unstarred":
				v := false
				out.IsStarred = &v
			default:
				out.FreeText = append(out.FreeText, tok)
			}
		case "after":
			if dt, ok := parseSearchDate(val); ok {
				out.After = &dt
			} else {
				out.FreeText = append(out.FreeText, tok)
			}
		case "before":
			if dt, ok := parseSearchDate(val); ok {
				out.Before = &dt
			} else {
				out.FreeText = append(out.FreeText, tok)
			}
		default:
			out.FreeText = append(out.FreeText, strings.Trim(tok, `"`))
		}
	}
	return out
}

func tokenizeSearchQuery(s string) []string {
	var tokens []string
	var cur strings.Builder
	inQuotes := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '"':
			inQuotes = !inQuotes
			cur.WriteByte(ch)
		case (ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n') && !inQuotes:
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func parseSearchDate(s string) (time.Time, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "/", "-")
	for _, layout := range []string{"2006-01-02", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// appendSearchSQL appends parameterized SQL predicates for ParsedSearchQuery onto conds/args (PostgreSQL default).
func appendSearchSQL(q ParsedSearchQuery, conds []string, args []any, argIdx int) ([]string, []any, int) {
	return appendSearchSQLWithDialect(dbx.NewDialect(dbx.DialectPostgres), q, conds, args, argIdx)
}

// appendSearchSQLWithDialect appends dialect-portable SQL predicates for ParsedSearchQuery onto conds/args.
func appendSearchSQLWithDialect(d dbx.Dialect, q ParsedSearchQuery, conds []string, args []any, argIdx int) ([]string, []any, int) {
	for _, fromVal := range q.From {
		conds = append(conds, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM messages m
			WHERE m.thread_id = t.id AND (%s OR %s)
		)`, d.ILike("m.from_email", argIdx), d.ILike("m.from_name", argIdx)))
		args = append(args, "%"+escapeLikeValue(fromVal)+"%")
		argIdx++
	}
	for _, toVal := range q.To {
		conds = append(conds, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM messages m
			WHERE m.thread_id = t.id AND (%s OR %s)
		)`, d.ILike("CAST(m.to_json AS TEXT)", argIdx), d.ILike("CAST(m.cc_json AS TEXT)", argIdx)))
		args = append(args, "%"+escapeLikeValue(toVal)+"%")
		argIdx++
	}
	for _, subjVal := range q.Subject {
		conds = append(conds, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM messages m
			WHERE m.thread_id = t.id AND %s
		)`, d.ILike("m.subject", argIdx)))
		args = append(args, "%"+escapeLikeValue(subjVal)+"%")
		argIdx++
	}
	if q.HasAttachment != nil {
		conds = append(conds, fmt.Sprintf("t.has_attachments = $%d", argIdx))
		args = append(args, *q.HasAttachment)
		argIdx++
	}
	if q.IsUnread != nil {
		if *q.IsUnread {
			conds = append(conds, "t.unread_count > 0")
		} else {
			conds = append(conds, "t.unread_count = 0")
		}
	}
	if q.IsStarred != nil {
		conds = append(conds, fmt.Sprintf("t.is_starred = $%d", argIdx))
		args = append(args, *q.IsStarred)
		argIdx++
	}
	if q.After != nil {
		conds = append(conds, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM messages m
			WHERE m.thread_id = t.id AND m.sent_at >= $%d
		)`, argIdx))
		args = append(args, *q.After)
		argIdx++
	}
	if q.Before != nil {
		conds = append(conds, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM messages m
			WHERE m.thread_id = t.id AND m.sent_at < $%d
		)`, argIdx))
		args = append(args, *q.Before)
		argIdx++
	}
	for _, term := range q.FreeText {
		if d.IsSQLite() {
			if ftsExpr, ok := formatSQLiteFTSTerm(term); ok {
				conds = append(conds, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM messages_fts
			JOIN messages m ON m.id = messages_fts.message_id
			WHERE m.thread_id = t.id AND messages_fts.user_id = t.user_id AND messages_fts MATCH $%d
		)`, argIdx))
				args = append(args, ftsExpr)
				argIdx++
				continue
			}
		}
		conds = append(conds, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM messages m
			WHERE m.thread_id = t.id AND %s
		)`, d.ILike("m.search_text", argIdx)))
		args = append(args, "%"+escapeLikeValue(term)+"%")
		argIdx++
	}
	return conds, args, argIdx
}

// formatSQLiteFTSTerm safely double-quotes a search term for SQLite FTS5 trigram MATCH.
// Returns ("", false) for terms shorter than 3 runes because the trigram tokenizer requires >= 3 chars.
func formatSQLiteFTSTerm(term string) (string, bool) {
	clean := strings.TrimSpace(strings.ReplaceAll(term, "\x00", " "))
	if utf8.RuneCountInString(clean) < 3 {
		return "", false
	}
	escaped := strings.ReplaceAll(clean, `"`, `""`)
	return `"` + escaped + `"`, true
}
