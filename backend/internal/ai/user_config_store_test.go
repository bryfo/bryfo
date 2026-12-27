package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"bryfo/internal/billing"
	"bryfo/internal/crypto"
	"bryfo/internal/db"
	"bryfo/internal/dbx"
	"bryfo/internal/settings"

	"github.com/google/uuid"
)

func TestPersonalAIConfigStoreOnSQLite(t *testing.T) {
	ctx := context.Background()
	database := dbx.OpenTestSQLite(t)
	if err := db.MigrateDB(ctx, database, nil); err != nil {
		t.Fatalf("MigrateDB(sqlite): %v", err)
	}

	uid := uuid.New()
	if _, err := database.Exec(ctx, `INSERT INTO users (id, email, display_name) VALUES ($1, $2, $3)`, uid, "local@example.com", "Local"); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	keyB64 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, 32))
	kr, err := crypto.NewKeyRing("1:" + keyB64)
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}

	svc := NewServiceWithDB(database, nil, nil, nil)
	svc.SetKeyRing(kr)
	svc.SetLocalMode(false)
	svc.SetAllowPrivateEndpoints(true)
	t.Cleanup(func() { svc.SetLocalMode(false) })

	// 1. Default empty config.
	def, err := svc.GetPersonalAIConfig(ctx, uid, true)
	if err != nil {
		t.Fatalf("GetPersonalAIConfig default: %v", err)
	}
	if def.Mode != "site" || !def.AllowBYOK || def.BYOKHasAPIKey {
		t.Fatalf("unexpected default personal config: %+v", def)
	}

	// 2. Non-local mode MUST unconditionally block private BYOK endpoints even when allowPrivateEndpoints=true.
	if _, err := svc.SavePersonalAIConfig(ctx, uid, billing.UserAIConfigUpdate{
		Mode:          "byok",
		BYOKBaseURL:   "http://127.0.0.1:11434/v1",
		BYOKAPIKey:    "ollama",
		BYOKChatModel: "qwen2.5:7b",
	}); !errors.Is(err, billing.ErrBYOKSSRFBlocked) {
		t.Fatalf("expected ErrBYOKSSRFBlocked in non-local mode, got %v", err)
	}

	// 3. Save public BYOK config (using public RFC IP literal so offline DNS never flakes).
	saved, err := svc.SavePersonalAIConfig(ctx, uid, billing.UserAIConfigUpdate{
		Mode:              "byok",
		BYOKBaseURL:       "https://1.1.1.1/v1",
		BYOKAPIKey:        "sk-public-1",
		BYOKChatModel:     "gpt-4o-mini",
		BYOKClassifyModel: "gpt-4o-mini",
		BYOKUserAgent:     "BryfoLocal/1.0",
	})
	if err != nil {
		t.Fatalf("SavePersonalAIConfig public: %v", err)
	}
	if saved.Mode != "byok" || !saved.BYOKHasAPIKey || saved.BYOKAPIKeyPlain != "" {
		t.Fatalf("expected masked saved config, got %+v", saved)
	}

	// 4. Changing origin without supplying a new key MUST fail with ErrAPIKeyRequiredOnOriginChange.
	if _, err := svc.SavePersonalAIConfig(ctx, uid, billing.UserAIConfigUpdate{
		Mode:          "byok",
		BYOKBaseURL:   "https://8.8.8.8/v1",
		BYOKChatModel: "gpt-4o-mini",
	}); !errors.Is(err, settings.ErrAPIKeyRequiredOnOriginChange) {
		t.Fatalf("expected ErrAPIKeyRequiredOnOriginChange on origin change, got %v", err)
	}

	// 5. Probe credentials helper MUST block cross-origin reuse of stored API key.
	if _, _, _, err := svc.ResolvePersonalBYOKProbeCredentials(ctx, uid, "https://8.8.8.8/v1", ""); !errors.Is(err, settings.ErrAPIKeyRequiredOnOriginChange) {
		t.Fatalf("expected ErrAPIKeyRequiredOnOriginChange on probe origin change, got %v", err)
	}
	base, key, ua, err := svc.ResolvePersonalBYOKProbeCredentials(ctx, uid, "https://1.1.1.1/v1", "")
	if err != nil || base != "https://1.1.1.1/v1" || key != "sk-public-1" || ua != "BryfoLocal/1.0" {
		t.Fatalf("unexpected same-origin probe creds: base=%q key=%q ua=%q err=%v", base, key, ua, err)
	}

	// 6. Prefs-only update preserves existing BYOK fields and encrypted key.
	enabled := true
	profile := "Concise and friendly.\x00"
	afterPrefs, err := svc.SavePersonalAIConfig(ctx, uid, billing.UserAIConfigUpdate{
		WritingStyleEnabled: &enabled,
		WritingStyleProfile: &profile,
	})
	if err != nil {
		t.Fatalf("SavePersonalAIConfig prefs-only: %v", err)
	}
	if afterPrefs.Mode != "byok" || !afterPrefs.BYOKHasAPIKey || !afterPrefs.WritingStyleEnabled || afterPrefs.WritingStyleProfile != "Concise and friendly." {
		t.Fatalf("prefs-only update did not preserve BYOK fields: %+v", afterPrefs)
	}

	// 7. GetEffectiveUserStatus & resolveAIRoute work when s.billing == nil.
	st, err := svc.GetEffectiveUserStatus(ctx, uid)
	if err != nil {
		t.Fatalf("GetEffectiveUserStatus: %v", err)
	}
	if !st.Configured || st.Mode != "byok" || st.ChatModel != "gpt-4o-mini" {
		t.Fatalf("unexpected EffectiveUserStatus: %+v", st)
	}
	route, err := svc.resolveAIRoute(ctx, uid, "chat")
	if err != nil {
		t.Fatalf("resolveAIRoute(public non-local): %v", err)
	}
	if route.Mode != "byok" || !route.ForcePublicOnly || route.APIKey != "sk-public-1" {
		t.Fatalf("unexpected public route: %+v", route)
	}

	// 8. Local mode WITH allowPrivateEndpoints=true allows local Ollama BYOK endpoint.
	svc.SetLocalMode(true)
	localSaved, err := svc.SavePersonalAIConfig(ctx, uid, billing.UserAIConfigUpdate{
		Mode:          "byok",
		BYOKBaseURL:   "http://127.0.0.1:11434/v1",
		BYOKAPIKey:    "ollama",
		BYOKChatModel: "qwen2.5:7b",
	})
	if err != nil {
		t.Fatalf("SavePersonalAIConfig local ollama: %v", err)
	}
	if localSaved.BYOKBaseURL != "http://127.0.0.1:11434/v1" || !localSaved.BYOKHasAPIKey {
		t.Fatalf("unexpected local saved config: %+v", localSaved)
	}
	localRoute, err := svc.resolveAIRoute(ctx, uid, "chat")
	if err != nil {
		t.Fatalf("resolveAIRoute(local ollama): %v", err)
	}
	if localRoute.Mode != "byok" || localRoute.ForcePublicOnly || localRoute.BaseURL != "http://127.0.0.1:11434/v1" {
		t.Fatalf("unexpected local ollama route: %+v", localRoute)
	}

	// 9. Local mode with allowPrivateEndpoints=false MUST still block private BYOK endpoints.
	svc.SetAllowPrivateEndpoints(false)
	if _, err := svc.resolveAIRoute(ctx, uid, "chat"); !errors.Is(err, billing.ErrBYOKSSRFBlocked) {
		t.Fatalf("expected ErrBYOKSSRFBlocked when allowPrivateEndpoints=false, got %v", err)
	}
}
