package dbx_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	// coreDualDBPackages are the personal/core domain packages guaranteed to run identically
	// on both PostgreSQL (cloud/self_hosted) and SQLite (desktop/local/mobile).
	coreDualDBPackages = []string{
		"mail",
		"ai",
		"extras",
		"settings",
		"storage",
		"tools",
		"crypto",
	}

	sqlCueRe = regexp.MustCompile(`(?i)\b(?:SELECT|INSERT\s+INTO|UPDATE\s+\w+|DELETE\s+FROM|RETURNING)\b`)

	bannedSQLPatterns = []struct {
		name string
		re   *regexp.Regexp
		hint string
	}{
		{"bare now()", regexp.MustCompile(`(?i)\bnow\s*\(\s*\)`), "bind dbx.NowUTC() as a parameter"},
		{"SQL INTERVAL literal", regexp.MustCompile(`(?i)\binterval\s+'`), "compute cutoff timestamps in Go and bind as a parameter"},
		{"DISTINCT ON", regexp.MustCompile(`(?i)\bdistinct\s+on\b`), "rewrite using ROW_NUMBER() OVER (PARTITION BY ... ORDER BY ...)"},
		{"LATERAL join", regexp.MustCompile(`(?i)\blateral\b`), "rewrite using a CTE with ROW_NUMBER() OVER (...)"},
		{"= ANY(...)", regexp.MustCompile(`(?i)=\s*any\s*\(`), "expand with db.Dialect().InClause(...)"},
		{"ILIKE operator", regexp.MustCompile(`(?i)\bilike\b`), "use db.Dialect().ILike(col, argIdx)"},
		{"hardcoded FOR UPDATE", regexp.MustCompile(`(?i)\bfor\s+update\b`), "use tx.Dialect().ForUpdate() or tx.Dialect().ForUpdateSkipLocked()"},
		{"GREATEST()", regexp.MustCompile(`(?i)\bgreatest\s*\(`), "use standard SQL CASE WHEN a > b THEN a ELSE b END"},
		{"LEAST()", regexp.MustCompile(`(?i)\bleast\s*\(`), "use standard SQL CASE WHEN a < b THEN a ELSE b END"},
		{"octet_length()", regexp.MustCompile(`(?i)\boctet_length\s*\(`), "use portable length() for BLOB/bytea byte counts"},
		{"to_regclass()", regexp.MustCompile(`(?i)\bto_regclass\s*\(`), "query sqlite_master / information_schema.tables based on tx.Dialect()"},
		{"cardinality()", regexp.MustCompile(`(?i)\bcardinality\s*\(`), "compute slice/array lengths in Go"},
		{"FILTER (WHERE ...)", regexp.MustCompile(`(?i)\bfilter\s*\(\s*where\b`), "use COALESCE(SUM(CASE WHEN ... THEN 1 ELSE 0 END), 0)"},
		{"PG :: type cast", regexp.MustCompile(`(?i)::(?:int|integer|bigint|text|jsonb|uuid|float8|date|boolean|timestamptz|bytea)\b`), "use standard CAST(expr AS type) or typed Go parameters"},
		{"PG xmax system column", regexp.MustCompile(`(?i)\bxmax\s*=`), "check existence explicitly or inspect RowsAffected()"},
		{"PG jsonb_array_elements", regexp.MustCompile(`(?i)\bjsonb_array_elements\b`), "parse JSON columns in Go"},
		{"PG jsonb_agg", regexp.MustCompile(`(?i)\bjsonb_agg\b`), "aggregate JSON arrays in Go"},
		{"PG to_jsonb", regexp.MustCompile(`(?i)\bto_jsonb\b`), "pass json.RawMessage from Go"},
		{"PG gen_random_uuid()", regexp.MustCompile(`(?i)\bgen_random_uuid\s*\(`), "generate uuid.New() in Go and pass as parameter"},
		{"DELETE ... USING", regexp.MustCompile(`(?i)\bdelete\s+from\b[\s\S]*\busing\b`), "use DELETE FROM ... WHERE col IN (SELECT ...)"},
	}
)

// TestDualDBDialectLint enforces Guardrail #1: core dual-DB packages (excluding *_pg.go, *_sqlite.go,
// and *_test.go) must stay free of PostgreSQL-only SQL syntax, raw pgx.ErrNoRows checks, and raw
// *pgxpool.Pool / pgx.Tx struct fields so SQLite local mode never silently regresses.
func TestDualDBDialectLint(t *testing.T) {
	internalDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve internal dir: %v", err)
	}

	fset := token.NewFileSet()
	var violations []string

	for _, pkg := range coreDualDBPackages {
		pkgDir := filepath.Join(internalDir, pkg)
		entries, err := os.ReadDir(pkgDir)
		if err != nil {
			t.Fatalf("read package dir %s: %v", pkgDir, err)
		}

		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
				continue
			}
			name := entry.Name()
			if strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_pg.go") || strings.HasSuffix(name, "_sqlite.go") {
				continue
			}

			fullPath := filepath.Join(pkgDir, name)
			fileNode, err := parser.ParseFile(fset, fullPath, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", fullPath, err)
			}

			relPath := filepath.Join("internal", pkg, name)

			ast.Inspect(fileNode, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.StructType:
					if node.Fields == nil {
						return true
					}
					for _, field := range node.Fields.List {
						if exprHasBannedPGXType(field.Type) {
							pos := fset.Position(field.Pos())
							violations = append(violations, relPath+":"+itoa(pos.Line)+": struct field uses raw pgx/pgxpool type (use dbx.DB / dbx.Tx)")
						}
					}
				case *ast.SelectorExpr:
					if id, ok := node.X.(*ast.Ident); ok && id.Name == "pgx" && node.Sel.Name == "ErrNoRows" {
						pos := fset.Position(node.Pos())
						violations = append(violations, relPath+":"+itoa(pos.Line)+": uses pgx.ErrNoRows (use dbx.IsNoRows(err))")
					}
				case *ast.BasicLit:
					if node.Kind != token.STRING {
						return true
					}
					val, err := strconv.Unquote(node.Value)
					if err != nil || !sqlCueRe.MatchString(val) {
						return true
					}
					for _, rule := range bannedSQLPatterns {
						if rule.re.MatchString(val) {
							pos := fset.Position(node.Pos())
							violations = append(violations, relPath+":"+itoa(pos.Line)+": PG-only SQL ["+rule.name+"] — "+rule.hint)
						}
					}
				}
				return true
			})
		}
	}

	if len(violations) > 0 {
		t.Fatalf("Dual-DB dialect lint failed with %d violation(s):\n- %s", len(violations), strings.Join(violations, "\n- "))
	}
}

func exprHasBannedPGXType(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.StarExpr:
		return exprHasBannedPGXType(e.X)
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			if id.Name == "pgxpool" && e.Sel.Name == "Pool" {
				return true
			}
			if id.Name == "pgx" && (e.Sel.Name == "Tx" || e.Sel.Name == "Rows" || e.Sel.Name == "Row") {
				return true
			}
		}
	}
	return false
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
