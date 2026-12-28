package db

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

const defaultMaxConns int32 = 16

type MigrationInfo struct {
	Version          string     `json:"version"`
	Checksum         string     `json:"checksum"`
	RecordedChecksum string     `json:"recorded_checksum,omitempty"`
	NoTransaction    bool       `json:"no_transaction"`
	Applied          bool       `json:"applied"`
	AppliedAt        *time.Time `json:"applied_at,omitempty"`
	ChecksumMismatch bool       `json:"checksum_mismatch,omitempty"`
}

type appliedMigrationRecord struct {
	Checksum  string
	AppliedAt time.Time
}

func Connect(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	return ConnectWithMaxConns(ctx, databaseURL, defaultMaxConns)
}

func ConnectWithMaxConns(ctx context.Context, databaseURL string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("db.Connect: parse config: %w", err)
	}
	if maxConns <= 0 {
		maxConns = defaultMaxConns
	}
	cfg.MaxConns = maxConns
	minConns := int32(2)
	if maxConns < minConns {
		minConns = maxConns
	}
	cfg.MinConns = minConns
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("db.Connect: create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db.Connect: ping database: %w", err)
	}
	return pool, nil
}

const migrateAdvisoryLockID int64 = 7418529630147

// MigrationChecksum returns the lowercase hex SHA-256 digest of a SQL migration file.
func MigrationChecksum(sqlBytes []byte) string {
	sum := sha256.Sum256(sqlBytes)
	return hex.EncodeToString(sum[:])
}

// ParseNoTransactionDirective reports whether the SQL file header specifies "-- +migrate no-transaction".
func ParseNoTransactionDirective(sqlText string) bool {
	normalized := strings.ReplaceAll(sqlText, "\r\n", "\n")
	for _, rawLine := range strings.Split(normalized, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "--") {
			// Stop scanning once actual SQL statements begin.
			break
		}
		commentBody := strings.TrimSpace(strings.TrimPrefix(line, "--"))
		fields := strings.Fields(commentBody)
		if len(fields) == 2 &&
			strings.EqualFold(fields[0], "+migrate") &&
			strings.EqualFold(fields[1], "no-transaction") {
			return true
		}
	}
	return false
}

func Migrate(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
	if pool == nil {
		return fmt.Errorf("db.Migrate: pool is nil")
	}

	// pg_advisory_lock is session-scoped in PostgreSQL; acquire a dedicated connection
	// so lock and unlock always execute on the exact same backend session.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("db.Migrate: acquire connection: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrateAdvisoryLockID); err != nil {
		return fmt.Errorf("db.Migrate: acquire advisory lock: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, migrateAdvisoryLockID)
	}()

	_, err = conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT PRIMARY KEY,
			checksum   TEXT NOT NULL DEFAULT '',
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		ALTER TABLE schema_migrations
			ADD COLUMN IF NOT EXISTS checksum TEXT NOT NULL DEFAULT '';
	`)
	if err != nil {
		return fmt.Errorf("db.Migrate: ensure schema_migrations: %w", err)
	}

	names, err := ListMigrationNames()
	if err != nil {
		return fmt.Errorf("db.Migrate: read embedded migrations: %w", err)
	}

	for _, name := range names {
		sqlBytes, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("db.Migrate: read migration %s: %w", name, err)
		}
		wantChecksum := MigrationChecksum(sqlBytes)

		var existingChecksum string
		err = conn.QueryRow(ctx, `SELECT COALESCE(checksum, '') FROM schema_migrations WHERE version = $1`, name).Scan(&existingChecksum)
		if err == nil {
			if existingChecksum == "" {
				if _, uerr := conn.Exec(ctx, `UPDATE schema_migrations SET checksum = $2 WHERE version = $1 AND COALESCE(checksum, '') = ''`, name, wantChecksum); uerr != nil {
					return fmt.Errorf("db.Migrate: backfill checksum %s: %w", name, uerr)
				}
				if logger != nil {
					logger.Info("backfilled migration checksum", "version", name)
				}
				continue
			}
			if existingChecksum != wantChecksum {
				return fmt.Errorf("db.Migrate: checksum mismatch for %s (recorded=%s current=%s)", name, existingChecksum, wantChecksum)
			}
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("db.Migrate: check migration %s: %w", name, err)
		}

		sqlText := string(sqlBytes)
		if ParseNoTransactionDirective(sqlText) {
			for _, stmt := range splitSQLStatements(sqlText) {
				if _, err := conn.Exec(ctx, stmt); err != nil {
					return fmt.Errorf("db.Migrate: apply (no-transaction) %s: %w", name, err)
				}
			}
			if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)`, name, wantChecksum); err != nil {
				return fmt.Errorf("db.Migrate: record %s: %w", name, err)
			}
			if logger != nil {
				logger.Info("applied database migration", "version", name, "no_transaction", true)
			}
			continue
		}

		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("db.Migrate: begin tx for %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, sqlText); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("db.Migrate: apply %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)`, name, wantChecksum); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("db.Migrate: record %s: %w", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("db.Migrate: commit %s: %w", name, err)
		}
		if logger != nil {
			logger.Info("applied database migration", "version", name)
		}
	}
	return nil
}

// GetMigrationStatus inspects schema_migrations read-only and returns status for all embedded migrations.
func GetMigrationStatus(ctx context.Context, pool *pgxpool.Pool) ([]MigrationInfo, error) {
	if pool == nil {
		return nil, fmt.Errorf("db.GetMigrationStatus: pool is nil")
	}

	applied, err := loadAppliedMigrations(ctx, pool)
	if err != nil {
		return nil, err
	}

	names, err := ListMigrationNames()
	if err != nil {
		return nil, fmt.Errorf("db.GetMigrationStatus: read embedded migrations: %w", err)
	}
	files := make(map[string][]byte, len(names))
	for _, name := range names {
		raw, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			return nil, fmt.Errorf("db.GetMigrationStatus: read migration %s: %w", name, err)
		}
		files[name] = raw
	}
	return evaluateMigrationStatus(names, files, applied), nil
}

// MigrateDryRun returns pending migrations in execution order without modifying the database.
// It fails if any already-applied migration has a recorded checksum mismatch.
func MigrateDryRun(ctx context.Context, pool *pgxpool.Pool) ([]MigrationInfo, error) {
	status, err := GetMigrationStatus(ctx, pool)
	if err != nil {
		return nil, err
	}
	return filterPendingMigrations(status)
}

func loadAppliedMigrations(ctx context.Context, pool *pgxpool.Pool) (map[string]appliedMigrationRecord, error) {
	applied := make(map[string]appliedMigrationRecord)

	rows, err := pool.Query(ctx, `
		SELECT column_name
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = 'schema_migrations'
	`)
	if err != nil {
		return nil, fmt.Errorf("db.GetMigrationStatus: inspect schema_migrations: %w", err)
	}
	var hasTable, hasChecksum bool
	for rows.Next() {
		hasTable = true
		var col string
		if scanErr := rows.Scan(&col); scanErr == nil && col == "checksum" {
			hasChecksum = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("db.GetMigrationStatus: scan columns: %w", err)
	}
	rows.Close()

	if !hasTable {
		return applied, nil
	}

	query := `SELECT version, ''::text, applied_at FROM schema_migrations ORDER BY version ASC`
	if hasChecksum {
		query = `SELECT version, COALESCE(checksum, ''), applied_at FROM schema_migrations ORDER BY version ASC`
	}
	mRows, err := pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("db.GetMigrationStatus: query schema_migrations: %w", err)
	}
	defer mRows.Close()

	for mRows.Next() {
		var version, checksum string
		var appliedAt time.Time
		if err := mRows.Scan(&version, &checksum, &appliedAt); err != nil {
			return nil, fmt.Errorf("db.GetMigrationStatus: scan row: %w", err)
		}
		applied[version] = appliedMigrationRecord{
			Checksum:  checksum,
			AppliedAt: appliedAt.UTC(),
		}
	}
	if err := mRows.Err(); err != nil {
		return nil, fmt.Errorf("db.GetMigrationStatus: iterate rows: %w", err)
	}
	return applied, nil
}

func evaluateMigrationStatus(names []string, files map[string][]byte, applied map[string]appliedMigrationRecord) []MigrationInfo {
	out := make([]MigrationInfo, 0, len(names))
	for _, name := range names {
		raw := files[name]
		checksum := MigrationChecksum(raw)
		info := MigrationInfo{
			Version:       name,
			Checksum:      checksum,
			NoTransaction: ParseNoTransactionDirective(string(raw)),
		}
		if rec, ok := applied[name]; ok {
			info.Applied = true
			ts := rec.AppliedAt
			info.AppliedAt = &ts
			info.RecordedChecksum = rec.Checksum
			if rec.Checksum != "" && rec.Checksum != checksum {
				info.ChecksumMismatch = true
			}
		}
		out = append(out, info)
	}
	return out
}

func filterPendingMigrations(status []MigrationInfo) ([]MigrationInfo, error) {
	pending := make([]MigrationInfo, 0)
	for _, item := range status {
		if item.ChecksumMismatch {
			return nil, fmt.Errorf("db.MigrateDryRun: checksum mismatch for %s (recorded=%s current=%s)", item.Version, item.RecordedChecksum, item.Checksum)
		}
		if !item.Applied {
			pending = append(pending, item)
		}
	}
	return pending, nil
}

// splitSQLStatements splits a SQL script into top-level executable statements while
// respecting single-quoted strings, double-quoted identifiers, dollar-quoted blocks,
// and SQL line/block comments.
func splitSQLStatements(sqlText string) []string {
	var stmts []string
	var cur strings.Builder

	n := len(sqlText)
	i := 0
	for i < n {
		ch := sqlText[i]

		// Line comment: -- ...\n
		if ch == '-' && i+1 < n && sqlText[i+1] == '-' {
			end := strings.IndexByte(sqlText[i:], '\n')
			if end < 0 {
				cur.WriteString(sqlText[i:])
				i = n
			} else {
				cur.WriteString(sqlText[i : i+end+1])
				i += end + 1
			}
			continue
		}

		// Block comment: /* ... */ (supports nesting in PostgreSQL)
		if ch == '/' && i+1 < n && sqlText[i+1] == '*' {
			start := i
			depth := 1
			i += 2
			for i < n && depth > 0 {
				if sqlText[i] == '/' && i+1 < n && sqlText[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if sqlText[i] == '*' && i+1 < n && sqlText[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			cur.WriteString(sqlText[start:i])
			continue
		}

		// Single-quoted string literal
		if ch == '\'' {
			start := i
			i++
			for i < n {
				if sqlText[i] == '\'' {
					if i+1 < n && sqlText[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			cur.WriteString(sqlText[start:i])
			continue
		}

		// Double-quoted identifier
		if ch == '"' {
			start := i
			i++
			for i < n {
				if sqlText[i] == '"' {
					if i+1 < n && sqlText[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			cur.WriteString(sqlText[start:i])
			continue
		}

		// Dollar-quoted string ($tag$...$tag$)
		if ch == '$' {
			if tag, ok := parseDollarTag(sqlText[i:]); ok {
				start := i
				i += len(tag)
				if endOffset := strings.Index(sqlText[i:], tag); endOffset >= 0 {
					i += endOffset + len(tag)
				} else {
					i = n
				}
				cur.WriteString(sqlText[start:i])
				continue
			}
		}

		if ch == ';' {
			if stmt := strings.TrimSpace(cur.String()); hasSQLContent(stmt) {
				stmts = append(stmts, stmt)
			}
			cur.Reset()
			i++
			continue
		}

		cur.WriteByte(ch)
		i++
	}

	if stmt := strings.TrimSpace(cur.String()); hasSQLContent(stmt) {
		stmts = append(stmts, stmt)
	}
	return stmts
}

func parseDollarTag(s string) (string, bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", false
	}
	for i := 1; i < len(s); i++ {
		c := rune(s[i])
		if s[i] == '$' {
			return s[:i+1], true
		}
		if i == 1 {
			if !unicode.IsLetter(c) && c != '_' {
				return "", false
			}
		} else if !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '_' {
			return "", false
		}
	}
	return "", false
}

func hasSQLContent(stmt string) bool {
	i := 0
	n := len(stmt)
	for i < n {
		c := stmt[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		if c == '-' && i+1 < n && stmt[i+1] == '-' {
			end := strings.IndexByte(stmt[i:], '\n')
			if end < 0 {
				return false
			}
			i += end + 1
			continue
		}
		if c == '/' && i+1 < n && stmt[i+1] == '*' {
			depth := 1
			i += 2
			for i < n && depth > 0 {
				if stmt[i] == '/' && i+1 < n && stmt[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if stmt[i] == '*' && i+1 < n && stmt[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			continue
		}
		return true
	}
	return false
}

// ListMigrationNames returns sorted embedded migration filenames.
func ListMigrationNames() ([]string, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}
