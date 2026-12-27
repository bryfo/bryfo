package dbx

import (
	"context"
	"fmt"
	"strings"
)

// DialectName identifies the underlying SQL database engine.
type DialectName string

const (
	DialectPostgres DialectName = "postgres"
	DialectSQLite   DialectName = "sqlite"
)

// CommandTag summarizes rows affected by an Exec call.
type CommandTag interface {
	RowsAffected() int64
}

type simpleCommandTag int64

func (t simpleCommandTag) RowsAffected() int64 { return int64(t) }

// Row represents a single result row.
type Row interface {
	Scan(dest ...any) error
}

// Rows represents an iterator over multiple result rows.
type Rows interface {
	Close()
	Err() error
	Next() bool
	Scan(dest ...any) error
}

// Querier is the minimal query contract shared by DB and Tx.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) Row
}

// Tx represents an active database transaction (or nested SAVEPOINT transaction).
type Tx interface {
	Querier
	Dialect() Dialect
	Begin(ctx context.Context) (Tx, error)
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

// DB is the unified dual-database handle supporting PostgreSQL (pgxpool) and SQLite (modernc.org/sqlite).
type DB interface {
	Querier
	Dialect() Dialect
	Begin(ctx context.Context) (Tx, error)
	// BeginWrite starts a write-intent transaction (BEGIN IMMEDIATE on SQLite, normal BEGIN on PostgreSQL).
	BeginWrite(ctx context.Context) (Tx, error)
	Ping(ctx context.Context) error
	Close() error
	// UnderlyingPG returns the underlying *pgxpool.Pool for PostgreSQL-only server modules, or nil on SQLite.
	UnderlyingPG() any
}

// OpenOptions configures pool sizing when opening a DB via Open.
type OpenOptions struct {
	MaxConns int32
}

// DetectDialect inspects a DATABASE_URL / DSN string and returns its dialect.
func DetectDialect(dsn string) DialectName {
	lower := strings.ToLower(strings.TrimSpace(dsn))
	if strings.HasPrefix(lower, "sqlite://") ||
		strings.HasPrefix(lower, "sqlite3://") ||
		strings.HasPrefix(lower, "sqlite:") ||
		strings.HasPrefix(lower, "file:") ||
		lower == ":memory:" {
		return DialectSQLite
	}
	return DialectPostgres
}

// Open connects to either PostgreSQL or SQLite based on the DSN scheme.
func Open(ctx context.Context, dsn string, opts OpenOptions) (DB, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf("dbx.Open: empty database DSN")
	}
	switch DetectDialect(dsn) {
	case DialectSQLite:
		return OpenSQLite(ctx, dsn)
	default:
		return OpenPG(ctx, dsn, opts.MaxConns)
	}
}
