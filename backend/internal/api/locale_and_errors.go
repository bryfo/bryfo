package api

import (
	"net/http"

	"bryfo/internal/i18n"
)

// APIError 统一结构化错误响应格式（AGENTS.md §2.1）：
// 前端优先根据 code 映射当前语言词条，未命中再回退展示 error。
type APIError struct {
	Code    string         `json:"code"`
	Error   string         `json:"error"`
	Details map[string]any `json:"details,omitempty"`
}

func writeAPIError(w http.ResponseWriter, status int, code, msg string, details map[string]any) {
	if code == "" {
		code = defaultErrorCode(status)
	}
	writeJSON(w, status, APIError{
		Code:    code,
		Error:   msg,
		Details: details,
	})
}

func defaultErrorCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "BAD_REQUEST"
	case http.StatusUnauthorized:
		return "UNAUTHORIZED"
	case http.StatusPaymentRequired:
		return "INSUFFICIENT_CREDITS"
	case http.StatusForbidden:
		return "FORBIDDEN"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusConflict:
		return "CONFLICT"
	case http.StatusTooManyRequests:
		return "RATE_LIMITED"
	case http.StatusServiceUnavailable:
		return "SERVICE_UNAVAILABLE"
	default:
		if status >= 500 {
			return "INTERNAL_ERROR"
		}
		return "REQUEST_FAILED"
	}
}

// LocaleMiddleware 解析请求头 Accept-Language 与 X-Bryfo-Timezone 并注入到请求上下文中，供事务邮件与 AI 响应匹配用户语言与本地时区。
func LocaleMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loc := i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
		ctx := i18n.WithLocale(r.Context(), loc)
		if tz := r.Header.Get("X-Bryfo-Timezone"); tz != "" {
			ctx = i18n.WithTimezone(ctx, tz)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
