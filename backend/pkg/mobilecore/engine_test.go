package mobilecore

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func isGomobileAllowedType(t reflect.Type) bool {
	if t == reflect.TypeOf((*error)(nil)).Elem() {
		return true
	}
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
		return t.Elem().PkgPath() == reflect.TypeOf(Engine{}).PkgPath()
	default:
		return false
	}
}

// TestGomobileExportedSignatureCompliance ensures every exported field on Config
// and every exported method on *Engine strictly obeys gomobile bind type constraints.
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
	rawKey := make([]byte, 32)
	if _, err := rand.Read(rawKey); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	encKey := "v1:" + base64.StdEncoding.EncodeToString(rawKey)

	cfgBytes, _ := json.Marshal(Config{
		DataDir:           dataDir,
		EncryptionKey:     encKey,
		PreferredPort:     0,
		WorkerConcurrency: 2,
		EnableIDLE:        false,
	})

	eng, err := Start(string(cfgBytes))
	if err != nil {
		t.Fatalf("mobilecore.Start: %v", err)
	}
	if !eng.IsRunning() || eng.Port() <= 0 || eng.BaseURL() == "" || eng.BootToken() == "" {
		t.Fatalf("unexpected engine metadata: running=%v port=%d url=%q", eng.IsRunning(), eng.Port(), eng.BaseURL())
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
	eng2, err := Start(string(cfgBytes))
	if err != nil {
		t.Fatalf("mobilecore.Start #2: %v", err)
	}
	defer func() { _ = eng2.Stop() }()
	if !eng2.IsRunning() {
		t.Fatal("expected restarted engine to be running")
	}
}
