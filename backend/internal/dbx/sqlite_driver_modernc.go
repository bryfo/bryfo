//go:build !android && !ios

package dbx

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const sqliteDriverName = "sqlite"

func buildSQLiteMemoryDSN(id uint64) string {
	return fmt.Sprintf(
		"file:bryfo_mem_%d?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)",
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
		out += sep + "_pragma=foreign_keys(1)"
		sep = "&"
	}
	if !strings.Contains(lower, "busy_timeout") {
		out += sep + "_pragma=busy_timeout(5000)"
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
	pragmas := []string{
		"foreign_keys(1)",
		"busy_timeout(5000)",
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
		"temp_store(MEMORY)",
		"cache_size(-32000)",
	}
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	encodedPath := encodeSQLiteURIPath(filepath.ToSlash(filePath))
	return "file:" + encodedPath + "?" + q.Encode()
}
