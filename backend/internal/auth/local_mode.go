package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"bryfo/internal/config"
	"bryfo/internal/crypto"
	"bryfo/internal/dbx"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const (
	DefaultLocalUserEmail       = "local@bryfo.local"
	DefaultLocalUserDisplayName = "Local Workspace"
	maxLocalSessions            = 256
)

type localSessionEntry struct {
	sess          SessionData
	ip            string
	userAgent     string
	lastActiveAt  time.Time
	idleExpiresAt time.Time
}

// NewServiceWithDB constructs an auth.Service backed by a dual-DB dbx.DB handle
// (PostgreSQL in server modes or SQLite in DEPLOYMENT_MODE=local).
func NewServiceWithDB(database dbx.DB, rdb *redis.Client, keyring *crypto.KeyRing, cfg *config.Config, logger *slog.Logger) *Service {
	var pool *pgxpool.Pool
	if database != nil {
		if p, ok := database.UnderlyingPG().(*pgxpool.Pool); ok {
			pool = p
		}
	}
	svc := NewService(pool, rdb, keyring, cfg, logger)
	svc.dbxDB = database
	return svc
}

func (s *Service) coreDB() dbx.DB {
	if s == nil {
		return nil
	}
	if s.dbxDB != nil {
		return s.dbxDB
	}
	if s.db != nil {
		return dbx.WrapPG(s.db)
	}
	return nil
}

// EnsureLocalUser idempotently ensures the single local workspace user exists in SQLite/PG
// for DEPLOYMENT_MODE=local and returns it.
func (s *Service) EnsureLocalUser(ctx context.Context) (*User, error) {
	cdb := s.coreDB()
	if cdb == nil {
		return nil, fmt.Errorf("auth.EnsureLocalUser: database unavailable")
	}

	var u User
	var passHash *string
	err := cdb.QueryRow(ctx, `
		SELECT id, email, display_name, role, totp_enabled, password_hash, is_active,
		       COALESCE(screener_enabled, FALSE), settings_json, tos_version, tos_accepted_at, created_at
		FROM users
		WHERE is_active = TRUE
		ORDER BY CASE WHEN email = $1 THEN 0 WHEN role = 'admin' THEN 1 ELSE 2 END ASC, created_at ASC
		LIMIT 1
	`, DefaultLocalUserEmail).Scan(
		&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.TOTPEnabled, &passHash, &u.IsActive,
		&u.ScreenerEnabled, &u.Settings, &u.ToSVersion, &u.ToSAcceptedAt, &u.CreatedAt,
	)
	if err == nil {
		u.HasPassword = passHash != nil && strings.TrimSpace(*passHash) != ""
		return &u, nil
	}
	if !dbx.IsNoRows(err) {
		return nil, fmt.Errorf("auth.EnsureLocalUser: query existing: %w", err)
	}

	now := dbx.NowUTC()
	uid := uuid.New()
	_, insErr := cdb.Exec(ctx, `
		INSERT INTO users (id, email, display_name, role, is_active, settings_json, email_verified_at, created_at, updated_at)
		VALUES ($1, $2, $3, 'admin', TRUE, $4, $5, $5, $5)
	`, uid, DefaultLocalUserEmail, DefaultLocalUserDisplayName, json.RawMessage("{}"), now)
	if insErr != nil && !dbx.IsUniqueViolation(insErr) {
		return nil, fmt.Errorf("auth.EnsureLocalUser: insert local user: %w", insErr)
	}
	return s.GetUserByID(ctx, uid)
}

// BootstrapLocalSession ensures the local workspace user exists and issues an authenticated local_boot session.
func (s *Service) BootstrapLocalSession(ctx context.Context, ip, ua string) (*SessionData, *User, error) {
	u, err := s.EnsureLocalUser(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !u.IsActive {
		return nil, nil, ErrUserDisabled
	}
	sess, err := s.createSessionWithMeta(ctx, u, ip, ua, "local_boot")
	if err != nil {
		return nil, nil, err
	}
	return sess, u, nil
}

func (s *Service) storeLocalSession(sess *SessionData, ip, ua string, now, slidingExpires time.Time) {
	if s == nil || sess == nil || sess.SessionID == "" {
		return
	}
	s.localSessMu.Lock()
	defer s.localSessMu.Unlock()
	if s.localSessions == nil {
		s.localSessions = make(map[string]*localSessionEntry)
	}
	if len(s.localSessions) >= maxLocalSessions {
		for k, ent := range s.localSessions {
			if !now.Before(ent.idleExpiresAt) || (!ent.sess.ExpiresAt.IsZero() && !now.Before(ent.sess.ExpiresAt)) {
				delete(s.localSessions, k)
			}
		}
		if len(s.localSessions) >= maxLocalSessions {
			var oldestKey string
			var oldestTime time.Time
			for k, ent := range s.localSessions {
				if oldestKey == "" || ent.lastActiveAt.Before(oldestTime) {
					oldestKey = k
					oldestTime = ent.lastActiveAt
				}
			}
			if oldestKey != "" {
				delete(s.localSessions, oldestKey)
			}
		}
	}
	cp := *sess
	s.localSessions[sess.SessionID] = &localSessionEntry{
		sess:          cp,
		ip:            ip,
		userAgent:     ua,
		lastActiveAt:  now,
		idleExpiresAt: slidingExpires,
	}
}

func (s *Service) loadLocalSession(sid string) *SessionData {
	if s == nil || sid == "" {
		return nil
	}
	now := time.Now().UTC()
	s.localSessMu.Lock()
	defer s.localSessMu.Unlock()
	ent, ok := s.localSessions[sid]
	if !ok || ent == nil {
		return nil
	}
	if !now.Before(ent.idleExpiresAt) || (!ent.sess.ExpiresAt.IsZero() && !now.Before(ent.sess.ExpiresAt)) {
		delete(s.localSessions, sid)
		return nil
	}
	cp := ent.sess
	return &cp
}

func (s *Service) touchLocalSession(sid, ip, ua string, nextTTL time.Duration) {
	if s == nil || sid == "" {
		return
	}
	now := time.Now().UTC()
	s.localSessMu.Lock()
	if ent, ok := s.localSessions[sid]; ok && ent != nil {
		ent.lastActiveAt = now
		if nextTTL > 0 {
			ent.idleExpiresAt = now.Add(nextTTL)
		}
		if ip != "" {
			ent.ip = ip
		}
		if ua != "" {
			ent.userAgent = ua
		}
	}
	s.localSessMu.Unlock()
}

func (s *Service) revokeLocalSession(sid string) (uuid.UUID, bool) {
	if s == nil || sid == "" {
		return uuid.Nil, false
	}
	s.localSessMu.Lock()
	defer s.localSessMu.Unlock()
	ent, ok := s.localSessions[sid]
	if !ok || ent == nil {
		return uuid.Nil, false
	}
	uid := ent.sess.UserID
	delete(s.localSessions, sid)
	return uid, true
}

func (s *Service) revokeLocalSessionByHash(userID uuid.UUID, sessionHash string) bool {
	if s == nil || userID == uuid.Nil || sessionHash == "" {
		return false
	}
	s.localSessMu.Lock()
	defer s.localSessMu.Unlock()
	found := false
	for sid, ent := range s.localSessions {
		if ent == nil || ent.sess.UserID != userID {
			continue
		}
		sh := ent.sess.SessionIDHash
		if sh == "" {
			sh = HashSessionID(sid)
		}
		if strings.EqualFold(sh, sessionHash) {
			delete(s.localSessions, sid)
			found = true
		}
	}
	return found
}

func (s *Service) revokeAllLocalSessions(userID uuid.UUID) int {
	if s == nil || userID == uuid.Nil {
		return 0
	}
	s.localSessMu.Lock()
	defer s.localSessMu.Unlock()
	count := 0
	for sid, ent := range s.localSessions {
		if ent != nil && ent.sess.UserID == userID {
			delete(s.localSessions, sid)
			count++
		}
	}
	return count
}

func (s *Service) revokeOtherLocalSessions(userID uuid.UUID, keepSID string) ([]string, int) {
	if s == nil || userID == uuid.Nil {
		return nil, 0
	}
	s.localSessMu.Lock()
	defer s.localSessMu.Unlock()
	var hashes []string
	count := 0
	for sid, ent := range s.localSessions {
		if ent != nil && ent.sess.UserID == userID && sid != keepSID {
			hashes = append(hashes, HashSessionID(sid))
			delete(s.localSessions, sid)
			count++
		}
	}
	return hashes, count
}

func (s *Service) listLocalSessions(userID uuid.UUID, currentHash string) []UserSession {
	now := time.Now().UTC()
	s.localSessMu.Lock()
	defer s.localSessMu.Unlock()
	out := make([]UserSession, 0)
	for sid, ent := range s.localSessions {
		if ent == nil {
			continue
		}
		if !now.Before(ent.idleExpiresAt) || (!ent.sess.ExpiresAt.IsZero() && !now.Before(ent.sess.ExpiresAt)) {
			delete(s.localSessions, sid)
			continue
		}
		if ent.sess.UserID != userID {
			continue
		}
		sh := ent.sess.SessionIDHash
		if sh == "" {
			sh = HashSessionID(sid)
		}
		out = append(out, UserSession{
			SessionIDHash: sh,
			UserID:        userID,
			IPAddress:     ent.ip,
			LastUsedIP:    ent.ip,
			UserAgent:     ent.userAgent,
			LoginMethod:   ent.sess.LoginMethod,
			CreatedAt:     ent.sess.CreatedAt,
			LastActiveAt:  ent.lastActiveAt,
			ExpiresAt:     ent.idleExpiresAt,
			IsCurrent:     currentHash != "" && sh == currentHash,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].LastActiveAt.After(out[j].LastActiveAt)
	})
	return out
}
