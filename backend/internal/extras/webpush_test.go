package extras

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMailPushOTPPreview(t *testing.T) {
	zh, en := MailPushPreview("Sign in", "482910")
	payload := PushPayload{Title: "Alice", TitleEN: "Alice", Body: zh, BodyEN: en}
	for locale, want := range map[string]string{"en": "[Code: 482910] Sign in", "zh-CN": "[验证码 482910] Sign in"} {
		prefs := &PushPreferences{Enabled: true, Locale: locale}
		out, ok := applyPushPreferencesFilter(prefs, payload, time.Now())
		if !ok || out.Body != want || out.Title != "Alice" {
			t.Fatalf("%s preview: %+v", locale, out)
		}
		prefs.HidePreview = true
		out, ok = applyPushPreferencesFilter(prefs, payload, time.Now())
		if !ok || strings.Contains(out.Body+out.BodyEN+out.Title+out.TitleEN, "482910") {
			t.Fatalf("%s hidden preview leaked a code: %+v", locale, out)
		}
	}
}

func TestWebPushSubscribeRejectsUnsafeEndpoints(t *testing.T) {
	svc := NewPushService(nil, nil, nil)
	ctx := context.Background()
	uid := uuid.New()

	unsafeEndpoints := []string{
		"http://push.example.com/sub",
		"https://127.0.0.1/push",
		"https://169.254.169.254/latest/meta-data",
		"https://localhost/push",
		"ftp://push.example.com/sub",
	}
	for _, ep := range unsafeEndpoints {
		if err := svc.Subscribe(ctx, uid, ep, "p256dh", "auth", "ua"); err == nil {
			t.Errorf("expected unsafe endpoint %q to be rejected", ep)
		}
	}
}

func TestWebPushPreferencesFilteringAndQuietHours(t *testing.T) {
	disabledAcc := uuid.New()
	otherAcc := uuid.New()
	basePayload := PushPayload{
		Title:     "Alice",
		Body:      "Secret preview body",
		Tag:       "t1",
		AccountID: otherAcc.String(),
		Category:  "primary",
	}

	// Disabled globally
	if _, ok := applyPushPreferencesFilter(&PushPreferences{Enabled: false}, basePayload, time.Now().UTC()); ok {
		t.Fatal("expected disabled push preferences to suppress notification")
	}

	// Disabled account
	prefs := &PushPreferences{
		Enabled:            true,
		DisabledAccountIDs: []uuid.UUID{disabledAcc},
	}
	if _, ok := applyPushPreferencesFilter(prefs, PushPayload{
		Title:     "Alert",
		Body:      "Body",
		AccountID: disabledAcc.String(),
	}, time.Now().UTC()); ok {
		t.Fatal("expected disabled account to suppress notification")
	}

	// Primary only skips non-primary categories
	prefs = &PushPreferences{Enabled: true, PrimaryOnly: true}
	if _, ok := applyPushPreferencesFilter(prefs, PushPayload{
		Title:    "Promo",
		Body:     "50% off",
		Category: "promotions",
	}, time.Now().UTC()); ok {
		t.Fatal("expected primary_only to skip promotions category")
	}
	if _, ok := applyPushPreferencesFilter(prefs, basePayload, time.Now().UTC()); !ok {
		t.Fatal("expected primary_only to allow primary category")
	}

	// Quiet hours overnight wrap in explicit UTC (22:00 - 07:00)
	prefs = &PushPreferences{Enabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "07:00", Timezone: "UTC"}
	if _, ok := applyPushPreferencesFilter(prefs, basePayload, time.Date(2026, 1, 1, 23, 30, 0, 0, time.UTC)); ok {
		t.Fatal("expected 23:30 UTC to fall inside 22:00-07:00 quiet hours")
	}
	if _, ok := applyPushPreferencesFilter(prefs, basePayload, time.Date(2026, 1, 1, 06, 59, 0, 0, time.UTC)); ok {
		t.Fatal("expected 06:59 UTC to fall inside 22:00-07:00 quiet hours")
	}
	if _, ok := applyPushPreferencesFilter(prefs, basePayload, time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)); !ok {
		t.Fatal("expected 12:00 UTC to be outside 22:00-07:00 quiet hours")
	}

	// Empty timezone falls back to UTC: 23:00 UTC is quiet, 15:00 UTC is active; explicit Asia/Shanghai maps 15:00 UTC -> 23:00 CST (quiet)
	prefsDefaultTZ := &PushPreferences{Enabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "07:00"}
	if _, ok := applyPushPreferencesFilter(prefsDefaultTZ, basePayload, time.Date(2026, 1, 1, 23, 0, 0, 0, time.UTC)); ok {
		t.Fatal("expected 23:00 UTC to fall inside quiet hours when timezone is empty (UTC default)")
	}
	if _, ok := applyPushPreferencesFilter(prefsDefaultTZ, basePayload, time.Date(2026, 1, 1, 15, 0, 0, 0, time.UTC)); !ok {
		t.Fatal("expected 15:00 UTC to be outside quiet hours when timezone defaults to UTC")
	}
	prefsShanghaiTZ := &PushPreferences{Enabled: true, QuietHoursStart: "22:00", QuietHoursEnd: "07:00", Timezone: "Asia/Shanghai"}
	if _, ok := applyPushPreferencesFilter(prefsShanghaiTZ, basePayload, time.Date(2026, 1, 1, 15, 0, 0, 0, time.UTC)); ok {
		t.Fatal("expected 15:00 UTC (23:00 Asia/Shanghai) to fall inside quiet hours when Asia/Shanghai is configured")
	}

	// Hide preview masks body and strips internal filter fields
	prefs = &PushPreferences{Enabled: true, HidePreview: true}
	out, ok := applyPushPreferencesFilter(prefs, basePayload, time.Now().UTC())
	if !ok {
		t.Fatal("expected hide_preview notification to be allowed")
	}
	if out.Body == basePayload.Body || out.AccountID != "" || out.Category != "" {
		t.Fatalf("expected preview masked and metadata stripped, got %+v", out)
	}

	// Locale overrides timezone for notification language & ThreadID is preserved
	threadID := uuid.NewString()
	bilingual := PushPayload{
		Title:    "新邮件提醒",
		TitleEN:  "New Email Alert",
		Body:     "中文摘要",
		BodyEN:   "English snippet",
		URL:      "/mail?thread=" + threadID,
		ThreadID: threadID,
		Category: "primary",
	}
	enInShanghai := &PushPreferences{Enabled: true, Timezone: "Asia/Shanghai", Locale: "en"}
	outEN, ok := applyPushPreferencesFilter(enInShanghai, bilingual, time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC))
	if !ok || outEN.Title != "New Email Alert" || outEN.Body != "English snippet" || outEN.ThreadID != threadID {
		t.Fatalf("expected Locale=en to override Asia/Shanghai timezone and preserve ThreadID, got %+v", outEN)
	}

	unsetLocalePrefs := &PushPreferences{Enabled: true, Timezone: "Asia/Shanghai", HidePreview: true}
	outDefaultEN, ok := applyPushPreferencesFilter(unsetLocalePrefs, bilingual, time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC))
	if !ok || outDefaultEN.Title != "New Email Alert" || outDefaultEN.Body != "You have a new email (preview hidden)" {
		t.Fatalf("expected unset locale to default to English copy, got %+v", outDefaultEN)
	}

	zhInUTC := &PushPreferences{Enabled: true, Timezone: "UTC", Locale: "zh-CN", HidePreview: true}
	outZH, ok := applyPushPreferencesFilter(zhInUTC, bilingual, time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	if !ok || outZH.Title != "新邮件提醒" || outZH.Body != "您有一封新邮件（预览已隐藏）" {
		t.Fatalf("expected Locale=zh-CN to override UTC timezone, got %+v", outZH)
	}

	svc := NewPushService(nil, nil, nil)
	if svc.ShouldDeferInboxPushForPrimaryOnly(context.Background(), uuid.New()) {
		t.Fatal("expected ShouldDeferInboxPushForPrimaryOnly with nil db to return false")
	}
}
