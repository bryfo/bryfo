package db

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"testing"

	"bryfo/internal/dbx"
)

// CoreDualDBTables lists every personal/core table that MUST maintain exact column parity
// between PostgreSQL migrations (0001..0021) and SQLite migrations (migrations/sqlite/).
var CoreDualDBTables = []string{
	"users",
	"api_tokens",
	"mail_accounts",
	"folders",
	"threads",
	"messages",
	"attachments",
	"labels",
	"message_labels",
	"mail_notes",
	"mail_templates",
	"push_subscriptions",
	"user_push_preferences",
	"bimi_cache",
	"embedding_models",
	"message_embeddings",
	"ai_conversations",
	"ai_messages",
	"ai_digests",
	"ai_usage_logs",
	"mcp_pending_actions",
	"system_settings",
	"upload_blobs",
	"blob_objects",
	"trusted_senders",
	"mail_rules",
	"privacy_alias_configs",
	"privacy_filter_stats",
	"user_privacy_configs",
	"user_ai_configs",
	"contacts",
	"screener_senders",
	"unsubscribed_senders",
	"user_passkeys",
}

var (
	reCreateTable = regexp.MustCompile(`(?is)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s*\((.*?)\);`)
	reAlterTable  = regexp.MustCompile(`(?is)ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)\s+(.*?);`)
	reAddColumn   = regexp.MustCompile(`(?i)ADD\s+COLUMN\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)`)
	reConstraint  = regexp.MustCompile(`(?i)^(PRIMARY|UNIQUE|FOREIGN|CHECK|CONSTRAINT)\b`)
)

func extractPGColumnsFromMigrations(t *testing.T) map[string]map[string]bool {
	t.Helper()
	names, err := ListMigrationNames()
	if err != nil {
		t.Fatalf("ListMigrationNames: %v", err)
	}
	colsByTable := make(map[string]map[string]bool)
	for _, name := range names {
		raw, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatalf("read PG migration %s: %v", name, err)
		}
		sqlText := string(raw)
		for _, m := range reCreateTable.FindAllStringSubmatch(sqlText, -1) {
			tname := strings.ToLower(m[1])
			if colsByTable[tname] == nil {
				colsByTable[tname] = make(map[string]bool)
			}
			for _, line := range strings.Split(m[2], "\n") {
				s := strings.TrimSpace(line)
				if s == "" || strings.HasPrefix(s, "--") || reConstraint.MatchString(s) {
					continue
				}
				fields := strings.Fields(s)
				if len(fields) == 0 {
					continue
				}
				cname := strings.ToLower(strings.Trim(fields[0], `",`))
				if cname != "" && !strings.HasPrefix(cname, "'") {
					colsByTable[tname][cname] = true
				}
			}
		}
		for _, m := range reAlterTable.FindAllStringSubmatch(sqlText, -1) {
			tname := strings.ToLower(m[1])
			if colsByTable[tname] == nil {
				colsByTable[tname] = make(map[string]bool)
			}
			for _, add := range reAddColumn.FindAllStringSubmatch(m[2], -1) {
				cname := strings.ToLower(strings.Trim(add[1], `"`))
				colsByTable[tname][cname] = true
			}
		}
	}
	return colsByTable
}

func inspectSQLiteColumns(t *testing.T, database dbx.DB, table string) map[string]bool {
	t.Helper()
	rows, err := database.Query(context.Background(), "PRAGMA table_info("+table+")")
	if err != nil {
		t.Fatalf("PRAGMA table_info(%s): %v", table, err)
	}
	defer rows.Close()
	out := make(map[string]bool)
	for rows.Next() {
		var (
			cid     int
			name    string
			colType string
			notNull int
			dflt    any
			pk      int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan pragma(%s): %v", table, err)
		}
		out[strings.ToLower(name)] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows pragma(%s): %v", table, err)
	}
	return out
}

func sortedDiff(a, b map[string]bool) []string {
	var diff []string
	for k := range a {
		if !b[k] {
			diff = append(diff, k)
		}
	}
	sort.Strings(diff)
	return diff
}

func TestSQLiteMigrationsAndCoreSchemaParity(t *testing.T) {
	ctx := context.Background()
	database := dbx.OpenTestSQLite(t)

	// Run twice to verify idempotency and checksum verification.
	if err := MigrateDB(ctx, database, nil); err != nil {
		t.Fatalf("first MigrateDB(sqlite) failed: %v", err)
	}
	if err := MigrateDB(ctx, database, nil); err != nil {
		t.Fatalf("second MigrateDB(sqlite) failed: %v", err)
	}

	status, err := GetSQLiteMigrationStatus(ctx, database)
	if err != nil || len(status) == 0 || !status[0].Applied || status[0].ChecksumMismatch {
		t.Fatalf("unexpected sqlite migration status: %+v err=%v", status, err)
	}

	pgSchema := extractPGColumnsFromMigrations(t)
	for _, table := range CoreDualDBTables {
		pgCols := pgSchema[table]
		if len(pgCols) == 0 {
			t.Fatalf("PG migrations missing expected core table %q", table)
		}
		sqliteCols := inspectSQLiteColumns(t, database, table)
		if len(sqliteCols) == 0 {
			t.Fatalf("SQLite schema missing core table %q", table)
		}
		if missingInSQLite := sortedDiff(pgCols, sqliteCols); len(missingInSQLite) > 0 {
			t.Errorf("table %q: columns in PG but missing in SQLite: %v", table, missingInSQLite)
		}
		if extraInSQLite := sortedDiff(sqliteCols, pgCols); len(extraInSQLite) > 0 {
			t.Errorf("table %q: unexpected extra columns in SQLite not in PG: %v", table, extraInSQLite)
		}
	}

	// Verify FTS5 trigram trigger sync works for both CJK and Latin queries.
	uid := "00000000-0000-0000-0000-000000000001"
	accID := "00000000-0000-0000-0000-000000000002"
	fldID := "00000000-0000-0000-0000-000000000003"
	thID := "00000000-0000-0000-0000-000000000004"
	msgID := "00000000-0000-0000-0000-000000000005"
	now := dbx.NowUTC()

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := database.Exec(ctx, q, args...); err != nil {
			t.Fatalf("exec failed: %v\nsql: %s", err, q)
		}
	}
	mustExec(`INSERT INTO users (id, email, display_name) VALUES ($1, 'u@example.com', 'User')`, uid)
	mustExec(`INSERT INTO mail_accounts (id, user_id, email, display_name, imap_host, smtp_host, username, secret_enc) VALUES ($1, $2, 'u@example.com', 'User', 'imap.example.com', 'smtp.example.com', 'u', X'01')`, accID, uid)
	mustExec(`INSERT INTO folders (id, user_id, account_id, remote_path, display_name, role) VALUES ($1, $2, $3, 'INBOX', 'Inbox', 'inbox')`, fldID, uid, accID)
	mustExec(`INSERT INTO threads (id, user_id, account_id, thread_key, subject, last_message_at) VALUES ($1, $2, $3, 'tk1', '发票报销提醒', $4)`, thID, uid, accID, now)
	mustExec(`INSERT INTO messages (id, user_id, account_id, thread_id, folder_id, subject, search_text, sent_at) VALUES ($1, $2, $3, $4, $5, '发票报销提醒', '请在周五前提交季度差旅发票报销单 quarterly invoice', $6)`, msgID, uid, accID, thID, fldID, now)

	var matchedID string
	if err := database.QueryRow(ctx, `SELECT message_id FROM messages_fts WHERE messages_fts MATCH $1 AND user_id = $2`, `"差旅发票"`, uid).Scan(&matchedID); err != nil || matchedID != msgID {
		t.Fatalf("FTS5 trigram CJK search failed: id=%q err=%v", matchedID, err)
	}
	if err := database.QueryRow(ctx, `SELECT message_id FROM messages_fts WHERE messages_fts MATCH $1 AND user_id = $2`, `"invoice"`, uid).Scan(&matchedID); err != nil || matchedID != msgID {
		t.Fatalf("FTS5 trigram Latin search failed: id=%q err=%v", matchedID, err)
	}

	// Verify key NOT NULL expectations on user_push_preferences (enforced by 0003_push_prefs_notnull.sql).
	pushNotNull := map[string]bool{}
	rows, err := database.Query(ctx, `PRAGMA table_info(user_push_preferences)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info(user_push_preferences): %v", err)
	}
	for rows.Next() {
		var (
			cid     int
			name    string
			colType string
			notNull int
			dflt    any
			pk      int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			t.Fatalf("scan pragma(user_push_preferences): %v", err)
		}
		pushNotNull[strings.ToLower(name)] = notNull == 1
	}
	rows.Close()
	for _, col := range []string{"quiet_hours_start", "quiet_hours_end", "disabled_account_ids", "timezone", "locale"} {
		if !pushNotNull[col] {
			t.Errorf("user_push_preferences.%s expected NOT NULL in SQLite schema", col)
		}
	}
}
