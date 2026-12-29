package dbx

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

var sqliteMemSeq atomic.Uint64

type sqliteTuningProfile struct {
	readerMaxOpenConns int
	readerMaxIdleConns int
	cacheSizeKB        int    // negative value means KiB (SQLite convention)
	journalSizeLimit   int64  // bytes
	mmapSize           int64  // bytes; 0 disables mmap
	autoVacuum         string // e.g. "INCREMENTAL" or ""
	synchronous        string
	tempStore          string
	busyTimeoutMs      int
	foreignKeys        bool
}

func defaultSQLiteProfile() sqliteTuningProfile {
	return sqliteProfileForOS(runtime.GOOS, strconv.IntSize)
}

func sqliteProfileForOS(goos string, intSize int) sqliteTuningProfile {
	if goos == "android" || goos == "ios" {
		return sqliteTuningProfile{
			readerMaxOpenConns: 2,
			readerMaxIdleConns: 2,
			cacheSizeKB:        -4000, // 4 MiB/conn -> 12 MiB max (1 writer + 2 readers)
			journalSizeLimit:   8 * 1024 * 1024,
			mmapSize:           0,
			autoVacuum:         "INCREMENTAL",
			synchronous:        "NORMAL",
			tempStore:          "MEMORY",
			busyTimeoutMs:      5000,
			foreignKeys:        true,
		}
	}
	var mmapSize int64
	if intSize >= 64 {
		mmapSize = 64 * 1024 * 1024 // 64 MiB read mmap on 64-bit desktop/server
	}
	return sqliteTuningProfile{
		readerMaxOpenConns: 2,
		readerMaxIdleConns: 2,
		cacheSizeKB:        -8000, // 8 MiB/conn -> 24 MiB max (1 writer + 2 readers)
		journalSizeLimit:   16 * 1024 * 1024,
		mmapSize:           mmapSize,
		autoVacuum:         "",
		synchronous:        "NORMAL",
		tempStore:          "MEMORY",
		busyTimeoutMs:      5000,
		foreignKeys:        true,
	}
}

// ShrinkSQLiteMemory asks SQLite to optimize planner statistics and release
// unused page-cache memory back to the allocator. Safe no-op on PostgreSQL or nil DB.
func ShrinkSQLiteMemory(ctx context.Context, database DB) error {
	if database == nil || database.Dialect().Name() != DialectSQLite {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var firstErr error
	if _, err := database.Exec(ctx, `PRAGMA optimize`); err != nil && firstErr == nil {
		firstErr = err
	}
	if _, err := database.Exec(ctx, `PRAGMA shrink_memory`); err != nil && firstErr == nil {
		firstErr = err
	}
	if s, ok := database.(*sqliteDB); ok && !s.isMemory && s.reader != nil && s.reader != s.writer {
		_, _ = s.reader.ExecContext(ctx, `PRAGMA shrink_memory`)
	}
	return firstErr
}

type sqliteDB struct {
	writer   *sql.DB
	reader   *sql.DB
	isMemory bool
}

// OpenSQLite opens an SQLite database (modernc.org/sqlite on desktop/server,
// mattn/go-sqlite3 via CGO on Android/iOS) with WAL mode, foreign keys enabled,
// busy_timeout, and a serialized single-writer + concurrent-reader pool.
func OpenSQLite(ctx context.Context, rawDSN string) (DB, error) {
	dsn, isMemory, filePath, err := normalizeSQLiteDSN(rawDSN)
	if err != nil {
		return nil, err
	}
	if !isMemory && filePath != "" {
		if dir := filepath.Dir(filePath); dir != "" && dir != "." {
			if mkErr := os.MkdirAll(dir, 0o700); mkErr != nil {
				return nil, fmt.Errorf("dbx.OpenSQLite: mkdir %s: %w", dir, mkErr)
			}
		}
	}

	writer, err := sql.Open(sqliteDriverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("dbx.OpenSQLite: open writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	writer.SetConnMaxLifetime(0)

	if err := writer.PingContext(ctx); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("dbx.OpenSQLite: ping writer: %w", err)
	}

	// For in-memory databases, share the single serialized connection so tables are always visible
	// across transactions without shared-cache lock contention.
	if isMemory {
		return &sqliteDB{writer: writer, reader: writer, isMemory: true}, nil
	}

	profile := defaultSQLiteProfile()
	reader, err := sql.Open(sqliteDriverName, dsn)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("dbx.OpenSQLite: open reader: %w", err)
	}
	reader.SetMaxOpenConns(profile.readerMaxOpenConns)
	reader.SetMaxIdleConns(profile.readerMaxIdleConns)
	reader.SetConnMaxLifetime(0)

	if err := reader.PingContext(ctx); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return nil, fmt.Errorf("dbx.OpenSQLite: ping reader: %w", err)
	}

	return &sqliteDB{writer: writer, reader: reader, isMemory: false}, nil
}

func normalizeSQLiteDSN(raw string) (dsn string, isMemory bool, filePath string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, "", fmt.Errorf("dbx.OpenSQLite: empty DSN")
	}

	lower := strings.ToLower(trimmed)
	if lower == ":memory:" || lower == "sqlite://:memory:" || lower == "sqlite3://:memory:" || lower == "sqlite::memory:" {
		id := sqliteMemSeq.Add(1)
		return buildSQLiteMemoryDSN(id), true, "", nil
	}

	if strings.HasPrefix(lower, "file:") {
		return applySQLiteFileURIOptions(trimmed, lower), strings.Contains(lower, "mode=memory"), "", nil
	}

	if strings.HasPrefix(lower, "sqlite://") {
		filePath = trimmed[len("sqlite://"):]
	} else if strings.HasPrefix(lower, "sqlite3://") {
		filePath = trimmed[len("sqlite3://"):]
	} else if strings.HasPrefix(lower, "sqlite:") {
		filePath = trimmed[len("sqlite:"):]
	} else {
		filePath = trimmed
	}

	// Strip optional query portion if user passed sqlite:///path/db?foo=bar
	extraQuery := ""
	if qIdx := strings.IndexByte(filePath, '?'); qIdx >= 0 && strings.Contains(filePath[qIdx+1:], "=") {
		extraQuery = filePath[qIdx+1:]
		filePath = filePath[:qIdx]
	}
	if filePath == "" {
		return "", false, "", fmt.Errorf("dbx.OpenSQLite: missing file path in %q", raw)
	}

	return buildSQLiteFileDSN(filePath, extraQuery), false, filePath, nil
}

// encodeSQLiteURIPath percent-encodes characters that carry special meaning in SQLite file: URIs
// while preserving path separators and Windows drive letters.
func encodeSQLiteURIPath(p string) string {
	return strings.NewReplacer(
		"%", "%25",
		"#", "%23",
		"?", "%3F",
		" ", "%20",
	).Replace(p)
}

func (s *sqliteDB) Dialect() Dialect  { return NewDialect(DialectSQLite) }
func (s *sqliteDB) UnderlyingPG() any { return nil }

func (s *sqliteDB) Ping(ctx context.Context) error {
	return s.writer.PingContext(ctx)
}

func (s *sqliteDB) Close() error {
	var firstErr error
	if !s.isMemory && s.reader != nil && s.reader != s.writer {
		if err := s.reader.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.writer != nil {
		if err := s.writer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// isMutatingSQL ensures `INSERT/UPDATE/DELETE ... RETURNING` queries execute on the serialized writer pool.
func isMutatingSQL(query string) bool {
	upper := strings.ToUpper(strings.TrimSpace(query))
	for _, prefix := range []string{"INSERT", "UPDATE", "DELETE", "REPLACE", "CREATE", "ALTER", "DROP", "PRAGMA", "VACUUM", "REINDEX"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	if strings.HasPrefix(upper, "WITH") {
		return strings.Contains(upper, "INSERT ") || strings.Contains(upper, "UPDATE ") || strings.Contains(upper, "DELETE ")
	}
	return false
}

// rewriteSQLitePlaceholders converts PostgreSQL-style numbered placeholders
// (`$1`, `$2`, ...) to SQLite's native numbered parameter syntax (`?1`, `?2`, ...).
//
// Why this is critical: SQLite's C parser treats `$NNN` as a *named* parameter
// indexed in order of first appearance, whereas `?NNN` explicitly sets the
// 1-based positional parameter index. `modernc.org/sqlite` adds custom `$N`
// handling, but `mattn/go-sqlite3` (CGO on Android/iOS) binds positional args
// directly to `args[i].Ordinal`, so any query with out-of-order placeholders
// (e.g. `SET updated_at = $3 WHERE user_id = $1 AND id IN ($2)`) silently
// misbinds parameters unless rewritten to `?N`.
func rewriteSQLitePlaceholders(query string) string {
	if strings.IndexByte(query, '$') < 0 {
		return query
	}
	var b strings.Builder
	b.Grow(len(query))
	n := len(query)
	i := 0
	for i < n {
		ch := query[i]
		// Single-quoted string literal ('...''...')
		if ch == '\'' {
			b.WriteByte(ch)
			i++
			for i < n {
				c := query[i]
				b.WriteByte(c)
				i++
				if c == '\'' {
					if i < n && query[i] == '\'' {
						b.WriteByte(query[i])
						i++
						continue
					}
					break
				}
			}
			continue
		}
		// Double-quoted identifier ("...""...")
		if ch == '"' {
			b.WriteByte(ch)
			i++
			for i < n {
				c := query[i]
				b.WriteByte(c)
				i++
				if c == '"' {
					if i < n && query[i] == '"' {
						b.WriteByte(query[i])
						i++
						continue
					}
					break
				}
			}
			continue
		}
		// Line comment (-- ...\n)
		if ch == '-' && i+1 < n && query[i+1] == '-' {
			b.WriteByte('-')
			b.WriteByte('-')
			i += 2
			for i < n {
				c := query[i]
				b.WriteByte(c)
				i++
				if c == '\n' {
					break
				}
			}
			continue
		}
		// Block comment (/* ... */)
		if ch == '/' && i+1 < n && query[i+1] == '*' {
			b.WriteByte('/')
			b.WriteByte('*')
			i += 2
			for i < n {
				c := query[i]
				b.WriteByte(c)
				i++
				if c == '*' && i < n && query[i] == '/' {
					b.WriteByte('/')
					i++
					break
				}
			}
			continue
		}
		// PostgreSQL numbered placeholder: $<digits> not followed by identifier char
		if ch == '$' && i+1 < n && query[i+1] >= '1' && query[i+1] <= '9' {
			j := i + 1
			for j < n && query[j] >= '0' && query[j] <= '9' {
				j++
			}
			// Guard against identifiers like $1foo or $$dollar-quoted$$
			if j == n || !isSQLIdentCont(query[j]) {
				b.WriteByte('?')
				b.WriteString(query[i+1 : j])
				i = j
				continue
			}
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}

func isSQLIdentCont(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '$'
}

func (s *sqliteDB) Exec(ctx context.Context, query string, args ...any) (CommandTag, error) {
	res, err := s.writer.ExecContext(ctx, rewriteSQLitePlaceholders(query), encodeSQLiteArgs(args)...)
	if err != nil {
		return simpleCommandTag(0), normalizeErr(err)
	}
	n, _ := res.RowsAffected()
	return simpleCommandTag(n), nil
}

func (s *sqliteDB) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	target := s.reader
	if isMutatingSQL(query) {
		target = s.writer
	}
	rows, err := target.QueryContext(ctx, rewriteSQLitePlaceholders(query), encodeSQLiteArgs(args)...)
	if err != nil {
		return nil, normalizeErr(err)
	}
	return &sqliteRows{rows: rows}, nil
}

func (s *sqliteDB) QueryRow(ctx context.Context, query string, args ...any) Row {
	target := s.reader
	if isMutatingSQL(query) {
		target = s.writer
	}
	rows, err := target.QueryContext(ctx, rewriteSQLitePlaceholders(query), encodeSQLiteArgs(args)...)
	if err != nil {
		return &sqliteSingleRow{err: normalizeErr(err)}
	}
	return &sqliteSingleRow{rows: rows}
}

func (s *sqliteDB) Begin(ctx context.Context) (Tx, error) {
	return s.beginSQLite(ctx, true)
}

func (s *sqliteDB) BeginWrite(ctx context.Context) (Tx, error) {
	return s.beginSQLite(ctx, true)
}

func (s *sqliteDB) beginSQLite(ctx context.Context, immediate bool) (Tx, error) {
	conn, err := s.writer.Conn(ctx)
	if err != nil {
		return nil, normalizeErr(err)
	}
	stmt := "BEGIN IMMEDIATE"
	if !immediate {
		stmt = "BEGIN DEFERRED"
	}
	if _, err := conn.ExecContext(ctx, stmt); err != nil {
		_ = conn.Close()
		return nil, normalizeErr(err)
	}
	return &sqliteTx{
		conn:  conn,
		spSeq: &atomic.Int64{},
	}, nil
}

type sqliteTx struct {
	conn   *sql.Conn
	spName string // empty for root tx, non-empty for nested savepoint tx
	spSeq  *atomic.Int64
	mu     sync.Mutex
	closed bool
}

func (t *sqliteTx) Dialect() Dialect { return NewDialect(DialectSQLite) }

func (t *sqliteTx) Exec(ctx context.Context, query string, args ...any) (CommandTag, error) {
	res, err := t.conn.ExecContext(ctx, rewriteSQLitePlaceholders(query), encodeSQLiteArgs(args)...)
	if err != nil {
		return simpleCommandTag(0), normalizeErr(err)
	}
	n, _ := res.RowsAffected()
	return simpleCommandTag(n), nil
}

func (t *sqliteTx) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	rows, err := t.conn.QueryContext(ctx, rewriteSQLitePlaceholders(query), encodeSQLiteArgs(args)...)
	if err != nil {
		return nil, normalizeErr(err)
	}
	return &sqliteRows{rows: rows}, nil
}

func (t *sqliteTx) QueryRow(ctx context.Context, query string, args ...any) Row {
	rows, err := t.conn.QueryContext(ctx, rewriteSQLitePlaceholders(query), encodeSQLiteArgs(args)...)
	if err != nil {
		return &sqliteSingleRow{err: normalizeErr(err)}
	}
	return &sqliteSingleRow{rows: rows}
}

func (t *sqliteTx) Begin(ctx context.Context) (Tx, error) {
	sp := fmt.Sprintf("dbx_sp_%d", t.spSeq.Add(1))
	if _, err := t.conn.ExecContext(ctx, "SAVEPOINT "+sp); err != nil {
		return nil, normalizeErr(err)
	}
	return &sqliteTx{
		conn:   t.conn,
		spName: sp,
		spSeq:  t.spSeq,
	}, nil
}

func (t *sqliteTx) Commit(ctx context.Context) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	t.mu.Unlock()

	if t.spName != "" {
		_, err := t.conn.ExecContext(ctx, "RELEASE SAVEPOINT "+t.spName)
		return normalizeErr(err)
	}
	_, err := t.conn.ExecContext(ctx, "COMMIT")
	closeErr := t.conn.Close()
	if err != nil {
		return normalizeErr(err)
	}
	return normalizeErr(closeErr)
}

func (t *sqliteTx) Rollback(ctx context.Context) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	t.mu.Unlock()

	if t.spName != "" {
		_, rErr := t.conn.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+t.spName)
		_, relErr := t.conn.ExecContext(ctx, "RELEASE SAVEPOINT "+t.spName)
		if rErr != nil {
			return normalizeErr(rErr)
		}
		return normalizeErr(relErr)
	}
	_, err := t.conn.ExecContext(ctx, "ROLLBACK")
	closeErr := t.conn.Close()
	if err != nil && !errors.Is(err, sql.ErrTxDone) {
		return normalizeErr(err)
	}
	return normalizeErr(closeErr)
}

// ============================================================
// Transparent SQLite Arg Encoding & Row Scanning Adapter
// ============================================================

func encodeSQLiteArgs(args []any) []any {
	if len(args) == 0 {
		return nil
	}
	out := make([]any, len(args))
	for i, a := range args {
		out[i] = encodeSQLiteArg(a)
	}
	return out
}

func encodeSQLiteArg(arg any) any {
	if arg == nil {
		return nil
	}
	switch v := arg.(type) {
	case time.Time:
		return FormatTimeUTC(v)
	case *time.Time:
		if v == nil {
			return nil
		}
		return FormatTimeUTC(*v)
	case uuid.UUID:
		return v.String()
	case *uuid.UUID:
		if v == nil {
			return nil
		}
		return v.String()
	case json.RawMessage:
		if len(v) == 0 {
			return nil
		}
		return string(v)
	case *json.RawMessage:
		if v == nil || len(*v) == 0 {
			return nil
		}
		return string(*v)
	case []string:
		if len(v) == 0 {
			return "[]"
		}
		raw, _ := json.Marshal(v)
		return string(raw)
	case []uuid.UUID:
		if len(v) == 0 {
			return "[]"
		}
		strs := make([]string, len(v))
		for i, id := range v {
			strs[i] = id.String()
		}
		raw, _ := json.Marshal(strs)
		return string(raw)
	case bool:
		if v {
			return int64(1)
		}
		return int64(0)
	case *bool:
		if v == nil {
			return nil
		}
		if *v {
			return int64(1)
		}
		return int64(0)
	default:
		return arg
	}
}

type sqliteRows struct {
	rows *sql.Rows
}

func (r *sqliteRows) Close()     { _ = r.rows.Close() }
func (r *sqliteRows) Err() error { return normalizeErr(r.rows.Err()) }
func (r *sqliteRows) Next() bool { return r.rows.Next() }

func (r *sqliteRows) Scan(dest ...any) error {
	return scanWithSQLiteAdapter(r.rows.Scan, dest...)
}

type sqliteSingleRow struct {
	rows *sql.Rows
	err  error
}

func (r *sqliteSingleRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if r.rows == nil {
		return ErrNoRows
	}
	defer func() { _ = r.rows.Close() }()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return normalizeErr(err)
		}
		return ErrNoRows
	}
	return scanWithSQLiteAdapter(r.rows.Scan, dest...)
}

func scanWithSQLiteAdapter(scanFn func(dest ...any) error, dest ...any) error {
	if len(dest) == 0 {
		return nil
	}
	needsAdapter := false
	for _, d := range dest {
		switch d.(type) {
		case *time.Time, **time.Time, *uuid.UUID, **uuid.UUID, *json.RawMessage, *[]string, *[]uuid.UUID, *bool, **bool:
			needsAdapter = true
		}
	}
	if !needsAdapter {
		return normalizeErr(scanFn(dest...))
	}

	rawHolders := make([]any, len(dest))
	scanTargets := make([]any, len(dest))
	adapted := make([]bool, len(dest))
	for i, d := range dest {
		switch d.(type) {
		case *time.Time, **time.Time, *uuid.UUID, **uuid.UUID, *json.RawMessage, *[]string, *[]uuid.UUID, *bool, **bool:
			adapted[i] = true
			scanTargets[i] = &rawHolders[i]
		default:
			scanTargets[i] = d
		}
	}
	if err := scanFn(scanTargets...); err != nil {
		return normalizeErr(err)
	}

	for i, d := range dest {
		if !adapted[i] {
			continue
		}
		val := rawHolders[i]
		switch target := d.(type) {
		case *time.Time:
			if val == nil {
				*target = time.Time{}
				continue
			}
			parsed, err := ParseTimeUTC(val)
			if err != nil {
				return err
			}
			*target = parsed

		case **time.Time:
			if val == nil {
				*target = nil
				continue
			}
			parsed, err := ParseTimeUTC(val)
			if err != nil {
				return err
			}
			*target = &parsed

		case *uuid.UUID:
			if val == nil {
				*target = uuid.Nil
				continue
			}
			var u UUID
			if err := u.Scan(val); err != nil {
				return err
			}
			*target = u.UUID

		case **uuid.UUID:
			if val == nil {
				*target = nil
				continue
			}
			var u UUID
			if err := u.Scan(val); err != nil {
				return err
			}
			parsed := u.UUID
			*target = &parsed

		case *json.RawMessage:
			if val == nil {
				*target = nil
				continue
			}
			switch b := val.(type) {
			case []byte:
				cp := make([]byte, len(b))
				copy(cp, b)
				*target = cp
			case string:
				*target = json.RawMessage(b)
			default:
				return fmt.Errorf("dbx: cannot scan %T into json.RawMessage", val)
			}

		case *[]string:
			out, err := decodeStringSlice(val)
			if err != nil {
				return err
			}
			*target = out

		case *[]uuid.UUID:
			out, err := decodeUUIDSlice(val)
			if err != nil {
				return err
			}
			*target = out

		case *bool:
			b, err := decodeSQLiteBool(val)
			if err != nil {
				return err
			}
			*target = b

		case **bool:
			if val == nil {
				*target = nil
				continue
			}
			b, err := decodeSQLiteBool(val)
			if err != nil {
				return err
			}
			*target = &b
		}
	}
	return nil
}

func decodeSQLiteBool(val any) (bool, error) {
	if val == nil {
		return false, nil
	}
	switch v := val.(type) {
	case bool:
		return v, nil
	case int64:
		return v != 0, nil
	case int:
		return v != 0, nil
	case string:
		lower := strings.ToLower(strings.TrimSpace(v))
		return lower == "1" || lower == "true" || lower == "t", nil
	case []byte:
		lower := strings.ToLower(strings.TrimSpace(string(v)))
		return lower == "1" || lower == "true" || lower == "t", nil
	default:
		return false, fmt.Errorf("dbx: cannot scan %T into bool", val)
	}
}
