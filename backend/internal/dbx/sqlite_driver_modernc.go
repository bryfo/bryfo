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
	p := defaultSQLiteProfile()
	return fmt.Sprintf(
		"file:bryfo_mem_%d?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(%d)&_pragma=temp_store(%s)&_pragma=cache_size(%d)",
		id, p.busyTimeoutMs, p.tempStore, p.cacheSizeKB,
	)
}

func applySQLiteFileURIOptions(trimmed, lower string) string {
	p := defaultSQLiteProfile()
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
		out += fmt.Sprintf("%s_pragma=busy_timeout(%d)", sep, p.busyTimeoutMs)
	}
	return out
}

func buildSQLiteFileDSN(filePath, extraQuery string) string {
	p := defaultSQLiteProfile()
	q := url.Values{}
	if extraQuery != "" {
		if parsed, pErr := url.ParseQuery(extraQuery); pErr == nil {
			q = parsed
		}
	}
	pragmas := []string{
		"foreign_keys(1)",
		fmt.Sprintf("busy_timeout(%d)", p.busyTimeoutMs),
		"journal_mode(WAL)",
		fmt.Sprintf("synchronous(%s)", p.synchronous),
		fmt.Sprintf("temp_store(%s)", p.tempStore),
		fmt.Sprintf("cache_size(%d)", p.cacheSizeKB),
		fmt.Sprintf("journal_size_limit(%d)", p.journalSizeLimit),
	}
	if p.autoVacuum != "" {
		pragmas = append(pragmas, fmt.Sprintf("auto_vacuum(%s)", p.autoVacuum))
	}
	if p.mmapSize > 0 {
		pragmas = append(pragmas, fmt.Sprintf("mmap_size(%d)", p.mmapSize))
	}
	for _, pragma := range pragmas {
		q.Add("_pragma", pragma)
	}
	encodedPath := encodeSQLiteURIPath(filepath.ToSlash(filePath))
	return "file:" + encodedPath + "?" + q.Encode()
}
