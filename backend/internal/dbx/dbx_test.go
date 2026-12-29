package dbx

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDetectDialectAndDialectHelpers(t *testing.T) {
	if got := DetectDialect("sqlite:///tmp/bryfo.db"); got != DialectSQLite {
		t.Fatalf("expected sqlite, got %s", got)
	}
	if got := DetectDialect("sqlite:/tmp/bryfo.db"); got != DialectSQLite {
		t.Fatalf("expected sqlite for sqlite: prefix, got %s", got)
	}
	if got := DetectDialect("sqlite::memory:"); got != DialectSQLite {
		t.Fatalf("expected sqlite for sqlite::memory:, got %s", got)
	}
	if got := DetectDialect(":memory:"); got != DialectSQLite {
		t.Fatalf("expected sqlite, got %s", got)
	}
	if got := DetectDialect("postgres://user:pass@127.0.0.1:5432/bryfo"); got != DialectPostgres {
		t.Fatalf("expected postgres, got %s", got)
	}

	pgD := NewDialect(DialectPostgres)
	slD := NewDialect(DialectSQLite)
	if pgD.ForUpdate() != " FOR UPDATE" || slD.ForUpdate() != "" {
		t.Fatalf("unexpected ForUpdate: pg=%q sqlite=%q", pgD.ForUpdate(), slD.ForUpdate())
	}
	inSQL, nextIdx := slD.InClause("id", 3, 3)
	if inSQL != "id IN ($3, $4, $5)" || nextIdx != 6 {
		t.Fatalf("unexpected InClause: %q next=%d", inSQL, nextIdx)
	}
}

func TestSQLiteTypesRoundTripAndErrors(t *testing.T) {
	db := OpenTestSQLite(t)
	ctx := context.Background()

	_, err := db.Exec(ctx, `
		CREATE TABLE parents (
			id TEXT PRIMARY KEY,
			email TEXT NOT NULL UNIQUE
		);
		CREATE TABLE items (
			id TEXT PRIMARY KEY,
			parent_id TEXT NOT NULL REFERENCES parents(id) ON DELETE CASCADE,
			tags TEXT NOT NULL DEFAULT '[]',
			ref_ids TEXT NOT NULL DEFAULT '[]',
			meta TEXT NOT NULL DEFAULT '{}',
			active INTEGER NOT NULL DEFAULT 0,
			opt_time TEXT,
			created_at TEXT NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("create tables failed: %v", err)
	}

	parentID := uuid.New()
	if _, err := db.Exec(ctx, `INSERT INTO parents (id, email) VALUES ($1, $2)`, parentID, "user@example.com"); err != nil {
		t.Fatalf("insert parent failed: %v", err)
	}

	// Unique constraint normalization.
	if _, err := db.Exec(ctx, `INSERT INTO parents (id, email) VALUES ($1, $2)`, uuid.New(), "user@example.com"); !IsUniqueViolation(err) || !errors.Is(err, ErrUniqueViolation) {
		t.Fatalf("expected IsUniqueViolation/ErrUniqueViolation, got %v", err)
	}

	// Foreign key enforcement (PRAGMA foreign_keys = ON).
	if _, err := db.Exec(ctx, `
		INSERT INTO items (id, parent_id, created_at) VALUES ($1, $2, $3)
	`, uuid.New(), uuid.New(), NowUTC()); !IsForeignKeyViolation(err) || !errors.Is(err, ErrForeignKeyViolation) {
		t.Fatalf("expected IsForeignKeyViolation/ErrForeignKeyViolation, got %v", err)
	}

	// Full smart arg/scan roundtrip including RETURNING.
	itemID := uuid.New()
	refA, refB := uuid.New(), uuid.New()
	now := NowUTC()
	var returnedID uuid.UUID
	err = db.QueryRow(ctx, `
		INSERT INTO items (id, parent_id, tags, ref_ids, meta, active, opt_time, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`, itemID, parentID, []string{"inbox", "中文"}, []uuid.UUID{refA, refB}, json.RawMessage(`{"k":"v"}`), true, &now, now).Scan(&returnedID)
	if err != nil || returnedID != itemID {
		t.Fatalf("insert returning failed: id=%v err=%v", returnedID, err)
	}

	var (
		gotID      uuid.UUID
		gotTags    []string
		gotRefs    []uuid.UUID
		gotMeta    json.RawMessage
		gotActive  bool
		gotOptTime *time.Time
		gotCreated time.Time
	)
	err = db.QueryRow(ctx, `
		SELECT id, tags, ref_ids, meta, active, opt_time, created_at FROM items WHERE id = $1
	`, itemID).Scan(&gotID, &gotTags, &gotRefs, &gotMeta, &gotActive, &gotOptTime, &gotCreated)
	if err != nil {
		t.Fatalf("select scan failed: %v", err)
	}
	if gotID != itemID || !gotActive || len(gotTags) != 2 || gotTags[1] != "中文" || len(gotRefs) != 2 || gotRefs[0] != refA {
		t.Fatalf("unexpected roundtrip values: id=%v active=%v tags=%v refs=%v", gotID, gotActive, gotTags, gotRefs)
	}
	if gotOptTime == nil || !gotOptTime.Equal(now) || !gotCreated.Equal(now) {
		t.Fatalf("unexpected timestamps: opt=%v created=%v want=%v", gotOptTime, gotCreated, now)
	}
	if string(gotMeta) != `{"k":"v"}` {
		t.Fatalf("unexpected json meta: %s", string(gotMeta))
	}

	// Missing row returns unified ErrNoRows.
	var dummy string
	if err := db.QueryRow(ctx, `SELECT id FROM items WHERE id = $1`, uuid.New()).Scan(&dummy); !IsNoRows(err) {
		t.Fatalf("expected IsNoRows, got %v", err)
	}

	// ON DELETE CASCADE works because foreign_keys=ON.
	if _, err := db.Exec(ctx, `DELETE FROM parents WHERE id = $1`, parentID); err != nil {
		t.Fatalf("delete parent failed: %v", err)
	}
	var count int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM items`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("expected cascade delete to remove child items, count=%d err=%v", count, err)
	}
}

func TestSQLiteSavepointAndConcurrentDualPool(t *testing.T) {
	db := OpenTestSQLite(t)
	ctx := context.Background()

	if _, err := db.Exec(ctx, `CREATE TABLE kv (k TEXT PRIMARY KEY, v INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create kv failed: %v", err)
	}

	// Nested savepoint rollback leaves outer tx intact.
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatalf("begin write failed: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO kv (k, v) VALUES ($1, $2)`, "outer", 1); err != nil {
		t.Fatalf("insert outer failed: %v", err)
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatalf("begin savepoint failed: %v", err)
	}
	if _, err := sp.Exec(ctx, `INSERT INTO kv (k, v) VALUES ($1, $2)`, "inner", 2); err != nil {
		t.Fatalf("insert inner failed: %v", err)
	}
	if err := sp.Rollback(ctx); err != nil {
		t.Fatalf("rollback savepoint failed: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit outer failed: %v", err)
	}

	var cnt int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM kv`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("expected only outer row committed, cnt=%d err=%v", cnt, err)
	}

	// Concurrent writers + readers under -race must never deadlock or fail with SQLITE_BUSY.
	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for i := 0; i < 10; i++ {
		wg.Add(2)
		idx := i
		go func() {
			defer wg.Done()
			wtx, err := db.BeginWrite(ctx)
			if err != nil {
				errCh <- err
				return
			}
			if _, err := wtx.Exec(ctx, `INSERT INTO kv (k, v) VALUES ($1, $2) ON CONFLICT (k) DO UPDATE SET v = excluded.v`, uuid.New().String(), idx); err != nil {
				_ = wtx.Rollback(ctx)
				errCh <- err
				return
			}
			if err := wtx.Commit(ctx); err != nil {
				errCh <- err
			}
		}()
		go func() {
			defer wg.Done()
			var n int
			if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM kv`).Scan(&n); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent dual-pool error: %v", err)
	}
}

func TestSQLiteURIPathEncodingWithSpecialChars(t *testing.T) {
	// Ensure #, ?, %, and spaces are percent-encoded properly.
	dsn, isMem, filePath, err := normalizeSQLiteDSN("sqlite:///tmp/my dir/100% #data?.db")
	if err != nil {
		t.Fatalf("normalizeSQLiteDSN failed: %v", err)
	}
	if isMem {
		t.Fatal("expected file DB, got in-memory")
	}
	if filePath != "/tmp/my dir/100% #data?.db" {
		t.Fatalf("unexpected raw filePath: %q", filePath)
	}
	wantPrefix := "file:/tmp/my%20dir/100%25%20%23data%3F.db?"
	if !strings.HasPrefix(dsn, wantPrefix) {
		t.Fatalf("expected DSN prefix %q, got %q", wantPrefix, dsn)
	}

	// Open a real SQLite file inside a directory containing spaces, '#', and '%'.
	baseDir := filepath.Join(t.TempDir(), "Bryfo Data #1 100%")
	dbFile := filepath.Join(baseDir, "local mail#test.db")
	db, err := OpenSQLite(context.Background(), "sqlite://"+dbFile)
	if err != nil {
		t.Fatalf("OpenSQLite special path failed: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(context.Background(), `CREATE TABLE t (v TEXT NOT NULL); INSERT INTO t (v) VALUES ('ok')`); err != nil {
		t.Fatalf("write special path DB failed: %v", err)
	}
	var got string
	if err := db.QueryRow(context.Background(), `SELECT v FROM t`).Scan(&got); err != nil || got != "ok" {
		t.Fatalf("read special path DB failed: got=%q err=%v", got, err)
	}
	if _, err := os.Stat(dbFile); err != nil {
		t.Fatalf("expected DB file created at exact path %q: %v", dbFile, err)
	}
}

func TestNormalizeSQLiteDriverErrorMessages(t *testing.T) {
	cases := []struct {
		raw  string
		want error
		fn   func(error) bool
	}{
		{"UNIQUE constraint failed: users.email", ErrUniqueViolation, IsUniqueViolation},
		{"FOREIGN KEY constraint failed", ErrForeignKeyViolation, IsForeignKeyViolation},
		{"database is locked", ErrRetryableLock, IsRetryableLock},
		{"database table is locked", ErrRetryableLock, IsRetryableLock},
	}
	for _, tc := range cases {
		got := normalizeErr(errors.New(tc.raw))
		if !errors.Is(got, tc.want) || !tc.fn(got) {
			t.Fatalf("normalizeErr(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestRewriteSQLitePlaceholdersAndOutOfOrderBinding(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   `SELECT 1`,
			want: `SELECT 1`,
		},
		{
			in:   `UPDATE threads SET primary_role = 'inbox', updated_at = $3 WHERE user_id = $1 AND id IN ($2)`,
			want: `UPDATE threads SET primary_role = 'inbox', updated_at = ?3 WHERE user_id = ?1 AND id IN (?2)`,
		},
		{
			in:   `SELECT '$1', "$2", $1, $12 -- $3` + "\n/* $4 */ WHERE a = $2 AND b = '$5''$6'",
			want: `SELECT '$1', "$2", ?1, ?12 -- $3` + "\n/* $4 */ WHERE a = ?2 AND b = '$5''$6'",
		},
		{
			in:   `SELECT $0, $1foo, $10`,
			want: `SELECT $0, $1foo, ?10`,
		},
	}
	for _, tc := range cases {
		if got := rewriteSQLitePlaceholders(tc.in); got != tc.want {
			t.Fatalf("rewriteSQLitePlaceholders(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
		}
	}

	// Execute a real out-of-order UPDATE inside a transaction (matching BatchUpdateThreads action=inbox)
	ctx := context.Background()
	db, err := OpenSQLite(ctx, "sqlite://:memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.Exec(ctx, `CREATE TABLE threads (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, primary_role TEXT NOT NULL, updated_at TEXT NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO threads (id, user_id, primary_role, updated_at) VALUES ($1, $2, 'archive', '2026-01-01T00:00:00Z')`, "t1", "u1"); err != nil {
		t.Fatalf("insert: %v", err)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	tag, err := tx.Exec(ctx, `UPDATE threads SET primary_role = 'inbox', updated_at = $3 WHERE user_id = $1 AND id IN ($2)`, "u1", "t1", "2026-12-29T04:00:00Z")
	if err != nil {
		t.Fatalf("out-of-order update: %v", err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("expected 1 row affected, got %d", tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}

	var role, updatedAt string
	if err := db.QueryRow(ctx, `SELECT primary_role, updated_at FROM threads WHERE id = $2 AND user_id = $1`, "u1", "t1").Scan(&role, &updatedAt); err != nil {
		t.Fatalf("select: %v", err)
	}
	if role != "inbox" || updatedAt != "2026-12-29T04:00:00Z" {
		t.Fatalf("unexpected row after out-of-order update: role=%q updated_at=%q", role, updatedAt)
	}
}
