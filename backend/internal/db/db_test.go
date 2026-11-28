package db

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestEmbeddedMigrationsInclude0004AndSorted(t *testing.T) {
	names, err := ListMigrationNames()
	if err != nil {
		t.Fatalf("ListMigrationNames: %v", err)
	}
	if len(names) < 3 {
		t.Fatalf("expected at least 3 migrations, got %v", names)
	}
	if !slices.IsSorted(names) {
		t.Fatalf("migrations not sorted: %v", names)
	}
	if !slices.Contains(names, "0004_mail_ux_and_rules.sql") {
		t.Fatalf("expected 0004_mail_ux_and_rules.sql in %v", names)
	}

	raw, err := migrationFiles.ReadFile("migrations/0004_mail_ux_and_rules.sql")
	if err != nil {
		t.Fatalf("read 0004 migration: %v", err)
	}
	sql := string(raw)
	required := []string{
		"list_unsubscribe_url",
		"list_unsubscribe_post",
		"auth_results",
		"signature_html",
		"signature_text",
		"send_as_aliases",
		"undo_send_seconds",
		"trusted_senders",
		"mail_rules",
		"privacy_alias_configs",
	}
	for _, token := range required {
		if !strings.Contains(sql, token) {
			t.Errorf("migration 0004 missing expected token %q", token)
		}
	}
}

func TestMigrateAdvisoryLockConstant(t *testing.T) {
	if migrateAdvisoryLockID == 0 {
		t.Fatal("migrateAdvisoryLockID must be non-zero")
	}
}

func TestMigrationChecksum(t *testing.T) {
	payload := []byte("CREATE TABLE t (id INT);\n")
	wantSum := sha256.Sum256(payload)
	wantHex := hex.EncodeToString(wantSum[:])

	got := MigrationChecksum(payload)
	if got != wantHex {
		t.Fatalf("MigrationChecksum = %q, want %q", got, wantHex)
	}
	if len(got) != 64 {
		t.Fatalf("checksum length = %d, want 64", len(got))
	}

	if other := MigrationChecksum([]byte("CREATE TABLE t (id BIGINT);\n")); other == got {
		t.Fatal("expected different SQL content to produce a different checksum")
	}

	// Verify every embedded migration produces a deterministic 64-char SHA-256 checksum.
	names, err := ListMigrationNames()
	if err != nil {
		t.Fatalf("ListMigrationNames: %v", err)
	}
	for _, name := range names {
		raw, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		sum := MigrationChecksum(raw)
		if len(sum) != 64 || sum != MigrationChecksum(raw) {
			t.Fatalf("invalid or non-deterministic checksum for %s: %q", name, sum)
		}
	}
}

func TestParseNoTransactionDirective(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want bool
	}{
		{
			name: "first line directive",
			sql:  "-- +migrate no-transaction\nCREATE INDEX CONCURRENTLY idx_a ON t(c);",
			want: true,
		},
		{
			name: "after title comment and blank line with CRLF",
			sql:  "-- 0099_idx.sql\r\n\r\n--   +migrate   NO-TRANSACTION  \r\nCREATE INDEX CONCURRENTLY idx_a ON t(c);",
			want: true,
		},
		{
			name: "regular migration without directive",
			sql:  "-- 0001_init.sql\nCREATE TABLE users (id UUID PRIMARY KEY);",
			want: false,
		},
		{
			name: "directive after SQL statement is ignored",
			sql:  "CREATE TABLE t (id INT);\n-- +migrate no-transaction\nCREATE INDEX idx_a ON t(id);",
			want: false,
		},
		{
			name: "other migrate comment",
			sql:  "-- +migrate transactional\nCREATE TABLE t (id INT);",
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseNoTransactionDirective(tc.sql); got != tc.want {
				t.Fatalf("ParseNoTransactionDirective() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSplitSQLStatements(t *testing.T) {
	script := `
-- +migrate no-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_msg_one ON messages (user_id, created_at);
/* comment with ; semicolon /* nested ; */ still comment */
INSERT INTO settings (k, v) VALUES ('semi;colon', $$block;with;semicolons$$);
-- trailing comment only;
`
	stmts := splitSQLStatements(script)
	if len(stmts) != 2 {
		t.Fatalf("got %d statements, want 2: %#v", len(stmts), stmts)
	}
	if !strings.Contains(stmts[0], "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_msg_one") {
		t.Errorf("unexpected stmt[0]: %q", stmts[0])
	}
	if !strings.Contains(stmts[1], "'semi;colon'") || !strings.Contains(stmts[1], "$$block;with;semicolons$$") {
		t.Errorf("unexpected stmt[1]: %q", stmts[1])
	}
}

func TestEvaluateMigrationStatusAndDryRunFiltering(t *testing.T) {
	names := []string{"0001_init.sql", "0002_legacy.sql", "0003_concurrent.sql"}
	files := map[string][]byte{
		"0001_init.sql":       []byte("CREATE TABLE a (id INT);"),
		"0002_legacy.sql":     []byte("CREATE TABLE b (id INT);"),
		"0003_concurrent.sql": []byte("-- +migrate no-transaction\nCREATE INDEX CONCURRENTLY idx_b ON b(id);"),
	}

	now := time.Now().UTC()
	applied := map[string]appliedMigrationRecord{
		"0001_init.sql": {
			Checksum:  MigrationChecksum(files["0001_init.sql"]),
			AppliedAt: now,
		},
		// Legacy row prior to checksum column backfill
		"0002_legacy.sql": {
			Checksum:  "",
			AppliedAt: now,
		},
	}

	status := evaluateMigrationStatus(names, files, applied)
	if len(status) != 3 {
		t.Fatalf("status len = %d, want 3", len(status))
	}
	if !status[0].Applied || status[0].ChecksumMismatch {
		t.Errorf("0001 status mismatch: %+v", status[0])
	}
	if !status[1].Applied || status[1].ChecksumMismatch {
		t.Errorf("legacy empty checksum should not trigger mismatch: %+v", status[1])
	}
	if status[2].Applied || !status[2].NoTransaction {
		t.Errorf("0003 should be pending and NoTransaction=true: %+v", status[2])
	}

	pending, err := filterPendingMigrations(status)
	if err != nil {
		t.Fatalf("filterPendingMigrations unexpected error: %v", err)
	}
	if len(pending) != 1 || pending[0].Version != "0003_concurrent.sql" {
		t.Fatalf("pending = %+v, want [0003_concurrent.sql]", pending)
	}

	// Tampered migration must fail dry-run filtering.
	applied["0001_init.sql"] = appliedMigrationRecord{
		Checksum:  "deadbeef",
		AppliedAt: now,
	}
	tamperedStatus := evaluateMigrationStatus(names, files, applied)
	if !tamperedStatus[0].ChecksumMismatch {
		t.Fatal("expected ChecksumMismatch=true for tampered 0001")
	}
	if _, err := filterPendingMigrations(tamperedStatus); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got %v", err)
	}
}
