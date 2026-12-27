package extras

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bryfo/internal/dbx"
	"bryfo/internal/netguard"
	"bryfo/internal/settings"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const defaultPushTimezone = "UTC"

type PushPayload struct {
	Title     string `json:"title"`
	TitleEN   string `json:"title_en,omitempty"`
	Body      string `json:"body"`
	BodyEN    string `json:"body_en,omitempty"`
	URL       string `json:"url,omitempty"`
	Tag       string `json:"tag,omitempty"`
	ThreadID  string `json:"thread_id,omitempty"`
	AccountID string `json:"account_id,omitempty"`
	Category  string `json:"category,omitempty"`
}

// MailPushPreview localizes the prefix while keeping codes out of notification titles.
func MailPushPreview(body, code string) (bodyZH, bodyEN string) {
	if code == "" {
		return body, body
	}
	return strings.TrimSpace("[验证码 " + code + "] " + body), strings.TrimSpace("[Code: " + code + "] " + body)
}

type PushPreferences struct {
	Enabled            bool        `json:"enabled"`
	PrimaryOnly        bool        `json:"primary_only"`
	HidePreview        bool        `json:"hide_preview"`
	QuietHoursStart    string      `json:"quiet_hours_start"`
	QuietHoursEnd      string      `json:"quiet_hours_end"`
	Timezone           string      `json:"timezone"`
	Locale             string      `json:"locale"`
	DisabledAccountIDs []uuid.UUID `json:"disabled_account_ids"`
	UpdatedAt          *time.Time  `json:"updated_at,omitempty"`
}

type PushService struct {
	db         dbx.DB
	settings   *settings.Store
	logger     *slog.Logger
	httpClient *http.Client
}

func NewPushService(db *pgxpool.Pool, settingsStore *settings.Store, logger *slog.Logger) *PushService {
	return NewPushServiceWithDB(dbx.WrapPG(db), settingsStore, logger)
}

func NewPushServiceWithDB(db dbx.DB, settingsStore *settings.Store, logger *slog.Logger) *PushService {
	return &PushService{
		db:         db,
		settings:   settingsStore,
		logger:     logger,
		httpClient: netguard.NewSafeHTTPClient(10*time.Second, false, 3),
	}
}

func (p *PushService) PublicKey(ctx context.Context) (string, error) {
	cfg, err := p.settings.EnsureVAPID(ctx, webpush.GenerateVAPIDKeys)
	if err != nil {
		return "", err
	}
	return cfg.PublicKey, nil
}

func (p *PushService) Subscribe(ctx context.Context, userID uuid.UUID, endpoint, p256dh, authKey, ua string) error {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" || p256dh == "" || authKey == "" {
		return fmt.Errorf("extras.PushSubscribe: endpoint and keys are required")
	}
	if _, err := netguard.ValidateEndpointURL(ctx, endpoint, true, false); err != nil {
		return fmt.Errorf("extras.PushSubscribe: invalid endpoint: %w", err)
	}
	_, err := p.db.Exec(ctx, `
		INSERT INTO push_subscriptions (id, user_id, endpoint, p256dh_key, auth_key, user_agent, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (endpoint) DO UPDATE
			SET user_id = EXCLUDED.user_id,
			    p256dh_key = EXCLUDED.p256dh_key,
			    auth_key = EXCLUDED.auth_key,
			    user_agent = EXCLUDED.user_agent
	`, uuid.New(), userID, endpoint, p256dh, authKey, ua, dbx.NowUTC())
	if err != nil {
		return fmt.Errorf("extras.PushSubscribe: %w", err)
	}
	return nil
}

func (p *PushService) Unsubscribe(ctx context.Context, userID uuid.UUID, endpoint string) error {
	_, err := p.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2`, userID, endpoint)
	return err
}

func resolvePushLocation(rawTZ string) *time.Location {
	tz := strings.TrimSpace(rawTZ)
	if tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil && loc != nil {
			return loc
		}
	}
	return time.UTC
}

func normalizePushTimezone(rawTZ string) string {
	tz := strings.TrimSpace(rawTZ)
	if tz != "" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	return defaultPushTimezone
}

func isChinesePushTimezone(rawTZ string) bool {
	tz := strings.ToLower(strings.TrimSpace(rawTZ))
	if tz == "" {
		return false
	}
	switch tz {
	case "asia/shanghai", "asia/chongqing", "asia/harbin", "asia/urumqi", "asia/kashgar",
		"asia/hong_kong", "asia/macau", "asia/taipei", "prc", "roc", "hongkong":
		return true
	default:
		return false
	}
}

func normalizePushLocale(raw string) string {
	loc := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(loc, "en"):
		return "en"
	case strings.HasPrefix(loc, "zh"):
		return "zh-CN"
	default:
		return ""
	}
}

func shouldUseChinesePushCopy(prefs *PushPreferences) bool {
	if prefs == nil {
		return false
	}
	return normalizePushLocale(prefs.Locale) == "zh-CN"
}

// ShouldDeferInboxPushForPrimaryOnly reports whether incoming inbox mail notifications for userID
// should be deferred until AI classification confirms category == "primary".
func (p *PushService) ShouldDeferInboxPushForPrimaryOnly(ctx context.Context, userID uuid.UUID) bool {
	if p == nil || p.db == nil || userID == uuid.Nil {
		return false
	}
	prefs, err := p.GetPushPreferences(ctx, userID)
	if err != nil || prefs == nil {
		return false
	}
	return prefs.PrimaryOnly
}

func (p *PushService) GetPushPreferences(ctx context.Context, userID uuid.UUID) (*PushPreferences, error) {
	prefs := &PushPreferences{
		Enabled:            true,
		Timezone:           defaultPushTimezone,
		DisabledAccountIDs: []uuid.UUID{},
	}
	if p.db == nil {
		return prefs, nil
	}
	var disabledRaw []byte
	var updatedAt time.Time
	err := p.db.QueryRow(ctx, `
		SELECT enabled, primary_only, hide_preview, COALESCE(quiet_hours_start, ''), COALESCE(quiet_hours_end, ''),
		       COALESCE(NULLIF(timezone, ''), 'UTC'), COALESCE(locale, ''), disabled_account_ids, updated_at
		FROM user_push_preferences
		WHERE user_id = $1
	`, userID).Scan(
		&prefs.Enabled,
		&prefs.PrimaryOnly,
		&prefs.HidePreview,
		&prefs.QuietHoursStart,
		&prefs.QuietHoursEnd,
		&prefs.Timezone,
		&prefs.Locale,
		&disabledRaw,
		&updatedAt,
	)
	if dbx.IsNoRows(err) {
		return prefs, nil
	}
	if err != nil {
		return nil, fmt.Errorf("extras.GetPushPreferences: %w", err)
	}
	prefs.Timezone = normalizePushTimezone(prefs.Timezone)
	prefs.Locale = normalizePushLocale(prefs.Locale)
	if len(disabledRaw) > 0 {
		_ = json.Unmarshal(disabledRaw, &prefs.DisabledAccountIDs)
	}
	if prefs.DisabledAccountIDs == nil {
		prefs.DisabledAccountIDs = []uuid.UUID{}
	}
	prefs.UpdatedAt = &updatedAt
	return prefs, nil
}

func parseHHMMMinutes(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	h, err1 := strconv.Atoi(s[:2])
	m, err2 := strconv.Atoi(s[3:])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func (p *PushService) SavePushPreferences(ctx context.Context, userID uuid.UUID, in PushPreferences) (*PushPreferences, error) {
	start := strings.TrimSpace(in.QuietHoursStart)
	end := strings.TrimSpace(in.QuietHoursEnd)
	if (start != "" && end == "") || (start == "" && end != "") {
		return nil, fmt.Errorf("extras.SavePushPreferences: both quiet_hours_start and quiet_hours_end must be set")
	}
	if start != "" {
		if _, ok := parseHHMMMinutes(start); !ok {
			return nil, fmt.Errorf("extras.SavePushPreferences: invalid quiet_hours_start %q (expected HH:MM)", start)
		}
		if _, ok := parseHHMMMinutes(end); !ok {
			return nil, fmt.Errorf("extras.SavePushPreferences: invalid quiet_hours_end %q (expected HH:MM)", end)
		}
	}

	rawTZ := strings.TrimSpace(in.Timezone)
	if rawTZ != "" {
		if _, err := time.LoadLocation(rawTZ); err != nil {
			return nil, fmt.Errorf("extras.SavePushPreferences: invalid timezone %q", rawTZ)
		}
	}
	insertTZ := rawTZ
	if insertTZ == "" {
		insertTZ = defaultPushTimezone
	}
	normLocale := normalizePushLocale(in.Locale)

	seen := make(map[uuid.UUID]struct{}, len(in.DisabledAccountIDs))
	cleanedIDs := make([]uuid.UUID, 0, len(in.DisabledAccountIDs))
	for _, id := range in.DisabledAccountIDs {
		if id == uuid.Nil {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		cleanedIDs = append(cleanedIDs, id)
	}
	disabledJSON, _ := json.Marshal(cleanedIDs)

	var out PushPreferences
	var disabledRaw []byte
	var updatedAt time.Time
	now := dbx.NowUTC()
	err := p.db.QueryRow(ctx, `
		INSERT INTO user_push_preferences (
			user_id, enabled, primary_only, hide_preview, quiet_hours_start, quiet_hours_end, timezone, locale, disabled_account_ids, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $11)
		ON CONFLICT (user_id) DO UPDATE SET
			enabled = EXCLUDED.enabled,
			primary_only = EXCLUDED.primary_only,
			hide_preview = EXCLUDED.hide_preview,
			quiet_hours_start = EXCLUDED.quiet_hours_start,
			quiet_hours_end = EXCLUDED.quiet_hours_end,
			timezone = CASE WHEN $10 = '' THEN COALESCE(NULLIF(user_push_preferences.timezone, ''), 'UTC') ELSE EXCLUDED.timezone END,
			locale = CASE WHEN $8 = '' THEN COALESCE(user_push_preferences.locale, '') ELSE EXCLUDED.locale END,
			disabled_account_ids = EXCLUDED.disabled_account_ids,
			updated_at = $11
		RETURNING enabled, primary_only, hide_preview, COALESCE(quiet_hours_start, ''), COALESCE(quiet_hours_end, ''), timezone, COALESCE(locale, ''), disabled_account_ids, updated_at
	`, userID, in.Enabled, in.PrimaryOnly, in.HidePreview, start, end, insertTZ, normLocale, string(disabledJSON), rawTZ, now).Scan(
		&out.Enabled,
		&out.PrimaryOnly,
		&out.HidePreview,
		&out.QuietHoursStart,
		&out.QuietHoursEnd,
		&out.Timezone,
		&out.Locale,
		&disabledRaw,
		&updatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("extras.SavePushPreferences: %w", err)
	}
	out.Timezone = normalizePushTimezone(out.Timezone)
	out.Locale = normalizePushLocale(out.Locale)
	if len(disabledRaw) > 0 {
		_ = json.Unmarshal(disabledRaw, &out.DisabledAccountIDs)
	}
	if out.DisabledAccountIDs == nil {
		out.DisabledAccountIDs = []uuid.UUID{}
	}
	out.UpdatedAt = &updatedAt
	return &out, nil
}

func isInQuietHours(now time.Time, startStr, endStr, tzStr string) bool {
	startMin, ok1 := parseHHMMMinutes(startStr)
	endMin, ok2 := parseHHMMMinutes(endStr)
	if !ok1 || !ok2 || startMin == endMin {
		return false
	}
	local := now.In(resolvePushLocation(tzStr))
	cur := local.Hour()*60 + local.Minute()
	if startMin < endMin {
		return cur >= startMin && cur < endMin
	}
	return cur >= startMin || cur < endMin
}

func applyPushPreferencesFilter(prefs *PushPreferences, payload PushPayload, now time.Time) (PushPayload, bool) {
	if prefs == nil {
		title := payload.Title
		if strings.TrimSpace(payload.TitleEN) != "" {
			title = payload.TitleEN
		}
		body := payload.Body
		if strings.TrimSpace(payload.BodyEN) != "" {
			body = payload.BodyEN
		}
		return PushPayload{
			Title:    title,
			Body:     body,
			URL:      payload.URL,
			Tag:      payload.Tag,
			ThreadID: payload.ThreadID,
		}, true
	}
	if !prefs.Enabled {
		return PushPayload{}, false
	}
	if isInQuietHours(now, prefs.QuietHoursStart, prefs.QuietHoursEnd, prefs.Timezone) {
		return PushPayload{}, false
	}
	if prefs.PrimaryOnly && payload.Category != "" && !strings.EqualFold(strings.TrimSpace(payload.Category), "primary") {
		return PushPayload{}, false
	}
	if accID := strings.TrimSpace(payload.AccountID); accID != "" {
		for _, disabled := range prefs.DisabledAccountIDs {
			if strings.EqualFold(disabled.String(), accID) {
				return PushPayload{}, false
			}
		}
	}
	useZH := shouldUseChinesePushCopy(prefs)
	title := payload.Title
	if !useZH && strings.TrimSpace(payload.TitleEN) != "" {
		title = payload.TitleEN
	}
	body := payload.Body
	if !useZH && strings.TrimSpace(payload.BodyEN) != "" {
		body = payload.BodyEN
	}
	out := PushPayload{
		Title:    title,
		Body:     body,
		URL:      payload.URL,
		Tag:      payload.Tag,
		ThreadID: payload.ThreadID,
	}
	if prefs.HidePreview {
		if useZH {
			out.Body = "您有一封新邮件（预览已隐藏）"
		} else {
			out.Body = "You have a new email (preview hidden)"
		}
	}
	return out, true
}

func (p *PushService) SendToUser(ctx context.Context, userID uuid.UUID, payload PushPayload) error {
	if p.db == nil {
		return nil
	}
	var isActive bool
	if err := p.db.QueryRow(ctx, `SELECT is_active FROM users WHERE id = $1`, userID).Scan(&isActive); err != nil {
		if dbx.IsNoRows(err) {
			return nil
		}
		return fmt.Errorf("extras.PushSendToUser: check user active: %w", err)
	}
	if !isActive {
		return nil
	}

	prefs, err := p.GetPushPreferences(ctx, userID)
	if err != nil {
		return err
	}
	filteredPayload, allow := applyPushPreferencesFilter(prefs, payload, time.Now().UTC())
	if !allow {
		return nil
	}

	vapid, err := p.settings.EnsureVAPID(ctx, webpush.GenerateVAPIDKeys)
	if err != nil {
		return err
	}

	rows, err := p.db.Query(ctx, `
		SELECT ps.id, ps.endpoint, ps.p256dh_key, ps.auth_key
		FROM push_subscriptions ps
		JOIN users u ON u.id = ps.user_id
		WHERE ps.user_id = $1 AND u.is_active = TRUE
	`, userID)
	if err != nil {
		return fmt.Errorf("extras.PushSendToUser: query subs: %w", err)
	}
	defer rows.Close()

	client := p.httpClient
	if client == nil {
		client = netguard.NewSafeHTTPClient(10*time.Second, false, 3)
	}

	raw, _ := json.Marshal(filteredPayload)
	for rows.Next() {
		var subID uuid.UUID
		var endpoint, p256dh, authKey string
		if err := rows.Scan(&subID, &endpoint, &p256dh, &authKey); err != nil {
			continue
		}
		if _, err := netguard.ValidateEndpointURL(ctx, endpoint, true, false); err != nil {
			if p.logger != nil {
				p.logger.Warn("webpush blocked unsafe endpoint", "sub_id", subID, "err", err)
			}
			continue
		}
		resp, err := webpush.SendNotificationWithContext(ctx, raw, &webpush.Subscription{
			Endpoint: endpoint,
			Keys: webpush.Keys{
				P256dh: p256dh,
				Auth:   authKey,
			},
		}, &webpush.Options{
			HTTPClient:      client,
			Subscriber:      vapid.Subject,
			VAPIDPublicKey:  vapid.PublicKey,
			VAPIDPrivateKey: vapid.PrivateKey,
			TTL:             60,
		})
		if err != nil {
			if p.logger != nil {
				p.logger.Warn("webpush send failed", "sub_id", subID, "err", err)
			}
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound {
			_, _ = p.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = $1`, subID)
		}
	}
	return nil
}
