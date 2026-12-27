package dbx

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const defaultPGMaxConns int32 = 16

type pgDB struct {
	pool *pgxpool.Pool
}

// WrapPG wraps an existing *pgxpool.Pool as a dbx.DB with zero overhead.
// Returns nil if pool is nil so nil-safe service tests preserve existing behavior.
func WrapPG(pool *pgxpool.Pool) DB {
	if pool == nil {
		return nil
	}
	return &pgDB{pool: pool}
}

// WrapPGTx wraps an existing pgx.Tx as a dbx.Tx for callers still migrating from raw pgx.
func WrapPGTx(tx pgx.Tx) Tx {
	if tx == nil {
		return nil
	}
	return &pgTx{tx: tx}
}

// OpenPG establishes a pgxpool connection pool and returns a dbx.DB.
func OpenPG(ctx context.Context, dsn string, maxConns int32) (DB, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("dbx.OpenPG: parse config: %w", err)
	}
	if maxConns <= 0 {
		maxConns = defaultPGMaxConns
	}
	cfg.MaxConns = maxConns
	minConns := int32(2)
	if maxConns < minConns {
		minConns = maxConns
	}
	cfg.MinConns = minConns

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("dbx.OpenPG: create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("dbx.OpenPG: ping: %w", err)
	}
	return &pgDB{pool: pool}, nil
}

func (p *pgDB) Dialect() Dialect  { return NewDialect(DialectPostgres) }
func (p *pgDB) UnderlyingPG() any { return p.pool }
func (p *pgDB) Ping(ctx context.Context) error {
	return p.pool.Ping(ctx)
}
func (p *pgDB) Close() error {
	p.pool.Close()
	return nil
}

func (p *pgDB) Exec(ctx context.Context, sql string, args ...any) (CommandTag, error) {
	tag, err := p.pool.Exec(ctx, sql, args...)
	if err != nil {
		return simpleCommandTag(0), normalizeErr(err)
	}
	return simpleCommandTag(tag.RowsAffected()), nil
}

func (p *pgDB) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	rows, err := p.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, normalizeErr(err)
	}
	return &pgRows{rows: rows}, nil
}

func (p *pgDB) QueryRow(ctx context.Context, sql string, args ...any) Row {
	return &pgRow{row: p.pool.QueryRow(ctx, sql, args...)}
}

func (p *pgDB) Begin(ctx context.Context) (Tx, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, normalizeErr(err)
	}
	return &pgTx{tx: tx}, nil
}

func (p *pgDB) BeginWrite(ctx context.Context) (Tx, error) {
	return p.Begin(ctx)
}

type pgTx struct {
	tx pgx.Tx
}

func (t *pgTx) Dialect() Dialect { return NewDialect(DialectPostgres) }

func (t *pgTx) Exec(ctx context.Context, sql string, args ...any) (CommandTag, error) {
	tag, err := t.tx.Exec(ctx, sql, args...)
	if err != nil {
		return simpleCommandTag(0), normalizeErr(err)
	}
	return simpleCommandTag(tag.RowsAffected()), nil
}

func (t *pgTx) Query(ctx context.Context, sql string, args ...any) (Rows, error) {
	rows, err := t.tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, normalizeErr(err)
	}
	return &pgRows{rows: rows}, nil
}

func (t *pgTx) QueryRow(ctx context.Context, sql string, args ...any) Row {
	return &pgRow{row: t.tx.QueryRow(ctx, sql, args...)}
}

func (t *pgTx) Begin(ctx context.Context) (Tx, error) {
	sub, err := t.tx.Begin(ctx)
	if err != nil {
		return nil, normalizeErr(err)
	}
	return &pgTx{tx: sub}, nil
}

func (t *pgTx) Commit(ctx context.Context) error {
	return normalizeErr(t.tx.Commit(ctx))
}

func (t *pgTx) Rollback(ctx context.Context) error {
	err := t.tx.Rollback(ctx)
	if errors.Is(err, pgx.ErrTxClosed) {
		return nil
	}
	return normalizeErr(err)
}

type pgRow struct {
	row pgx.Row
}

func (r *pgRow) Scan(dest ...any) error {
	return normalizeErr(r.row.Scan(dest...))
}

type pgRows struct {
	rows pgx.Rows
}

func (r *pgRows) Close()     { r.rows.Close() }
func (r *pgRows) Err() error { return normalizeErr(r.rows.Err()) }
func (r *pgRows) Next() bool { return r.rows.Next() }
func (r *pgRows) Scan(dest ...any) error {
	return normalizeErr(r.rows.Scan(dest...))
}
