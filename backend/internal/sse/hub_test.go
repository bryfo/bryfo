package sse

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// sseFrame represents a single parsed Server-Sent Events frame.
type sseFrame struct {
	ID    string
	Event string
	Data  string
}

func readSSEFrames(ctx context.Context, body io.Reader) <-chan sseFrame {
	ch := make(chan sseFrame, 64)
	go func() {
		defer close(ch)
		scanner := bufio.NewScanner(body)
		// Allow larger JSON event payloads in tests.
		scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
		var cur sseFrame
		hasField := false
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if hasField {
					select {
					case ch <- cur:
					case <-ctx.Done():
						return
					}
					cur = sseFrame{}
					hasField = false
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			switch {
			case strings.HasPrefix(line, "id:"):
				cur.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
				hasField = true
			case strings.HasPrefix(line, "event:"):
				cur.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				hasField = true
			case strings.HasPrefix(line, "data:"):
				cur.Data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				hasField = true
			}
		}
	}()
	return ch
}

func waitForFrame(t *testing.T, ch <-chan sseFrame, timeout time.Duration) sseFrame {
	t.Helper()
	select {
	case f, ok := <-ch:
		if !ok {
			t.Fatal("SSE stream closed unexpectedly while waiting for frame")
		}
		return f
	case <-time.After(timeout):
		t.Fatalf("timed out after %v waiting for SSE frame", timeout)
		return sseFrame{}
	}
}

func waitForPatternSubscriberCount(t *testing.T, broker *pubsubMiniRedis, pattern string, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if broker.PatternSubscriberCount(pattern) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("pattern subscriber count for %q = %d, want %d after %v", pattern, broker.PatternSubscriberCount(pattern), want, timeout)
}

func waitForHubSubscribers(t *testing.T, hub *Hub, userID uuid.UUID, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if hub.SubscriberCount(userID) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("hub subscriber count for %s = %d, want %d after %v", userID, hub.SubscriberCount(userID), want, timeout)
}

func TestHubPublishAndCustomEventFormats(t *testing.T) {
	rdb, broker, cleanup := startPubSubMiniRedis(t)
	defer cleanup()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := NewHub(rdb, logger)
	defer hub.Shutdown()
	userID := uuid.New()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeStream(w, r, userID)
	}))
	defer ts.Close()

	streamCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, ts.URL, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("connect stream: %v", err)
	}
	defer resp.Body.Close()

	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache, no-transform" {
		t.Fatalf("Cache-Control = %q, want no-cache, no-transform", got)
	}
	if got := resp.Header.Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", got)
	}

	frames := readSSEFrames(streamCtx, resp.Body)

	// Initial handshake frame
	connected := waitForFrame(t, frames, 2*time.Second)
	if connected.Event != "connected" || connected.Data != `{"ok":true}` {
		t.Fatalf("unexpected connected frame: %+v", connected)
	}
	waitForPatternSubscriberCount(t, broker, pubsubChannelPattern, 1, 2*time.Second)
	waitForHubSubscribers(t, hub, userID, 1, 2*time.Second)

	events := []struct {
		eventType string
		payload   map[string]any
	}{
		{
			eventType: "ai.classify_progress",
			payload:   map[string]any{"running": true, "done": float64(12), "total": float64(50)},
		},
		{
			eventType: "mail.new",
			payload:   map[string]any{"account_id": uuid.NewString(), "thread_id": uuid.NewString(), "subject": "Invoice Ready"},
		},
		{
			eventType: "mcp.pending",
			payload:   map[string]any{"action_id": uuid.NewString(), "tool_name": "send_email", "status": "pending"},
		},
	}

	for _, tc := range events {
		if err := hub.Publish(context.Background(), userID, tc.eventType, tc.payload); err != nil {
			t.Fatalf("Publish(%s): %v", tc.eventType, err)
		}
		frame := waitForFrame(t, frames, 2*time.Second)
		if frame.Event != tc.eventType {
			t.Fatalf("frame.Event = %q, want %q", frame.Event, tc.eventType)
		}
		if frame.ID == "" {
			t.Fatalf("frame.ID is empty for event %q", tc.eventType)
		}

		var decoded struct {
			ID        string         `json:"id"`
			Type      string         `json:"type"`
			Payload   map[string]any `json:"payload"`
			Timestamp int64          `json:"ts"`
		}
		if err := json.Unmarshal([]byte(frame.Data), &decoded); err != nil {
			t.Fatalf("unmarshal frame data for %q: %v (raw=%s)", tc.eventType, err, frame.Data)
		}
		if decoded.ID != frame.ID {
			t.Errorf("decoded.ID = %q, want %q", decoded.ID, frame.ID)
		}
		if decoded.Type != tc.eventType {
			t.Errorf("decoded.Type = %q, want %q", decoded.Type, tc.eventType)
		}
		if decoded.Timestamp <= 0 {
			t.Errorf("decoded.Timestamp = %d, want > 0", decoded.Timestamp)
		}
		for k, wantVal := range tc.payload {
			if decoded.Payload[k] != wantVal {
				t.Errorf("event %q payload[%q] = %#v, want %#v", tc.eventType, k, decoded.Payload[k], wantVal)
			}
		}
	}
}

func TestHubStrictUserIsolation(t *testing.T) {
	rdb, broker, cleanup := startPubSubMiniRedis(t)
	defer cleanup()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := NewHub(rdb, logger)
	defer hub.Shutdown()
	userA := uuid.New()
	userB := uuid.New()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, err := uuid.Parse(r.URL.Query().Get("uid"))
		if err != nil {
			http.Error(w, "bad uid", http.StatusBadRequest)
			return
		}
		hub.ServeStream(w, r, uid)
	}))
	defer ts.Close()

	ctxA, cancelA := context.WithCancel(context.Background())
	defer cancelA()
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()

	reqA, _ := http.NewRequestWithContext(ctxA, http.MethodGet, ts.URL+"?uid="+userA.String(), nil)
	respA, err := ts.Client().Do(reqA)
	if err != nil {
		t.Fatalf("connect userA: %v", err)
	}
	defer respA.Body.Close()

	reqB, _ := http.NewRequestWithContext(ctxB, http.MethodGet, ts.URL+"?uid="+userB.String(), nil)
	respB, err := ts.Client().Do(reqB)
	if err != nil {
		t.Fatalf("connect userB: %v", err)
	}
	defer respB.Body.Close()

	framesA := readSSEFrames(ctxA, respA.Body)
	framesB := readSSEFrames(ctxB, respB.Body)

	if f := waitForFrame(t, framesA, 2*time.Second); f.Event != "connected" {
		t.Fatalf("userA expected connected, got %+v", f)
	}
	if f := waitForFrame(t, framesB, 2*time.Second); f.Event != "connected" {
		t.Fatalf("userB expected connected, got %+v", f)
	}
	waitForPatternSubscriberCount(t, broker, pubsubChannelPattern, 1, 2*time.Second)
	waitForHubSubscribers(t, hub, userA, 1, 2*time.Second)
	waitForHubSubscribers(t, hub, userB, 1, 2*time.Second)

	// Publish private events exclusively to User B.
	if err := hub.Publish(context.Background(), userB, "mail.new", map[string]any{"secret": "user-b-private-mail"}); err != nil {
		t.Fatalf("publish B1: %v", err)
	}
	if err := hub.Publish(context.Background(), userB, "mcp.pending", map[string]any{"owner": "user-b"}); err != nil {
		t.Fatalf("publish B2: %v", err)
	}
	// Publish sentinel event exclusively to User A.
	if err := hub.Publish(context.Background(), userA, "ai.classify_progress", map[string]any{"owner": "user-a", "done": 1}); err != nil {
		t.Fatalf("publish A1: %v", err)
	}

	// User A's very next frame MUST be User A's own event (never User B's).
	gotA := waitForFrame(t, framesA, 2*time.Second)
	if gotA.Event != "ai.classify_progress" || strings.Contains(gotA.Data, "user-b") {
		t.Fatalf("user isolation breached on userA: got %+v", gotA)
	}

	// User B must receive both of User B's events and nothing belonging to User A.
	gotB1 := waitForFrame(t, framesB, 2*time.Second)
	gotB2 := waitForFrame(t, framesB, 2*time.Second)
	if gotB1.Event != "mail.new" || !strings.Contains(gotB1.Data, "user-b-private-mail") {
		t.Fatalf("unexpected userB frame 1: %+v", gotB1)
	}
	if gotB2.Event != "mcp.pending" || !strings.Contains(gotB2.Data, "user-b") {
		t.Fatalf("unexpected userB frame 2: %+v", gotB2)
	}

	// Confirm neither user receives stray cross-user events.
	select {
	case extra := <-framesA:
		t.Fatalf("userA received unexpected extra frame: %+v", extra)
	case extra := <-framesB:
		t.Fatalf("userB received unexpected extra frame: %+v", extra)
	case <-time.After(120 * time.Millisecond):
	}
}

func TestHubConcurrentMultiConnectionBroadcast(t *testing.T) {
	rdb, broker, cleanup := startPubSubMiniRedis(t)
	defer cleanup()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := NewHub(rdb, logger)
	defer hub.Shutdown()
	userID := uuid.New()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeStream(w, r, userID)
	}))
	defer ts.Close()

	const numClients = 5
	const numEvents = 20

	cancels := make([]context.CancelFunc, numClients)
	resps := make([]*http.Response, numClients)
	streams := make([]<-chan sseFrame, numClients)

	for i := 0; i < numClients; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancels[i] = cancel
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL, nil)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("client %d connect: %v", i, err)
		}
		resps[i] = resp
		streams[i] = readSSEFrames(ctx, resp.Body)
		if f := waitForFrame(t, streams[i], 2*time.Second); f.Event != "connected" {
			t.Fatalf("client %d expected connected frame, got %+v", i, f)
		}
	}
	defer func() {
		for i := 0; i < numClients; i++ {
			cancels[i]()
			_ = resps[i].Body.Close()
		}
	}()

	// All 5 connections share a single multiplexed Redis PSubscribe connection.
	waitForPatternSubscriberCount(t, broker, pubsubChannelPattern, 1, 2*time.Second)
	waitForHubSubscribers(t, hub, userID, numClients, 2*time.Second)

	// Concurrently publish events from multiple goroutines to exercise race safety.
	var pubWG sync.WaitGroup
	for i := 0; i < numEvents; i++ {
		pubWG.Add(1)
		go func(seq int) {
			defer pubWG.Done()
			if err := hub.Publish(context.Background(), userID, "mail.new", map[string]any{"seq": seq}); err != nil {
				t.Errorf("concurrent publish %d: %v", seq, err)
			}
		}(i)
	}
	pubWG.Wait()

	// Every client must receive all numEvents distinct sequence numbers.
	var readWG sync.WaitGroup
	for c := 0; c < numClients; c++ {
		readWG.Add(1)
		go func(clientIdx int) {
			defer readWG.Done()
			seen := make(map[int]bool, numEvents)
			for i := 0; i < numEvents; i++ {
				f := waitForFrame(t, streams[clientIdx], 3*time.Second)
				if f.Event != "mail.new" {
					t.Errorf("client %d got event %q, want mail.new", clientIdx, f.Event)
					continue
				}
				var decoded struct {
					Payload struct {
						Seq int `json:"seq"`
					} `json:"payload"`
				}
				if err := json.Unmarshal([]byte(f.Data), &decoded); err != nil {
					t.Errorf("client %d invalid json: %v", clientIdx, err)
					continue
				}
				seen[decoded.Payload.Seq] = true
			}
			if len(seen) != numEvents {
				t.Errorf("client %d received %d unique events, want %d", clientIdx, len(seen), numEvents)
			}
		}(c)
	}
	readWG.Wait()
}

func TestHubDisconnectAutoCleanup(t *testing.T) {
	rdb, broker, cleanup := startPubSubMiniRedis(t)
	defer cleanup()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := NewHub(rdb, logger)
	defer hub.Shutdown()
	userID := uuid.New()

	streamExited := make(chan struct{}, 2)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeStream(w, r, userID)
		streamExited <- struct{}{}
	}))
	defer ts.Close()

	ctx1, cancel1 := context.WithCancel(context.Background())
	req1, _ := http.NewRequestWithContext(ctx1, http.MethodGet, ts.URL, nil)
	resp1, err := ts.Client().Do(req1)
	if err != nil {
		t.Fatalf("connect 1: %v", err)
	}
	frames1 := readSSEFrames(ctx1, resp1.Body)
	waitForFrame(t, frames1, 2*time.Second)

	ctx2, cancel2 := context.WithCancel(context.Background())
	req2, _ := http.NewRequestWithContext(ctx2, http.MethodGet, ts.URL, nil)
	resp2, err := ts.Client().Do(req2)
	if err != nil {
		t.Fatalf("connect 2: %v", err)
	}
	frames2 := readSSEFrames(ctx2, resp2.Body)
	waitForFrame(t, frames2, 2*time.Second)

	waitForPatternSubscriberCount(t, broker, pubsubChannelPattern, 1, 2*time.Second)
	waitForHubSubscribers(t, hub, userID, 2, 2*time.Second)

	// Disconnect client 1: ServeStream must return and subscriber count must drop to 1.
	cancel1()
	_ = resp1.Body.Close()

	select {
	case <-streamExited:
	case <-time.After(2 * time.Second):
		t.Fatal("ServeStream for client 1 did not exit after disconnect")
	}
	waitForHubSubscribers(t, hub, userID, 1, 2*time.Second)

	// Client 2 must still receive newly published events.
	if err := hub.Publish(context.Background(), userID, "ai.classify_progress", map[string]any{"done": 5}); err != nil {
		t.Fatalf("publish after partial disconnect: %v", err)
	}
	f2 := waitForFrame(t, frames2, 2*time.Second)
	if f2.Event != "ai.classify_progress" {
		t.Fatalf("client 2 expected ai.classify_progress, got %+v", f2)
	}

	// Disconnect client 2: subscriber count must return to 0.
	cancel2()
	_ = resp2.Body.Close()

	select {
	case <-streamExited:
	case <-time.After(2 * time.Second):
		t.Fatal("ServeStream for client 2 did not exit after disconnect")
	}
	waitForHubSubscribers(t, hub, userID, 0, 2*time.Second)
}

func TestHubShutdownClosesStreamsImmediately(t *testing.T) {
	rdb, _, cleanup := startPubSubMiniRedis(t)
	defer cleanup()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := NewHub(rdb, logger)
	userID := uuid.New()

	streamExited := make(chan struct{}, 2)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeStream(w, r, userID)
		streamExited <- struct{}{}
	}))
	defer ts.Close()

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	req1, _ := http.NewRequestWithContext(ctx1, http.MethodGet, ts.URL, nil)
	resp1, err := ts.Client().Do(req1)
	if err != nil {
		t.Fatalf("connect 1: %v", err)
	}
	defer resp1.Body.Close()
	waitForFrame(t, readSSEFrames(ctx1, resp1.Body), 2*time.Second)

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	req2, _ := http.NewRequestWithContext(ctx2, http.MethodGet, ts.URL, nil)
	resp2, err := ts.Client().Do(req2)
	if err != nil {
		t.Fatalf("connect 2: %v", err)
	}
	defer resp2.Body.Close()
	waitForFrame(t, readSSEFrames(ctx2, resp2.Body), 2*time.Second)

	waitForHubSubscribers(t, hub, userID, 2, 2*time.Second)

	start := time.Now()
	hub.Shutdown()
	for i := 0; i < 2; i++ {
		select {
		case <-streamExited:
		case <-time.After(1 * time.Second):
			t.Fatalf("ServeStream %d did not exit immediately on Shutdown", i+1)
		}
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Shutdown took %v, want < 1s", elapsed)
	}
	waitForHubSubscribers(t, hub, userID, 0, 1*time.Second)

	// New connections after Shutdown return 503 immediately.
	rec := httptest.NewRecorder()
	reqAfter := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	hub.ServeStream(rec, reqAfter, userID)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ServeStream after Shutdown status = %d, want 503", rec.Code)
	}
}

func TestHubLastEventIDReplayAndBacklogLimit(t *testing.T) {
	rdb, _, cleanup := startPubSubMiniRedis(t)
	defer cleanup()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := NewHub(rdb, logger)
	defer hub.Shutdown()
	userID := uuid.New()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeStream(w, r, userID)
	}))
	defer ts.Close()

	// Publish 3 events while client is temporarily disconnected.
	for i := 1; i <= 3; i++ {
		if err := hub.Publish(context.Background(), userID, "mail.new", map[string]any{"n": i}); err != nil {
			t.Fatalf("publish %d: %v", i, err)
		}
	}

	rawItems, err := rdb.LRange(context.Background(), backlogKey(userID), 0, -1).Result()
	if err != nil || len(rawItems) != 3 {
		t.Fatalf("LRange backlog len = %d err = %v, want 3", len(rawItems), err)
	}
	var firstEvt, thirdEvt Event
	_ = json.Unmarshal([]byte(rawItems[0]), &firstEvt)
	_ = json.Unmarshal([]byte(rawItems[2]), &thirdEvt)

	// Reconnect with Last-Event-ID = firstEvt.ID -> must replay events 2 and 3, then stream live event 4.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL, nil)
	req.Header.Set("Last-Event-ID", firstEvt.ID)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("reconnect stream: %v", err)
	}
	defer resp.Body.Close()

	frames := readSSEFrames(ctx, resp.Body)
	if f := waitForFrame(t, frames, 2*time.Second); f.Event != "connected" {
		t.Fatalf("expected connected frame, got %+v", f)
	}
	f2 := waitForFrame(t, frames, 2*time.Second)
	f3 := waitForFrame(t, frames, 2*time.Second)
	if !strings.Contains(f2.Data, `"n":2`) || !strings.Contains(f3.Data, `"n":3`) {
		t.Fatalf("expected replayed n=2 and n=3, got %+v and %+v", f2, f3)
	}

	if err := hub.Publish(context.Background(), userID, "mail.new", map[string]any{"n": 4}); err != nil {
		t.Fatalf("publish 4: %v", err)
	}
	f4 := waitForFrame(t, frames, 2*time.Second)
	if !strings.Contains(f4.Data, `"n":4`) {
		t.Fatalf("expected live n=4, got %+v", f4)
	}

	if err := hub.PublishLive(ctx, userID, "mail.otp", map[string]string{"otp_code": "482910"}); err != nil {
		t.Fatalf("publish live OTP: %v", err)
	}
	if f := waitForFrame(t, frames, 2*time.Second); f.Event != "mail.otp" || f.ID != "" || !strings.Contains(f.Data, "482910") {
		t.Fatalf("expected live OTP without a replay ID, got %+v", f)
	}

	// Reconnecting with the latest event ID replays nothing.
	if missed := hub.backlogAfter(context.Background(), userID, f4.ID); len(missed) != 0 {
		t.Fatalf("expected 0 missed events after latest ID, got %d", len(missed))
	}
	// Unknown ID replays nothing.
	if missed := hub.backlogAfter(context.Background(), userID, "nonexistent-id"); len(missed) != 0 {
		t.Fatalf("expected 0 missed events for unknown ID, got %d", len(missed))
	}

	// Backlog trims to max 50 items.
	for i := 5; i <= 65; i++ {
		if err := hub.Publish(context.Background(), userID, "mail.new", map[string]any{"n": i}); err != nil {
			t.Fatalf("publish %d: %v", i, err)
		}
	}
	trimmed, err := rdb.LRange(context.Background(), backlogKey(userID), 0, -1).Result()
	if err != nil {
		t.Fatalf("LRange after burst: %v", err)
	}
	if len(trimmed) != backlogMaxEvents {
		t.Fatalf("backlog size = %d, want %d", len(trimmed), backlogMaxEvents)
	}
	// thirdEvt (n=3) should have been evicted.
	if missed := hub.backlogAfter(context.Background(), userID, thirdEvt.ID); len(missed) != 0 {
		t.Fatalf("evicted event ID should return 0 items, got %d", len(missed))
	}
}

type nonFlushingResponseWriter struct {
	header http.Header
	code   int
	body   strings.Builder
}

func (n *nonFlushingResponseWriter) Header() http.Header         { return n.header }
func (n *nonFlushingResponseWriter) WriteHeader(statusCode int)  { n.code = statusCode }
func (n *nonFlushingResponseWriter) Write(p []byte) (int, error) { return n.body.Write(p) }

func TestHubErrorAndMalformedPayloadResilience(t *testing.T) {
	rdb, broker, cleanup := startPubSubMiniRedis(t)
	defer cleanup()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := NewHub(rdb, logger)
	defer hub.Shutdown()
	userID := uuid.New()

	// 1. ResponseWriter without http.Flusher returns 500 JSON error.
	nw := &nonFlushingResponseWriter{header: make(http.Header)}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	hub.ServeStream(nw, req, userID)
	if nw.code != http.StatusInternalServerError {
		t.Fatalf("non-flusher status = %d, want 500", nw.code)
	}
	if !strings.Contains(nw.body.String(), "streaming unsupported") {
		t.Fatalf("unexpected non-flusher body: %q", nw.body.String())
	}

	// 2. Unmarshalable payload returns an error instead of panicking.
	if err := hub.Publish(context.Background(), userID, "mail.new", make(chan int)); err == nil {
		t.Fatal("Publish with chan payload expected error, got nil")
	}

	// 3. Invalid JSON on Redis channel is skipped gracefully without breaking subsequent events.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeStream(w, r, userID)
	}))
	defer ts.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL, nil)
	resp, err := ts.Client().Do(sReq)
	if err != nil {
		t.Fatalf("connect stream: %v", err)
	}
	defer resp.Body.Close()
	frames := readSSEFrames(ctx, resp.Body)
	waitForFrame(t, frames, 2*time.Second)
	waitForPatternSubscriberCount(t, broker, pubsubChannelPattern, 1, 2*time.Second)
	waitForHubSubscribers(t, hub, userID, 1, 2*time.Second)

	// Inject corrupted payload directly into Redis Pub/Sub.
	if err := rdb.Publish(context.Background(), channelName(userID), "{not-valid-json").Err(); err != nil {
		t.Fatalf("raw redis publish: %v", err)
	}
	// Follow with a valid event; stream must remain healthy and deliver it.
	if err := hub.Publish(context.Background(), userID, "mcp.pending", map[string]any{"ok": true}); err != nil {
		t.Fatalf("publish valid after malformed: %v", err)
	}
	f := waitForFrame(t, frames, 2*time.Second)
	if f.Event != "mcp.pending" {
		t.Fatalf("expected valid frame mcp.pending after malformed message, got %+v", f)
	}
}

func TestHubDisconnectUserMultiReplicaKickAndBacklogClear(t *testing.T) {
	rdb, broker, cleanup := startPubSubMiniRedis(t)
	defer cleanup()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub1 := NewHub(rdb, logger)
	defer hub1.Shutdown()
	hub2 := NewHub(rdb, logger)
	defer hub2.Shutdown()

	targetUser := uuid.New()
	otherUser := uuid.New()

	exited := make(chan string, 3)
	ts1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub1.ServeStream(w, r, targetUser)
		exited <- "hub1-target"
	}))
	defer ts1.Close()

	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("u") == "other" {
			hub2.ServeStream(w, r, otherUser)
			exited <- "hub2-other"
			return
		}
		hub2.ServeStream(w, r, targetUser)
		exited <- "hub2-target"
	}))
	defer ts2.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req1, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts1.URL, nil)
	resp1, err := ts1.Client().Do(req1)
	if err != nil {
		t.Fatalf("connect hub1: %v", err)
	}
	defer resp1.Body.Close()
	waitForFrame(t, readSSEFrames(ctx, resp1.Body), 2*time.Second)

	req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts2.URL, nil)
	resp2, err := ts2.Client().Do(req2)
	if err != nil {
		t.Fatalf("connect hub2 target: %v", err)
	}
	defer resp2.Body.Close()
	waitForFrame(t, readSSEFrames(ctx, resp2.Body), 2*time.Second)

	reqOther, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts2.URL+"?u=other", nil)
	respOther, err := ts2.Client().Do(reqOther)
	if err != nil {
		t.Fatalf("connect hub2 other: %v", err)
	}
	defer respOther.Body.Close()
	otherFrames := readSSEFrames(ctx, respOther.Body)
	waitForFrame(t, otherFrames, 2*time.Second)

	waitForPatternSubscriberCount(t, broker, PubSubControlKickChannel, 2, 2*time.Second)
	_ = hub1.Publish(ctx, targetUser, "mail.new", map[string]any{"seq": 1})

	// 在 hub1 调用 DisconnectUser，必须同步踢断 hub1 与 hub2 上该用户全部 SSE 连接并清空 sse:backlog:<uid>
	if err := hub1.DisconnectUser(ctx, targetUser); err != nil {
		t.Fatalf("DisconnectUser: %v", err)
	}

	waitForHubSubscribers(t, hub1, targetUser, 0, 2*time.Second)
	waitForHubSubscribers(t, hub2, targetUser, 0, 2*time.Second)
	if hub2.SubscriberCount(otherUser) != 1 {
		t.Fatalf("otherUser stream must remain untouched")
	}
	items, _ := rdb.LRange(ctx, backlogKey(targetUser), 0, -1).Result()
	if len(items) != 0 {
		t.Fatalf("expected sse:backlog cleared on DisconnectUser, got %d items", len(items))
	}
}

func TestHubSessionAndIPDisconnectPlusPingActiveRecheck(t *testing.T) {
	rdb, broker, cleanup := startPubSubMiniRedis(t)
	defer cleanup()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub1 := NewHub(rdb, logger)
	defer hub1.Shutdown()
	hub2 := NewHub(rdb, logger)
	defer hub2.Shutdown()

	uid := uuid.New()
	ts1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub1.ServeStreamWithMeta(w, r, uid, r.URL.Query().Get("sh"), r.URL.Query().Get("ip"))
	}))
	defer ts1.Close()

	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub2.ServeStreamWithMeta(w, r, uid, r.URL.Query().Get("sh"), r.URL.Query().Get("ip"))
	}))
	defer ts2.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Connect session A on hub1 and session B on hub2
	reqA, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts1.URL+"?sh=hash_a&ip=198.51.100.10", nil)
	respA, err := ts1.Client().Do(reqA)
	if err != nil {
		t.Fatal(err)
	}
	defer respA.Body.Close()
	waitForFrame(t, readSSEFrames(ctx, respA.Body), 2*time.Second)

	reqB, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts2.URL+"?sh=hash_b&ip=203.0.113.42", nil)
	respB, err := ts2.Client().Do(reqB)
	if err != nil {
		t.Fatal(err)
	}
	defer respB.Body.Close()
	waitForFrame(t, readSSEFrames(ctx, respB.Body), 2*time.Second)

	waitForPatternSubscriberCount(t, broker, PubSubControlKickChannel, 2, 2*time.Second)

	// 1. DisconnectSession 仅踢断 hash_b（跨实例 PubSub），保留同用户的 hash_a
	if err := hub1.DisconnectSession(ctx, uid, "hash_b"); err != nil {
		t.Fatalf("DisconnectSession: %v", err)
	}
	waitForHubSubscribers(t, hub2, uid, 0, 2*time.Second)
	if hub1.SubscriberCount(uid) != 1 {
		t.Fatalf("expected session hash_a on hub1 to stay connected")
	}

	// 2. DisconnectIP 支持 CIDR 网段跨实例踢断
	if err := hub2.DisconnectIP(ctx, "198.51.100.0/24"); err != nil {
		t.Fatalf("DisconnectIP CIDR: %v", err)
	}
	waitForHubSubscribers(t, hub1, uid, 0, 2*time.Second)

	// 3. SetUserActiveChecker 在心跳复核发现禁用时自动断开
	hub3 := NewHub(nil, logger)
	defer hub3.Shutdown()
	hub3.SetPingInterval(25 * time.Millisecond)
	var activeMu sync.Mutex
	isActive := true
	hub3.SetUserActiveChecker(func(_ context.Context, _ uuid.UUID) bool {
		activeMu.Lock()
		defer activeMu.Unlock()
		return isActive
	})
	ts3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub3.ServeStream(w, r, uid)
	}))
	defer ts3.Close()

	req3, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts3.URL, nil)
	resp3, err := ts3.Client().Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	waitForFrame(t, readSSEFrames(ctx, resp3.Body), 2*time.Second)
	waitForHubSubscribers(t, hub3, uid, 1, time.Second)

	activeMu.Lock()
	isActive = false
	activeMu.Unlock()
	waitForHubSubscribers(t, hub3, uid, 0, 2*time.Second)
}

// ============================================================
// Lightweight in-memory RESP2 Pub/Sub + List server for race-safe SSE tests
// ============================================================

type pubsubSubscriber struct {
	wmu      sync.Mutex
	w        *bufio.Writer
	channels map[string]struct{}
	patterns map[string]struct{}
}

func (s *pubsubSubscriber) writeRaw(raw string) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if _, err := s.w.WriteString(raw); err != nil {
		return err
	}
	return s.w.Flush()
}

type pubsubMiniRedis struct {
	ln    net.Listener
	mu    sync.RWMutex
	subs  map[string]map[*pubsubSubscriber]struct{}
	psubs map[string]map[*pubsubSubscriber]struct{}
	lists map[string][]string
}

func startPubSubMiniRedis(t *testing.T) (*redis.Client, *pubsubMiniRedis, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen pubsubMiniRedis: %v", err)
	}
	broker := &pubsubMiniRedis{
		ln:    ln,
		subs:  make(map[string]map[*pubsubSubscriber]struct{}),
		psubs: make(map[string]map[*pubsubSubscriber]struct{}),
		lists: make(map[string][]string),
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go broker.serve(conn)
		}
	}()

	rdb := redis.NewClient(&redis.Options{
		Addr:            ln.Addr().String(),
		Protocol:        2,
		DisableIdentity: true,
	})
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		_ = ln.Close()
		t.Fatalf("ping pubsubMiniRedis: %v", err)
	}
	return rdb, broker, func() {
		_ = rdb.Close()
		_ = ln.Close()
	}
}

func (b *pubsubMiniRedis) SubscriberCount(channel string) int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs[channel])
}

func (b *pubsubMiniRedis) PatternSubscriberCount(pattern string) int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.psubs[pattern])
}

func (b *pubsubMiniRedis) removeAll(sub *pubsubSubscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range sub.channels {
		if set, ok := b.subs[ch]; ok {
			delete(set, sub)
			if len(set) == 0 {
				delete(b.subs, ch)
			}
		}
	}
	clear(sub.channels)
	for pat := range sub.patterns {
		if set, ok := b.psubs[pat]; ok {
			delete(set, sub)
			if len(set) == 0 {
				delete(b.psubs, pat)
			}
		}
	}
	clear(sub.patterns)
}

func formatRESPBulk(s string) string {
	return fmt.Sprintf("$%d\r\n%s\r\n", len(s), s)
}

func matchRedisPattern(pattern, ch string) bool {
	if pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(ch, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == ch
}

func normalizeRedisRange(n, start, stop int) (int, int, bool) {
	if n == 0 {
		return 0, 0, false
	}
	if start < 0 {
		start = n + start
	}
	if stop < 0 {
		stop = n + stop
	}
	if start < 0 {
		start = 0
	}
	if stop >= n {
		stop = n - 1
	}
	if start > stop || start >= n || stop < 0 {
		return 0, 0, false
	}
	return start, stop, true
}

func (b *pubsubMiniRedis) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	sub := &pubsubSubscriber{
		w:        bufio.NewWriter(conn),
		channels: make(map[string]struct{}),
		patterns: make(map[string]struct{}),
	}
	defer b.removeAll(sub)

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "*") {
			continue
		}
		n, _ := strconv.Atoi(line[1:])
		args := make([]string, 0, n)
		for i := 0; i < n; i++ {
			hdr, err := r.ReadString('\n')
			if err != nil {
				return
			}
			sz, _ := strconv.Atoi(strings.TrimPrefix(strings.TrimRight(hdr, "\r\n"), "$"))
			buf := make([]byte, sz+2)
			if _, err := io.ReadFull(r, buf); err != nil {
				return
			}
			args = append(args, string(buf[:sz]))
		}
		if len(args) == 0 {
			continue
		}

		cmd := strings.ToUpper(args[0])
		switch cmd {
		case "PING":
			if len(sub.channels) > 0 || len(sub.patterns) > 0 {
				_ = sub.writeRaw("*2\r\n$4\r\npong\r\n$0\r\n\r\n")
			} else {
				_ = sub.writeRaw("+PONG\r\n")
			}
		case "CLIENT":
			_ = sub.writeRaw("+OK\r\n")
		case "SUBSCRIBE":
			for _, ch := range args[1:] {
				b.mu.Lock()
				if b.subs[ch] == nil {
					b.subs[ch] = make(map[*pubsubSubscriber]struct{})
				}
				b.subs[ch][sub] = struct{}{}
				sub.channels[ch] = struct{}{}
				cnt := len(sub.channels) + len(sub.patterns)
				b.mu.Unlock()
				msg := fmt.Sprintf("*3\r\n$9\r\nsubscribe\r\n%s:%d\r\n", formatRESPBulk(ch), cnt)
				if err := sub.writeRaw(msg); err != nil {
					return
				}
			}
		case "UNSUBSCRIBE":
			targets := args[1:]
			b.mu.Lock()
			if len(targets) == 0 {
				for ch := range sub.channels {
					targets = append(targets, ch)
				}
			}
			for _, ch := range targets {
				delete(sub.channels, ch)
				if set, ok := b.subs[ch]; ok {
					delete(set, sub)
					if len(set) == 0 {
						delete(b.subs, ch)
					}
				}
			}
			cnt := len(sub.channels) + len(sub.patterns)
			b.mu.Unlock()
			for _, ch := range targets {
				msg := fmt.Sprintf("*3\r\n$11\r\nunsubscribe\r\n%s:%d\r\n", formatRESPBulk(ch), cnt)
				_ = sub.writeRaw(msg)
			}
		case "PSUBSCRIBE":
			for _, pat := range args[1:] {
				b.mu.Lock()
				if b.psubs[pat] == nil {
					b.psubs[pat] = make(map[*pubsubSubscriber]struct{})
				}
				b.psubs[pat][sub] = struct{}{}
				sub.patterns[pat] = struct{}{}
				cnt := len(sub.channels) + len(sub.patterns)
				b.mu.Unlock()
				msg := fmt.Sprintf("*3\r\n$10\r\npsubscribe\r\n%s:%d\r\n", formatRESPBulk(pat), cnt)
				if err := sub.writeRaw(msg); err != nil {
					return
				}
			}
		case "PUNSUBSCRIBE":
			targets := args[1:]
			b.mu.Lock()
			if len(targets) == 0 {
				for pat := range sub.patterns {
					targets = append(targets, pat)
				}
			}
			for _, pat := range targets {
				delete(sub.patterns, pat)
				if set, ok := b.psubs[pat]; ok {
					delete(set, sub)
					if len(set) == 0 {
						delete(b.psubs, pat)
					}
				}
			}
			cnt := len(sub.channels) + len(sub.patterns)
			b.mu.Unlock()
			for _, pat := range targets {
				msg := fmt.Sprintf("*3\r\n$12\r\npunsubscribe\r\n%s:%d\r\n", formatRESPBulk(pat), cnt)
				_ = sub.writeRaw(msg)
			}
		case "RPUSH":
			if len(args) < 3 {
				_ = sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			key := args[1]
			b.mu.Lock()
			b.lists[key] = append(b.lists[key], args[2:]...)
			length := len(b.lists[key])
			b.mu.Unlock()
			_ = sub.writeRaw(fmt.Sprintf(":%d\r\n", length))
		case "LTRIM":
			if len(args) < 4 {
				_ = sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			key := args[1]
			start, _ := strconv.Atoi(args[2])
			stop, _ := strconv.Atoi(args[3])
			b.mu.Lock()
			items := b.lists[key]
			sIdx, eIdx, ok := normalizeRedisRange(len(items), start, stop)
			if !ok {
				delete(b.lists, key)
			} else {
				trimmed := make([]string, eIdx-sIdx+1)
				copy(trimmed, items[sIdx:eIdx+1])
				b.lists[key] = trimmed
			}
			b.mu.Unlock()
			_ = sub.writeRaw("+OK\r\n")
		case "LRANGE":
			if len(args) < 4 {
				_ = sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			key := args[1]
			start, _ := strconv.Atoi(args[2])
			stop, _ := strconv.Atoi(args[3])
			b.mu.RLock()
			items := b.lists[key]
			sIdx, eIdx, ok := normalizeRedisRange(len(items), start, stop)
			var slice []string
			if ok {
				slice = append(slice, items[sIdx:eIdx+1]...)
			}
			b.mu.RUnlock()
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("*%d\r\n", len(slice)))
			for _, it := range slice {
				sb.WriteString(formatRESPBulk(it))
			}
			_ = sub.writeRaw(sb.String())
		case "EXPIRE":
			if len(args) < 3 {
				_ = sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			b.mu.RLock()
			_, exists := b.lists[args[1]]
			b.mu.RUnlock()
			if exists {
				_ = sub.writeRaw(":1\r\n")
			} else {
				_ = sub.writeRaw(":0\r\n")
			}
		case "DEL":
			deleted := 0
			b.mu.Lock()
			for _, k := range args[1:] {
				if _, ok := b.lists[k]; ok {
					delete(b.lists, k)
					deleted++
				}
			}
			b.mu.Unlock()
			_ = sub.writeRaw(fmt.Sprintf(":%d\r\n", deleted))
		case "PUBLISH":
			if len(args) < 3 {
				_ = sub.writeRaw("-ERR wrong number of arguments\r\n")
				continue
			}
			ch, payload := args[1], args[2]
			type pmsgTarget struct {
				sub     *pubsubSubscriber
				pattern string
			}
			b.mu.RLock()
			targets := make([]*pubsubSubscriber, 0, len(b.subs[ch]))
			for s := range b.subs[ch] {
				targets = append(targets, s)
			}
			var ptargets []pmsgTarget
			for pat, set := range b.psubs {
				if matchRedisPattern(pat, ch) {
					for s := range set {
						ptargets = append(ptargets, pmsgTarget{sub: s, pattern: pat})
					}
				}
			}
			b.mu.RUnlock()

			wire := fmt.Sprintf("*3\r\n$7\r\nmessage\r\n%s%s", formatRESPBulk(ch), formatRESPBulk(payload))
			delivered := 0
			for _, target := range targets {
				if err := target.writeRaw(wire); err == nil {
					delivered++
				}
			}
			for _, pt := range ptargets {
				pwire := fmt.Sprintf("*4\r\n$8\r\npmessage\r\n%s%s%s", formatRESPBulk(pt.pattern), formatRESPBulk(ch), formatRESPBulk(payload))
				if err := pt.sub.writeRaw(pwire); err == nil {
					delivered++
				}
			}
			if err := sub.writeRaw(fmt.Sprintf(":%d\r\n", delivered)); err != nil {
				return
			}
		default:
			_ = sub.writeRaw(fmt.Sprintf("-ERR unknown command %s\r\n", cmd))
		}
	}
}
