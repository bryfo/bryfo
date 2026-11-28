package mail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bryfo/internal/settings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	idleInitialBackoff       = 5 * time.Second
	idleMaxBackoff           = 2 * time.Minute
	idleHealthyResetDuration = 60 * time.Second
	idleRenewInterval        = 25 * time.Minute // RFC 2177 requires <= 29 minutes
	idleDoneTimeout          = 10 * time.Second

	IDLEControlChannel     = "control:idle:events"
	OpsIDLEActiveCountKey  = "ops:idle:active_count"
	idleActiveHeartbeatTTL = 90 * time.Second
	idleHeartbeatInterval  = 30 * time.Second
)

var (
	errStopIDLE           = errors.New("stop idle loop")
	errIDLERenewReconnect = errors.New("idle renew connection closed")
)

func isExpectedIDLEClosedError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, net.ErrClosed) || errors.Is(err, context.Canceled) || errors.Is(err, errIDLERenewReconnect) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "use of closed network connection")
}

type IDLEControlEvent struct {
	Action    string    `json:"action"` // watch | stop | sync
	UserID    uuid.UUID `json:"user_id"`
	AccountID uuid.UUID `json:"account_id"`
}

// PublishIDLEControl 通过 Redis Pub/Sub 通知 Worker 中的 IDLEManager 动态启停账号长连接。
func PublishIDLEControl(ctx context.Context, rdb *redis.Client, action string, userID, accountID uuid.UUID) error {
	if rdb == nil || accountID == uuid.Nil {
		return nil
	}
	raw, err := json.Marshal(IDLEControlEvent{
		Action:    action,
		UserID:    userID,
		AccountID: accountID,
	})
	if err != nil {
		return err
	}
	return rdb.Publish(ctx, IDLEControlChannel, raw).Err()
}

// IDLEManager 为每个活跃邮箱维护一条独立 IMAP IDLE 长连接，断线指数退避重连，
// 健康连接持续超过 60s 后自动重置退避，并按 RFC 2177 每 25 分钟发送 DONE 续期防止半开连接僵死。
type IDLEManager struct {
	svc      *Service
	notifier SyncNotifier
	logger   *slog.Logger

	initialBackoff time.Duration
	maxBackoff     time.Duration
	healthyReset   time.Duration
	renewInterval  time.Duration

	// Cloud 模式活跃分级调度配置（self_hosted 下默认关闭，保持全账号常驻 IDLE）
	rdb                 *redis.Client
	cloudTiered         bool
	activeWindow        time.Duration
	offlinePollInterval time.Duration
	lastOfflinePoll     map[uuid.UUID]time.Time

	activeCount atomic.Int32

	mu      sync.Mutex
	rootCtx context.Context
	stopped bool
	cancels map[uuid.UUID]context.CancelFunc
	wg      sync.WaitGroup
}

func NewIDLEManager(svc *Service, notifier SyncNotifier, logger *slog.Logger) *IDLEManager {
	var rdb *redis.Client
	if svc != nil {
		rdb = svc.rdb
	}
	return &IDLEManager{
		svc:             svc,
		notifier:        notifier,
		logger:          logger,
		rdb:             rdb,
		initialBackoff:  idleInitialBackoff,
		maxBackoff:      idleMaxBackoff,
		healthyReset:    idleHealthyResetDuration,
		renewInterval:   idleRenewInterval,
		cancels:         make(map[uuid.UUID]context.CancelFunc),
		lastOfflinePoll: make(map[uuid.UUID]time.Time),
	}
}

// SetRedis sets the Redis client used for Pub/Sub lifecycle control and active connection heartbeats.
func (m *IDLEManager) SetRedis(rdb *redis.Client) {
	m.mu.Lock()
	m.rdb = rdb
	m.mu.Unlock()
}

// ConfigureCloudTiering 在 DEPLOYMENT_MODE=cloud 下启用活跃分级 IDLE 调度：
// 活跃用户保持长连接 IDLE，离线超阈值的用户自动释放长连接改为周期轮询。
func (m *IDLEManager) ConfigureCloudTiering(rdb *redis.Client, enabled bool, activeWindow, offlinePollInterval time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rdb != nil {
		m.rdb = rdb
	}
	m.cloudTiered = enabled
	if activeWindow <= 0 {
		activeWindow = 30 * time.Minute
	}
	if offlinePollInterval <= 0 {
		offlinePollInterval = 15 * time.Minute
	}
	m.activeWindow = activeWindow
	m.offlinePollInterval = offlinePollInterval
}

func (m *IDLEManager) isUserActiveForIDLE(ctx context.Context, userID uuid.UUID) bool {
	m.mu.Lock()
	tiered := m.cloudTiered
	rdb := m.rdb
	m.mu.Unlock()
	if !tiered || rdb == nil {
		return true
	}
	n, err := rdb.Exists(ctx, "user:active:"+userID.String()).Result()
	if err != nil {
		// Redis 瞬时不可用时保守放行
		return true
	}
	return n > 0
}

// ActiveCount returns the number of currently active IMAP IDLE connections.
func (m *IDLEManager) ActiveCount() int {
	return int(m.activeCount.Load())
}

func (m *IDLEManager) publishActiveCountHeartbeat(ctx context.Context) {
	m.mu.Lock()
	rdb := m.rdb
	m.mu.Unlock()
	if rdb == nil {
		return
	}
	_ = rdb.Set(ctx, OpsIDLEActiveCountKey, m.ActiveCount(), idleActiveHeartbeatTTL).Err()
}

func (m *IDLEManager) Start(ctx context.Context) error {
	m.mu.Lock()
	m.rootCtx = ctx
	m.stopped = false
	tiered := m.cloudTiered
	rdb := m.rdb
	m.mu.Unlock()

	accounts, err := m.svc.ListAllActiveAccounts(ctx)
	if err != nil {
		return err
	}
	for _, acc := range accounts {
		if !tiered || m.isUserActiveForIDLE(ctx, acc.UserID) {
			m.WatchAccount(acc)
		}
	}

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.runReconciler(ctx)
	}()

	if rdb != nil {
		m.publishActiveCountHeartbeat(ctx)
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.runActiveCountHeartbeat(ctx)
		}()
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.runControlLoop(ctx)
		}()
	}
	return nil
}

func (m *IDLEManager) runActiveCountHeartbeat(ctx context.Context) {
	ticker := time.NewTicker(idleHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.publishActiveCountHeartbeat(ctx)
		}
	}
}

func (m *IDLEManager) runControlLoop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		rdb := m.rdb
		m.mu.Unlock()
		if rdb == nil {
			return
		}

		sub := rdb.Subscribe(ctx, IDLEControlChannel)
		ch := sub.Channel()
		closedCleanly := false
		for !closedCleanly {
			select {
			case <-ctx.Done():
				_ = sub.Close()
				return
			case msg, ok := <-ch:
				if !ok {
					closedCleanly = true
					break
				}
				m.handleControlMessage(ctx, msg.Payload)
			}
		}
		_ = sub.Close()
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (m *IDLEManager) handleControlMessage(ctx context.Context, payload string) {
	var evt IDLEControlEvent
	if err := json.Unmarshal([]byte(payload), &evt); err != nil {
		return
	}
	switch evt.Action {
	case "stop":
		m.StopAccount(evt.AccountID)
	case "watch":
		if m.svc == nil || evt.AccountID == uuid.Nil {
			return
		}
		acc, _, err := m.svc.GetAccountWithSecret(ctx, evt.UserID, evt.AccountID)
		if err != nil {
			m.StopAccount(evt.AccountID)
			return
		}
		if acc.SyncStatus == "paused" || acc.SyncStatus == "auth_required" {
			m.StopAccount(evt.AccountID)
			return
		}
		if m.isUserActiveForIDLE(ctx, acc.UserID) {
			m.WatchAccount(*acc)
		} else {
			m.StopAccount(evt.AccountID)
		}
	case "sync":
		if m.notifier != nil && evt.UserID != uuid.Nil && evt.AccountID != uuid.Nil {
			_ = m.notifier.EnqueueSync(ctx, evt.UserID, evt.AccountID)
		}
	}
}

func (m *IDLEManager) runReconciler(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.reconcileTieredOnce(ctx)
		}
	}
}

func (m *IDLEManager) reconcileTieredOnce(ctx context.Context) {
	accounts, err := m.svc.ListAllActiveAccounts(ctx)
	if err != nil {
		return
	}
	activeSet := make(map[uuid.UUID]struct{}, len(accounts))
	for _, acc := range accounts {
		activeSet[acc.ID] = struct{}{}
	}

	// 清理已删除、已暂停或 auth_required 账号的 goroutine 与 map 状态，防内存泄漏
	m.mu.Lock()
	for id, cancel := range m.cancels {
		if _, ok := activeSet[id]; !ok {
			cancel()
			delete(m.cancels, id)
		}
	}
	for id := range m.lastOfflinePoll {
		if _, ok := activeSet[id]; !ok {
			delete(m.lastOfflinePoll, id)
		}
	}
	tiered := m.cloudTiered
	pollEvery := m.offlinePollInterval
	m.mu.Unlock()

	if m.svc != nil && m.svc.settingsStore != nil {
		var seed settings.ObservabilitySeed
		if m.svc.oauthCfg != nil {
			seed = settings.ObservabilitySeed{
				LogLevel:                       m.svc.oauthCfg.LogLevel,
				SentryDSN:                      m.svc.oauthCfg.SentryDSN,
				MetricsToken:                   m.svc.oauthCfg.MetricsToken,
				IDLEActiveWindowMinutes:        m.svc.oauthCfg.IDLEActiveWindowMinutes,
				IDLEOfflinePollIntervalMinutes: m.svc.oauthCfg.IDLEOfflinePollIntervalMinutes,
			}
		}
		if obs, err := m.svc.settingsStore.ResolveObservabilityConfig(ctx, seed); err == nil && obs.IDLEOfflinePollIntervalMinutes > 0 {
			pollEvery = time.Duration(obs.IDLEOfflinePollIntervalMinutes) * time.Minute
		}
	}

	now := time.Now().UTC()
	for _, acc := range accounts {
		active := !tiered || m.isUserActiveForIDLE(ctx, acc.UserID)
		m.mu.Lock()
		_, watching := m.cancels[acc.ID]
		lastPoll := m.lastOfflinePoll[acc.ID]
		m.mu.Unlock()

		if active {
			if !watching {
				m.WatchAccount(acc)
			}
			continue
		}
		if watching {
			m.StopAccount(acc.ID)
		}
		if m.notifier != nil && (lastPoll.IsZero() || now.Sub(lastPoll) >= pollEvery) {
			_ = m.notifier.EnqueueSync(ctx, acc.UserID, acc.ID)
			m.mu.Lock()
			m.lastOfflinePoll[acc.ID] = now
			m.mu.Unlock()
		}
	}
}

func (m *IDLEManager) WatchAccount(acc Account) {
	m.mu.Lock()
	if m.stopped || m.rootCtx == nil || m.rootCtx.Err() != nil {
		m.mu.Unlock()
		return
	}
	if prev, ok := m.cancels[acc.ID]; ok {
		prev()
	}
	ctx, cancel := context.WithCancel(m.rootCtx)
	m.cancels[acc.ID] = cancel
	m.wg.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.wg.Done()
		m.runLoop(ctx, acc.UserID, acc.ID, acc.Email)
	}()
}

func (m *IDLEManager) StopAccount(accountID uuid.UUID) {
	m.mu.Lock()
	if cancel, ok := m.cancels[accountID]; ok {
		cancel()
		delete(m.cancels, accountID)
	}
	delete(m.lastOfflinePoll, accountID)
	m.mu.Unlock()
}

func (m *IDLEManager) StopAll() {
	m.mu.Lock()
	m.stopped = true
	for id, cancel := range m.cancels {
		cancel()
		delete(m.cancels, id)
	}
	for id := range m.lastOfflinePoll {
		delete(m.lastOfflinePoll, id)
	}
	rdb := m.rdb
	m.mu.Unlock()
	m.wg.Wait()
	if rdb != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = rdb.Set(ctx, OpsIDLEActiveCountKey, 0, idleActiveHeartbeatTTL).Err()
		cancel()
	}
}

func nextIDLEBackoff(current, initial, maxBackoff, sessionDuration, healthyThreshold time.Duration) time.Duration {
	if sessionDuration >= healthyThreshold {
		return initial
	}
	next := current * 2
	if next > maxBackoff {
		return maxBackoff
	}
	if next < initial {
		return initial
	}
	return next
}

func (m *IDLEManager) runLoop(ctx context.Context, userID, accountID uuid.UUID, email string) {
	backoff := m.initialBackoff
	if backoff <= 0 {
		backoff = idleInitialBackoff
	}
	for {
		if ctx.Err() != nil {
			return
		}
		startedAt := time.Now()
		err := m.idleOnce(ctx, userID, accountID, email)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errStopIDLE) {
			m.StopAccount(accountID)
			return
		}
		if isExpectedIDLEClosedError(err) {
			backoff = m.initialBackoff
			if backoff <= 0 {
				backoff = idleInitialBackoff
			}
			if m.logger != nil {
				m.logger.Debug("imap idle closed during renewal/control, reconnecting", "email", email)
			}
			continue
		}
		sessionDuration := time.Since(startedAt)
		if sessionDuration >= m.healthyReset {
			backoff = m.initialBackoff
		}
		if m.logger != nil {
			m.logger.Warn("imap idle disconnected, scheduling reconnect",
				"email", email,
				"session_duration", sessionDuration.Round(time.Second),
				"backoff", backoff,
				"err", err,
			)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = nextIDLEBackoff(backoff, m.initialBackoff, m.maxBackoff, sessionDuration, m.healthyReset)
	}
}

func (m *IDLEManager) idleOnce(ctx context.Context, userID, accountID uuid.UUID, email string) error {
	acc, sec, err := m.svc.GetAccountWithSecret(ctx, userID, accountID)
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrUserDisabled) {
			return errStopIDLE
		}
		return err
	}
	if acc.SyncStatus == "paused" || acc.SyncStatus == "auth_required" {
		return errStopIDLE
	}
	token, err := m.svc.resolveValidSecret(ctx, acc, sec)
	if err != nil {
		return errStopIDLE
	}

	notifyCh := make(chan struct{}, 1)
	handler := &imapclient.UnilateralDataHandler{
		Mailbox: func(_ *imapclient.UnilateralDataMailbox) {
			select {
			case notifyCh <- struct{}{}:
			default:
			}
		},
	}

	c, err := m.svc.DialAccountIMAP(ctx, acc, token, handler)
	if err != nil {
		return err
	}
	defer func() {
		_ = c.Close()
	}()

	if _, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		return err
	}

	m.activeCount.Add(1)
	m.publishActiveCountHeartbeat(ctx)
	defer func() {
		m.activeCount.Add(-1)
		m.publishActiveCountHeartbeat(context.Background())
	}()

	// 启动后先触发一次增量同步，补齐断线期间的新信
	if m.notifier != nil {
		_ = m.notifier.EnqueueSync(ctx, userID, accountID)
	}

	fallbackTicker := time.NewTicker(5 * time.Minute)
	defer fallbackTicker.Stop()

	renewInterval := m.renewInterval
	if renewInterval <= 0 {
		renewInterval = idleRenewInterval
	}
	renewTicker := time.NewTicker(renewInterval)
	defer renewTicker.Stop()

	for {
		idleCmd, err := c.Idle()
		if err != nil {
			// 服务端不支持 IDLE 时退化为 2 分钟定时轮询
			if m.logger != nil {
				m.logger.Info("imap server does not support IDLE, falling back to polling", "email", email)
			}
			ticker := time.NewTicker(2 * time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-ticker.C:
					if err := c.Noop().Wait(); err != nil {
						return err
					}
					if m.notifier != nil {
						_ = m.notifier.EnqueueSync(ctx, userID, accountID)
					}
				}
			}
		}

		doneCh := make(chan error, 1)
		go func() {
			doneCh <- idleCmd.Wait()
		}()

		renewed := false
		for !renewed {
			select {
			case <-ctx.Done():
				_ = idleCmd.Close()
				return ctx.Err()
			case err := <-doneCh:
				return err
			case <-notifyCh:
				if m.notifier != nil {
					_ = m.notifier.EnqueueSync(ctx, userID, accountID)
				}
			case <-fallbackTicker.C:
				if m.notifier != nil {
					_ = m.notifier.EnqueueSync(ctx, userID, accountID)
				}
			case <-renewTicker.C:
				// RFC 2177 §3: send DONE before 29 minutes and re-issue IDLE to keep NAT/server healthy.
				if err := idleCmd.Close(); err != nil {
					if isExpectedIDLEClosedError(err) {
						return errIDLERenewReconnect
					}
					return fmt.Errorf("idle renew DONE failed: %w", err)
				}
				select {
				case err := <-doneCh:
					if err != nil {
						if isExpectedIDLEClosedError(err) {
							return errIDLERenewReconnect
						}
						return fmt.Errorf("idle renew wait failed: %w", err)
					}
				case <-time.After(idleDoneTimeout):
					_ = c.Close()
					return errIDLERenewReconnect
				case <-ctx.Done():
					return ctx.Err()
				}
				if err := c.Noop().Wait(); err != nil {
					if isExpectedIDLEClosedError(err) {
						return errIDLERenewReconnect
					}
					return fmt.Errorf("idle renew NOOP failed: %w", err)
				}
				if m.logger != nil {
					m.logger.Debug("imap idle renewed cleanly", "email", email)
				}
				renewed = true
			}
		}
	}
}
