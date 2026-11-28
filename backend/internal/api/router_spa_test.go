package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSPAHandlerCacheControlAndBuildHeaders(t *testing.T) {
	distDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(distDir, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(distDir, ".well-known"), 0o755); err != nil {
		t.Fatalf("mkdir .well-known: %v", err)
	}
	files := map[string]string{
		"index.html":               "<!doctype html><html><body>bryfo-spa</body></html>",
		"version.json":             `{"build":"deadbeefcafebabe","since":1795600000000}`,
		"sw.js":                    "// service worker",
		"push-sw.js":               "// push service worker",
		"registerSW.js":            "// register sw",
		"theme-init.js":            "// theme init",
		"manifest.webmanifest":     `{"name":"Bryfo Mail"}`,
		"assets/app-12345.js":      "console.log('ok');",
		".well-known/security.txt": "Contact: mailto:security@example.com\n",
		".env":                     "SECRET_SHOULD_NEVER_BE_SERVED=1",
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(distDir, rel), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	build, since := loadWebBuildMeta(distDir)
	if build != "deadbeefcafebabe" || since != "1795600000000" {
		t.Fatalf("unexpected build meta: build=%q since=%q", build, since)
	}

	handler := WebBuildHeadersMiddleware(build, since)(spaHandler(distDir))

	htmlRoutes := []string{"/", "/index.html", "/mail", "/admin/security"}
	for _, path := range htmlRoutes {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", path, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("%s: expected Cache-Control no-cache, got %q", path, got)
		}
		if got := rec.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
			t.Fatalf("%s: expected X-Robots-Tag noindex, nofollow, got %q", path, got)
		}
		if got := rec.Header().Get("X-Bryfo-Web-Build"); got != "deadbeefcafebabe" {
			t.Fatalf("%s: expected X-Bryfo-Web-Build deadbeefcafebabe, got %q", path, got)
		}
		if got := rec.Header().Get("X-Bryfo-Web-Target-Since"); got != "1795600000000" {
			t.Fatalf("%s: expected X-Bryfo-Web-Target-Since 1795600000000, got %q", path, got)
		}
		if body := rec.Body.String(); body != files["index.html"] {
			t.Fatalf("%s: unexpected body %q", path, body)
		}
	}

	cases := []struct {
		path string
		cc   string
	}{
		{path: "/version.json", cc: "no-store, no-cache, must-revalidate"},
		{path: "/sw.js", cc: "no-cache"},
		{path: "/push-sw.js", cc: "no-cache"},
		{path: "/registerSW.js", cc: "no-cache"},
		{path: "/theme-init.js", cc: "no-cache"},
		{path: "/manifest.webmanifest", cc: "no-cache"},
		{path: "/assets/app-12345.js", cc: "public, max-age=31536000, immutable"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", tc.path, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != tc.cc {
			t.Fatalf("%s: expected Cache-Control %q, got %q", tc.path, tc.cc, got)
		}
	}

	// /.well-known/ explicit file is served (200), while missing /.well-known/ and hidden dotfiles return true 404
	wkReq := httptest.NewRequest(http.MethodGet, "/.well-known/security.txt", nil)
	wkRec := httptest.NewRecorder()
	handler.ServeHTTP(wkRec, wkReq)
	if wkRec.Code != http.StatusOK || wkRec.Body.String() != files[".well-known/security.txt"] {
		t.Fatalf("/.well-known/security.txt: expected 200 with security.txt content, got %d (%q)", wkRec.Code, wkRec.Body.String())
	}

	notFoundPaths := []string{
		"/.env",
		"/.git/config",
		"/assets/.secret",
		"/.well-known/.hidden",
		"/.well-known/nonexistent",
		"/api/v1/unknown-route",
		"/mcp/unknown-endpoint",
	}
	for _, p := range notFoundPaths {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: expected true 404 (never index.html or dotfile leak), got %d (%q)", p, rec.Code, rec.Body.String())
		}
	}
}

func TestRouterRobotsTxtDisallowsIndexingAndSPASetsNoIndex(t *testing.T) {
	distDir := t.TempDir()
	indexHTML := "<!doctype html><html><body>bryfo-app-shell</body></html>"
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte(indexHTML), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "version.json"), []byte(`{"build":"b123","since":1795600000000}`), 0o644); err != nil {
		t.Fatalf("write version.json: %v", err)
	}

	router := NewRouter(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, distDir, nil)

	// 1. /robots.txt disallows all crawlers on app server instances
	robotsReq := httptest.NewRequest(http.MethodGet, "/robots.txt", nil)
	robotsRec := httptest.NewRecorder()
	router.ServeHTTP(robotsRec, robotsReq)
	if robotsRec.Code != http.StatusOK {
		t.Fatalf("/robots.txt: expected 200, got %d", robotsRec.Code)
	}
	if ct := robotsRec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("/robots.txt: expected Content-Type text/plain; charset=utf-8, got %q", ct)
	}
	wantRobots := "User-agent: *\nDisallow: /\n"
	if got := robotsRec.Body.String(); got != wantRobots {
		t.Fatalf("/robots.txt: expected %q, got %q", wantRobots, got)
	}

	// 2. App SPA routes carry X-Robots-Tag: noindex, nofollow and X-Bryfo-Web-Build
	for _, route := range []string{"/", "/mail", "/auth/login"} {
		req := httptest.NewRequest(http.MethodGet, route, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d", route, rec.Code)
		}
		if got := rec.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
			t.Fatalf("%s: expected X-Robots-Tag noindex, nofollow, got %q", route, got)
		}
		if got := rec.Header().Get("X-Bryfo-Web-Build"); got != "b123" {
			t.Fatalf("%s: expected X-Bryfo-Web-Build b123, got %q", route, got)
		}
		if got := rec.Body.String(); got != indexHTML {
			t.Fatalf("%s: unexpected body %q", route, got)
		}
	}
}
