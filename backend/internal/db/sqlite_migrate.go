package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"time"

	"bryfo/internal/dbx"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/sqlite/*.sql
var sqliteMigrationFiles embed.FS

// ListSQLiteMigrationNames returns sorted embedded SQLite migration filenames.
func ListSQLiteMigrationNames() ([]string, error) {
	entries, err := fs.ReadDir(sqliteMigrationFiles, "migrations/sqlite")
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

// MigrateDB applies embedded migrations for the database dialect (PostgreSQL or SQLite)
// while preserving SHA-256 checksum verification across both tracks.
func MigrateDB(ctx context.Context, database dbx.DB, logger *slog.Logger) error {
	if database == nil {
		return fmt.Errorf("db.MigrateDB: db is nil")
	}
	if database.Dialect().IsPostgres() {
		pool, ok := database.UnderlyingPG().(*pgxpool.Pool)
		if !ok || pool == nil {
			return fmt.Errorf("db.MigrateDB: postgres handle missing pgxpool")
		}
		return Migrate(ctx, pool, logger)
	}
	return migrateSQLite(ctx, database, logger)
}

func migrateSQLite(ctx context.Context, database dbx.DB, logger *slog.Logger) error {
	if _, err := database.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT PRIMARY KEY,
			checksum   TEXT NOT NULL DEFAULT '',
			applied_at TEXT NOT NULL
		)
	`); err != nil {
		return fmt.Errorf("db.MigrateSQLite: ensure schema_migrations: %w", err)
	}

	names, err := ListSQLiteMigrationNames()
	if err != nil {
		return fmt.Errorf("db.MigrateSQLite: list migrations: %w", err)
	}

	for _, name := range names {
		sqlBytes, err := sqliteMigrationFiles.ReadFile("migrations/sqlite/" + name)
		if err != nil {
			return fmt.Errorf("db.MigrateSQLite: read %s: %w", name, err)
		}
		wantChecksum := MigrationChecksum(sqlBytes)

		var existingChecksum string
		err = database.QueryRow(ctx, `SELECT COALESCE(checksum, '') FROM schema_migrations WHERE version = $1`, name).Scan(&existingChecksum)
		if err == nil {
			if existingChecksum == "" {
				if _, uerr := database.Exec(ctx, `UPDATE schema_migrations SET checksum = $2 WHERE version = $1 AND COALESCE(checksum, '') = ''`, name, wantChecksum); uerr != nil {
					return fmt.Errorf("db.MigrateSQLite: backfill checksum %s: %w", name, uerr)
				}
				continue
			}
			if existingChecksum != wantChecksum {
				return fmt.Errorf("db.MigrateSQLite: checksum mismatch for %s (recorded=%s current=%s)", name, existingChecksum, wantChecksum)
			}
			continue
		}
		if !dbx.IsNoRows(err) {
			return fmt.Errorf("db.MigrateSQLite: check %s: %w", name, err)
		}

		tx, err := database.BeginWrite(ctx)
		if err != nil {
			return fmt.Errorf("db.MigrateSQLite: begin tx for %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("db.MigrateSQLite: apply %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version, checksum, applied_at) VALUES ($1, $2, $3)`, name, wantChecksum, dbx.NowUTC()); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("db.MigrateSQLite: record %s: %w", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("db.MigrateSQLite: commit %s: %w", name, err)
		}
		if logger != nil {
			logger.Info("applied sqlite migration", "version", name)
		}
	}
	return nil
}

// GetSQLiteMigrationStatus returns status of all embedded SQLite migrations without mutating the DB.
func GetSQLiteMigrationStatus(ctx context.Context, database dbx.DB) ([]MigrationInfo, error) {
	if database == nil {
		return nil, fmt.Errorf("db.GetSQLiteMigrationStatus: db is nil")
	}
	applied := make(map[string]appliedMigrationRecord)

	var tableName string
	err := database.QueryRow(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&tableName)
	if err == nil && tableName == "schema_migrations" {
		rows, qErr := database.Query(ctx, `SELECT version, COALESCE(checksum, ''), applied_at FROM schema_migrations ORDER BY version ASC`)
		if qErr != nil {
			return nil, fmt.Errorf("db.GetSQLiteMigrationStatus: query: %w", qErr)
		}
		defer rows.Close()
		for rows.Next() {
			var version, checksum string
			var appliedAt time.Time
			if sErr := rows.Scan(&version, &checksum, &appliedAt); sErr != nil {
				return nil, fmt.Errorf("db.GetSQLiteMigrationStatus: scan: %w", sErr)
			}
			applied[version] = appliedMigrationRecord{Checksum: checksum, AppliedAt: appliedAt.UTC()}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	names, err := ListSQLiteMigrationNames()
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte, len(names))
	for _, name := range names {
		raw, rErr := sqliteMigrationFiles.ReadFile("migrations/sqlite/" + name)
		if rErr != nil {
			return nil, rErr
		}
		files[name] = raw
	}
	return evaluateMigrationStatus(names, files, applied), nil
}

// GetMigrationStatusDB dispatches read-only migration status inspection for either PostgreSQL or SQLite.
func GetMigrationStatusDB(ctx context.Context, database dbx.DB) ([]MigrationInfo, error) {
	if database == nil {
		return nil, fmt.Errorf("db.GetMigrationStatusDB: db is nil")
	}
	if database.Dialect().IsPostgres() {
		pool, ok := database.UnderlyingPG().(*pgxpool.Pool)
		if !ok || pool == nil {
			return nil, fmt.Errorf("db.GetMigrationStatusDB: postgres handle missing pgxpool")
		}
		return GetMigrationStatus(ctx, pool)
	}
	return GetSQLiteMigrationStatus(ctx, database)
}

// MigrateDryRunDB returns pending migrations in execution order for either PostgreSQL or SQLite.
func MigrateDryRunDB(ctx context.Context, database dbx.DB) ([]MigrationInfo, error) {
	status, err := GetMigrationStatusDB(ctx, database)
	if err != nil {
		return nil, err
	}
	return filterPendingMigrations(status)
}
