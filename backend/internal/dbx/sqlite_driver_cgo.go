//go:build android || ios

package dbx

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	sqlite3 "github.com/mattn/go-sqlite3"
)

const sqliteDriverName = "bryfo_sqlite3"

func init() {
	sql.Register(sqliteDriverName, &sqlite3.SQLiteDriver{
		ConnectHook: func(conn *sqlite3.SQLiteConn) error {
			for _, pragma := range []string{
				"PRAGMA foreign_keys = ON;",
				"PRAGMA busy_timeout = 5000;",
				"PRAGMA temp_store = MEMORY;",
				"PRAGMA cache_size = -32000;",
			} {
				if _, err := conn.Exec(pragma, nil); err != nil {
					return fmt.Errorf("dbx: sqlite connect hook %q: %w", pragma, err)
				}
			}
			return nil
		},
	})
}

func buildSQLiteMemoryDSN(id uint64) string {
	return fmt.Sprintf(
		"file:bryfo_mem_%d?mode=memory&cache=shared&_foreign_keys=1&_busy_timeout=5000&_txlock=immediate",
		id,
	)
}

func applySQLiteFileURIOptions(trimmed, lower string) string {
	sep := "?"
	if strings.Contains(trimmed, "?") {
		sep = "&"
	}
	out := trimmed
	if !strings.Contains(lower, "foreign_keys") {
		out += sep + "_foreign_keys=1"
		sep = "&"
	}
	if !strings.Contains(lower, "busy_timeout") {
		out += sep + "_busy_timeout=5000"
		sep = "&"
	}
	if !strings.Contains(lower, "_txlock") {
		out += sep + "_txlock=immediate"
	}
	return out
}

func buildSQLiteFileDSN(filePath, extraQuery string) string {
	q := url.Values{}
	if extraQuery != "" {
		if parsed, pErr := url.ParseQuery(extraQuery); pErr == nil {
			q = parsed
		}
	}
	q.Set("_foreign_keys", "1")
	q.Set("_busy_timeout", "5000")
	q.Set("_journal_mode", "WAL")
	q.Set("_synchronous", "NORMAL")
	q.Set("_txlock", "immediate")
	encodedPath := encodeSQLiteURIPath(filepath.ToSlash(filePath))
	return "file:" + encodedPath + "?" + q.Encode()
}
