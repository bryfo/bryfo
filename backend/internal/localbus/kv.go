package localbus

import (
	"sync"
	"time"
)

const (
	defaultMaxKeys       = 16384
	defaultSweepInterval = 2 * time.Minute
)

type kvEntry struct {
	val       []byte
	expiresAt time.Time
}

type hashEntry struct {
	fields    map[string]string
	expiresAt time.Time
}

// KV is a thread-safe, bounded, TTL-aware in-memory key-value, lock, and hash store.
// It replaces Redis/Valkey short-lived state (sessions, OAuth state, sync locks, and
// AES-256-GCM encrypted privacy session maps) in single-process DEPLOYMENT_MODE=local.
type KV struct {
	mu      sync.Mutex
	maxKeys int
	items   map[string]kvEntry
	hashes  map[string]hashEntry
}

// NewKV creates a new bounded in-memory TTL store.
func NewKV() *KV {
	return NewKVWithLimit(defaultMaxKeys)
}

// NewKVWithLimit creates a new in-memory TTL store with a custom maximum entry limit.
func NewKVWithLimit(maxKeys int) *KV {
	if maxKeys <= 0 {
		maxKeys = defaultMaxKeys
	}
	return &KV{
		maxKeys: maxKeys,
		items:   make(map[string]kvEntry),
		hashes:  make(map[string]hashEntry),
	}
}

// StartSweeper periodically removes expired entries until stopCh is closed.
func (k *KV) StartSweeper(stopCh <-chan struct{}) {
	if k == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(defaultSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				k.SweepExpired()
			}
		}
	}()
}

// SweepExpired removes all expired scalar and hash keys immediately.
func (k *KV) SweepExpired() {
	if k == nil {
		return
	}
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	for key, ent := range k.items {
		if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
			delete(k.items, key)
		}
	}
	for key, ent := range k.hashes {
		if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
			delete(k.hashes, key)
		}
	}
}

func (k *KV) evictIfNeededLocked(now time.Time) {
	if len(k.items)+len(k.hashes) < k.maxKeys {
		return
	}
	for key, ent := range k.items {
		if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
			delete(k.items, key)
		}
	}
	for key, ent := range k.hashes {
		if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
			delete(k.hashes, key)
		}
	}
	if len(k.items)+len(k.hashes) < k.maxKeys {
		return
	}
	var oldestKey string
	var oldestExp time.Time
	oldestIsHash := false
	for key, ent := range k.items {
		if oldestKey == "" || (!ent.expiresAt.IsZero() && (oldestExp.IsZero() || ent.expiresAt.Before(oldestExp))) {
			oldestKey = key
			oldestExp = ent.expiresAt
			oldestIsHash = false
		}
	}
	for key, ent := range k.hashes {
		if oldestKey == "" || (!ent.expiresAt.IsZero() && (oldestExp.IsZero() || ent.expiresAt.Before(oldestExp))) {
			oldestKey = key
			oldestExp = ent.expiresAt
			oldestIsHash = true
		}
	}
	if oldestKey != "" {
		if oldestIsHash {
			delete(k.hashes, oldestKey)
		} else {
			delete(k.items, oldestKey)
		}
	}
}

// Set stores a copy of val under key with the given TTL (<=0 means no expiry).
func (k *KV) Set(key string, val []byte, ttl time.Duration) {
	if k == nil || key == "" {
		return
	}
	now := time.Now()
	var exp time.Time
	if ttl > 0 {
		exp = now.Add(ttl)
	}
	cp := make([]byte, len(val))
	copy(cp, val)

	k.mu.Lock()
	if _, exists := k.items[key]; !exists {
		k.evictIfNeededLocked(now)
	}
	k.items[key] = kvEntry{val: cp, expiresAt: exp}
	k.mu.Unlock()
}

// Get retrieves a copy of the bytes stored under key if present and unexpired.
func (k *KV) Get(key string) ([]byte, bool) {
	if k == nil || key == "" {
		return nil, false
	}
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	ent, ok := k.items[key]
	if !ok {
		return nil, false
	}
	if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
		delete(k.items, key)
		return nil, false
	}
	cp := make([]byte, len(ent.val))
	copy(cp, ent.val)
	return cp, true
}

// GetDel atomically retrieves and deletes key if present and unexpired.
func (k *KV) GetDel(key string) ([]byte, bool) {
	if k == nil || key == "" {
		return nil, false
	}
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	ent, ok := k.items[key]
	if !ok {
		return nil, false
	}
	delete(k.items, key)
	if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
		return nil, false
	}
	cp := make([]byte, len(ent.val))
	copy(cp, ent.val)
	return cp, true
}

// Expire updates the TTL of an existing scalar or hash key.
func (k *KV) Expire(key string, ttl time.Duration) bool {
	if k == nil || key == "" {
		return false
	}
	now := time.Now()
	var exp time.Time
	if ttl > 0 {
		exp = now.Add(ttl)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if ent, ok := k.items[key]; ok {
		if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
			delete(k.items, key)
			return false
		}
		ent.expiresAt = exp
		k.items[key] = ent
		return true
	}
	if ent, ok := k.hashes[key]; ok {
		if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
			delete(k.hashes, key)
			return false
		}
		ent.expiresAt = exp
		k.hashes[key] = ent
		return true
	}
	return false
}

// SetNX stores key only if it does not exist or has already expired.
func (k *KV) SetNX(key string, val []byte, ttl time.Duration) bool {
	if k == nil || key == "" {
		return false
	}
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	if ent, ok := k.items[key]; ok && (ent.expiresAt.IsZero() || now.Before(ent.expiresAt)) {
		return false
	}
	k.evictIfNeededLocked(now)
	var exp time.Time
	if ttl > 0 {
		exp = now.Add(ttl)
	}
	cp := make([]byte, len(val))
	copy(cp, val)
	k.items[key] = kvEntry{val: cp, expiresAt: exp}
	return true
}

// CompareAndDelete deletes key only when its current unexpired value equals expected.
func (k *KV) CompareAndDelete(key string, expected []byte) bool {
	if k == nil || key == "" {
		return false
	}
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	ent, ok := k.items[key]
	if !ok {
		return false
	}
	if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
		delete(k.items, key)
		return false
	}
	if string(ent.val) != string(expected) {
		return false
	}
	delete(k.items, key)
	return true
}

// Del removes one or more scalar or hash keys.
func (k *KV) Del(keys ...string) {
	if k == nil || len(keys) == 0 {
		return
	}
	k.mu.Lock()
	for _, key := range keys {
		delete(k.items, key)
		delete(k.hashes, key)
	}
	k.mu.Unlock()
}

// HSetNX sets field inside the hash stored at key only if field does not already exist,
// and refreshes the hash TTL when ttl > 0.
func (k *KV) HSetNX(key, field, val string, ttl time.Duration) bool {
	if k == nil || key == "" || field == "" {
		return false
	}
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	ent, ok := k.hashes[key]
	if !ok || (!ent.expiresAt.IsZero() && !now.Before(ent.expiresAt)) {
		if !ok {
			k.evictIfNeededLocked(now)
		}
		ent = hashEntry{fields: make(map[string]string)}
	}
	inserted := false
	if _, exists := ent.fields[field]; !exists {
		ent.fields[field] = val
		inserted = true
	}
	if ttl > 0 {
		ent.expiresAt = now.Add(ttl)
	}
	k.hashes[key] = ent
	return inserted
}

// HGetAll returns a shallow copy of all fields stored in hash key, or nil if absent/expired.
func (k *KV) HGetAll(key string) map[string]string {
	if k == nil || key == "" {
		return nil
	}
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	ent, ok := k.hashes[key]
	if !ok {
		return nil
	}
	if !ent.expiresAt.IsZero() && !now.Before(ent.expiresAt) {
		delete(k.hashes, key)
		return nil
	}
	out := make(map[string]string, len(ent.fields))
	for fk, fv := range ent.fields {
		out[fk] = fv
	}
	return out
}
