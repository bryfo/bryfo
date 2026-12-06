package sse

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	pubsubChannelPattern     = "pubsub:user:*"
	pubsubChannelPrefix      = "pubsub:user:"
	PubSubControlKickChannel = "pubsub:control:kick_user"
	backlogKeyPrefix         = "sse:backlog:"
	backlogMaxEvents         = 50
	backlogTTL               = 5 * time.Minute
	subscriberBufSize        = 128
	muxReadyWaitTimeout      = 2 * time.Second
	defaultPingInterval      = 25 * time.Second
	defaultSessionCookieName = "bryfo_session"
)

type Event struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Payload   any    `json:"payload"`
	Timestamp int64  `json:"ts"`
}

type subscriber struct {
	ch            chan string
	sessionIDHash string
	clientIP      string
	closeOnce     sync.Once
}

func (s *subscriber) close() {
	s.closeOnce.Do(func() {
		close(s.ch)
	})
}

type kickControlMessage struct {
	Op                string `json:"op,omitempty"`
	UserID            string `json:"user_id,omitempty"`
	SessionIDHash     string `json:"session_id_hash,omitempty"`
	KeepSessionIDHash string `json:"keep_session_id_hash,omitempty"`
	IP                string `json:"ip,omitempty"`
}

type Hub struct {
	rdb    *redis.Client
	logger *slog.Logger

	mu           sync.RWMutex
	subs         map[uuid.UUID]map[*subscriber]struct{}
	localBacklog map[uuid.UUID][]string

	checkerMu         sync.RWMutex
	userActiveChecker func(ctx context.Context, userID uuid.UUID) bool
	ipBlockedChecker  func(ctx context.Context, ip string) bool
	pingInterval      time.Duration

	muxMu        sync.Mutex
	muxStarted   bool
	shuttingDown bool
	cancelSub    context.CancelFunc
	readyOnce    sync.Once
	muxReady     chan struct{}
	wg           sync.WaitGroup

	shutdownCh chan struct{}
	closeOnce  sync.Once
}

func NewHub(rdb *redis.Client, logger *slog.Logger) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	return &Hub{
		rdb:          rdb,
		logger:       logger,
		subs:         make(map[uuid.UUID]map[*subscriber]struct{}),
		localBacklog: make(map[uuid.UUID][]string),
		pingInterval: defaultPingInterval,
		muxReady:     make(chan struct{}),
		shutdownCh:   make(chan struct{}),
	}
}

// SetUserActiveChecker registers a callback invoked on every SSE ping tick (25s) to verify
// that the subscriber's user account is still active. Returning false terminates the stream.
func (h *Hub) SetUserActiveChecker(fn func(ctx context.Context, userID uuid.UUID) bool) {
	if h == nil {
		return
	}
	h.checkerMu.Lock()
	h.userActiveChecker = fn
	h.checkerMu.Unlock()
}

// SetIPBlockedChecker registers an optional callback invoked on every SSE ping tick (25s) to verify
// whether the subscriber's client IP has been dynamically blocked. Returning true terminates the stream.
func (h *Hub) SetIPBlockedChecker(fn func(ctx context.Context, ip string) bool) {
	if h == nil {
		return
	}
	h.checkerMu.Lock()
	h.ipBlockedChecker = fn
	h.checkerMu.Unlock()
}

// SetPingInterval overrides the heartbeat & revalidation interval (defaults to 25s; useful for tests).
func (h *Hub) SetPingInterval(d time.Duration) {
	if h == nil || d <= 0 {
		return
	}
	h.checkerMu.Lock()
	h.pingInterval = d
	h.checkerMu.Unlock()
}

func (h *Hub) effectivePingInterval() time.Duration {
	if h == nil {
		return defaultPingInterval
	}
	h.checkerMu.RLock()
	d := h.pingInterval
	h.checkerMu.RUnlock()
	if d <= 0 {
		return defaultPingInterval
	}
	return d
}

func (h *Hub) shouldKeepAlive(ctx context.Context, userID uuid.UUID, clientIP string) bool {
	if h == nil {
		return false
	}
	h.checkerMu.RLock()
	userFn := h.userActiveChecker
	ipFn := h.ipBlockedChecker
	h.checkerMu.RUnlock()

	if userFn != nil && !userFn(ctx, userID) {
		return false
	}
	if ipFn != nil && clientIP != "" && ipFn(ctx, clientIP) {
		return false
	}
	return true
}

func channelName(userID uuid.UUID) string {
	return pubsubChannelPrefix + userID.String()
}

func backlogKey(userID uuid.UUID) string {
	return backlogKeyPrefix + userID.String()
}

// Shutdown closes the internal shutdown signal channel so all active ServeStream
// handlers terminate immediately, and stops the shared Redis PSubscribe multiplexer.
func (h *Hub) Shutdown() {
	if h == nil {
		return
	}
	h.closeOnce.Do(func() {
		close(h.shutdownCh)

		h.muxMu.Lock()
		h.shuttingDown = true
		cancel := h.cancelSub
		h.muxMu.Unlock()

		if cancel != nil {
			cancel()
		}
		h.wg.Wait()
	})
}

// SubscriberCount returns the number of active local SSE streams for a user.
func (h *Hub) SubscriberCount(userID uuid.UUID) int {
	if h == nil {
		return 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subs[userID])
}

// DisconnectUser immediately closes all active local SSE subscriber channels for userID,
// clears sse:backlog:<uid>, and broadcasts pubsub:control:kick_user so all other replicas
// synchronously terminate the user's SSE streams as well.
func (h *Hub) DisconnectUser(ctx context.Context, userID uuid.UUID) error {
	if h == nil || userID == uuid.Nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	h.disconnectLocalUser(userID)

	if h.rdb == nil {
		return nil
	}
	pipe := h.rdb.Pipeline()
	delCmd := pipe.Del(ctx, backlogKey(userID))
	pubCmd := pipe.Publish(ctx, PubSubControlKickChannel, userID.String())
	_, err := pipe.Exec(ctx)
	if pubErr := pubCmd.Err(); pubErr != nil {
		return fmt.Errorf("sse.DisconnectUser(%s): publish kick: %w", userID, pubErr)
	}
	if delErr := delCmd.Err(); delErr != nil {
		return fmt.Errorf("sse.DisconnectUser(%s): delete backlog: %w", userID, delErr)
	}
	if err != nil {
		return fmt.Errorf("sse.DisconnectUser(%s): %w", userID, err)
	}
	return nil
}

func (h *Hub) disconnectLocalUser(userID uuid.UUID) {
	if h == nil || userID == uuid.Nil {
		return
	}
	h.mu.Lock()
	set := h.subs[userID]
	delete(h.subs, userID)
	delete(h.localBacklog, userID)
	for sub := range set {
		sub.close()
	}
	h.mu.Unlock()
}

// DisconnectSession terminates all active SSE streams bound to (userID, sessionIDHash) across all replicas.
func (h *Hub) DisconnectSession(ctx context.Context, userID uuid.UUID, sessionIDHash string) error {
	sessionIDHash = strings.ToLower(strings.TrimSpace(sessionIDHash))
	if h == nil || userID == uuid.Nil || sessionIDHash == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	h.disconnectLocalSession(userID, sessionIDHash)

	if h.rdb == nil {
		return nil
	}
	raw, _ := json.Marshal(kickControlMessage{
		Op:            "session",
		UserID:        userID.String(),
		SessionIDHash: sessionIDHash,
	})
	if err := h.rdb.Publish(ctx, PubSubControlKickChannel, string(raw)).Err(); err != nil {
		return fmt.Errorf("sse.DisconnectSession(%s): publish kick: %w", userID, err)
	}
	return nil
}

// DisconnectOtherSessions terminates all active SSE streams for userID except keepSessionIDHash across all replicas.
func (h *Hub) DisconnectOtherSessions(ctx context.Context, userID uuid.UUID, keepSessionIDHash string) error {
	keepSessionIDHash = strings.ToLower(strings.TrimSpace(keepSessionIDHash))
	if h == nil || userID == uuid.Nil {
		return nil
	}
	if keepSessionIDHash == "" {
		return h.DisconnectUser(ctx, userID)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	h.disconnectLocalOtherSessions(userID, keepSessionIDHash)

	if h.rdb == nil {
		return nil
	}
	raw, _ := json.Marshal(kickControlMessage{
		Op:                "other_sessions",
		UserID:            userID.String(),
		KeepSessionIDHash: keepSessionIDHash,
	})
	if err := h.rdb.Publish(ctx, PubSubControlKickChannel, string(raw)).Err(); err != nil {
		return fmt.Errorf("sse.DisconnectOtherSessions(%s): publish kick: %w", userID, err)
	}
	return nil
}

// DisconnectIP terminates all active SSE streams originating from ip (exact IP or CIDR prefix) across all replicas.
func (h *Hub) DisconnectIP(ctx context.Context, ip string) error {
	ip = strings.TrimSpace(ip)
	if h == nil || ip == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	h.disconnectLocalIP(ip)

	if h.rdb == nil {
		return nil
	}
	raw, _ := json.Marshal(kickControlMessage{
		Op: "ip",
		IP: ip,
	})
	if err := h.rdb.Publish(ctx, PubSubControlKickChannel, string(raw)).Err(); err != nil {
		return fmt.Errorf("sse.DisconnectIP(%s): publish kick: %w", ip, err)
	}
	return nil
}

func (h *Hub) disconnectLocalSession(userID uuid.UUID, sessionIDHash string) {
	sessionIDHash = strings.ToLower(strings.TrimSpace(sessionIDHash))
	if h == nil || userID == uuid.Nil || sessionIDHash == "" {
		return
	}
	h.mu.Lock()
	if set, ok := h.subs[userID]; ok {
		for sub := range set {
			if sub.sessionIDHash == sessionIDHash {
				delete(set, sub)
				sub.close()
			}
		}
		if len(set) == 0 {
			delete(h.subs, userID)
		}
	}
	h.mu.Unlock()
}

func (h *Hub) disconnectLocalOtherSessions(userID uuid.UUID, keepSessionIDHash string) {
	keepSessionIDHash = strings.ToLower(strings.TrimSpace(keepSessionIDHash))
	if h == nil || userID == uuid.Nil {
		return
	}
	h.mu.Lock()
	if set, ok := h.subs[userID]; ok {
		for sub := range set {
			if sub.sessionIDHash != keepSessionIDHash {
				delete(set, sub)
				sub.close()
			}
		}
		if len(set) == 0 {
			delete(h.subs, userID)
		}
	}
	h.mu.Unlock()
}

func matchTargetIPOrCIDR(subIP, target string) bool {
	subIP = strings.Trim(strings.TrimSpace(subIP), "[]")
	target = strings.Trim(strings.TrimSpace(target), "[]")
	if subIP == "" || target == "" {
		return false
	}
	addr, err := netip.ParseAddr(subIP)
	if err != nil {
		return strings.EqualFold(subIP, target)
	}
	addr = addr.Unmap()
	if strings.Contains(target, "/") {
		pfx, err := netip.ParsePrefix(target)
		if err != nil {
			return false
		}
		return pfx.Masked().Contains(addr)
	}
	tAddr, err := netip.ParseAddr(target)
	if err != nil {
		return false
	}
	return addr == tAddr.Unmap()
}

func (h *Hub) disconnectLocalIP(ipOrCIDR string) {
	if h == nil || strings.TrimSpace(ipOrCIDR) == "" {
		return
	}
	h.mu.Lock()
	for uid, set := range h.subs {
		for sub := range set {
			if matchTargetIPOrCIDR(sub.clientIP, ipOrCIDR) {
				delete(set, sub)
				sub.close()
			}
		}
		if len(set) == 0 {
			delete(h.subs, uid)
		}
	}
	h.mu.Unlock()
}

func (h *Hub) isShuttingDown() bool {
	select {
	case <-h.shutdownCh:
		return true
	default:
		return false
	}
}

func (h *Hub) markMuxReady() {
	h.readyOnce.Do(func() {
		close(h.muxReady)
	})
}

func (h *Hub) ensureStarted() {
	if h.rdb == nil {
		return
	}
	h.muxMu.Lock()
	if h.shuttingDown || h.muxStarted {
		h.muxMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.cancelSub = cancel
	h.muxStarted = true
	h.wg.Add(1)
	go h.runMultiplexer(ctx)
	h.muxMu.Unlock()
}

func (h *Hub) runMultiplexer(ctx context.Context) {
	defer h.wg.Done()

	backoff := 100 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}

		pubsub := h.rdb.PSubscribe(ctx, pubsubChannelPattern, PubSubControlKickChannel)
		if _, err := pubsub.Receive(ctx); err != nil {
			_ = pubsub.Close()
			if ctx.Err() != nil || errors.Is(err, redis.ErrClosed) {
				return
			}
			h.logger.Warn("sse: psubscribe failed, retrying", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 5*time.Second {
				backoff *= 2
			}
			continue
		}

		backoff = 100 * time.Millisecond
		h.markMuxReady()

		ch := pubsub.Channel()
		loopOpen := true
		for loopOpen {
			select {
			case <-ctx.Done():
				loopOpen = false
			case msg, ok := <-ch:
				if !ok {
					loopOpen = false
					break
				}
				h.dispatchMessage(msg)
			}
		}
		_ = pubsub.Close()

		if ctx.Err() != nil {
			return
		}
		h.logger.Warn("sse: psubscribe channel closed, reconnecting")
	}
}

func parseKickUserID(payload string) (uuid.UUID, bool) {
	raw := strings.TrimSpace(payload)
	if raw == "" {
		return uuid.Nil, false
	}
	if uid, err := uuid.Parse(raw); err == nil && uid != uuid.Nil {
		return uid, true
	}
	var obj struct {
		UserID string `json:"user_id"`
	}
	if err := json.Unmarshal([]byte(raw), &obj); err == nil {
		if uid, err := uuid.Parse(strings.TrimSpace(obj.UserID)); err == nil && uid != uuid.Nil {
			return uid, true
		}
	}
	return uuid.Nil, false
}

func (h *Hub) dispatchMessage(msg *redis.Message) {
	if msg == nil {
		return
	}
	if msg.Channel == PubSubControlKickChannel {
		var ctrl kickControlMessage
		if raw := strings.TrimSpace(msg.Payload); strings.HasPrefix(raw, "{") && json.Unmarshal([]byte(raw), &ctrl) == nil && ctrl.Op != "" {
			switch ctrl.Op {
			case "session":
				if uid, err := uuid.Parse(strings.TrimSpace(ctrl.UserID)); err == nil && uid != uuid.Nil {
					h.disconnectLocalSession(uid, ctrl.SessionIDHash)
				}
				return
			case "other_sessions":
				if uid, err := uuid.Parse(strings.TrimSpace(ctrl.UserID)); err == nil && uid != uuid.Nil {
					h.disconnectLocalOtherSessions(uid, ctrl.KeepSessionIDHash)
				}
				return
			case "ip":
				h.disconnectLocalIP(ctrl.IP)
				return
			case "user":
				if uid, err := uuid.Parse(strings.TrimSpace(ctrl.UserID)); err == nil && uid != uuid.Nil {
					h.disconnectLocalUser(uid)
				}
				return
			}
		}
		if userID, ok := parseKickUserID(msg.Payload); ok {
			h.disconnectLocalUser(userID)
		}
		return
	}
	uidStr := strings.TrimPrefix(msg.Channel, pubsubChannelPrefix)
	userID, err := uuid.Parse(uidStr)
	if err != nil {
		return
	}
	var evt Event
	if err := json.Unmarshal([]byte(msg.Payload), &evt); err != nil {
		h.logger.Warn("sse: invalid event json", "err", err)
		return
	}
	h.fanOut(userID, msg.Payload)
}

func (h *Hub) fanOut(userID uuid.UUID, rawPayload string) {
	h.mu.RLock()
	set := h.subs[userID]
	for sub := range set {
		select {
		case sub.ch <- rawPayload:
		default:
			h.logger.Warn("sse: dropping event for slow subscriber", "user_id", userID)
		}
	}
	h.mu.RUnlock()
}

func normalizeClientIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(s); err == nil && host != "" {
		s = host
	}
	s = strings.Trim(s, "[]")
	if addr, err := netip.ParseAddr(s); err == nil {
		return addr.Unmap().String()
	}
	return s
}

func extractSessionHashFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	c, err := r.Cookie(defaultSessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(c.Value)))
	return hex.EncodeToString(sum[:])
}

// Subscribe registers an SSE subscriber channel for userID (backward-compatible wrapper around SubscribeWithMeta).
func (h *Hub) Subscribe(userID uuid.UUID) (<-chan string, func()) {
	return h.SubscribeWithMeta(userID, "", "")
}

// SubscribeWithMeta registers an SSE subscriber channel bound to sessionIDHash and clientIP,
// returning the receive-only event channel and an idempotent unsubscribe closure.
func (h *Hub) SubscribeWithMeta(userID uuid.UUID, sessionIDHash, clientIP string) (<-chan string, func()) {
	sub := h.subscribeWithMeta(userID, sessionIDHash, clientIP)
	var once sync.Once
	return sub.ch, func() {
		once.Do(func() {
			h.unsubscribe(userID, sub)
			sub.close()
		})
	}
}

func (h *Hub) subscribe(userID uuid.UUID) *subscriber {
	return h.subscribeWithMeta(userID, "", "")
}

func (h *Hub) subscribeWithMeta(userID uuid.UUID, sessionIDHash, clientIP string) *subscriber {
	sub := &subscriber{
		ch:            make(chan string, subscriberBufSize),
		sessionIDHash: strings.ToLower(strings.TrimSpace(sessionIDHash)),
		clientIP:      normalizeClientIP(clientIP),
	}
	h.mu.Lock()
	set := h.subs[userID]
	if set == nil {
		set = make(map[*subscriber]struct{})
		h.subs[userID] = set
	}
	set[sub] = struct{}{}
	h.mu.Unlock()
	return sub
}

func (h *Hub) unsubscribe(userID uuid.UUID, sub *subscriber) {
	h.mu.Lock()
	if set, ok := h.subs[userID]; ok {
		delete(set, sub)
		if len(set) == 0 {
			delete(h.subs, userID)
		}
	}
	h.mu.Unlock()
}

func (h *Hub) Publish(ctx context.Context, userID uuid.UUID, eventType string, payload any) error {
	return h.publish(ctx, userID, eventType, payload, uuid.NewString())
}

// PublishLive fans out without retaining sensitive payloads for reconnect replay.
func (h *Hub) PublishLive(ctx context.Context, userID uuid.UUID, eventType string, payload any) error {
	return h.publish(ctx, userID, eventType, payload, "")
}

func (h *Hub) publish(ctx context.Context, userID uuid.UUID, eventType string, payload any, replayID string) error {
	evt := Event{
		ID:        replayID,
		Type:      eventType,
		Payload:   payload,
		Timestamp: time.Now().UnixMilli(),
	}
	raw, err := json.Marshal(evt)
	if err != nil {
		return fmt.Errorf("sse.Publish(%s): marshal: %w", eventType, err)
	}
	rawStr := string(raw)
	if replayID == "" {
		if h.rdb == nil {
			h.fanOut(userID, rawStr)
		} else if err := h.rdb.Publish(ctx, channelName(userID), rawStr).Err(); err != nil {
			return fmt.Errorf("sse.PublishLive(%s): redis publish: %w", eventType, err)
		}
		return nil
	}

	if h.rdb == nil {
		h.mu.Lock()
		ring := append(h.localBacklog[userID], rawStr)
		if len(ring) > backlogMaxEvents {
			ring = ring[len(ring)-backlogMaxEvents:]
		}
		h.localBacklog[userID] = ring
		h.mu.Unlock()
		h.fanOut(userID, rawStr)
		return nil
	}

	pipe := h.rdb.Pipeline()
	key := backlogKey(userID)
	pipe.RPush(ctx, key, rawStr)
	pipe.LTrim(ctx, key, -backlogMaxEvents, -1)
	pipe.Expire(ctx, key, backlogTTL)
	pubCmd := pipe.Publish(ctx, channelName(userID), rawStr)

	_, pipeErr := pipe.Exec(ctx)
	if pubErr := pubCmd.Err(); pubErr != nil {
		return fmt.Errorf("sse.Publish(%s): redis publish: %w", eventType, pubErr)
	}
	if pipeErr != nil {
		h.logger.Warn("sse: failed to update backlog", "user_id", userID, "event_type", eventType, "err", pipeErr)
	}
	return nil
}

func (h *Hub) backlogAfter(ctx context.Context, userID uuid.UUID, lastEventID string) []Event {
	var rawItems []string
	if h.rdb == nil {
		h.mu.RLock()
		if ring := h.localBacklog[userID]; len(ring) > 0 {
			rawItems = make([]string, len(ring))
			copy(rawItems, ring)
		}
		h.mu.RUnlock()
	} else {
		items, err := h.rdb.LRange(ctx, backlogKey(userID), 0, -1).Result()
		if err != nil {
			h.logger.Warn("sse: read backlog failed", "user_id", userID, "err", err)
			return nil
		}
		rawItems = items
	}

	if len(rawItems) == 0 {
		return nil
	}

	events := make([]Event, 0, len(rawItems))
	matchIdx := -1
	for _, raw := range rawItems {
		var evt Event
		if err := json.Unmarshal([]byte(raw), &evt); err != nil {
			continue
		}
		idx := len(events)
		events = append(events, evt)
		if evt.ID == lastEventID {
			matchIdx = idx
		}
	}
	if matchIdx < 0 || matchIdx+1 >= len(events) {
		return nil
	}
	return events[matchIdx+1:]
}

func (h *Hub) ServeStream(w http.ResponseWriter, r *http.Request, userID uuid.UUID) {
	var sidHash, clientIP string
	if r != nil {
		sidHash = extractSessionHashFromRequest(r)
		clientIP = normalizeClientIP(r.RemoteAddr)
	}
	h.ServeStreamWithMeta(w, r, userID, sidHash, clientIP)
}

func writeSSEJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":  code,
		"error": msg,
	})
}

// ServeStreamWithMeta streams SSE events while binding the connection to sessionIDHash and clientIP
// and re-checking account/IP status on every heartbeat tick.
func (h *Hub) ServeStreamWithMeta(w http.ResponseWriter, r *http.Request, userID uuid.UUID, sessionIDHash, clientIP string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeSSEJSONError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "streaming unsupported")
		return
	}

	if h.isShuttingDown() {
		writeSSEJSONError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "server shutting down")
		return
	}

	if sessionIDHash == "" && r != nil {
		sessionIDHash = extractSessionHashFromRequest(r)
	}
	if clientIP == "" && r != nil {
		clientIP = normalizeClientIP(r.RemoteAddr)
	} else {
		clientIP = normalizeClientIP(clientIP)
	}

	if h.rdb != nil {
		h.ensureStarted()
		select {
		case <-h.muxReady:
		case <-r.Context().Done():
			return
		case <-h.shutdownCh:
			writeSSEJSONError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "server shutting down")
			return
		case <-time.After(muxReadyWaitTimeout):
		}
	}

	sub := h.subscribeWithMeta(userID, sessionIDHash, clientIP)
	defer h.unsubscribe(userID, sub)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	_, _ = fmt.Fprintf(w, "event: connected\ndata: {\"ok\":true}\n\n")
	flusher.Flush()

	var replayedIDs map[string]struct{}
	if lastEventID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastEventID != "" {
		missed := h.backlogAfter(r.Context(), userID, lastEventID)
		if len(missed) > 0 {
			replayedIDs = make(map[string]struct{}, len(missed))
			for _, evt := range missed {
				raw, err := json.Marshal(evt)
				if err != nil {
					continue
				}
				replayedIDs[evt.ID] = struct{}{}
				_, _ = fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", evt.ID, evt.Type, raw)
			}
			flusher.Flush()
		}
	}

	ticker := time.NewTicker(h.effectivePingInterval())
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-h.shutdownCh:
			return
		case <-ticker.C:
			checkCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			alive := h.shouldKeepAlive(checkCtx, userID, sub.clientIP)
			cancel()
			if !alive {
				return
			}
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case raw, open := <-sub.ch:
			if !open {
				return
			}
			var evt Event
			if err := json.Unmarshal([]byte(raw), &evt); err != nil {
				h.logger.Warn("sse: invalid event json", "err", err)
				continue
			}
			if len(replayedIDs) > 0 {
				if _, seen := replayedIDs[evt.ID]; seen {
					delete(replayedIDs, evt.ID)
					continue
				}
			}
			if evt.ID != "" {
				_, _ = fmt.Fprintf(w, "id: %s\n", evt.ID)
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, raw)
			flusher.Flush()
		}
	}
}
