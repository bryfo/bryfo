//go:build !local_lite

package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
)

// FixedKeyStore 是可选扩展接口，供内容寻址去重层按固定 key（如 sha256 路径）幂等写入。
type FixedKeyStore interface {
	Store
	PutKey(key string, data []byte) error
	BackendName() string
}

// PresignableStore 是可选扩展接口，支持生成 S3/R2 短期预签名下载 URL。
type PresignableStore interface {
	PresignGetURL(ctx context.Context, key string, ttl time.Duration) (string, error)
}

// PresignWithHeadersStore 支持在预签名下载 URL 中覆盖安全 Content-Disposition 与 Content-Type 响应头。
type PresignWithHeadersStore interface {
	PresignableStore
	PresignGetURLWithHeaders(ctx context.Context, key string, ttl time.Duration, filename, contentType string, forceAttachment bool) (string, error)
}

type S3Config struct {
	Endpoint        string
	Bucket          string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	ForcePathStyle  bool
	PresignDownload bool
	HTTPClient      *http.Client
}

// S3Store 基于官方 aws-sdk-go-v2/service/s3，兼容 Cloudflare R2、AWS S3、阿里云 OSS、Garage 与 SeaweedFS。
type S3Store struct {
	client          *s3.Client
	presigner       *s3.PresignClient
	bucket          string
	presignDownload bool
}

func NewS3Store(ctx context.Context, cfg S3Config) (*S3Store, error) {
	bucket := strings.TrimSpace(cfg.Bucket)
	if bucket == "" {
		return nil, fmt.Errorf("storage.NewS3Store: S3_BUCKET is required")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "auto"
	}

	loadOpts := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(region),
	}
	if strings.TrimSpace(cfg.AccessKeyID) != "" && strings.TrimSpace(cfg.SecretAccessKey) != "" {
		loadOpts = append(loadOpts, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(strings.TrimSpace(cfg.AccessKeyID), strings.TrimSpace(cfg.SecretAccessKey), ""),
		))
	}
	if cfg.HTTPClient != nil {
		loadOpts = append(loadOpts, awsconfig.WithHTTPClient(cfg.HTTPClient))
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		return nil, fmt.Errorf("storage.NewS3Store: load aws config: %w", err)
	}

	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if ep := strings.TrimSpace(cfg.Endpoint); ep != "" {
			o.BaseEndpoint = aws.String(ep)
		}
		if cfg.ForcePathStyle {
			o.UsePathStyle = true
		}
	})

	return &S3Store{
		client:          client,
		presigner:       s3.NewPresignClient(client),
		bucket:          bucket,
		presignDownload: cfg.PresignDownload,
	}, nil
}

func (s *S3Store) BackendName() string {
	return "s3"
}

func (s *S3Store) Put(userID, category string, data []byte) (string, error) {
	now := time.Now().UTC()
	key := path.Join(
		sanitizeSegment(userID),
		sanitizeSegment(category),
		now.Format("2006"),
		now.Format("01"),
		uuid.NewString(),
	)
	if err := s.PutKey(key, data); err != nil {
		return "", err
	}
	return key, nil
}

func (s *S3Store) PutKey(key string, data []byte) error {
	clean := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(key)), "/")
	if clean == "" || clean == "." {
		return fmt.Errorf("storage.S3Store.PutKey: invalid key %q", key)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(clean),
		Body:   bytes.NewReader(data),
	})
	if err != nil {
		return fmt.Errorf("storage.S3Store.PutKey(%q): %w", clean, err)
	}
	return nil
}

func (s *S3Store) Open(key string) (io.ReadCloser, error) {
	clean := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(key)), "/")
	if clean == "" || clean == "." {
		return nil, fmt.Errorf("storage.S3Store.Open: invalid key %q", key)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(clean),
	})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("storage.S3Store.Open(%q): %w", clean, err)
	}
	return &cancelOnCloseReadCloser{ReadCloser: out.Body, cancel: cancel}, nil
}

func (s *S3Store) Delete(key string) error {
	clean := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(key)), "/")
	if clean == "" || clean == "." {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(clean),
	})
	if err != nil {
		return fmt.Errorf("storage.S3Store.Delete(%q): %w", clean, err)
	}
	return nil
}

// Walk 分页枚举对象存储桶内所有对象，满足 WalkableStore 接口以支持孤儿清理 GC。
func (s *S3Store) Walk(fn func(key string, modTime time.Time, size int64) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return s.WalkContext(ctx, fn)
}

// WalkContext 使用 S3 ListObjectsV2 分页枚举对象。
func (s *S3Store) WalkContext(ctx context.Context, fn func(key string, modTime time.Time, size int64) error) error {
	if s.client == nil {
		return nil
	}
	paginator := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
	})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("storage.S3Store.Walk: list objects: %w", err)
		}
		for _, obj := range page.Contents {
			if obj.Key == nil || *obj.Key == "" {
				continue
			}
			var modTime time.Time
			if obj.LastModified != nil {
				modTime = *obj.LastModified
			}
			var size int64
			if obj.Size != nil {
				size = *obj.Size
			}
			if err := fn(*obj.Key, modTime, size); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *S3Store) PresignGetURL(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return s.PresignGetURLWithHeaders(ctx, key, ttl, "", "", true)
}

// PresignGetURLWithHeaders 生成带安全 ResponseContentDisposition（RFC 5987，非安全位图强制 attachment）
// 与清洗后 ResponseContentType 的短期预签名下载链接。
func (s *S3Store) PresignGetURLWithHeaders(
	ctx context.Context,
	key string,
	ttl time.Duration,
	filename, contentType string,
	forceAttachment bool,
) (string, error) {
	if !s.presignDownload || s.presigner == nil {
		return "", nil
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	clean := strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(key)), "/")
	if clean == "" || clean == "." {
		return "", fmt.Errorf("storage.S3Store.PresignGetURL: invalid key %q", key)
	}

	cleanCT := sanitizeContentType(contentType)
	dispType := "attachment"
	if !forceAttachment && isSafeInlineImageContentType(cleanCT) {
		dispType = "inline"
	}
	disposition := buildContentDisposition(dispType, filename)

	in := &s3.GetObjectInput{
		Bucket:                     aws.String(s.bucket),
		Key:                        aws.String(clean),
		ResponseContentDisposition: aws.String(disposition),
	}
	if cleanCT != "" {
		in.ResponseContentType = aws.String(cleanCT)
	}
	res, err := s.presigner.PresignGetObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("storage.S3Store.PresignGetURL(%q): %w", clean, err)
	}
	return res.URL, nil
}

func sanitizeContentType(raw string) string {
	s := strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(strings.TrimSpace(raw))
	if s == "" {
		return "application/octet-stream"
	}
	mediatype, _, err := mime.ParseMediaType(s)
	if err != nil || mediatype == "" {
		base := strings.ToLower(strings.TrimSpace(strings.SplitN(s, ";", 2)[0]))
		if base == "" || !strings.Contains(base, "/") || strings.ContainsAny(base, " \t<>\"'") {
			return "application/octet-stream"
		}
		return base
	}
	return strings.ToLower(mediatype)
}

func isSafeInlineImageContentType(ct string) bool {
	switch strings.ToLower(strings.TrimSpace(ct)) {
	case "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp", "image/x-icon", "image/vnd.microsoft.icon":
		return true
	default:
		return false
	}
}

func sanitizeDispositionFilename(raw string) string {
	s := strings.NewReplacer("\r", "", "\n", "", "\x00", "", "/", "_", "\\", "_", "\"", "'").Replace(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	return s
}

func asciiFallbackFilename(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 0x20 && c <= 0x7e && c != '"' && c != '\\' && c != ';' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "attachment.bin"
	}
	return out
}

func encodeRFC5987(s string) string {
	const hexChars = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAttrChar := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '!' || c == '#' || c == '$' || c == '&' || c == '+' || c == '-' || c == '.' ||
			c == '^' || c == '_' || c == '`' || c == '|' || c == '~'
		if isAttrChar {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexChars[c>>4])
			b.WriteByte(hexChars[c&0x0f])
		}
	}
	return b.String()
}

func buildContentDisposition(dispType, rawFilename string) string {
	cleanName := sanitizeDispositionFilename(rawFilename)
	if cleanName == "" {
		return dispType
	}
	asciiName := asciiFallbackFilename(cleanName)
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, dispType, asciiName, encodeRFC5987(cleanName))
}

type cancelOnCloseReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnCloseReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}
