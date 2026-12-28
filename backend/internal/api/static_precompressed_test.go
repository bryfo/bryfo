package api

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestStaticPrecompressedNegotiationHeadersAndETag(t *testing.T) {
	distDir := t.TempDir()
	assetsDir := filepath.Join(distDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}

	rawJS := []byte("console.log('bryfo-bundle');")
	fakeBR := []byte("fake-brotli-stream-bytes")
	gzJS := gzipBytes(t, rawJS)

	if err := os.WriteFile(filepath.Join(assetsDir, "app-abc123.js"), rawJS, 0o644); err != nil {
		t.Fatalf("write raw js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app-abc123.js.br"), fakeBR, 0o644); err != nil {
		t.Fatalf("write br js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app-abc123.js.gz"), gzJS, 0o644); err != nil {
		t.Fatalf("write gz js: %v", err)
	}

	// Only .gz sidecar for CSS asset to verify gzip fallback.
	rawCSS := []byte("body{color:red;}")
	gzCSS := gzipBytes(t, rawCSS)
	if err := os.WriteFile(filepath.Join(assetsDir, "app-abc123.css"), rawCSS, 0o644); err != nil {
		t.Fatalf("write raw css: %v", err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app-abc123.css.gz"), gzCSS, 0o644); err != nil {
		t.Fatalf("write gz css: %v", err)
	}

	// index.html with .br sidecar must keep no-cache and X-Robots-Tag.
	rawHTML := []byte("<!doctype html><html><body>bryfo</body></html>")
	brHTML := []byte("fake-br-html")
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), rawHTML, 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.html.br"), brHTML, 0o644); err != nil {
		t.Fatalf("write index.html.br: %v", err)
	}

	// Non-asset JS files must remain no-cache even under precompression.
	for _, f := range []string{"sw.js", "push-sw.js", "theme-init.js"} {
		if err := os.WriteFile(filepath.Join(distDir, f), rawJS, 0o644); err != nil {
			t.Fatalf("write %s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(distDir, f+".br"), fakeBR, 0o644); err != nil {
			t.Fatalf("write %s.br: %v", f, err)
		}
	}
	if err := os.WriteFile(filepath.Join(distDir, "manifest.webmanifest"), []byte(`{"name":"Bryfo"}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "version.json"), []byte(`{"build":"v1"}`), 0o644); err != nil {
		t.Fatalf("write version.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, ".env"), []byte("SECRET=1"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	handler := spaHandler(distDir)

	// 1. Prefers brotli when both br and gzip are accepted.
	req := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("br js status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "br" {
		t.Fatalf("br js Content-Encoding = %q, want br", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/javascript") {
		t.Fatalf("br js Content-Type = %q, want text/javascript*", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Accept-Encoding") {
		t.Fatalf("br js Vary = %q, want Accept-Encoding", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("br js Cache-Control = %q, want immutable", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), fakeBR) {
		t.Fatalf("br js unexpected body: %q", rec.Body.Bytes())
	}
	brETag := rec.Header().Get("ETag")
	if brETag == "" {
		t.Fatal("expected ETag on br response")
	}

	// 1b. Conditional GET with If-None-Match returns 304.
	req304 := httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	req304.Header.Set("Accept-Encoding", "br")
	req304.Header.Set("If-None-Match", brETag)
	rec304 := httptest.NewRecorder()
	handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d, want 304", rec304.Code)
	}

	// 2. Falls back to gzip when br is disabled (q=0) or unavailable.
	req = httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	req.Header.Set("Accept-Encoding", "br;q=0, gzip;q=1")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(rec.Body.Bytes(), gzJS) {
		t.Fatalf("gzip fallback failed: enc=%q len=%d", rec.Header().Get("Content-Encoding"), rec.Body.Len())
	}
	if got := rec.Header().Get("ETag"); got == "" || got == brETag {
		t.Fatalf("expected distinct gzip ETag, got %q (br=%q)", got, brETag)
	}

	req = httptest.NewRequest(http.MethodGet, "/assets/app-abc123.css", nil)
	req.Header.Set("Accept-Encoding", "br, gzip")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("css Content-Encoding = %q, want gzip", rec.Header().Get("Content-Encoding"))
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/css") {
		t.Fatalf("css Content-Type = %q, want text/css*", got)
	}
	if !bytes.Equal(rec.Body.Bytes(), gzCSS) {
		t.Fatalf("css unexpected body")
	}

	// 3. Falls back to raw uncompressed file when client sends no Accept-Encoding.
	req = httptest.NewRequest(http.MethodGet, "/assets/app-abc123.js", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("raw Content-Encoding = %q, want empty", rec.Header().Get("Content-Encoding"))
	}
	if !bytes.Equal(rec.Body.Bytes(), rawJS) {
		t.Fatalf("raw body mismatch: %q", rec.Body.Bytes())
	}

	// 4. HTML keeps no-cache & X-Robots-Tag even when served precompressed.
	req = httptest.NewRequest(http.MethodGet, "/mail/inbox", nil)
	req.Header.Set("Accept-Encoding", "br")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "br" {
		t.Fatalf("spa html br failed: code=%d enc=%q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Fatalf("spa html Content-Type = %q, want text/html*", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("spa html Cache-Control = %q, want no-cache", got)
	}
	if got := rec.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
		t.Fatalf("spa html X-Robots-Tag = %q, want noindex, nofollow", got)
	}

	// 5. Non-immutable special files keep no-cache / no-store headers.
	for path, wantCC := range map[string]string{
		"/sw.js":                "no-cache",
		"/push-sw.js":           "no-cache",
		"/theme-init.js":        "no-cache",
		"/manifest.webmanifest": "no-cache",
		"/version.json":         "no-store, no-cache, must-revalidate",
	} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", "br")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", path, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != wantCC {
			t.Fatalf("%s Cache-Control = %q, want %q", path, got, wantCC)
		}
	}

	// 6. Path traversal, hidden dotfiles, and unknown /api/* or /mcp/* never leak.
	for _, p := range []string{
		"/assets/../../etc/passwd",
		"/../.env",
		"/.env",
		"/assets/%5c..%5c.env",
		"/api/v1/nope",
		"/mcp/nope",
	} {
		req = httptest.NewRequest(http.MethodGet, p, nil)
		req.Header.Set("Accept-Encoding", "br, gzip")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if p == "/assets/../../etc/passwd" || p == "/../.env" {
			// path.Clean normalizes traversal to index.html or root; verify neither SECRET nor /etc/passwd leaks.
			if strings.Contains(rec.Body.String(), "SECRET=1") || strings.Contains(rec.Body.String(), "root:") {
				t.Fatalf("%s leaked sensitive content: %q", p, rec.Body.String())
			}
			continue
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404 (body=%q)", p, rec.Code, rec.Body.String())
		}
	}

	// 7. HEAD request returns headers with empty body.
	req = httptest.NewRequest(http.MethodHead, "/assets/app-abc123.js", nil)
	req.Header.Set("Accept-Encoding", "br")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "br" || rec.Body.Len() != 0 {
		t.Fatalf("HEAD br failed: code=%d enc=%q bodyLen=%d", rec.Code, rec.Header().Get("Content-Encoding"), rec.Body.Len())
	}

	// 8. Non-GET/HEAD method on static asset returns 405.
	req = httptest.NewRequest(http.MethodPost, "/assets/app-abc123.js", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST static asset status = %d, want 405", rec.Code)
	}

	// 9. Direct unit check on isPathContained.
	absDist, _ := filepath.Abs(distDir)
	if isPathContained(absDist, filepath.Join(absDist, "..", "outside")) {
		t.Fatal("expected outside path rejected by isPathContained")
	}
	if !isPathContained(absDist, filepath.Join(absDist, "assets", "app-abc123.js.br")) {
		t.Fatal("expected contained asset accepted by isPathContained")
	}
}
