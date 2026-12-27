package extras

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"bryfo/internal/dbx"
	"bryfo/internal/mail"
	"bryfo/internal/netguard"
	"bryfo/internal/storage"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

var domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

type bimiRedisEntry struct {
	Status      string `json:"status"`
	BlobKey     string `json:"blob_key,omitempty"`
	ContentType string `json:"content_type,omitempty"`
}

type BIMIEnqueuer interface {
	EnqueueBIMI(ctx context.Context, domain string) error
}

type BIMIService struct {
	db       dbx.DB
	rdb      *redis.Client
	blobs    storage.Store
	enqueuer BIMIEnqueuer
	client   *http.Client
}

func NewBIMIService(db *pgxpool.Pool, rdb *redis.Client, blobs storage.Store, enqueuer BIMIEnqueuer) *BIMIService {
	return NewBIMIServiceWithDB(dbx.WrapPG(db), rdb, blobs, enqueuer)
}

func NewBIMIServiceWithDB(db dbx.DB, rdb *redis.Client, blobs storage.Store, enqueuer BIMIEnqueuer) *BIMIService {
	return &BIMIService{
		db:       db,
		rdb:      rdb,
		blobs:    blobs,
		enqueuer: enqueuer,
		client:   netguard.NewSafeHTTPClient(10*time.Second, false, 3),
	}
}

func NormalizeDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.LastIndex(d, "@"); idx >= 0 {
		d = d[idx+1:]
	}
	if !domainRe.MatchString(d) {
		return ""
	}
	return d
}

// GetLogo 返回缓存的品牌头像流；未命中时异步触发抓取并立即返回 ErrNotFound（前端优雅降级为首字母头像）。
func (b *BIMIService) GetLogo(ctx context.Context, rawDomain string) (string, io.ReadCloser, error) {
	domain := NormalizeDomain(rawDomain)
	if domain == "" {
		return "", nil, ErrNotFound
	}

	cacheKey := "cache:bimi:" + domain
	if b.rdb != nil {
		if raw, err := b.rdb.Get(ctx, cacheKey).Bytes(); err == nil {
			var entry bimiRedisEntry
			if json.Unmarshal(raw, &entry) == nil {
				if entry.Status == "none" || entry.BlobKey == "" {
					return "", nil, ErrNotFound
				}
				rc, err := b.blobs.Open(entry.BlobKey)
				if err == nil {
					return entry.ContentType, rc, nil
				}
			}
		}
	}

	var status string
	var blobKey, contentType *string
	var expiresAt time.Time
	err := b.db.QueryRow(ctx, `
		SELECT status, blob_key, content_type, expires_at
		FROM bimi_cache
		WHERE domain = $1
	`, domain).Scan(&status, &blobKey, &contentType, &expiresAt)
	if err == nil && time.Now().Before(expiresAt) {
		entry := bimiRedisEntry{Status: status}
		if blobKey != nil {
			entry.BlobKey = *blobKey
		}
		if contentType != nil {
			entry.ContentType = *contentType
		}
		if b.rdb != nil {
			raw, _ := json.Marshal(entry)
			_ = b.rdb.Set(ctx, cacheKey, raw, 12*time.Hour).Err()
		}

		if status != "none" && entry.BlobKey != "" {
			rc, err := b.blobs.Open(entry.BlobKey)
			if err == nil {
				return entry.ContentType, rc, nil
			}
		}
		return "", nil, ErrNotFound
	}
	if err != nil && !dbx.IsNoRows(err) {
		return "", nil, err
	}

	// 异步触发抓取（不阻塞当前列表渲染）
	if b.enqueuer != nil {
		_ = b.enqueuer.EnqueueBIMI(ctx, domain)
	}
	return "", nil, ErrNotFound
}

// FetchAndCache 由 asynq Worker 执行：先查 DNS BIMI TXT，失败回退抓域名 favicon，写 Blob 与双层缓存。
func (b *BIMIService) FetchAndCache(ctx context.Context, rawDomain string) error {
	domain := NormalizeDomain(rawDomain)
	if domain == "" {
		return nil
	}

	// 1. 尝试 DNS BIMI 记录: default._bimi.<domain>
	if svgURL := lookupBIMISVGURL(ctx, domain); svgURL != "" {
		if data, ctype, ok := b.downloadSafeImage(ctx, svgURL); ok {
			return b.saveCache(ctx, domain, "bimi", data, ctype, 7*24*time.Hour)
		}
	}

	// 2. 回退尝试常见域名图标地址
	candidates := []string{
		"https://" + domain + "/apple-touch-icon.png",
		"https://" + domain + "/favicon.ico",
	}
	for _, u := range candidates {
		if data, ctype, ok := b.downloadSafeImage(ctx, u); ok {
			return b.saveCache(ctx, domain, "favicon", data, ctype, 7*24*time.Hour)
		}
	}

	// 3. 记录 24 小时负缓存，避免反复探测无图标域名
	return b.saveCache(ctx, domain, "none", nil, "", 24*time.Hour)
}

func (b *BIMIService) saveCache(ctx context.Context, domain, status string, data []byte, contentType string, ttl time.Duration) error {
	var blobKey *string
	var ctypePtr *string
	entry := bimiRedisEntry{Status: status}

	if status != "none" && len(data) > 0 {
		key, err := b.blobs.Put("system", "bimi", data)
		if err != nil {
			return err
		}
		blobKey = &key
		ctypePtr = &contentType
		entry.BlobKey = key
		entry.ContentType = contentType
	}

	now := dbx.NowUTC()
	expiresAt := now.Add(ttl)
	var oldBlobKey string
	_ = b.db.QueryRow(ctx, `SELECT COALESCE(blob_key, '') FROM bimi_cache WHERE domain = $1`, domain).Scan(&oldBlobKey)

	_, err := b.db.Exec(ctx, `
		INSERT INTO bimi_cache (domain, status, blob_key, content_type, expires_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (domain) DO UPDATE
			SET status = EXCLUDED.status,
			    blob_key = EXCLUDED.blob_key,
			    content_type = EXCLUDED.content_type,
			    expires_at = EXCLUDED.expires_at,
			    updated_at = $6
	`, domain, status, blobKey, ctypePtr, expiresAt, now)
	if err != nil {
		if entry.BlobKey != "" && b.blobs != nil {
			_ = b.blobs.Delete(entry.BlobKey)
		}
		return err
	}
	if oldBlobKey != "" && b.blobs != nil && (strings.HasPrefix(oldBlobKey, "sha256/") || oldBlobKey != entry.BlobKey) {
		_ = b.blobs.Delete(oldBlobKey)
	}

	if b.rdb != nil {
		raw, _ := json.Marshal(entry)
		_ = b.rdb.Set(ctx, "cache:bimi:"+domain, raw, 12*time.Hour).Err()
	}
	return nil
}

func lookupBIMISVGURL(ctx context.Context, domain string) string {
	txts, err := net.DefaultResolver.LookupTXT(ctx, "default._bimi."+domain)
	if err != nil {
		return ""
	}
	for _, txt := range txts {
		if !strings.Contains(strings.ToUpper(txt), "V=BIMI1") {
			continue
		}
		for _, part := range strings.Split(txt, ";") {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(strings.ToLower(part), "l=") {
				rawURL := strings.TrimSpace(part[2:])
				if u, err := url.Parse(rawURL); err == nil && u.Scheme == "https" && u.Host != "" {
					return rawURL
				}
			}
		}
	}
	return ""
}

func (b *BIMIService) downloadSafeImage(ctx context.Context, rawURL string) ([]byte, string, bool) {
	if _, err := netguard.ValidateEndpointURL(ctx, rawURL, true, false); err != nil {
		return nil, "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", false
	}
	req.Header.Set("User-Agent", "BryfoMail/1.0")
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, "", false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.Request != nil && resp.Request.URL != nil && !strings.EqualFold(resp.Request.URL.Scheme, "https") {
		return nil, "", false
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024+1))
	if err != nil || len(data) == 0 || len(data) > 512*1024 {
		return nil, "", false
	}
	ctype := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if isCandidateSVG(data, ctype) {
		if !isSafeBIMISVG(data) {
			return nil, "", false
		}
		return data, "image/svg+xml", true
	}
	sniffed := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	headerForCheck := ctype
	if headerForCheck == "image/x-icon" || headerForCheck == "image/vnd.microsoft.icon" || headerForCheck == "image/jpg" {
		headerForCheck = ""
	}
	if !mail.IsSafeInlineRasterImage(data, headerForCheck) {
		return nil, "", false
	}
	return data, sniffed, true
}

var (
	bimiSVGCommentRe      = regexp.MustCompile(`(?s)<!--.*?-->`)
	bimiSVGDangerousTagRe = regexp.MustCompile(`(?i)<\s*/?\s*(?:script|foreignobject|iframe|object|embed|applet|meta|link|html|body|audio|video|animate|set)\b|<!\s*entity\b`)
	bimiSVGEventAttrRe    = regexp.MustCompile(`(?i)[\s"'/<]on[a-z0-9_-]+\s*=`)
	bimiSVGExternalRefRe  = regexp.MustCompile(`(?i)(?:\b(?:xlink:)?href\s*=\s*["']?\s*(?:https?:|//|javascript:|vbscript:|data:)|url\s*\(\s*["']?\s*(?:https?:|//|javascript:|vbscript:|data:)|@import\b|expression\s*\()`)
)

func isCandidateSVG(data []byte, contentType string) bool {
	if contentType == "image/svg+xml" {
		return true
	}
	head := strings.ToLower(string(data[:min(1024, len(data))]))
	return strings.Contains(head, "<svg")
}

// isSafeBIMISVG enforces strict static-vector hygiene on BIMI SVGs (<script>, <foreignObject>,
// event handlers, external references, and XXE entities are rejected; exact "image/svg+xml"
// is returned so HTTP handlers always force Content-Disposition: attachment per AGENTS.md §4.1).
func isSafeBIMISVG(data []byte) bool {
	if len(data) == 0 || !utf8.Valid(data) {
		return false
	}
	for _, b := range data {
		if b == 0x00 {
			return false
		}
	}
	raw := string(data)
	stripped := bimiSVGCommentRe.ReplaceAllString(raw, " ")
	lower := strings.ToLower(stripped)
	if !strings.Contains(lower, "<svg") {
		return false
	}
	if bimiSVGDangerousTagRe.MatchString(stripped) || bimiSVGEventAttrRe.MatchString(stripped) || bimiSVGExternalRefRe.MatchString(stripped) {
		return false
	}
	return true
}

func isPrivateOrReservedIP(ip net.IP) bool {
	return netguard.IsBlockedIP(ip)
}
