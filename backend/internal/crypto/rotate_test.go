package crypto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"bryfo/internal/dbx"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestKeyRingReencryptAndVersionPrefixed(t *testing.T) {
	k1 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x11}, 32))
	k2 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, 32))

	kr1, err := NewKeyRing("1:" + k1)
	if err != nil {
		t.Fatalf("NewKeyRing v1: %v", err)
	}
	kr2, err := NewKeyRing("1:" + k1 + ",2:" + k2)
	if err != nil {
		t.Fatalf("NewKeyRing v1+v2: %v", err)
	}

	// 1. 普通分离版本号列（mail_accounts.secret_enc / system_settings.secret_enc）
	ver1, ct1, err := kr1.Encrypt([]byte("imap-app-password"))
	if err != nil || ver1 != 1 {
		t.Fatalf("Encrypt v1: ver=%d err=%v", ver1, err)
	}

	newVer, newCT, changed, err := kr2.Reencrypt(ver1, ct1)
	if err != nil || !changed || newVer != 2 {
		t.Fatalf("Reencrypt v1->v2 failed: newVer=%d changed=%v err=%v", newVer, changed, err)
	}
	plain, err := kr2.Decrypt(newVer, newCT)
	if err != nil || string(plain) != "imap-app-password" {
		t.Fatalf("Decrypt rotated ciphertext failed: plain=%q err=%v", string(plain), err)
	}

	// 已是最新版本密文应跳过
	sameVer, sameCT, changed, err := kr2.Reencrypt(newVer, newCT)
	if err != nil || changed || sameVer != 2 || !bytes.Equal(sameCT, newCT) {
		t.Fatalf("expected already-latest ciphertext to skip: ver=%d changed=%v err=%v", sameVer, changed, err)
	}

	// 2. 4 字节版本号前缀列（users.totp_secret_enc）
	totpVer, totpCT, err := kr1.Encrypt([]byte("JBSWY3DPEHPK3PXP"))
	if err != nil {
		t.Fatalf("Encrypt totp v1: %v", err)
	}
	blobV1 := make([]byte, 4+len(totpCT))
	binary.BigEndian.PutUint32(blobV1[:4], uint32(totpVer))
	copy(blobV1[4:], totpCT)

	blobV2, changed, err := kr2.ReencryptVersionPrefixed(blobV1)
	if err != nil || !changed {
		t.Fatalf("ReencryptVersionPrefixed v1->v2 failed: changed=%v err=%v", changed, err)
	}
	gotVer := int(binary.BigEndian.Uint32(blobV2[:4]))
	if gotVer != 2 {
		t.Fatalf("expected rotated prefix version 2, got %d", gotVer)
	}
	decTOTP, err := kr2.Decrypt(gotVer, blobV2[4:])
	if err != nil || string(decTOTP) != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("Decrypt rotated totp secret failed: plain=%q err=%v", string(decTOTP), err)
	}

	// 已是 v2 的前缀密文应跳过
	blobV2Again, changed, err := kr2.ReencryptVersionPrefixed(blobV2)
	if err != nil || changed || !bytes.Equal(blobV2Again, blobV2) {
		t.Fatalf("expected v2 totp blob to skip: changed=%v err=%v", changed, err)
	}

	// 异常短密文必须报错
	if _, _, err := kr2.ReencryptVersionPrefixed([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected short prefixed blob to fail")
	}

	// 仅保留 v2 密钥环后，轮换后的密文依然可正常解密
	krOnly2, err := NewKeyRing("2:" + k2)
	if err != nil {
		t.Fatalf("NewKeyRing v2 only: %v", err)
	}
	if p, err := krOnly2.Decrypt(newVer, newCT); err != nil || string(p) != "imap-app-password" {
		t.Fatalf("rotated secret must decrypt with v2-only keyring: plain=%q err=%v", string(p), err)
	}
	if p, err := krOnly2.Decrypt(gotVer, blobV2[4:]); err != nil || string(p) != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("rotated totp secret must decrypt with v2-only keyring: plain=%q err=%v", string(p), err)
	}
}

func TestRotationReportTotalsAndNilGuards(t *testing.T) {
	rep := &RotationReport{
		TargetVersion:   2,
		MailAccounts:    TableRotationStats{Scanned: 3, Rotated: 2, Skipped: 1},
		SystemSettings:  TableRotationStats{Scanned: 4, Rotated: 4, Skipped: 0},
		UserTOTPSecrets: TableRotationStats{Scanned: 2, Rotated: 1, Skipped: 1},
	}
	if rep.TotalScanned() != 9 || rep.TotalRotated() != 7 || rep.TotalSkipped() != 2 {
		t.Fatalf("unexpected totals: scanned=%d rotated=%d skipped=%d", rep.TotalScanned(), rep.TotalRotated(), rep.TotalSkipped())
	}
	if _, err := RotateDatabaseKeys(context.Background(), nil, nil, true); err == nil {
		t.Fatal("expected error for nil pool/keyring")
	}
	if _, err := RotateRedisPrivacySessions(context.Background(), nil, nil); err == nil {
		t.Fatal("expected error for nil keyring in RotateRedisPrivacySessions")
	}
	k1 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x11}, 32))
	k2 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, 32))
	kr1, _ := NewKeyRing("1:" + k1)
	kr2, _ := NewKeyRing("1:" + k1 + ",2:" + k2)
	if st, err := RotateRedisPrivacySessions(context.Background(), nil, kr2); err != nil || st.Scanned != 0 {
		t.Fatalf("expected nil redis client to return empty stats, got %+v err=%v", st, err)
	}
	_, ct, _ := kr1.Encrypt([]byte(`{"k":"alice@example.com","v":"x@y.invalid"}`))
	rawV1 := `{"v":1,"d":"` + base64.StdEncoding.EncodeToString(ct) + `"}`
	rawV2, changed, err := reencryptJSONEnvelope(kr2, rawV1)
	if err != nil || !changed {
		t.Fatalf("reencryptJSONEnvelope failed: changed=%v err=%v", changed, err)
	}
	if _, changedAgain, err := reencryptJSONEnvelope(kr2, rawV2); err != nil || changedAgain {
		t.Fatalf("expected already-v2 envelope to skip: changed=%v err=%v", changedAgain, err)
	}
}

func TestSystemSettingsNewSecretKeysAndRedisPendingTOTPRotation(t *testing.T) {
	k1 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x19}, 32))
	k2 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x29}, 32))
	kr1, err := NewKeyRing("1:" + k1)
	if err != nil {
		t.Fatalf("NewKeyRing v1: %v", err)
	}
	kr2, err := NewKeyRing("1:" + k1 + ",2:" + k2)
	if err != nil {
		t.Fatalf("NewKeyRing v1+v2: %v", err)
	}
	kr2Only, err := NewKeyRing("2:" + k2)
	if err != nil {
		t.Fatalf("NewKeyRing v2-only: %v", err)
	}

	// Verify all newly added system_settings encrypted secret keys rotate cleanly from v1 -> v2.
	secretSettings := map[string]string{
		"oidc_client_secret":            "oidc-sec-val",
		"google_oauth_client_secret":    "google-oauth-sec-val",
		"microsoft_oauth_client_secret": "ms-oauth-sec-val",
		"turnstile_secret_key":          "0x4AAAAAAATurnstileSec",
		"s3_secret_access_key":          "r2-secret-access-key",
		"metrics_token":                 "prom-bearer-tok",
		"sentry_dsn":                    "https://pub@o1.ingest.sentry.io/123",
		"security_alert_webhook_url":    "https://hooks.example.com/services/T0/B0/sec",
	}
	for keyName, plainVal := range secretSettings {
		v1, ct1, err := kr1.Encrypt([]byte(plainVal))
		if err != nil {
			t.Fatalf("encrypt %s: %v", keyName, err)
		}
		v2, ct2, changed, err := kr2.Reencrypt(v1, ct1)
		if err != nil || !changed || v2 != 2 {
			t.Fatalf("reencrypt %s failed: v2=%d changed=%v err=%v", keyName, v2, changed, err)
		}
		dec, err := kr2Only.Decrypt(v2, ct2)
		if err != nil || string(dec) != plainVal {
			t.Fatalf("decrypt %s with v2-only keyring failed: got=%q err=%v", keyName, string(dec), err)
		}
	}

	// Nil guards for RotateRedisPendingTOTP
	if _, err := RotateRedisPendingTOTP(context.Background(), nil, nil); err == nil {
		t.Fatal("expected nil keyring error in RotateRedisPendingTOTP")
	}
	if st, err := RotateRedisPendingTOTP(context.Background(), nil, kr2); err != nil || st.Scanned != 0 {
		t.Fatalf("expected empty stats for nil redis in RotateRedisPendingTOTP, got %+v err=%v", st, err)
	}

	// Spin up an in-process minimal RESP2 server to exercise RotateRedisPendingTOTPWithOptions end-to-end.
	srvAddr, closeSrv := startMiniRESPServer(t)
	defer closeSrv()

	rdb := redis.NewClient(&redis.Options{
		Addr:     srvAddr,
		Protocol: 2,
	})
	defer func() { _ = rdb.Close() }()

	ctx := context.Background()
	makePrefixed := func(kr *KeyRing, secret string) []byte {
		ver, ct, err := kr.Encrypt([]byte(secret))
		if err != nil {
			t.Fatalf("encrypt totp: %v", err)
		}
		b := make([]byte, 4+len(ct))
		binary.BigEndian.PutUint32(b[:4], uint32(ver))
		copy(b[4:], ct)
		return b
	}

	if err := rdb.Set(ctx, "totp:pending:u1", makePrefixed(kr1, "JBSWY3DPEHPK3PXP"), 8*time.Minute).Err(); err != nil {
		t.Fatalf("set u1: %v", err)
	}
	if err := rdb.Set(ctx, "totp:pending:u2", makePrefixed(kr2, "NB2W45DFOIZA===="), 9*time.Minute).Err(); err != nil {
		t.Fatalf("set u2: %v", err)
	}

	dryStats, err := RotateRedisPendingTOTPWithOptions(ctx, rdb, kr2, true)
	if err != nil || dryStats.Scanned != 2 || dryStats.Rotated != 1 || dryStats.Skipped != 1 {
		t.Fatalf("dry-run RotateRedisPendingTOTP unexpected stats: %+v err=%v", dryStats, err)
	}
	stillV1, _ := rdb.Get(ctx, "totp:pending:u1").Bytes()
	if gotVer := int(binary.BigEndian.Uint32(stillV1[:4])); gotVer != 1 {
		t.Fatalf("dry-run must not mutate Redis value, got version %d", gotVer)
	}

	liveStats, err := RotateRedisPendingTOTPWithOptions(ctx, rdb, kr2, false)
	if err != nil || liveStats.Scanned != 2 || liveStats.Rotated != 1 || liveStats.Skipped != 1 {
		t.Fatalf("live RotateRedisPendingTOTP unexpected stats: %+v err=%v", liveStats, err)
	}
	rotatedU1, err := rdb.Get(ctx, "totp:pending:u1").Bytes()
	if err != nil {
		t.Fatalf("get rotated u1: %v", err)
	}
	if gotVer := int(binary.BigEndian.Uint32(rotatedU1[:4])); gotVer != 2 {
		t.Fatalf("expected rotated u1 version 2, got %d", gotVer)
	}
	plainU1, err := kr2Only.Decrypt(2, rotatedU1[4:])
	if err != nil || string(plainU1) != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("decrypt rotated u1 failed: got=%q err=%v", string(plainU1), err)
	}
	pttl, err := rdb.PTTL(ctx, "totp:pending:u1").Result()
	if err != nil || pttl <= 0 {
		t.Fatalf("expected positive PTTL preserved after rotation, got %v err=%v", pttl, err)
	}
}

func startMiniRESPServer(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mini resp: %v", err)
	}
	type entry struct {
		val []byte
		exp time.Time
	}
	var mu sync.Mutex
	kv := make(map[string]entry)

	readArgs := func(br *bufio.Reader) ([][]byte, error) {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "*") {
			return nil, fmt.Errorf("expected array, got %q", line)
		}
		n, err := strconv.Atoi(line[1:])
		if err != nil {
			return nil, err
		}
		args := make([][]byte, 0, n)
		for i := 0; i < n; i++ {
			hdr, err := br.ReadString('\n')
			if err != nil {
				return nil, err
			}
			hdr = strings.TrimRight(hdr, "\r\n")
			sz, err := strconv.Atoi(strings.TrimPrefix(hdr, "$"))
			if err != nil {
				return nil, err
			}
			buf := make([]byte, sz+2)
			if _, err := io.ReadFull(br, buf); err != nil {
				return nil, err
			}
			args = append(args, buf[:sz])
		}
		return args, nil
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				for {
					args, err := readArgs(br)
					if err != nil || len(args) == 0 {
						return
					}
					cmd := strings.ToUpper(string(args[0]))
					switch cmd {
					case "PING":
						_, _ = c.Write([]byte("+PONG\r\n"))
					case "SET":
						key := string(args[1])
						val := append([]byte(nil), args[2]...)
						exp := time.Now().Add(10 * time.Minute)
						for i := 3; i+1 < len(args); i += 2 {
							opt := strings.ToUpper(string(args[i]))
							ms, _ := strconv.ParseInt(string(args[i+1]), 10, 64)
							if opt == "PX" && ms > 0 {
								exp = time.Now().Add(time.Duration(ms) * time.Millisecond)
							} else if opt == "EX" && ms > 0 {
								exp = time.Now().Add(time.Duration(ms) * time.Second)
							}
						}
						mu.Lock()
						kv[key] = entry{val: val, exp: exp}
						mu.Unlock()
						_, _ = c.Write([]byte("+OK\r\n"))
					case "GET":
						key := string(args[1])
						mu.Lock()
						ent, ok := kv[key]
						mu.Unlock()
						if !ok {
							_, _ = c.Write([]byte("$-1\r\n"))
						} else {
							_, _ = fmt.Fprintf(c, "$%d\r\n", len(ent.val))
							_, _ = c.Write(ent.val)
							_, _ = c.Write([]byte("\r\n"))
						}
					case "PTTL":
						key := string(args[1])
						mu.Lock()
						ent, ok := kv[key]
						mu.Unlock()
						if !ok {
							_, _ = c.Write([]byte(":-2\r\n"))
						} else {
							ms := time.Until(ent.exp).Milliseconds()
							if ms < 1 {
								ms = 1000
							}
							_, _ = fmt.Fprintf(c, ":%d\r\n", ms)
						}
					case "SCAN":
						var prefix string
						for i := 2; i+1 < len(args); i++ {
							if strings.EqualFold(string(args[i]), "MATCH") {
								prefix = strings.TrimSuffix(string(args[i+1]), "*")
							}
						}
						mu.Lock()
						var matched []string
						for k := range kv {
							if strings.HasPrefix(k, prefix) {
								matched = append(matched, k)
							}
						}
						mu.Unlock()
						var sb strings.Builder
						sb.WriteString("*2\r\n$1\r\n0\r\n")
						fmt.Fprintf(&sb, "*%d\r\n", len(matched))
						for _, k := range matched {
							fmt.Fprintf(&sb, "$%d\r\n%s\r\n", len(k), k)
						}
						_, _ = c.Write([]byte(sb.String()))
					case "EVAL":
						// EVAL <script> <numkeys> <key> <expectedRaw> <newBlob> <fallbackTTLMs>
						if len(args) < 7 {
							_, _ = c.Write([]byte("-ERR wrong number of arguments for EVAL\r\n"))
							continue
						}
						key := string(args[3])
						expected := args[4]
						newBlob := append([]byte(nil), args[5]...)
						fallbackMs, _ := strconv.ParseInt(string(args[6]), 10, 64)
						if fallbackMs <= 0 {
							fallbackMs = 600000
						}
						mu.Lock()
						ent, ok := kv[key]
						if !ok || !bytes.Equal(ent.val, expected) {
							mu.Unlock()
							_, _ = c.Write([]byte(":0\r\n"))
							continue
						}
						remMs := time.Until(ent.exp).Milliseconds()
						if remMs <= 0 {
							remMs = fallbackMs
						}
						kv[key] = entry{val: newBlob, exp: time.Now().Add(time.Duration(remMs) * time.Millisecond)}
						mu.Unlock()
						_, _ = c.Write([]byte(":1\r\n"))
					case "EVALSHA":
						_, _ = c.Write([]byte("-NOSCRIPT No matching script. Please use EVAL.\r\n"))
					default:
						_, _ = c.Write([]byte("-ERR unsupported command\r\n"))
					}
				}
			}(conn)
		}
	}()

	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestRotateDatabaseKeysDBOnSQLite(t *testing.T) {
	ctx := context.Background()
	database := dbx.OpenTestSQLite(t)

	// Create minimal schemas matching SQLite core tables for all 5 encrypted tables.
	if _, err := database.Exec(ctx, `
		CREATE TABLE users (
			id TEXT PRIMARY KEY,
			totp_secret_enc BLOB,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE mail_accounts (
			id TEXT PRIMARY KEY,
			secret_key_version INTEGER NOT NULL,
			secret_enc BLOB NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE system_settings (
			key TEXT PRIMARY KEY,
			is_secret INTEGER NOT NULL DEFAULT 0,
			secret_ver INTEGER NOT NULL DEFAULT 0,
			secret_enc BLOB,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE privacy_alias_configs (
			user_id TEXT PRIMARY KEY,
			api_key_version INTEGER NOT NULL,
			api_key_enc BLOB,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE user_ai_configs (
			user_id TEXT PRIMARY KEY,
			byok_api_key_version INTEGER NOT NULL,
			byok_api_key_enc BLOB,
			updated_at TEXT NOT NULL
		);
	`); err != nil {
		t.Fatalf("create sqlite tables: %v", err)
	}

	k1 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x31}, 32))
	k2 := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	kr1, err := NewKeyRing("1:" + k1)
	if err != nil {
		t.Fatalf("NewKeyRing v1: %v", err)
	}
	kr2, err := NewKeyRing("1:" + k1 + ",2:" + k2)
	if err != nil {
		t.Fatalf("NewKeyRing v1+v2: %v", err)
	}
	kr2Only, err := NewKeyRing("2:" + k2)
	if err != nil {
		t.Fatalf("NewKeyRing v2-only: %v", err)
	}

	uid := uuid.New()
	accID := uuid.New()
	now := dbx.NowUTC()

	encV1 := func(secret string) (int, []byte) {
		t.Helper()
		v, ct, err := kr1.Encrypt([]byte(secret))
		if err != nil {
			t.Fatalf("encrypt: %v", err)
		}
		return v, ct
	}
	tv, tct := encV1("TOTP-SECRET-1234")
	totpBlob := make([]byte, 4+len(tct))
	binary.BigEndian.PutUint32(totpBlob[:4], uint32(tv))
	copy(totpBlob[4:], tct)

	av, act := encV1("imap-secret")
	sv, sct := encV1("ai-site-secret")
	pv, pct := encV1("alias-api-secret")
	bv, bct := encV1("byok-api-secret")

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := database.Exec(ctx, q, args...); err != nil {
			t.Fatalf("exec failed: %v\nsql: %s", err, q)
		}
	}
	mustExec(`INSERT INTO users (id, totp_secret_enc, updated_at) VALUES ($1, $2, $3)`, uid, totpBlob, now)
	mustExec(`INSERT INTO mail_accounts (id, secret_key_version, secret_enc, updated_at) VALUES ($1, $2, $3, $4)`, accID, av, act, now)
	mustExec(`INSERT INTO system_settings (key, is_secret, secret_ver, secret_enc, updated_at) VALUES ('ai_api_key', TRUE, $1, $2, $3)`, sv, sct, now)
	mustExec(`INSERT INTO privacy_alias_configs (user_id, api_key_version, api_key_enc, updated_at) VALUES ($1, $2, $3, $4)`, uid, pv, pct, now)
	mustExec(`INSERT INTO user_ai_configs (user_id, byok_api_key_version, byok_api_key_enc, updated_at) VALUES ($1, $2, $3, $4)`, uid, bv, bct, now)

	// Dry run must report all 5 rows needing rotation without mutating DB.
	dryRep, err := RotateDatabaseKeysDB(ctx, database, kr2, true)
	if err != nil {
		t.Fatalf("dry-run RotateDatabaseKeysDB: %v", err)
	}
	if dryRep.TotalScanned() != 5 || dryRep.TotalRotated() != 5 || dryRep.TotalSkipped() != 0 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	var stillVer int
	if err := database.QueryRow(ctx, `SELECT secret_key_version FROM mail_accounts WHERE id = $1`, accID).Scan(&stillVer); err != nil || stillVer != 1 {
		t.Fatalf("dry-run must not mutate mail_accounts version, got %d err=%v", stillVer, err)
	}

	// Live rotation must upgrade all 5 tables to v2.
	rep, err := RotateDatabaseKeysDB(ctx, database, kr2, false)
	if err != nil {
		t.Fatalf("live RotateDatabaseKeysDB: %v", err)
	}
	if rep.TotalScanned() != 5 || rep.TotalRotated() != 5 || rep.TotalSkipped() != 0 {
		t.Fatalf("unexpected live report: %+v", rep)
	}

	// Second live rotation must skip all 5 rows.
	rep2, err := RotateDatabaseKeysDB(ctx, database, kr2, false)
	if err != nil {
		t.Fatalf("second RotateDatabaseKeysDB: %v", err)
	}
	if rep2.TotalScanned() != 5 || rep2.TotalRotated() != 0 || rep2.TotalSkipped() != 5 {
		t.Fatalf("expected all 5 skipped on re-run, got %+v", rep2)
	}

	// Verify all 5 secrets decrypt cleanly with v2-only keyring.
	var gotBlob []byte
	if err := database.QueryRow(ctx, `SELECT totp_secret_enc FROM users WHERE id = $1`, uid).Scan(&gotBlob); err != nil {
		t.Fatalf("read rotated totp: %v", err)
	}
	if dec, err := kr2Only.Decrypt(int(binary.BigEndian.Uint32(gotBlob[:4])), gotBlob[4:]); err != nil || string(dec) != "TOTP-SECRET-1234" {
		t.Fatalf("decrypt rotated totp failed: %q err=%v", string(dec), err)
	}
	checkRow := func(q string, want string, args ...any) {
		t.Helper()
		var v int
		var ct []byte
		if err := database.QueryRow(ctx, q, args...).Scan(&v, &ct); err != nil {
			t.Fatalf("query rotated row: %v", err)
		}
		if v != 2 {
			t.Fatalf("expected version 2, got %d for %s", v, want)
		}
		if dec, err := kr2Only.Decrypt(v, ct); err != nil || string(dec) != want {
			t.Fatalf("decrypt %s failed: %q err=%v", want, string(dec), err)
		}
	}
	checkRow(`SELECT secret_key_version, secret_enc FROM mail_accounts WHERE id = $1`, "imap-secret", accID)
	checkRow(`SELECT secret_ver, secret_enc FROM system_settings WHERE key = 'ai_api_key'`, "ai-site-secret")
	checkRow(`SELECT api_key_version, api_key_enc FROM privacy_alias_configs WHERE user_id = $1`, "alias-api-secret", uid)
	checkRow(`SELECT byok_api_key_version, byok_api_key_enc FROM user_ai_configs WHERE user_id = $1`, "byok-api-secret", uid)
}
