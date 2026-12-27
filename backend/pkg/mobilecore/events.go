package mobilecore

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
)

// EventListener receives asynchronous structured events and log messages from the
// embedded Bryfo engine. Native shells (iOS Swift / Android Kotlin) implement this
// interface to drive local notifications (UNUserNotificationCenter / NotificationManager)
// and forward diagnostics without requiring a live WebView.
//
// All parameter types are strictly gomobile bind-compatible.
type EventListener interface {
	OnEvent(kind string, payloadJSON string)
	OnLog(level string, message string)
}

type eventBridge struct {
	mu       sync.RWMutex
	listener EventListener
}

func newEventBridge() *eventBridge {
	return &eventBridge{}
}

func (b *eventBridge) setListener(l EventListener) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.listener = l
	b.mu.Unlock()
}

func (b *eventBridge) hasListener() bool {
	if b == nil {
		return false
	}
	b.mu.RLock()
	ok := b.listener != nil
	b.mu.RUnlock()
	return ok
}

func (b *eventBridge) emitEvent(kind string, payload any) {
	if b == nil {
		return
	}
	b.mu.RLock()
	l := b.listener
	b.mu.RUnlock()
	if l == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		raw = []byte("{}")
	}
	l.OnEvent(kind, string(raw))
}

func (b *eventBridge) emitLog(level, message string) {
	if b == nil {
		return
	}
	b.mu.RLock()
	l := b.listener
	b.mu.RUnlock()
	if l == nil {
		return
	}
	l.OnLog(level, message)
}

func parseLogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func formatLogLevel(lvl slog.Level) string {
	switch {
	case lvl >= slog.LevelError:
		return "error"
	case lvl >= slog.LevelWarn:
		return "warn"
	case lvl >= slog.LevelInfo:
		return "info"
	default:
		return "debug"
	}
}

// bridgeLogHandler is a lightweight slog.Handler that forwards records to EventListener.OnLog
// when a listener is attached, and acts as a zero-overhead io.Discard equivalent otherwise.
type bridgeLogHandler struct {
	bridge *eventBridge
	level  slog.Level
	attrs  []slog.Attr
	groups []string
}

func newBridgeLogHandler(bridge *eventBridge, level slog.Level) slog.Handler {
	return &bridgeLogHandler{
		bridge: bridge,
		level:  level,
	}
}

func (h *bridgeLogHandler) Enabled(_ context.Context, lvl slog.Level) bool {
	return lvl >= h.level && h.bridge.hasListener()
}

func (h *bridgeLogHandler) Handle(_ context.Context, r slog.Record) error {
	if !h.bridge.hasListener() {
		return nil
	}
	var sb strings.Builder
	sb.WriteString(r.Message)
	prefix := strings.Join(h.groups, ".")
	writeAttr := func(a slog.Attr) {
		a.Value = a.Value.Resolve()
		if a.Equal(slog.Attr{}) {
			return
		}
		sb.WriteByte(' ')
		if prefix != "" {
			sb.WriteString(prefix)
			sb.WriteByte('.')
		}
		sb.WriteString(a.Key)
		sb.WriteByte('=')
		sb.WriteString(a.Value.String())
	}
	for _, a := range h.attrs {
		writeAttr(a)
	}
	r.Attrs(func(a slog.Attr) bool {
		writeAttr(a)
		return true
	})
	h.bridge.emitLog(formatLogLevel(r.Level), sb.String())
	return nil
}

func (h *bridgeLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	next := make([]slog.Attr, len(h.attrs)+len(attrs))
	copy(next, h.attrs)
	copy(next[len(h.attrs):], attrs)
	return &bridgeLogHandler{
		bridge: h.bridge,
		level:  h.level,
		attrs:  next,
		groups: h.groups,
	}
}

func (h *bridgeLogHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	next := make([]string, len(h.groups)+1)
	copy(next, h.groups)
	next[len(h.groups)] = name
	return &bridgeLogHandler{
		bridge: h.bridge,
		level:  h.level,
		attrs:  h.attrs,
		groups: next,
	}
}
