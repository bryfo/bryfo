package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestIsBlockedIP(t *testing.T) {
	cases := []struct {
		ip      string
		blocked bool
	}{
		{"127.0.0.1", true},
		{"10.0.0.5", true},
		{"172.16.1.2", true},
		{"192.168.1.1", true},
		{"169.254.169.254", true},
		{"100.100.100.200", true}, // Alibaba Cloud metadata in CGNAT range
		{"100.64.0.1", true},
		{"0.0.0.0", true},
		{"224.0.0.1", true},
		{"::1", true},
		{"::ffff:127.0.0.1", true},
		{"::ffff:169.254.169.254", true},
		{"64:ff9b::10.0.0.1", true}, // NAT64 RFC 6052
		{"64:ff9b::a9fe:a9fe", true},
		{"64:ff9b:1::1", true},
		{"fe80::1", true},
		{"fd00:ec2::254", true},
		{"fc00::1", true},
		{"1.1.1.1", false},
		{"8.8.8.8", false},
		{"2606:4700:4700::1111", false},
	}

	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if got := IsBlockedIP(ip); got != tc.blocked {
			t.Errorf("IsBlockedIP(%s) = %v, want %v", tc.ip, got, tc.blocked)
		}
	}
}

func TestSafeHTTPClientBlocksLoopbackAndMetadataAndNotifiesObserver(t *testing.T) {
	var mu sync.Mutex
	var globalEvents []string
	SetBlockedObserver(func(_ context.Context, target, ip string) {
		mu.Lock()
		globalEvents = append(globalEvents, target+"|"+ip)
		mu.Unlock()
	})
	defer SetBlockedObserver(nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := NewSafeHTTPClient(2*time.Second, false, 3)
	if _, err := client.Get(srv.URL); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("expected ErrBlockedAddress on loopback, got %v", err)
	}

	var ctxHit string
	obsCtx := WithBlockedObserver(context.Background(), func(_ context.Context, target, ip string) {
		ctxHit = target + "|" + ip
	})
	if _, err := ValidateEndpointURL(obsCtx, "http://[64:ff9b::a9fe:a9fe]/latest/meta-data", false, false); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("expected ErrBlockedAddress on NAT64 metadata URL, got %v", err)
	}
	if ctxHit == "" {
		t.Fatalf("expected context blocked observer to fire on NAT64 block")
	}

	mu.Lock()
	gotCount := len(globalEvents)
	mu.Unlock()
	if gotCount < 2 {
		t.Fatalf("expected >= 2 global blocked observer events, got %d (%v)", gotCount, globalEvents)
	}

	allowClient := NewSafeHTTPClient(2*time.Second, true, 3)
	resp, err := allowClient.Get(srv.URL)
	if err != nil {
		t.Fatalf("expected allowPrivate=true to succeed on local test server, got %v", err)
	}
	_ = resp.Body.Close()
}
