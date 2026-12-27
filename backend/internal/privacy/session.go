package privacy

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"bryfo/internal/crypto"
	"bryfo/internal/localbus"

	"github.com/redis/go-redis/v9"
)

const (
	SessionRedisPrefix    = "privacy:sess:"
	SessionRedisTTL       = 24 * time.Hour
	maxEngineCacheEntries = 256
)

var (
	engineCacheMu    sync.Mutex
	engineCacheMap   = make(map[string]*Engine)
	engineCacheOrder []string

	nerPolicyMu       sync.RWMutex
	nerPolicyOverride *bool
)

// SetAllowPrivateNER 显式设置隐私引擎构建本地 NER 侧车检测器时是否允许访问回环/私网地址（Cloud 模式应保持 false）。
func SetAllowPrivateNER(allow bool) {
	nerPolicyMu.Lock()
	v := allow
	nerPolicyOverride = &v
	nerPolicyMu.Unlock()
}

func resolveNERAllowPrivate(endpoint string) bool {
	nerPolicyMu.RLock()
	ov := nerPolicyOverride
	nerPolicyMu.RUnlock()
	if ov != nil {
		return *ov && isLoopbackNERURL(endpoint)
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("DEPLOYMENT_MODE")), "cloud") {
		return false
	}
	return isLoopbackNERURL(endpoint)
}

func engineCacheKey(cfg *Config, allowPrivateNER bool) string {
	if cfg == nil {
		return fmt.Sprintf("%t:nil", allowPrivateNER)
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%t:%s", allowPrivateNER, crypto.SHA256Hex(string(raw)))
}

func touchEngineCacheOrderLocked(key string) {
	for i, k := range engineCacheOrder {
		if k == key {
			if i == len(engineCacheOrder)-1 {
				return
			}
			copy(engineCacheOrder[i:], engineCacheOrder[i+1:])
			engineCacheOrder[len(engineCacheOrder)-1] = key
			return
		}
	}
	engineCacheOrder = append(engineCacheOrder, key)
}

// GetCachedEngine 按规则配置哈希缓存并返回编译后的 *Engine，避免每次请求重复编译全套 RE2 正则。
func GetCachedEngine(cfg *Config) (*Engine, error) {
	return NewEngine(cfg)
}

// Hit 描述一次 Try-It 或脱敏命中的明细（Start/End 为 UTF-8 rune 偏移，便于前端精准高亮）。
type Hit struct {
	Kind      string `json:"kind"`
	RuleID    string `json:"rule_id"`
	RuleName  string `json:"rule_name"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Original  string `json:"original"`
	Surrogate string `json:"surrogate"`
	HighRisk  bool   `json:"high_risk"`
}

type TryItResult struct {
	Hits          []Hit          `json:"hits"`
	MaskedText    string         `json:"masked_text"`
	RestoredText  string         `json:"restored_text"`
	SummaryByKind map[string]int `json:"summary_by_kind"`
}

type MaskReport struct {
	MaskedText string
	Hits       []Hit
	HitsByKind map[string]int
}

// Engine 组合所有启用检测器（内置规则 + 自定义 RE2 + 可选本地 NER 侧车）及配置策略。
type Engine struct {
	cfg       *Config
	detectors []Detector
}

func NewEngine(cfg *Config, extraDetectors ...Detector) (*Engine, error) {
	allowPrivateNER := false
	if cfg != nil && strings.TrimSpace(cfg.NEREndpoint) != "" {
		allowPrivateNER = resolveNERAllowPrivate(cfg.NEREndpoint)
	}
	return NewEngineWithNERPolicy(cfg, allowPrivateNER, extraDetectors...)
}

// NewEngineWithNERPolicy 按指定 allowPrivateNER 策略构建或复用 LRU 缓存中的编译态 *Engine（淘汰最旧项，绝不整表清空）。
func NewEngineWithNERPolicy(cfg *Config, allowPrivateNER bool, extraDetectors ...Detector) (*Engine, error) {
	cacheKey := ""
	if len(extraDetectors) == 0 {
		cacheKey = engineCacheKey(cfg, allowPrivateNER)
		if cacheKey != "" {
			engineCacheMu.Lock()
			if cached, ok := engineCacheMap[cacheKey]; ok {
				touchEngineCacheOrderLocked(cacheKey)
				engineCacheMu.Unlock()
				return cached, nil
			}
			engineCacheMu.Unlock()
		}
	}

	norm, err := NormalizeAndValidate(cfg)
	if err != nil {
		return nil, err
	}
	rd, err := NewRuleDetector(norm)
	if err != nil {
		return nil, err
	}
	dets := []Detector{rd}
	if norm.NEREndpoint != "" {
		dets = append(dets, NewHTTPNERDetector(norm.NEREndpoint, allowPrivateNER))
	}
	dets = append(dets, extraDetectors...)
	eng := &Engine{
		cfg:       norm,
		detectors: dets,
	}

	if len(extraDetectors) == 0 && cacheKey != "" {
		engineCacheMu.Lock()
		if existing, ok := engineCacheMap[cacheKey]; ok {
			touchEngineCacheOrderLocked(cacheKey)
			engineCacheMu.Unlock()
			return existing, nil
		}
		for len(engineCacheOrder) >= maxEngineCacheEntries {
			oldest := engineCacheOrder[0]
			engineCacheOrder = engineCacheOrder[1:]
			delete(engineCacheMap, oldest)
		}
		engineCacheMap[cacheKey] = eng
		engineCacheOrder = append(engineCacheOrder, cacheKey)
		engineCacheMu.Unlock()
	}
	return eng, nil
}

func (e *Engine) Config() *Config {
	return CloneConfig(e.cfg)
}

func (e *Engine) Detect(ctx context.Context, text string, highRiskOnly bool) []Span {
	if text == "" {
		return nil
	}
	var raw []Span
	for _, det := range e.detectors {
		spans, err := det.Detect(ctx, text)
		if err != nil || len(spans) == 0 {
			// 外部侧车默认 fail-open，不阻塞主流程
			continue
		}
		raw = append(raw, spans...)
	}
	if len(raw) == 0 {
		return nil
	}
	merged := resolveOverlaps(raw)
	out := make([]Span, 0, len(merged))
	for _, sp := range merged {
		if highRiskOnly && !sp.HighRisk {
			continue
		}
		if MatchAllowlistForSpan(sp, e.cfg) {
			continue
		}
		out = append(out, sp)
	}
	return out
}

// SessionStore 管理会话级双向映射的加密持久化（服务端走 Redis Hash，本地模式回退至 localbus.KV，均按条目 HSetNX 避免并发 Lost Update）。
type SessionStore struct {
	rdb     *redis.Client
	localKV *localbus.KV
	keyring *crypto.KeyRing
	ttl     time.Duration
}

func NewSessionStore(rdb *redis.Client, keyring *crypto.KeyRing) *SessionStore {
	return &SessionStore{
		rdb:     rdb,
		keyring: keyring,
		ttl:     SessionRedisTTL,
	}
}

func NewLocalSessionStore(kv *localbus.KV, keyring *crypto.KeyRing) *SessionStore {
	return &SessionStore{
		localKV: kv,
		keyring: keyring,
		ttl:     SessionRedisTTL,
	}
}

func NewSessionStoreWithLocal(rdb *redis.Client, kv *localbus.KV, keyring *crypto.KeyRing) *SessionStore {
	return &SessionStore{
		rdb:     rdb,
		localKV: kv,
		keyring: keyring,
		ttl:     SessionRedisTTL,
	}
}

type encryptedEnvelope struct {
	V int    `json:"v"`
	D string `json:"d"`
}

type hashMappingEntry struct {
	K string `json:"k"`
	V string `json:"v"`
}

type sessionSnapshot struct {
	Salt       []byte            `json:"salt"`
	OrigToSurr map[string]string `json:"orig_to_surr"`
	SurrToOrig map[string]string `json:"surr_to_orig"`
	DomainMap  map[string]string `json:"domain_map"`
}

func (st *SessionStore) encryptPayload(v any) (string, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	ver, cipherBytes, err := st.keyring.Encrypt(plain)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(encryptedEnvelope{
		V: ver,
		D: base64.StdEncoding.EncodeToString(cipherBytes),
	})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (st *SessionStore) decryptPayload(raw string, out any) error {
	var env encryptedEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return err
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(env.D)
	if err != nil {
		return err
	}
	plain, err := st.keyring.Decrypt(env.V, cipherBytes)
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, out)
}

func (st *SessionStore) loadLegacyString(ctx context.Context, scopeKey string) (*sessionSnapshot, error) {
	raw, err := st.rdb.Get(ctx, SessionRedisPrefix+scopeKey).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("privacy.SessionStore.Load: redis get legacy: %w", err)
	}
	snap, err := DecryptSnapshot(st.keyring, raw)
	if err != nil {
		return nil, fmt.Errorf("privacy.SessionStore.Load: decrypt legacy: %w", err)
	}
	return snap, nil
}

func (st *SessionStore) Load(ctx context.Context, scopeKey string) (*sessionSnapshot, error) {
	if st == nil || (st.rdb == nil && st.localKV == nil) || st.keyring == nil || scopeKey == "" {
		return nil, nil
	}
	redisKey := SessionRedisPrefix + scopeKey
	var fields map[string]string
	if st.rdb != nil {
		var err error
		fields, err = st.rdb.HGetAll(ctx, redisKey).Result()
		if err != nil {
			if strings.Contains(err.Error(), "WRONGTYPE") {
				return st.loadLegacyString(ctx, scopeKey)
			}
			return nil, fmt.Errorf("privacy.SessionStore.Load: redis hgetall: %w", err)
		}
	} else {
		fields = st.localKV.HGetAll(redisKey)
	}
	if len(fields) == 0 {
		return nil, nil
	}

	snap := &sessionSnapshot{
		OrigToSurr: make(map[string]string),
		SurrToOrig: make(map[string]string),
		DomainMap:  make(map[string]string),
	}
	for field, val := range fields {
		switch {
		case field == "meta:salt":
			var salt []byte
			if derr := st.decryptPayload(val, &salt); derr != nil {
				return nil, fmt.Errorf("privacy.SessionStore.Load: decrypt salt: %w", derr)
			}
			snap.Salt = salt
		case strings.HasPrefix(field, "m:"):
			var entry hashMappingEntry
			if derr := st.decryptPayload(val, &entry); derr != nil {
				return nil, fmt.Errorf("privacy.SessionStore.Load: decrypt mapping: %w", derr)
			}
			if entry.K != "" && entry.V != "" {
				snap.OrigToSurr[entry.K] = entry.V
				snap.SurrToOrig[entry.V] = entry.K
			}
		case strings.HasPrefix(field, "d:"):
			var entry hashMappingEntry
			if derr := st.decryptPayload(val, &entry); derr != nil {
				return nil, fmt.Errorf("privacy.SessionStore.Load: decrypt domain: %w", derr)
			}
			if entry.K != "" && entry.V != "" {
				snap.DomainMap[entry.K] = entry.V
			}
		}
	}
	return snap, nil
}

func (st *SessionStore) Save(ctx context.Context, scopeKey string, snap *sessionSnapshot) error {
	if st == nil || (st.rdb == nil && st.localKV == nil) || st.keyring == nil || scopeKey == "" || snap == nil {
		return nil
	}
	redisKey := SessionRedisPrefix + scopeKey
	ttl := st.ttl
	if ttl <= 0 {
		ttl = SessionRedisTTL
	}

	if st.rdb == nil {
		ops := 0
		if len(snap.Salt) > 0 {
			encSalt, err := st.encryptPayload(snap.Salt)
			if err != nil {
				return fmt.Errorf("privacy.SessionStore.Save: encrypt salt: %w", err)
			}
			st.localKV.HSetNX(redisKey, "meta:salt", encSalt, ttl)
			ops++
		}
		for orig, surr := range snap.OrigToSurr {
			if orig == "" || surr == "" {
				continue
			}
			encEntry, err := st.encryptPayload(hashMappingEntry{K: orig, V: surr})
			if err != nil {
				return fmt.Errorf("privacy.SessionStore.Save: encrypt mapping: %w", err)
			}
			st.localKV.HSetNX(redisKey, "m:"+crypto.SHA256Hex(orig), encEntry, ttl)
			ops++
		}
		for dom, obfDom := range snap.DomainMap {
			if dom == "" || obfDom == "" {
				continue
			}
			encDom, err := st.encryptPayload(hashMappingEntry{K: dom, V: obfDom})
			if err != nil {
				return fmt.Errorf("privacy.SessionStore.Save: encrypt domain: %w", err)
			}
			st.localKV.HSetNX(redisKey, "d:"+crypto.SHA256Hex(dom), encDom, ttl)
			ops++
		}
		if ops > 0 {
			st.localKV.Expire(redisKey, ttl)
		}
		return nil
	}

	pipe := st.rdb.Pipeline()
	ops := 0
	if len(snap.Salt) > 0 {
		encSalt, err := st.encryptPayload(snap.Salt)
		if err != nil {
			return fmt.Errorf("privacy.SessionStore.Save: encrypt salt: %w", err)
		}
		pipe.HSetNX(ctx, redisKey, "meta:salt", encSalt)
		ops++
	}
	for orig, surr := range snap.OrigToSurr {
		if orig == "" || surr == "" {
			continue
		}
		encEntry, err := st.encryptPayload(hashMappingEntry{K: orig, V: surr})
		if err != nil {
			return fmt.Errorf("privacy.SessionStore.Save: encrypt mapping: %w", err)
		}
		pipe.HSetNX(ctx, redisKey, "m:"+crypto.SHA256Hex(orig), encEntry)
		ops++
	}
	for dom, obfDom := range snap.DomainMap {
		if dom == "" || obfDom == "" {
			continue
		}
		encDom, err := st.encryptPayload(hashMappingEntry{K: dom, V: obfDom})
		if err != nil {
			return fmt.Errorf("privacy.SessionStore.Save: encrypt domain: %w", err)
		}
		pipe.HSetNX(ctx, redisKey, "d:"+crypto.SHA256Hex(dom), encDom)
		ops++
	}
	if ops == 0 {
		return nil
	}
	pipe.Expire(ctx, redisKey, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("privacy.SessionStore.Save: redis hset: %w", err)
	}
	return nil
}

// EncryptSnapshot / DecryptSnapshot 暴露供单测验证 AES-256-GCM 加解密闭环。
func EncryptSnapshot(keyring *crypto.KeyRing, snap *sessionSnapshot) ([]byte, error) {
	plain, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	ver, cipherBytes, err := keyring.Encrypt(plain)
	if err != nil {
		return nil, err
	}
	return json.Marshal(encryptedEnvelope{
		V: ver,
		D: base64.StdEncoding.EncodeToString(cipherBytes),
	})
}

func DecryptSnapshot(keyring *crypto.KeyRing, raw []byte) (*sessionSnapshot, error) {
	var env encryptedEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(env.D)
	if err != nil {
		return nil, err
	}
	plain, err := keyring.Decrypt(env.V, cipherBytes)
	if err != nil {
		return nil, err
	}
	var snap sessionSnapshot
	if err := json.Unmarshal(plain, &snap); err != nil {
		return nil, err
	}
	return &snap, nil
}

// Session 维护同一会话作用域内的双向映射表（原文 <-> 替身），线程安全。
type Session struct {
	engine   *Engine
	store    *SessionStore
	scopeKey string

	mu           sync.RWMutex
	salt         []byte
	origToSurr   map[string]string
	surrToOrig   map[string]string
	domainMap    map[string]string
	hitsByKind   map[string]int
	dirtyOrigs   map[string]struct{}
	dirtyDomains map[string]struct{}
	dirty        bool
}

func newSession(engine *Engine, store *SessionStore, scopeKey string, snap *sessionSnapshot) *Session {
	s := &Session{
		engine:       engine,
		store:        store,
		scopeKey:     scopeKey,
		origToSurr:   make(map[string]string),
		surrToOrig:   make(map[string]string),
		domainMap:    make(map[string]string),
		hitsByKind:   make(map[string]int),
		dirtyOrigs:   make(map[string]struct{}),
		dirtyDomains: make(map[string]struct{}),
	}
	if snap != nil && len(snap.Salt) > 0 {
		s.salt = append([]byte{}, snap.Salt...)
		for k, v := range snap.OrigToSurr {
			s.origToSurr[k] = v
		}
		for k, v := range snap.SurrToOrig {
			s.surrToOrig[k] = v
		}
		for k, v := range snap.DomainMap {
			s.domainMap[k] = v
		}
	} else {
		s.salt = make([]byte, 32)
		_, _ = rand.Read(s.salt)
	}
	return s
}

func NewEphemeralSession(engine *Engine) *Session {
	return newSession(engine, nil, "", nil)
}

func LoadOrCreateSession(ctx context.Context, engine *Engine, store *SessionStore, scopeKey string) *Session {
	var snap *sessionSnapshot
	if store != nil && scopeKey != "" {
		if loaded, err := store.Load(ctx, scopeKey); err == nil && loaded != nil {
			snap = loaded
		}
	}
	return newSession(engine, store, scopeKey, snap)
}

func (s *Session) Save(ctx context.Context) error {
	if s.store == nil || s.scopeKey == "" {
		return nil
	}
	s.mu.Lock()
	if !s.dirty || len(s.dirtyOrigs) == 0 {
		s.mu.Unlock()
		return nil
	}
	delta := s.dirtyDeltaLocked()
	savedOrigs := s.dirtyOrigs
	savedDomains := s.dirtyDomains
	s.dirtyOrigs = make(map[string]struct{})
	s.dirtyDomains = make(map[string]struct{})
	s.dirty = false
	s.mu.Unlock()

	if err := s.store.Save(ctx, s.scopeKey, delta); err != nil {
		s.mu.Lock()
		for k := range savedOrigs {
			s.dirtyOrigs[k] = struct{}{}
		}
		for k := range savedDomains {
			s.dirtyDomains[k] = struct{}{}
		}
		s.dirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

func (s *Session) dirtyDeltaLocked() *sessionSnapshot {
	orig := make(map[string]string, len(s.dirtyOrigs))
	surr := make(map[string]string, len(s.dirtyOrigs))
	for k := range s.dirtyOrigs {
		if v, ok := s.origToSurr[k]; ok {
			orig[k] = v
			surr[v] = k
		}
	}
	dom := make(map[string]string, len(s.dirtyDomains))
	for d := range s.dirtyDomains {
		if v, ok := s.domainMap[d]; ok {
			dom[d] = v
		}
	}
	return &sessionSnapshot{
		Salt:       append([]byte{}, s.salt...),
		OrigToSurr: orig,
		SurrToOrig: surr,
		DomainMap:  dom,
	}
}

func (s *Session) snapshotLocked() *sessionSnapshot {
	orig := make(map[string]string, len(s.origToSurr))
	for k, v := range s.origToSurr {
		orig[k] = v
	}
	surr := make(map[string]string, len(s.surrToOrig))
	for k, v := range s.surrToOrig {
		surr[k] = v
	}
	dom := make(map[string]string, len(s.domainMap))
	for k, v := range s.domainMap {
		dom[k] = v
	}
	return &sessionSnapshot{
		Salt:       append([]byte{}, s.salt...),
		OrigToSurr: orig,
		SurrToOrig: surr,
		DomainMap:  dom,
	}
}

func (s *Session) HitsByKind() map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]int, len(s.hitsByKind))
	for k, v := range s.hitsByKind {
		out[k] = v
	}
	return out
}

func (s *Session) TotalHits() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, v := range s.hitsByKind {
		n += v
	}
	return n
}

func (s *Session) ReverseMap() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.surrToOrig))
	for k, v := range s.surrToOrig {
		out[k] = v
	}
	return out
}

func (s *Session) getOrCreateSurrogateLocked(kind, original string) string {
	if existing, ok := s.origToSurr[original]; ok {
		return existing
	}
	mode := ModeObfuscate
	if s.engine != nil && s.engine.cfg != nil && s.engine.cfg.Mode != "" {
		mode = s.engine.cfg.Mode
	}
	var domKey string
	hadDom := false
	if kind == KindEmail && mode != ModePlaceholder {
		if _, d, ok := strings.Cut(original, "@"); ok {
			domKey = strings.ToLower(d)
			_, hadDom = s.domainMap[domKey]
		}
	}
	for attempt := 0; attempt < 64; attempt++ {
		var cand string
		if mode == ModePlaceholder {
			cand = generatePlaceholder(s.salt, kind, original, attempt)
		} else {
			cand = generateObfuscated(s.salt, kind, original, s.domainMap, attempt)
		}
		if cand == "" || cand == original {
			continue
		}
		if prevOrig, collision := s.surrToOrig[cand]; collision && prevOrig != original {
			continue
		}
		s.origToSurr[original] = cand
		s.surrToOrig[cand] = original
		s.dirtyOrigs[original] = struct{}{}
		if domKey != "" && !hadDom {
			if _, nowDom := s.domainMap[domKey]; nowDom {
				s.dirtyDomains[domKey] = struct{}{}
			}
		}
		s.dirty = true
		return cand
	}
	// 极端兜底
	cand := generatePlaceholder(s.salt, kind, original, 999)
	s.origToSurr[original] = cand
	s.surrToOrig[cand] = original
	s.dirtyOrigs[original] = struct{}{}
	s.dirty = true
	return cand
}

// Mask 对文本执行隐私检测并替换为会话一致替身（可按 highRiskOnly 过滤仅脱敏高危凭据）。
func (s *Session) Mask(ctx context.Context, text string, highRiskOnly bool) MaskReport {
	if text == "" || s.engine == nil {
		return MaskReport{MaskedText: text, HitsByKind: map[string]int{}}
	}
	spans := s.engine.Detect(ctx, text, highRiskOnly)
	if len(spans) == 0 {
		return MaskReport{MaskedText: s.ApplyKnownMappings(text), HitsByKind: map[string]int{}}
	}

	hits := make([]Hit, 0, len(spans))
	localCounts := make(map[string]int)

	var b strings.Builder
	b.Grow(len(text) + len(spans)*16)
	cursor := 0
	runeCursor := 0

	s.mu.Lock()
	for _, sp := range spans {
		if sp.Start < cursor {
			continue
		}
		// 如果原文里已经出现当前会话曾生成的替身，避免二次脱敏破坏映射
		if _, isAlreadySurrogate := s.surrToOrig[sp.Text]; isAlreadySurrogate {
			continue
		}
		b.WriteString(text[cursor:sp.Start])
		runeStart := runeCursor + utf8.RuneCountInString(text[cursor:sp.Start])
		runeEnd := runeStart + utf8.RuneCountInString(sp.Text)

		surr := s.getOrCreateSurrogateLocked(sp.Kind, sp.Text)
		b.WriteString(surr)

		s.hitsByKind[sp.Kind]++
		localCounts[sp.Kind]++
		hits = append(hits, Hit{
			Kind:      sp.Kind,
			RuleID:    sp.RuleID,
			RuleName:  sp.RuleName,
			Start:     runeStart,
			End:       runeEnd,
			Original:  sp.Text,
			Surrogate: surr,
			HighRisk:  sp.HighRisk,
		})
		cursor = sp.End
		runeCursor = runeEnd
	}
	s.mu.Unlock()

	b.WriteString(text[cursor:])
	return MaskReport{
		MaskedText: s.ApplyKnownMappings(b.String()),
		Hits:       hits,
		HitsByKind: localCounts,
	}
}

func isTokenBoundaryNeighbor(c byte) bool {
	return isASCIIAlnum(c) || c == '.' || c == '@' || c == '-' || c == '_'
}

// ApplyKnownMappings 将当前会话已确认的敏感原文（长度 >= 4，按最长优先）在独立词边界处统一替换为既有替身，
// 确保同一验证码/敏感串在无上下文关键词的标题与正文中始终映射为同一个替身，杜绝漏脱敏与前后不一致错觉。
func (s *Session) ApplyKnownMappings(text string) string {
	if s == nil || text == "" {
		return text
	}
	type pair struct {
		orig string
		surr string
	}
	s.mu.RLock()
	if len(s.origToSurr) == 0 {
		s.mu.RUnlock()
		return text
	}
	pairs := make([]pair, 0, len(s.origToSurr))
	surrSet := make(map[string]struct{}, len(s.surrToOrig))
	for surr := range s.surrToOrig {
		surrSet[surr] = struct{}{}
	}
	for orig, surr := range s.origToSurr {
		if len(orig) < 4 || orig == surr || surr == "" {
			continue
		}
		if strings.Contains(text, orig) {
			pairs = append(pairs, pair{orig: orig, surr: surr})
		}
	}
	s.mu.RUnlock()

	if len(pairs) == 0 {
		return text
	}
	sort.Slice(pairs, func(i, j int) bool {
		if len(pairs[i].orig) != len(pairs[j].orig) {
			return len(pairs[i].orig) > len(pairs[j].orig)
		}
		return pairs[i].orig < pairs[j].orig
	})

	cur := text
	for _, p := range pairs {
		if !strings.Contains(cur, p.orig) {
			continue
		}
		needLeftBound := isASCIIAlnum(p.orig[0])
		needRightBound := isASCIIAlnum(p.orig[len(p.orig)-1])

		var out strings.Builder
		searchFrom := 0
		changed := false
		for {
			idx := strings.Index(cur[searchFrom:], p.orig)
			if idx < 0 {
				break
			}
			absStart := searchFrom + idx
			absEnd := absStart + len(p.orig)
			leftOK := !needLeftBound || absStart == 0 || !isTokenBoundaryNeighbor(cur[absStart-1])
			rightOK := !needRightBound || absEnd == len(cur) || !isTokenBoundaryNeighbor(cur[absEnd])
			// 避免切入已经替换完成的 [OTP_n] 或 {{KIND_xxx}} 替身内部
			insideSurr := false
			for surr := range surrSet {
				if len(surr) > len(p.orig) && strings.Contains(surr, p.orig) {
					sIdx := strings.Index(cur[max(0, absStart-len(surr)):min(len(cur), absEnd+len(surr))], surr)
					if sIdx >= 0 {
						insideSurr = true
						break
					}
				}
			}
			if leftOK && rightOK && !insideSurr {
				out.WriteString(cur[searchFrom:absStart])
				out.WriteString(p.surr)
				searchFrom = absEnd
				changed = true
			} else {
				out.WriteString(cur[searchFrom : absStart+1])
				searchFrom = absStart + 1
			}
		}
		if changed {
			out.WriteString(cur[searchFrom:])
			cur = out.String()
		}
	}
	return cur
}

// Unmask 将文本中所有已知替身精确还原为原文（复用 StreamUnmasker 保证流式/非流式边界语义完全一致）。
func (s *Session) Unmask(text string) string {
	if text == "" {
		return text
	}
	u := s.NewStreamUnmasker()
	if !u.HasMappings() {
		return text
	}
	return u.Write(text) + u.Flush()
}

// UnmaskJSON 在不破坏 JSON 结构的前提下递归还原所有 JSON 字符串值（用于 Tool Calling 入参还原）。
func (s *Session) UnmaskJSON(rawJSON string) string {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON
	}
	var val any
	if err := json.Unmarshal([]byte(rawJSON), &val); err != nil {
		return s.Unmask(rawJSON)
	}
	transformed := walkJSONStrings(val, func(str string) string {
		return s.Unmask(str)
	})
	out, err := json.Marshal(transformed)
	if err != nil {
		return s.Unmask(rawJSON)
	}
	return string(out)
}

var immutableMetadataJSONKeys = map[string]bool{
	"attachment_ids":                 true,
	"untrusted_email_content_notice": true,
	"match_source":                   true,
	"auth_type":                      true,
	"provider_preset":                true,
	"sync_status":                    true,
	"status":                         true,
	"color_hex":                      true,
	"primary_role":                   true,
	"ai_category":                    true,
	"content_type":                   true,
	"send_status":                    true,
	"sent_at":                        true,
	"received_at":                    true,
	"created_at":                     true,
	"updated_at":                     true,
	"last_sync_at":                   true,
	"last_message_at":                true,
	"snoozed_until":                  true,
}

func isImmutableIDJSONKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	return k == "id" || strings.HasSuffix(k, "_id") || immutableMetadataJSONKeys[k]
}

// MaskJSON 在不破坏 JSON 结构的前提下两遍递归脱敏所有 JSON 字符串值（跳过 UUID 标识字段）：
// 第一遍识别所有带上下文的敏感实体写入会话映射；第二遍将同载荷内（如标题/摘要）独立出现的同值敏感串对齐替换为同一替身。
func (s *Session) MaskJSON(ctx context.Context, rawJSON string, highRiskOnly bool) string {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON
	}
	var val any
	if err := json.Unmarshal([]byte(rawJSON), &val); err != nil {
		return s.Mask(ctx, rawJSON, highRiskOnly).MaskedText
	}
	pass1 := walkJSONStringsKeyed("", val, func(key, str string) string {
		if isImmutableIDJSONKey(key) {
			return str
		}
		return s.Mask(ctx, str, highRiskOnly).MaskedText
	})
	pass2 := walkJSONStringsKeyed("", pass1, func(key, str string) string {
		if isImmutableIDJSONKey(key) {
			return str
		}
		return s.ApplyKnownMappings(str)
	})
	out, err := json.Marshal(pass2)
	if err != nil {
		return s.Mask(ctx, rawJSON, highRiskOnly).MaskedText
	}
	return string(out)
}

func walkJSONStringsKeyed(parentKey string, v any, fn func(key, str string) string) any {
	switch tv := v.(type) {
	case string:
		return fn(parentKey, tv)
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = walkJSONStringsKeyed(parentKey, item, fn)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, item := range tv {
			out[k] = walkJSONStringsKeyed(k, item, fn)
		}
		return out
	default:
		return v
	}
}

func walkJSONStrings(v any, fn func(string) string) any {
	switch tv := v.(type) {
	case string:
		return fn(tv)
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = walkJSONStrings(item, fn)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, item := range tv {
			out[k] = walkJSONStrings(item, fn)
		}
		return out
	default:
		return v
	}
}

// TryIt 使用未保存的草稿配置对样例文本执行一次性试测（上限 64 KiB），返回命中明细、脱敏后文本、还原文本与分类统计，绝不污染生产配置。
func TryIt(ctx context.Context, draftCfg *Config, text string, highRiskOnly bool, extraDetectors ...Detector) (*TryItResult, error) {
	if len(text) > MaxTryItTextBytes {
		return nil, fmt.Errorf("privacy.TryIt: input text exceeds maximum size of %d bytes (64 KiB)", MaxTryItTextBytes)
	}
	eng, err := NewEngine(draftCfg, extraDetectors...)
	if err != nil {
		return nil, err
	}
	sess := NewEphemeralSession(eng)
	rep := sess.Mask(ctx, text, highRiskOnly)
	restored := sess.Unmask(rep.MaskedText)
	hits := rep.Hits
	if hits == nil {
		hits = []Hit{}
	}
	summary := rep.HitsByKind
	if summary == nil {
		summary = map[string]int{}
	}
	return &TryItResult{
		Hits:          hits,
		MaskedText:    rep.MaskedText,
		RestoredText:  restored,
		SummaryByKind: summary,
	}, nil
}
