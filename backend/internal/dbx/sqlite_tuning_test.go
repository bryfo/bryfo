package dbx

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
)

type stubPGDB struct{}

func (stubPGDB) Exec(context.Context, string, ...any) (CommandTag, error) {
	return simpleCommandTag(0), nil
}
func (stubPGDB) Query(context.Context, string, ...any) (Rows, error) { return nil, nil }
func (stubPGDB) QueryRow(context.Context, string, ...any) Row        { return nil }
func (stubPGDB) Dialect() Dialect                                    { return NewDialect(DialectPostgres) }
func (stubPGDB) Begin(context.Context) (Tx, error)                   { return nil, nil }
func (stubPGDB) BeginWrite(context.Context) (Tx, error)              { return nil, nil }
func (stubPGDB) Ping(context.Context) error                          { return nil }
func (stubPGDB) Close() error                                        { return nil }
func (stubPGDB) UnderlyingPG() any                                   { return nil }

func TestSQLiteTuningProfiles(t *testing.T) {
	for _, goos := range []string{"android", "ios"} {
		p := sqliteProfileForOS(goos, 64)
		if p.readerMaxOpenConns != 2 || p.readerMaxIdleConns != 2 {
			t.Fatalf("%s: expected reader pool 2/2, got %d/%d", goos, p.readerMaxOpenConns, p.readerMaxIdleConns)
		}
		if p.cacheSizeKB != -4000 {
			t.Fatalf("%s: expected cache_size -4000, got %d", goos, p.cacheSizeKB)
		}
		if p.journalSizeLimit != 8388608 {
			t.Fatalf("%s: expected journal_size_limit 8388608, got %d", goos, p.journalSizeLimit)
		}
		if p.autoVacuum != "INCREMENTAL" {
			t.Fatalf("%s: expected auto_vacuum INCREMENTAL, got %q", goos, p.autoVacuum)
		}
		if p.mmapSize != 0 {
			t.Fatalf("%s: expected mmap_size 0, got %d", goos, p.mmapSize)
		}
		if p.synchronous != "NORMAL" || p.tempStore != "MEMORY" || p.busyTimeoutMs != 5000 || !p.foreignKeys {
			t.Fatalf("%s: unexpected core pragma profile: %+v", goos, p)
		}
	}

	desk64 := sqliteProfileForOS("linux", 64)
	if desk64.readerMaxOpenConns != 2 || desk64.readerMaxIdleConns != 2 {
		t.Fatalf("desktop: expected reader pool 2/2, got %d/%d", desk64.readerMaxOpenConns, desk64.readerMaxIdleConns)
	}
	if desk64.cacheSizeKB != -8000 {
		t.Fatalf("desktop: expected cache_size -8000, got %d", desk64.cacheSizeKB)
	}
	if desk64.journalSizeLimit != 16777216 {
		t.Fatalf("desktop: expected journal_size_limit 16777216, got %d", desk64.journalSizeLimit)
	}
	if desk64.mmapSize != 67108864 {
		t.Fatalf("desktop 64-bit: expected mmap_size 67108864, got %d", desk64.mmapSize)
	}

	desk32 := sqliteProfileForOS("linux", 32)
	if desk32.mmapSize != 0 {
		t.Fatalf("desktop 32-bit: expected mmap_size 0, got %d", desk32.mmapSize)
	}
}

func TestSQLiteFilePragmasAndShrinkMemory(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "tuned.db")
	db, err := OpenSQLite(ctx, "sqlite://"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = db.Close() }()

	want := defaultSQLiteProfile()

	s, ok := db.(*sqliteDB)
	if !ok {
		t.Fatalf("expected *sqliteDB, got %T", db)
	}
	if got := s.reader.Stats().MaxOpenConnections; got != want.readerMaxOpenConns {
		t.Fatalf("reader MaxOpenConnections = %d, want %d", got, want.readerMaxOpenConns)
	}

	var cacheSize int
	if err := db.QueryRow(ctx, `PRAGMA cache_size`).Scan(&cacheSize); err != nil {
		t.Fatalf("PRAGMA cache_size: %v", err)
	}
	if cacheSize != want.cacheSizeKB {
		t.Fatalf("PRAGMA cache_size = %d, want %d", cacheSize, want.cacheSizeKB)
	}

	var journalLimit int64
	if err := db.QueryRow(ctx, `PRAGMA journal_size_limit`).Scan(&journalLimit); err != nil {
		t.Fatalf("PRAGMA journal_size_limit: %v", err)
	}
	if journalLimit != want.journalSizeLimit {
		t.Fatalf("PRAGMA journal_size_limit = %d, want %d", journalLimit, want.journalSizeLimit)
	}

	var syncMode int
	if err := db.QueryRow(ctx, `PRAGMA synchronous`).Scan(&syncMode); err != nil {
		t.Fatalf("PRAGMA synchronous: %v", err)
	}
	if syncMode != 1 { // 1 == NORMAL
		t.Fatalf("PRAGMA synchronous = %d, want 1 (NORMAL)", syncMode)
	}

	var foreignKeys int
	if err := db.QueryRow(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("PRAGMA foreign_keys = %d, want 1", foreignKeys)
	}

	var tempStore int
	if err := db.QueryRow(ctx, `PRAGMA temp_store`).Scan(&tempStore); err != nil {
		t.Fatalf("PRAGMA temp_store: %v", err)
	}
	if tempStore != 2 { // 2 == MEMORY
		t.Fatalf("PRAGMA temp_store = %d, want 2 (MEMORY)", tempStore)
	}

	var busyTimeout int
	if err := db.QueryRow(ctx, `PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		t.Fatalf("PRAGMA busy_timeout: %v", err)
	}
	if busyTimeout != want.busyTimeoutMs {
		t.Fatalf("PRAGMA busy_timeout = %d, want %d", busyTimeout, want.busyTimeoutMs)
	}

	if strconv.IntSize >= 64 && want.mmapSize > 0 {
		var mmapSize int64
		if err := db.QueryRow(ctx, `PRAGMA mmap_size`).Scan(&mmapSize); err != nil {
			t.Fatalf("PRAGMA mmap_size: %v", err)
		}
		if mmapSize != want.mmapSize {
			t.Fatalf("PRAGMA mmap_size = %d, want %d", mmapSize, want.mmapSize)
		}
	}

	if err := ShrinkSQLiteMemory(ctx, db); err != nil {
		t.Fatalf("ShrinkSQLiteMemory(sqlite): %v", err)
	}
	if err := ShrinkSQLiteMemory(ctx, nil); err != nil {
		t.Fatalf("ShrinkSQLiteMemory(nil): %v", err)
	}
	if err := ShrinkSQLiteMemory(ctx, stubPGDB{}); err != nil {
		t.Fatalf("ShrinkSQLiteMemory(postgres): %v", err)
	}
}
