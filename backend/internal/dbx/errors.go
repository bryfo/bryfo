package dbx

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrNoRows is the unified sentinel returned when QueryRow finds no matching row on any dialect.
var ErrNoRows = errors.New("dbx: no rows in result set")

// ErrUniqueViolation is wrapped onto unique/primary-key constraint errors across PG and SQLite drivers.
var ErrUniqueViolation = errors.New("dbx: unique constraint violation")

// ErrForeignKeyViolation is wrapped onto foreign key constraint errors across PG and SQLite drivers.
var ErrForeignKeyViolation = errors.New("dbx: foreign key constraint violation")

// ErrRetryableLock is wrapped onto transient lock/busy/serialization errors across PG and SQLite drivers.
var ErrRetryableLock = errors.New("dbx: retryable lock error")

func normalizeErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, sql.ErrNoRows) {
		return ErrNoRows
	}
	if errors.Is(err, ErrUniqueViolation) || errors.Is(err, ErrForeignKeyViolation) || errors.Is(err, ErrRetryableLock) {
		return err
	}
	switch {
	case IsUniqueViolation(err):
		return fmt.Errorf("%w: %w", ErrUniqueViolation, err)
	case IsForeignKeyViolation(err):
		return fmt.Errorf("%w: %w", ErrForeignKeyViolation, err)
	case IsRetryableLock(err):
		return fmt.Errorf("%w: %w", ErrRetryableLock, err)
	default:
		return err
	}
}

// IsNoRows reports whether err represents a missing row (dbx.ErrNoRows, pgx.ErrNoRows, or sql.ErrNoRows).
func IsNoRows(err error) bool {
	return errors.Is(err, ErrNoRows) || errors.Is(err, pgx.ErrNoRows) || errors.Is(err, sql.ErrNoRows)
}

type sqliteCoder interface {
	Code() int
}

// IsUniqueViolation reports whether err is a unique/primary-key constraint violation on PG or SQLite.
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrUniqueViolation) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	var sc sqliteCoder
	if errors.As(err, &sc) {
		code := sc.Code()
		// SQLITE_CONSTRAINT_UNIQUE (2067), SQLITE_CONSTRAINT_PRIMARYKEY (1555)
		return code == 2067 || code == 1555
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint failed") ||
		strings.Contains(msg, "primary key constraint failed") ||
		strings.Contains(msg, "duplicate key value violates unique constraint")
}

// IsForeignKeyViolation reports whether err is a foreign key constraint failure on PG or SQLite.
func IsForeignKeyViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrForeignKeyViolation) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23503"
	}
	var sc sqliteCoder
	if errors.As(err, &sc) {
		// SQLITE_CONSTRAINT_FOREIGNKEY (787)
		return sc.Code() == 787
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "foreign key constraint failed") ||
		strings.Contains(msg, "violates foreign key constraint")
}

// IsRetryableLock reports whether err is a transient serialization/deadlock/busy lock error.
func IsRetryableLock(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrRetryableLock) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "40001" || pgErr.Code == "40P01" || pgErr.Code == "55P03"
	}
	var sc sqliteCoder
	if errors.As(err, &sc) {
		base := sc.Code() & 0xff
		// SQLITE_BUSY (5), SQLITE_LOCKED (6)
		return base == 5 || base == 6
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") || strings.Contains(msg, "database table is locked")
}
