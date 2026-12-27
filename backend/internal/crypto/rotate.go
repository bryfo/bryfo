package crypto

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"time"

	"bryfo/internal/dbx"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// TableRotationStats 记录单张表的密钥轮换统计。
type TableRotationStats struct {
	Scanned int `json:"scanned"`
	Rotated int `json:"rotated"`
	Skipped int `json:"skipped"`
}

// RotationReport 汇总全库密文重加密到最新密钥版本的结果。
type RotationReport struct {
	TargetVersion       int                `json:"target_version"`
	DryRun              bool               `json:"dry_run"`
	MailAccounts        TableRotationStats `json:"mail_accounts"`
	SystemSettings      TableRotationStats `json:"system_settings"`
	UserTOTPSecrets     TableRotationStats `json:"user_totp_secrets"`
	PrivacyAliasConfigs TableRotationStats `json:"privacy_alias_configs"`
	UserAIConfigs       TableRotationStats `json:"user_ai_configs"`
}

func (r *RotationReport) TotalScanned() int {
	return r.MailAccounts.Scanned + r.SystemSettings.Scanned + r.UserTOTPSecrets.Scanned + r.PrivacyAliasConfigs.Scanned + r.UserAIConfigs.Scanned
}

func (r *RotationReport) TotalRotated() int {
	return r.MailAccounts.Rotated + r.SystemSettings.Rotated + r.UserTOTPSecrets.Rotated + r.PrivacyAliasConfigs.Rotated + r.UserAIConfigs.Rotated
}

func (r *RotationReport) TotalSkipped() int {
	return r.MailAccounts.Skipped + r.SystemSettings.Skipped + r.UserTOTPSecrets.Skipped + r.PrivacyAliasConfigs.Skipped + r.UserAIConfigs.Skipped
}

// Reencrypt 若密文版本不是当前最新密钥版本，则解密并用最新版本重加密。
func (kr *KeyRing) Reencrypt(version int, ciphertext []byte) (int, []byte, bool, error) {
	if kr == nil {
		return 0, nil, false, fmt.Errorf("crypto.Reencrypt: nil keyring")
	}
	if version == kr.currentVersion {
		return version, ciphertext, false, nil
	}
	plain, err := kr.Decrypt(version, ciphertext)
	if err != nil {
		return 0, nil, false, fmt.Errorf("crypto.Reencrypt: %w", err)
	}
	newVer, newCT, err := kr.Encrypt(plain)
	if err != nil {
		return 0, nil, false, fmt.Errorf("crypto.Reencrypt: %w", err)
	}
	return newVer, newCT, true, nil
}

// ReencryptVersionPrefixed 重加密带 4 字节大端版本号前缀的密文（用于 users.totp_secret_enc）。
func (kr *KeyRing) ReencryptVersionPrefixed(blob []byte) ([]byte, bool, error) {
	if kr == nil {
		return nil, false, fmt.Errorf("crypto.ReencryptVersionPrefixed: nil keyring")
	}
	if len(blob) <= 4 {
		return nil, false, fmt.Errorf("crypto.ReencryptVersionPrefixed: ciphertext too short (%d bytes)", len(blob))
	}
	ver := int(binary.BigEndian.Uint32(blob[:4]))
	newVer, newCT, changed, err := kr.Reencrypt(ver, blob[4:])
	if err != nil {
		return nil, false, err
	}
	if !changed {
		return blob, false, nil
	}
	out := make([]byte, 4+len(newCT))
	binary.BigEndian.PutUint32(out[:4], uint32(newVer))
	copy(out[4:], newCT)
	return out, true, nil
}

func tableExistsInTx(ctx context.Context, tx dbx.Tx, tableName string) bool {
	var exists int
	var query string
	if tx.Dialect().IsSQLite() {
		query = `SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = $1 LIMIT 1`
	} else {
		query = `SELECT 1 FROM information_schema.tables WHERE table_schema = 'public' AND table_name = $1 LIMIT 1`
	}
	err := tx.QueryRow(ctx, query, tableName).Scan(&exists)
	return err == nil && exists == 1
}

// RotateDatabaseKeys 在单个事务中将 mail_accounts.secret_enc（含密码与 XOAUTH2 凭据）、
// system_settings.secret_enc 及 users.totp_secret_enc 重加密至 KeyRing 最新密钥版本（PostgreSQL 兼容入口）。
func RotateDatabaseKeys(ctx context.Context, pool *pgxpool.Pool, kr *KeyRing, dryRun bool) (*RotationReport, error) {
	if pool == nil {
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: nil database pool")
	}
	return RotateDatabaseKeysDB(ctx, dbx.WrapPG(pool), kr, dryRun)
}

// RotateDatabaseKeysDB 在单个事务中将全部加密表重加密至 KeyRing 最新密钥版本，同时支持 PostgreSQL 与 SQLite。
func RotateDatabaseKeysDB(ctx context.Context, database dbx.DB, kr *KeyRing, dryRun bool) (*RotationReport, error) {
	if database == nil {
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: nil database handle")
	}
	if kr == nil {
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: nil keyring")
	}

	report := &RotationReport{
		TargetVersion: kr.CurrentVersion(),
		DryRun:        dryRun,
	}

	tx, err := database.BeginWrite(ctx)
	if err != nil {
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := dbx.NowUTC()

	// 1. mail_accounts (secret_key_version, secret_enc — 涵盖密码与 OAuth2 令牌密文)
	type mailAccountRow struct {
		id  uuid.UUID
		ver int
		enc []byte
	}
	var accRows []mailAccountRow
	rows, err := tx.Query(ctx, `
		SELECT id, secret_key_version, secret_enc
		FROM mail_accounts
		WHERE secret_enc IS NOT NULL AND length(secret_enc) > 0
	`)
	if err != nil {
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: query mail_accounts: %w", err)
	}
	for rows.Next() {
		var r mailAccountRow
		if err := rows.Scan(&r.id, &r.ver, &r.enc); err != nil {
			rows.Close()
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: scan mail_accounts: %w", err)
		}
		accRows = append(accRows, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: iterate mail_accounts: %w", err)
	}
	rows.Close()

	for _, r := range accRows {
		report.MailAccounts.Scanned++
		newVer, newCT, changed, err := kr.Reencrypt(r.ver, r.enc)
		if err != nil {
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: mail_accounts(%s): %w", r.id, err)
		}
		if !changed {
			report.MailAccounts.Skipped++
			continue
		}
		if !dryRun {
			tag, err := tx.Exec(ctx, `
				UPDATE mail_accounts
				SET secret_key_version = $1, secret_enc = $2, updated_at = $6
				WHERE id = $3 AND secret_key_version = $4 AND secret_enc = $5
			`, newVer, newCT, r.id, r.ver, r.enc, now)
			if err != nil {
				return nil, fmt.Errorf("crypto.RotateDatabaseKeys: update mail_accounts(%s): %w", r.id, err)
			}
			if tag.RowsAffected() == 0 {
				report.MailAccounts.Skipped++
				continue
			}
		}
		report.MailAccounts.Rotated++
	}

	// 2. system_settings (is_secret = TRUE, secret_ver, secret_enc)
	type settingRow struct {
		key string
		ver int
		enc []byte
	}
	var setRows []settingRow
	rows, err = tx.Query(ctx, `
		SELECT key, secret_ver, secret_enc
		FROM system_settings
		WHERE is_secret = TRUE AND secret_enc IS NOT NULL AND length(secret_enc) > 0
	`)
	if err != nil {
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: query system_settings: %w", err)
	}
	for rows.Next() {
		var r settingRow
		if err := rows.Scan(&r.key, &r.ver, &r.enc); err != nil {
			rows.Close()
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: scan system_settings: %w", err)
		}
		setRows = append(setRows, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: iterate system_settings: %w", err)
	}
	rows.Close()

	for _, r := range setRows {
		report.SystemSettings.Scanned++
		newVer, newCT, changed, err := kr.Reencrypt(r.ver, r.enc)
		if err != nil {
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: system_settings(%s): %w", r.key, err)
		}
		if !changed {
			report.SystemSettings.Skipped++
			continue
		}
		if !dryRun {
			tag, err := tx.Exec(ctx, `
				UPDATE system_settings
				SET secret_ver = $1, secret_enc = $2, updated_at = $6
				WHERE key = $3 AND secret_ver = $4 AND secret_enc = $5
			`, newVer, newCT, r.key, r.ver, r.enc, now)
			if err != nil {
				return nil, fmt.Errorf("crypto.RotateDatabaseKeys: update system_settings(%s): %w", r.key, err)
			}
			if tag.RowsAffected() == 0 {
				report.SystemSettings.Skipped++
				continue
			}
		}
		report.SystemSettings.Rotated++
	}

	// 3. users (totp_secret_enc — 4 字节大端版本号前缀 + GCM 密文)
	type totpRow struct {
		id  uuid.UUID
		enc []byte
	}
	var totpRows []totpRow
	rows, err = tx.Query(ctx, `
		SELECT id, totp_secret_enc
		FROM users
		WHERE totp_secret_enc IS NOT NULL AND length(totp_secret_enc) > 4
	`)
	if err != nil {
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: query users: %w", err)
	}
	for rows.Next() {
		var r totpRow
		if err := rows.Scan(&r.id, &r.enc); err != nil {
			rows.Close()
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: scan users: %w", err)
		}
		totpRows = append(totpRows, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("crypto.RotateDatabaseKeys: iterate users: %w", err)
	}
	rows.Close()

	for _, r := range totpRows {
		report.UserTOTPSecrets.Scanned++
		newBlob, changed, err := kr.ReencryptVersionPrefixed(r.enc)
		if err != nil {
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: users(%s): %w", r.id, err)
		}
		if !changed {
			report.UserTOTPSecrets.Skipped++
			continue
		}
		if !dryRun {
			if _, err := tx.Exec(ctx, `
				UPDATE users
				SET totp_secret_enc = $1, updated_at = $3
				WHERE id = $2
			`, newBlob, r.id, now); err != nil {
				return nil, fmt.Errorf("crypto.RotateDatabaseKeys: update users(%s): %w", r.id, err)
			}
		}
		report.UserTOTPSecrets.Rotated++
	}

	// 4. privacy_alias_configs (api_key_version, api_key_enc)
	type aliasRow struct {
		userID uuid.UUID
		ver    int
		enc    []byte
	}
	if tableExistsInTx(ctx, tx, "privacy_alias_configs") {
		var aliasRows []aliasRow
		rows, err = tx.Query(ctx, `
			SELECT user_id, api_key_version, api_key_enc
			FROM privacy_alias_configs
			WHERE api_key_enc IS NOT NULL AND length(api_key_enc) > 0
		`)
		if err != nil {
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: query privacy_alias_configs: %w", err)
		}
		for rows.Next() {
			var r aliasRow
			if err := rows.Scan(&r.userID, &r.ver, &r.enc); err != nil {
				rows.Close()
				return nil, fmt.Errorf("crypto.RotateDatabaseKeys: scan privacy_alias_configs: %w", err)
			}
			aliasRows = append(aliasRows, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: iterate privacy_alias_configs: %w", err)
		}
		rows.Close()

		for _, r := range aliasRows {
			report.PrivacyAliasConfigs.Scanned++
			newVer, newCT, changed, err := kr.Reencrypt(r.ver, r.enc)
			if err != nil {
				return nil, fmt.Errorf("crypto.RotateDatabaseKeys: privacy_alias_configs(%s): %w", r.userID, err)
			}
			if !changed {
				report.PrivacyAliasConfigs.Skipped++
				continue
			}
			if !dryRun {
				if _, err := tx.Exec(ctx, `
					UPDATE privacy_alias_configs
					SET api_key_version = $1, api_key_enc = $2, updated_at = $4
					WHERE user_id = $3
				`, newVer, newCT, r.userID, now); err != nil {
					return nil, fmt.Errorf("crypto.RotateDatabaseKeys: update privacy_alias_configs(%s): %w", r.userID, err)
				}
			}
			report.PrivacyAliasConfigs.Rotated++
		}
	}

	// 5. user_ai_configs (byok_api_key_version, byok_api_key_enc — 用户个人 BYOK 密钥)
	type userAIRow struct {
		userID uuid.UUID
		ver    int
		enc    []byte
	}
	if tableExistsInTx(ctx, tx, "user_ai_configs") {
		var aiRows []userAIRow
		rows, err = tx.Query(ctx, `
			SELECT user_id, byok_api_key_version, byok_api_key_enc
			FROM user_ai_configs
			WHERE byok_api_key_enc IS NOT NULL AND length(byok_api_key_enc) > 0
		`)
		if err != nil {
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: query user_ai_configs: %w", err)
		}
		for rows.Next() {
			var r userAIRow
			if err := rows.Scan(&r.userID, &r.ver, &r.enc); err != nil {
				rows.Close()
				return nil, fmt.Errorf("crypto.RotateDatabaseKeys: scan user_ai_configs: %w", err)
			}
			aiRows = append(aiRows, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: iterate user_ai_configs: %w", err)
		}
		rows.Close()

		for _, r := range aiRows {
			report.UserAIConfigs.Scanned++
			newVer, newCT, changed, err := kr.Reencrypt(r.ver, r.enc)
			if err != nil {
				return nil, fmt.Errorf("crypto.RotateDatabaseKeys: user_ai_configs(%s): %w", r.userID, err)
			}
			if !changed {
				report.UserAIConfigs.Skipped++
				continue
			}
			if !dryRun {
				if _, err := tx.Exec(ctx, `
					UPDATE user_ai_configs
					SET byok_api_key_version = $1, byok_api_key_enc = $2, updated_at = $4
					WHERE user_id = $3
				`, newVer, newCT, r.userID, now); err != nil {
					return nil, fmt.Errorf("crypto.RotateDatabaseKeys: update user_ai_configs(%s): %w", r.userID, err)
				}
			}
			report.UserAIConfigs.Rotated++
		}
	}

	if !dryRun {
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("crypto.RotateDatabaseKeys: commit: %w", err)
		}
	}
	return report, nil
}

type redisEncryptedEnvelope struct {
	V int    `json:"v"`
	D string `json:"d"`
}

func reencryptJSONEnvelope(kr *KeyRing, raw string) (string, bool, error) {
	var env redisEncryptedEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return "", false, fmt.Errorf("decode envelope: %w", err)
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(env.D)
	if err != nil {
		return "", false, fmt.Errorf("decode base64 ciphertext: %w", err)
	}
	newVer, newCT, changed, err := kr.Reencrypt(env.V, cipherBytes)
	if err != nil {
		return "", false, err
	}
	if !changed {
		return raw, false, nil
	}
	outBytes, err := json.Marshal(redisEncryptedEnvelope{
		V: newVer,
		D: base64.StdEncoding.EncodeToString(newCT),
	})
	if err != nil {
		return "", false, err
	}
	return string(outBytes), true, nil
}

// RotateRedisPrivacySessions 扫描并重加密 Redis 中所有 privacy:sess:* 短期会话密文（Hash 条目与旧版 String 快照）至最新密钥版本。
func RotateRedisPrivacySessions(ctx context.Context, rdb *redis.Client, keyring *KeyRing) (*TableRotationStats, error) {
	return RotateRedisPrivacySessionsWithOptions(ctx, rdb, keyring, false)
}

// RotateRedisPrivacySessionsWithOptions 支持 dryRun 模式的 Redis privacy:sess:* 密文轮换辅助方法。
func RotateRedisPrivacySessionsWithOptions(ctx context.Context, rdb *redis.Client, keyring *KeyRing, dryRun bool) (*TableRotationStats, error) {
	if keyring == nil {
		return nil, fmt.Errorf("crypto.RotateRedisPrivacySessions: nil keyring")
	}
	stats := &TableRotationStats{}
	if rdb == nil {
		return stats, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var cursor uint64
	for {
		keys, nextCursor, err := rdb.Scan(ctx, cursor, "privacy:sess:*", 100).Result()
		if err != nil {
			return stats, fmt.Errorf("crypto.RotateRedisPrivacySessions: scan: %w", err)
		}
		for _, key := range keys {
			keyType, err := rdb.Type(ctx, key).Result()
			if err != nil {
				continue
			}
			switch keyType {
			case "hash":
				fields, err := rdb.HGetAll(ctx, key).Result()
				if err != nil || len(fields) == 0 {
					continue
				}
				updates := make(map[string]any)
				for field, val := range fields {
					stats.Scanned++
					newVal, changed, rErr := reencryptJSONEnvelope(keyring, val)
					if rErr != nil {
						return stats, fmt.Errorf("crypto.RotateRedisPrivacySessions: %s[%s]: %w", key, field, rErr)
					}
					if !changed {
						stats.Skipped++
						continue
					}
					stats.Rotated++
					updates[field] = newVal
				}
				if !dryRun && len(updates) > 0 {
					if err := rdb.HSet(ctx, key, updates).Err(); err != nil {
						return stats, fmt.Errorf("crypto.RotateRedisPrivacySessions: hset %s: %w", key, err)
					}
				}
			case "string":
				val, err := rdb.Get(ctx, key).Result()
				if err != nil || val == "" {
					continue
				}
				stats.Scanned++
				newVal, changed, rErr := reencryptJSONEnvelope(keyring, val)
				if rErr != nil {
					return stats, fmt.Errorf("crypto.RotateRedisPrivacySessions: %s: %w", key, rErr)
				}
				if !changed {
					stats.Skipped++
					continue
				}
				stats.Rotated++
				if !dryRun {
					ttl, _ := rdb.PTTL(ctx, key).Result()
					if ttl <= 0 {
						ttl = 24 * time.Hour
					}
					if err := rdb.Set(ctx, key, newVal, ttl).Err(); err != nil {
						return stats, fmt.Errorf("crypto.RotateRedisPrivacySessions: set %s: %w", key, err)
					}
				}
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return stats, nil
}

var rotatePendingTOTPLua = redis.NewScript(`
local cur = redis.call('GET', KEYS[1])
if not cur or cur ~= ARGV[1] then
  return 0
end
local ttl = redis.call('PTTL', KEYS[1])
if ttl <= 0 then
  ttl = tonumber(ARGV[3])
end
redis.call('SET', KEYS[1], ARGV[2], 'PX', ttl)
return 1
`)

// RotateRedisPendingTOTP 扫描并重加密 Valkey 中所有 totp:pending:* 短期绑定密文（4 字节大端版本号前缀）至最新密钥版本。
func RotateRedisPendingTOTP(ctx context.Context, rdb *redis.Client, keyring *KeyRing) (*TableRotationStats, error) {
	return RotateRedisPendingTOTPWithOptions(ctx, rdb, keyring, false)
}

// RotateRedisPendingTOTPWithOptions 支持 dryRun 模式的 Valkey totp:pending:* 密文轮换并原子保留剩余 TTL（绝不复活已被消费删除的键）。
func RotateRedisPendingTOTPWithOptions(ctx context.Context, rdb *redis.Client, keyring *KeyRing, dryRun bool) (*TableRotationStats, error) {
	if keyring == nil {
		return nil, fmt.Errorf("crypto.RotateRedisPendingTOTP: nil keyring")
	}
	stats := &TableRotationStats{}
	if rdb == nil {
		return stats, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	fallbackTTLMs := (10 * time.Minute).Milliseconds()
	var cursor uint64
	for {
		keys, nextCursor, err := rdb.Scan(ctx, cursor, "totp:pending:*", 100).Result()
		if err != nil {
			return stats, fmt.Errorf("crypto.RotateRedisPendingTOTP: scan: %w", err)
		}
		for _, key := range keys {
			rawBytes, err := rdb.Get(ctx, key).Bytes()
			if err != nil || len(rawBytes) == 0 {
				continue
			}
			stats.Scanned++
			newBlob, changed, rErr := keyring.ReencryptVersionPrefixed(rawBytes)
			if rErr != nil {
				return stats, fmt.Errorf("crypto.RotateRedisPendingTOTP: %s: %w", key, rErr)
			}
			if !changed {
				stats.Skipped++
				continue
			}
			if dryRun {
				stats.Rotated++
				continue
			}
			applied, err := rotatePendingTOTPLua.Run(ctx, rdb, []string{key}, rawBytes, newBlob, fallbackTTLMs).Int64()
			if err != nil {
				return stats, fmt.Errorf("crypto.RotateRedisPendingTOTP: set %s: %w", key, err)
			}
			if applied == 1 {
				stats.Rotated++
			} else {
				stats.Skipped++
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return stats, nil
}
