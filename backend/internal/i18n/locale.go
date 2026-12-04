package i18n

import (
	"context"
	"strings"
	"time"
)

const (
	LocaleZH = "zh-CN"
	LocaleEN = "en"
)

type ctxKey struct{}
type tzCtxKey struct{}

// Normalize converts a raw browser/user language tag into one of Bryfo's supported locales ("zh-CN" or "en").
func Normalize(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return LocaleEN
	}
	if strings.HasPrefix(s, "zh") {
		return LocaleZH
	}
	return LocaleEN
}

// ParseAcceptLanguage picks the highest-priority supported locale from an HTTP Accept-Language header.
// Defaults to "en" if empty or unrecognized; any "zh*" tag maps to "zh-CN".
func ParseAcceptLanguage(header string) string {
	header = strings.TrimSpace(header)
	if header == "" {
		return LocaleEN
	}
	parts := strings.Split(header, ",")
	for _, part := range parts {
		tag := strings.TrimSpace(part)
		if semi := strings.IndexByte(tag, ';'); semi >= 0 {
			tag = strings.TrimSpace(tag[:semi])
		}
		if tag == "" || tag == "*" {
			continue
		}
		lower := strings.ToLower(tag)
		if strings.HasPrefix(lower, "zh") {
			return LocaleZH
		}
		if strings.HasPrefix(lower, "en") {
			return LocaleEN
		}
	}
	return LocaleEN
}

// WithLocale attaches a normalized locale to ctx.
func WithLocale(ctx context.Context, locale string) context.Context {
	return context.WithValue(ctx, ctxKey{}, Normalize(locale))
}

// HasLocale reports whether an explicit locale was attached to ctx via WithLocale.
func HasLocale(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, ok := ctx.Value(ctxKey{}).(string)
	return ok && strings.TrimSpace(v) != ""
}

// FromContext returns the locale attached to ctx, defaulting to LocaleEN if unset.
func FromContext(ctx context.Context) string {
	if ctx == nil {
		return LocaleEN
	}
	if v, ok := ctx.Value(ctxKey{}).(string); ok && v != "" {
		return Normalize(v)
	}
	return LocaleEN
}

// WithTimezone validates an IANA timezone name (e.g. "Asia/Shanghai", "Asia/Taipei", "America/Los_Angeles")
// and attaches it to ctx when valid.
func WithTimezone(ctx context.Context, rawTZ string) context.Context {
	tz := strings.TrimSpace(rawTZ)
	if tz == "" || len(tz) > 64 {
		return ctx
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return ctx
	}
	return context.WithValue(ctx, tzCtxKey{}, tz)
}

// TimezoneFromContext returns the validated IANA timezone string stored on ctx, or "" if unset.
func TimezoneFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(tzCtxKey{}).(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// LocationFromContext resolves the user's *time.Location and canonical timezone name from ctx.
// When no explicit timezone was attached, zh-CN defaults to Asia/Shanghai (UTC+08:00) and en defaults to UTC.
func LocationFromContext(ctx context.Context) (*time.Location, string) {
	if tz := TimezoneFromContext(ctx); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc, tz
		}
	}
	if FromContext(ctx) == LocaleZH {
		if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
			return loc, "Asia/Shanghai"
		}
		return time.FixedZone("UTC+8", 8*3600), "UTC+08:00"
	}
	return time.UTC, "UTC"
}
