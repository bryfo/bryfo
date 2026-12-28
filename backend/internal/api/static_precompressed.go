package api

import (
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func isPathContained(baseDir, candidate string) bool {
	rel, err := filepath.Rel(baseDir, candidate)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func acceptsEncoding(header, target string) bool {
	if header == "" || target == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tok := part
		q := 1.0
		if semi := strings.IndexByte(part, ';'); semi >= 0 {
			tok = strings.TrimSpace(part[:semi])
			params := strings.Split(part[semi+1:], ";")
			for _, p := range params {
				p = strings.TrimSpace(p)
				if len(p) >= 2 && (p[0] == 'q' || p[0] == 'Q') && p[1] == '=' {
					parsed, err := strconv.ParseFloat(strings.TrimSpace(p[2:]), 64)
					if err != nil {
						q = 0
					} else {
						q = parsed
					}
					break
				}
			}
		}
		if strings.EqualFold(tok, target) {
			return q > 0
		}
	}
	return false
}

func addVaryHeader(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for _, tok := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

func contentTypeForStaticPath(rel string) string {
	ext := strings.ToLower(filepath.Ext(rel))
	switch ext {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".webmanifest":
		return "application/manifest+json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".wasm":
		return "application/wasm"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".xml":
		return "application/xml; charset=utf-8"
	}
	if ext != "" {
		return mime.TypeByExtension(ext)
	}
	return ""
}

func setStaticCacheHeaders(w http.ResponseWriter, rel string) {
	switch {
	case rel == "version.json":
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	case strings.HasSuffix(rel, ".html"):
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	case rel == "sw.js", rel == "push-sw.js", rel == "registerSW.js", rel == "theme-init.js", rel == "manifest.webmanifest":
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasPrefix(rel, "assets/"):
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
}

// resolvePrecompressedCandidate selects the best existing precompressed sidecar
// (.br preferred over .gz) inside absDistDir, or falls back to cleanFull.
func resolvePrecompressedCandidate(absDistDir, cleanFull, acceptEncoding string) (selectedPath, encoding string) {
	lower := strings.ToLower(cleanFull)
	if !strings.HasSuffix(lower, ".br") && !strings.HasSuffix(lower, ".gz") {
		if acceptsEncoding(acceptEncoding, "br") {
			brPath := cleanFull + ".br"
			if isPathContained(absDistDir, brPath) {
				if info, err := os.Stat(brPath); err == nil && !info.IsDir() {
					return brPath, "br"
				}
			}
		}
		if acceptsEncoding(acceptEncoding, "gzip") {
			gzPath := cleanFull + ".gz"
			if isPathContained(absDistDir, gzPath) {
				if info, err := os.Stat(gzPath); err == nil && !info.IsDir() {
					return gzPath, "gzip"
				}
			}
		}
	}
	return cleanFull, ""
}

// servePrecompressedFile serves a static file from absDistDir, transparently
// negotiating precompressed .br / .gz sidecars while preserving Content-Type,
// Vary, Cache-Control, ETag, Last-Modified, 304, and Range handling.
// Returns false when the target file does not exist or is a directory.
func servePrecompressedFile(w http.ResponseWriter, r *http.Request, absDistDir, rel string) bool {
	if strings.Contains(rel, "\\") {
		return false
	}
	cleanFull := filepath.Clean(filepath.Join(absDistDir, filepath.FromSlash(rel)))
	if !isPathContained(absDistDir, cleanFull) {
		return false
	}
	origInfo, err := os.Stat(cleanFull)
	if err != nil || origInfo.IsDir() {
		return false
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return true
	}

	selectedPath, encoding := resolvePrecompressedCandidate(absDistDir, cleanFull, r.Header.Get("Accept-Encoding"))
	f, err := os.Open(selectedPath)
	if err != nil {
		// Fall back to original file if sidecar vanished between Stat and Open.
		if encoding != "" {
			encoding = ""
			f, err = os.Open(cleanFull)
		}
		if err != nil {
			return false
		}
	}
	defer f.Close()

	serveInfo, err := f.Stat()
	if err != nil || serveInfo.IsDir() {
		return false
	}

	setStaticCacheHeaders(w, rel)
	addVaryHeader(w.Header(), "Accept-Encoding")
	if ct := contentTypeForStaticPath(rel); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	encTag := "raw"
	if encoding != "" {
		w.Header().Set("Content-Encoding", encoding)
		encTag = encoding
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%x-%x-%s"`, serveInfo.Size(), serveInfo.ModTime().UnixNano(), encTag))

	http.ServeContent(w, r, filepath.Base(rel), serveInfo.ModTime(), f)
	return true
}
