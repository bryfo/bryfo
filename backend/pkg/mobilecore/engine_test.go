package mobilecore

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"bryfo/internal/mail"

	"github.com/google/uuid"
)

func isGomobileAllowedType(t reflect.Type) bool {
	if t == reflect.TypeOf((*error)(nil)).Elem() {
		return true
	}
	pkgPath := reflect.TypeOf(Engine{}).PkgPath()
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Float32, reflect.Float64, reflect.String:
		return true
	case reflect.Slice:
		return t.Elem().Kind() == reflect.Uint8 // []byte only
	case reflect.Ptr:
		if t.Elem().Kind() != reflect.Struct {
			return false
		}
		return t.Elem().PkgPath() == pkgPath
	case reflect.Interface:
		if t.PkgPath() != pkgPath {
			return false
		}
		for i := 0; i < t.NumMethod(); i++ {
			mt := t.Method(i).Type
			for p := 0; p < mt.NumIn(); p++ {
				if !isGomobileAllowedType(mt.In(p)) {
					return false
				}
			}
			if mt.NumOut() > 2 {
				return false
			}
			for r := 0; r < mt.NumOut(); r++ {
				if !isGomobileAllowedType(mt.Out(r)) {
					return false
				}
			}
		}
		return true
	default:
		return false
	}
}

type recordedEvent struct {
	kind    string
	payload string
}

type recordedLog struct {
	level   string
	message string
}

type captureListener struct {
	mu     sync.Mutex
	events []recordedEvent
	logs   []recordedLog
	onEvt  func(kind, payload string)
}

func (l *captureListener) OnEvent(kind string, payloadJSON string) {
	l.mu.Lock()
	l.events = append(l.events, recordedEvent{kind: kind, payload: payloadJSON})
	cb := l.onEvt
	l.mu.Unlock()
	if cb != nil {
		cb(kind, payloadJSON)
	}
}

func (l *captureListener) OnLog(level string, message string) {
	l.mu.Lock()
	l.logs = append(l.logs, recordedLog{level: level, message: message})
	l.mu.Unlock()
}

func (l *captureListener) hasEvent(kind string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, ev := range l.events {
		if ev.kind == kind {
			return true
		}
	}
	return false
}

func (l *captureListener) eventCount(kind string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, ev := range l.events {
		if ev.kind == kind {
			n++
		}
	}
	return n
}

func (l *captureListener) logCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.logs)
}

func newTestConfigJSON(t *testing.T, dataDir string, enableIDLE bool) string {
	t.Helper()
	rawKey := make([]byte, 32)
	if _, err := rand.Read(rawKey); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	encKey := "v1:" + base64.StdEncoding.EncodeToString(rawKey)
	cfgBytes, err := json.Marshal(Config{
		DataDir:           dataDir,
		EncryptionKey:     encKey,
		PreferredPort:     0,
		WorkerConcurrency: 2,
		EnableIDLE:        enableIDLE,
		LogLevel:          "info",
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(cfgBytes)
}

// TestGomobileExportedSignatureCompliance ensures every exported field on Config,
// every exported method on *Engine, and EventListener strictly obey gomobile bind type constraints.
func TestGomobileExportedSignatureCompliance(t *testing.T) {
	cfgType := reflect.TypeOf(Config{})
	for i := 0; i < cfgType.NumField(); i++ {
		f := cfgType.Field(i)
		if !f.IsExported() {
			continue
		}
		if !isGomobileAllowedType(f.Type) {
			t.Errorf("Config.%s has gomobile-incompatible type %s", f.Name, f.Type)
		}
	}

	listenerType := reflect.TypeOf((*EventListener)(nil)).Elem()
	if !isGomobileAllowedType(listenerType) {
		t.Errorf("EventListener interface has gomobile-incompatible method signatures")
	}

	engType := reflect.TypeOf(&Engine{})
	for i := 0; i < engType.NumMethod(); i++ {
		m := engType.Method(i)
		ft := m.Type
		for p := 1; p < ft.NumIn(); p++ {
			if !isGomobileAllowedType(ft.In(p)) {
				t.Errorf("Engine.%s param #%d has gomobile-incompatible type %s", m.Name, p, ft.In(p))
			}
		}
		if ft.NumOut() > 2 {
			t.Errorf("Engine.%s returns %d values (gomobile allows at most 2)", m.Name, ft.NumOut())
		}
		for r := 0; r < ft.NumOut(); r++ {
			if !isGomobileAllowedType(ft.Out(r)) {
				t.Errorf("Engine.%s return #%d has gomobile-incompatible type %s", m.Name, r, ft.Out(r))
			}
		}
	}
}

func TestMobileCoreStartBootstrapUnreadCheckpointAndRestart(t *testing.T) {
	dataDir := t.TempDir()
	cfgStr := newTestConfigJSON(t, dataDir, false)

	eng, err := Start(cfgStr)
	if err != nil {
		t.Fatalf("mobilecore.Start: %v", err)
	}
	if !eng.IsRunning() || eng.IsPaused() || eng.Port() <= 0 || eng.BaseURL() == "" || eng.BootToken() == "" {
		t.Fatalf("unexpected engine metadata: running=%v paused=%v port=%d url=%q", eng.IsRunning(), eng.IsPaused(), eng.Port(), eng.BaseURL())
	}

	jar, _ := cookiejar.New(nil)
	cli := &http.Client{Jar: jar, Timeout: 5 * time.Second}

	// 1. /readyz reports SQLite ready
	resp, err := cli.Get(eng.BaseURL() + "/readyz")
	if err != nil {
		t.Fatalf("GET /readyz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /readyz status = %d, want 200", resp.StatusCode)
	}

	// 2. Native shell exchanges BootToken for HttpOnly session cookie
	req, _ := http.NewRequest(http.MethodPost, eng.BaseURL()+"/api/v1/auth/local/bootstrap", nil)
	req.Header.Set("X-Bryfo-Local-Boot", eng.BootToken())
	resp, err = cli.Do(req)
	if err != nil {
		t.Fatalf("POST /auth/local/bootstrap: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/local/bootstrap status = %d, want 200", resp.StatusCode)
	}

	// 3. /api/v1/auth/me works with cookie
	resp, err = cli.Get(eng.BaseURL() + "/api/v1/auth/me")
	if err != nil {
		t.Fatalf("GET /auth/me: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/me status = %d, want 200", resp.StatusCode)
	}

	// 4. Native bridge helpers: GetUnreadSummaryJSON, SyncNow (0 accounts), HealthJSON, CheckpointWAL
	unreadJSON, err := eng.GetUnreadSummaryJSON()
	if err != nil || unreadJSON == "" {
		t.Fatalf("GetUnreadSummaryJSON = (%q, %v)", unreadJSON, err)
	}
	if synced, err := eng.SyncNow(); err != nil || synced != 0 {
		t.Fatalf("SyncNow = (%d, %v)", synced, err)
	}
	if health := eng.HealthJSON(); health == "" {
		t.Fatal("HealthJSON returned empty string")
	}
	if err := eng.CheckpointWAL(); err != nil {
		t.Fatalf("CheckpointWAL: %v", err)
	}

	// 5. Graceful Stop leaves intact bryfo.db and cleanly stops
	if err := eng.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if eng.IsRunning() {
		t.Fatal("expected IsRunning() == false after Stop()")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "bryfo.db")); err != nil {
		t.Fatalf("expected persisted bryfo.db: %v", err)
	}

	// 6. Restart on same DataDir reuses existing migrated SQLite DB cleanly
	eng2, err := Start(cfgStr)
	if err != nil {
		t.Fatalf("mobilecore.Start #2: %v", err)
	}
	defer func() { _ = eng2.Stop() }()
	if !eng2.IsRunning() {
		t.Fatal("expected restarted engine to be running")
	}
}

func TestMobileCorePauseSyncNowResumeAndStop(t *testing.T) {
	eng, err := Start(newTestConfigJSON(t, t.TempDir(), true))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = eng.Stop() }()

	listener := &captureListener{}
	listener.onEvt = func(_, _ string) {
		// Re-entering engine metadata getters from listener callback must never deadlock.
		_ = eng.IsPaused()
		_ = eng.IsRunning()
		_ = eng.Port()
		_ = eng.BaseURL()
	}
	eng.SetEventListener(listener)

	cli := &http.Client{Timeout: 2 * time.Second}
	origURL := eng.BaseURL()
	resp, err := cli.Get(origURL + "/readyz")
	if err != nil {
		t.Fatalf("initial /readyz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initial /readyz status = %d, want 200", resp.StatusCode)
	}

	// Pause suspends HTTP & IDLE, keeps DB warm, emits engine.paused & logs.
	if err := eng.Pause(); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if !eng.IsPaused() {
		t.Fatal("expected IsPaused() == true after Pause()")
	}
	if eng.IsRunning() {
		t.Fatal("expected IsRunning() == false after Pause()")
	}
	if !listener.hasEvent("engine.paused") {
		t.Fatal("expected engine.paused event")
	}
	if listener.logCount() == 0 {
		t.Fatal("expected structured logs forwarded to EventListener.OnLog")
	}
	if resp, err := cli.Get(origURL + "/readyz"); err == nil {
		resp.Body.Close()
		t.Fatal("expected /readyz connection failure while paused")
	}

	// SyncNow & GetUnreadSummaryJSON remain functional while paused.
	if synced, err := eng.SyncNow(); err != nil || synced != 0 {
		t.Fatalf("SyncNow while paused = (%d, %v)", synced, err)
	}
	if unread, err := eng.GetUnreadSummaryJSON(); err != nil || unread == "" {
		t.Fatalf("GetUnreadSummaryJSON while paused = (%q, %v)", unread, err)
	}

	// TrimMemory is safe while paused.
	eng.TrimMemory()

	// Idempotent Pause().
	if err := eng.Pause(); err != nil {
		t.Fatalf("second Pause: %v", err)
	}

	// Resume re-binds loopback listener, restarts IDLE, reconciles scheduled work, emits engine.resumed.
	if err := eng.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if eng.IsPaused() || !eng.IsRunning() {
		t.Fatalf("expected running & unpaused after Resume(): running=%v paused=%v", eng.IsRunning(), eng.IsPaused())
	}
	if !listener.hasEvent("engine.resumed") {
		t.Fatal("expected engine.resumed event")
	}

	// TrimMemory is safe while running.
	eng.TrimMemory()

	resp, err = cli.Get(eng.BaseURL() + "/readyz")
	if err != nil {
		t.Fatalf("GET /readyz after Resume: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /readyz after Resume status = %d, want 200", resp.StatusCode)
	}

	// Pause -> Stop cleanly shuts down even when paused, and Stop is idempotent.
	if err := eng.Pause(); err != nil {
		t.Fatalf("Pause before Stop: %v", err)
	}
	if err := eng.Stop(); err != nil {
		t.Fatalf("Stop while paused: %v", err)
	}
	if err := eng.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	// TrimMemory is a safe no-op after Stop or on nil receiver.
	eng.TrimMemory()
	(*Engine)(nil).TrimMemory()
	if eng.IsRunning() || eng.IsPaused() {
		t.Fatalf("expected stopped state: running=%v paused=%v", eng.IsRunning(), eng.IsPaused())
	}
	if _, err := eng.SyncNow(); err == nil {
		t.Fatal("expected SyncNow error after Stop")
	}
}

func TestMobileCoreEventBridgeAndIngestHook(t *testing.T) {
	eng, err := Start(newTestConfigJSON(t, t.TempDir(), false))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = eng.Stop() }()

	listener := &captureListener{}
	eng.SetEventListener(listener)

	// Verify log level filtering and dynamic attachment.
	eng.logger.Debug("debug-filtered")
	eng.logger.Info("info-visible", "k", "v")
	if got := listener.logCount(); got != 1 {
		t.Fatalf("expected 1 log (info only), got %d", got)
	}

	// Verify ingest hook forwards mail.otp and mail.new to EventListener and skips AI gracefully when SkipAI=true.
	hook := eng.buildIngestHook(nil)
	hook(context.Background(), mail.IngestEvent{
		UserID:     eng.userID,
		AccountID:  uuid.New(),
		ThreadID:   uuid.New(),
		MessageID:  uuid.New(),
		FolderRole: "inbox",
		FromEmail:  "verify@example.com",
		Subject:    "Your verification code",
		Snippet:    "Code is 123456",
		OTPCode:    "123456",
		LiveOTP:    true,
		IsNew:      true,
		IsRead:     false,
		SkipAI:     true,
	})
	if listener.eventCount("mail.otp") != 1 {
		t.Fatalf("expected 1 mail.otp event, got %d", listener.eventCount("mail.otp"))
	}
	if listener.eventCount("mail.new") != 1 {
		t.Fatalf("expected 1 mail.new event, got %d", listener.eventCount("mail.new"))
	}

	// Verify clearing listener suppresses subsequent logs and events cleanly.
	eng.SetEventListener(nil)
	eng.logger.Info("after-detach")
	hook(context.Background(), mail.IngestEvent{
		UserID:     eng.userID,
		AccountID:  uuid.New(),
		ThreadID:   uuid.New(),
		MessageID:  uuid.New(),
		FolderRole: "inbox",
		FromEmail:  "hello@example.com",
		Subject:    "Hello",
		IsNew:      true,
		IsRead:     false,
		SkipAI:     true,
	})
	if got := listener.logCount(); got != 1 {
		t.Fatalf("expected logCount to remain 1 after detach, got %d", got)
	}
	if got := listener.eventCount("mail.new"); got != 1 {
		t.Fatalf("expected mail.new count to remain 1 after detach, got %d", got)
	}

	// Verify ParseLogLevel helper recognizes standard levels.
	if parseLogLevel("error") != slog.LevelError {
		t.Fatalf("parseLogLevel(error) != LevelError")
	}
	if parseLogLevel("debug") != slog.LevelDebug {
		t.Fatalf("parseLogLevel(debug) != LevelDebug")
	}
}
