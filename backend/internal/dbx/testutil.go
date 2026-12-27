package dbx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// OpenTestSQLite opens an isolated temporary file-backed SQLite DB with full WAL dual-pool behavior.
func OpenTestSQLite(t testing.TB) DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := OpenSQLite(context.Background(), "sqlite://"+dbPath)
	if err != nil {
		t.Fatalf("OpenTestSQLite failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// RunDualDB runs fn against an isolated SQLite test DB and, when BRYFO_TEST_DATABASE_URL is configured,
// also runs fn against PostgreSQL so core contract tests exercise both dialects automatically.
func RunDualDB(t *testing.T, prepare func(t *testing.T, db DB), fn func(t *testing.T, db DB)) {
	t.Helper()

	t.Run("sqlite", func(t *testing.T) {
		db := OpenTestSQLite(t)
		if prepare != nil {
			prepare(t, db)
		}
		fn(t, db)
	})

	pgURL := strings.TrimSpace(os.Getenv("BRYFO_TEST_DATABASE_URL"))
	if pgURL == "" {
		return
	}
	t.Run("postgres", func(t *testing.T) {
		db, err := OpenPG(context.Background(), pgURL, 4)
		if err != nil {
			t.Fatalf("OpenPG failed: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if prepare != nil {
			prepare(t, db)
		}
		fn(t, db)
	})
}
