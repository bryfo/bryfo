package dbx

import (
	"fmt"
	"strings"
)

// Dialect provides minimal SQL fragment helpers where PostgreSQL and SQLite differ.
type Dialect struct {
	name DialectName
}

func NewDialect(name DialectName) Dialect {
	return Dialect{name: name}
}

func (d Dialect) Name() DialectName { return d.name }
func (d Dialect) IsPostgres() bool  { return d.name == DialectPostgres }
func (d Dialect) IsSQLite() bool    { return d.name == DialectSQLite }

// ForUpdate returns " FOR UPDATE" on PostgreSQL and "" on SQLite (where BeginWrite serializes writers).
func (d Dialect) ForUpdate() string {
	if d.IsSQLite() {
		return ""
	}
	return " FOR UPDATE"
}

// ForUpdateSkipLocked returns " FOR UPDATE SKIP LOCKED" on PostgreSQL and "" on SQLite.
func (d Dialect) ForUpdateSkipLocked() string {
	if d.IsSQLite() {
		return ""
	}
	return " FOR UPDATE SKIP LOCKED"
}

// ILike returns a case-insensitive LIKE predicate with backslash escaping on both dialects.
func (d Dialect) ILike(col string, argIdx int) string {
	if d.IsSQLite() {
		return fmt.Sprintf(`LOWER(%s) LIKE LOWER($%d) ESCAPE '\'`, col, argIdx)
	}
	return fmt.Sprintf(`%s ILIKE $%d ESCAPE '\'`, col, argIdx)
}

// InClause expands a portable `col IN ($startIdx, ...)` predicate and returns the placeholder SQL
// plus the next unused 1-based argument index. If count == 0, returns "1=0".
func (d Dialect) InClause(col string, startIdx, count int) (string, int) {
	if count <= 0 {
		return "1=0", startIdx
	}
	parts := make([]string, count)
	for i := 0; i < count; i++ {
		parts[i] = fmt.Sprintf("$%d", startIdx+i)
	}
	return fmt.Sprintf("%s IN (%s)", col, strings.Join(parts, ", ")), startIdx + count
}

// UTCDateExpr returns a SQL expression producing 'YYYY-MM-DD' in UTC for a timestamp column.
func (d Dialect) UTCDateExpr(col string) string {
	if d.IsSQLite() {
		return fmt.Sprintf("SUBSTR(%s, 1, 10)", col)
	}
	return fmt.Sprintf("to_char((%s AT TIME ZONE 'UTC')::date, 'YYYY-MM-DD')", col)
}
