//go:build local_lite

package storage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

// ErrS3UnavailableInLocalLite is returned when S3 object storage is invoked in local_lite builds.
var ErrS3UnavailableInLocalLite = errors.New("S3 object storage is unavailable in local_lite builds")

// FixedKeyStore is an optional extension interface for content-addressed deduplication writes.
type FixedKeyStore interface {
	Store
	PutKey(key string, data []byte) error
	BackendName() string
}

// PresignableStore is an optional extension interface for generating short-lived S3/R2 download URLs.
type PresignableStore interface {
	PresignGetURL(ctx context.Context, key string, ttl time.Duration) (string, error)
}

// PresignWithHeadersStore supports overriding response headers on presigned download URLs.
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

// S3Store is a lightweight stub in local_lite builds that avoids linking aws-sdk-go-v2.
type S3Store struct{}

func NewS3Store(_ context.Context, _ S3Config) (*S3Store, error) {
	return nil, ErrS3UnavailableInLocalLite
}

func (s *S3Store) BackendName() string {
	return "s3"
}

func (s *S3Store) Put(_, _ string, _ []byte) (string, error) {
	return "", ErrS3UnavailableInLocalLite
}

func (s *S3Store) PutKey(_ string, _ []byte) error {
	return ErrS3UnavailableInLocalLite
}

func (s *S3Store) Open(_ string) (io.ReadCloser, error) {
	return nil, ErrS3UnavailableInLocalLite
}

func (s *S3Store) Delete(_ string) error {
	return ErrS3UnavailableInLocalLite
}

func (s *S3Store) Walk(_ func(key string, modTime time.Time, size int64) error) error {
	return ErrS3UnavailableInLocalLite
}

func (s *S3Store) WalkContext(_ context.Context, _ func(key string, modTime time.Time, size int64) error) error {
	return ErrS3UnavailableInLocalLite
}

func (s *S3Store) PresignGetURL(_ context.Context, _ string, _ time.Duration) (string, error) {
	return "", nil
}

func (s *S3Store) PresignGetURLWithHeaders(
	_ context.Context,
	_ string,
	_ time.Duration,
	_, _ string,
	_ bool,
) (string, error) {
	return "", nil
}
