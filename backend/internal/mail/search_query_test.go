package mail

import (
	"context"
	"strings"
	"testing"

	"bryfo/internal/db"
	"bryfo/internal/dbx"

	"github.com/google/uuid"
)

func TestAppendSearchSQLWithSQLiteFTS5AndShortTermFallback(t *testing.T) {
	ctx := context.Background()
	database := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(ctx, database, nil); err != nil {
		t.Fatalf("MigrateDB(sqlite): %v", err)
	}

	uid := uuid.New()
	otherUID := uuid.New()
	accID := uuid.New()
	fldID := uuid.New()
	thMatch := uuid.New()
	thOther := uuid.New()
	now := dbx.NowUTC()

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := database.Exec(ctx, q, args...); err != nil {
			t.Fatalf("exec failed: %v\nsql: %s", err, q)
		}
	}
	mustExec(`INSERT INTO users (id, email, display_name) VALUES ($1, 'u1@example.com', 'U1')`, uid)
	mustExec(`INSERT INTO users (id, email, display_name) VALUES ($1, 'u2@example.com', 'U2')`, otherUID)
	mustExec(`INSERT INTO mail_accounts (id, user_id, email, display_name, imap_host, smtp_host, username, secret_enc) VALUES ($1, $2, 'u1@example.com', 'U1', 'imap.example.com', 'smtp.example.com', 'u1', X'01')`, accID, uid)
	mustExec(`INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role) VALUES ($1, $2, $3, 'INBOX', 'Inbox', 'inbox')`, fldID, uid, accID)
	mustExec(`INSERT INTO threads (id, user_id, account_id, thread_key, subject, last_message_at) VALUES ($1, $2, $3, 'tk-1', 'Quarterly Invoice', $4)`, thMatch, uid, accID, now)
	mustExec(`INSERT INTO threads (id, user_id, account_id, thread_key, subject, last_message_at) VALUES ($1, $2, $3, 'tk-2', 'Other Thread', $4)`, thOther, uid, accID, now)

	mustExec(`INSERT INTO messages (id, user_id, account_id, thread_id, folder_id, subject, search_text, sent_at) VALUES ($1, $2, $3, $4, $5, 'Quarterly Invoice', '差旅发票报销单 quarterly invoice "VIP":OK', $6)`, uuid.New(), uid, accID, thMatch, fldID, now)
	mustExec(`INSERT INTO messages (id, user_id, account_id, thread_id, folder_id, subject, search_text, sent_at) VALUES ($1, $2, $3, $4, $5, 'Other Thread', 'weekly sync meeting AI notes', $6)`, uuid.New(), uid, accID, thOther, fldID, now)

	runSearch := func(rawQuery string) []uuid.UUID {
		t.Helper()
		parsed := ParseSearchQuery(rawQuery)
		conds, args, _ := appendSearchSQLWithDialect(database.Dialect(), parsed, []string{"t.user_id = $1"}, []any{uid}, 2)
		sqlStr := "SELECT t.id FROM threads t WHERE " + strings.Join(conds, " AND ")
		rows, err := database.Query(ctx, sqlStr, args...)
		if err != nil {
			t.Fatalf("query %q failed: %v\nsql: %s", rawQuery, err, sqlStr)
		}
		defer rows.Close()
		var ids []uuid.UUID
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				t.Fatalf("scan: %v", err)
			}
			ids = append(ids, id)
		}
		return ids
	}

	// >=3 char Latin uses FTS5 trigram
	qLatin := ParseSearchQuery("invoice")
	condsLatin, _, _ := appendSearchSQLWithDialect(database.Dialect(), qLatin, []string{"t.user_id = $1"}, []any{uid}, 2)
	if !strings.Contains(strings.Join(condsLatin, " "), "messages_fts MATCH") {
		t.Fatalf("expected FTS5 MATCH predicate for >=3-char term, got %v", condsLatin)
	}
	if ids := runSearch("invoice"); len(ids) != 1 || ids[0] != thMatch {
		t.Fatalf("FTS5 latin search unexpected ids: %v", ids)
	}

	// >=3 char CJK uses FTS5 trigram
	if ids := runSearch("差旅发票"); len(ids) != 1 || ids[0] != thMatch {
		t.Fatalf("FTS5 CJK search unexpected ids: %v", ids)
	}

	// Special FTS5 syntax characters MUST be safely escaped and not error
	if ids := runSearch(`"VIP":OK`); len(ids) != 1 || ids[0] != thMatch {
		t.Fatalf("FTS5 escaped special-char search unexpected ids: %v", ids)
	}

	// <3 char term MUST fall back to portable LIKE
	qShort := ParseSearchQuery("AI")
	condsShort, _, _ := appendSearchSQLWithDialect(database.Dialect(), qShort, []string{"t.user_id = $1"}, []any{uid}, 2)
	if strings.Contains(strings.Join(condsShort, " "), "messages_fts MATCH") {
		t.Fatalf("expected LIKE fallback for <3-char term, got %v", condsShort)
	}
	if ids := runSearch("AI"); len(ids) != 1 || ids[0] != thOther {
		t.Fatalf("short LIKE fallback unexpected ids: %v", ids)
	}
}
