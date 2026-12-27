package localbus

import (
	"testing"
	"time"
)

func TestKVBasicAndExpiration(t *testing.T) {
	kv := NewKVWithLimit(4)
	kv.Set("k1", []byte("v1"), 50*time.Millisecond)

	got, ok := kv.Get("k1")
	if !ok || string(got) != "v1" {
		t.Fatalf("expected v1, got %q (ok=%v)", got, ok)
	}

	// Mutating returned slice must not mutate store.
	got[0] = 'X'
	got2, ok := kv.Get("k1")
	if !ok || string(got2) != "v1" {
		t.Fatalf("expected immutable copy v1, got %q", got2)
	}

	time.Sleep(70 * time.Millisecond)
	if _, ok := kv.Get("k1"); ok {
		t.Fatalf("expected k1 to expire")
	}
}

func TestKVGetDelAndLocking(t *testing.T) {
	kv := NewKV()
	kv.Set("state:1", []byte("payload"), time.Minute)
	v, ok := kv.GetDel("state:1")
	if !ok || string(v) != "payload" {
		t.Fatalf("expected payload on first GetDel, got %q (ok=%v)", v, ok)
	}
	if _, ok := kv.GetDel("state:1"); ok {
		t.Fatalf("expected second GetDel to return false")
	}

	if !kv.SetNX("lock:a", []byte("tok1"), time.Minute) {
		t.Fatalf("expected first SetNX to succeed")
	}
	if kv.SetNX("lock:a", []byte("tok2"), time.Minute) {
		t.Fatalf("expected second SetNX to fail while held")
	}
	if kv.CompareAndDelete("lock:a", []byte("wrong")) {
		t.Fatalf("CompareAndDelete must fail with wrong token")
	}
	if !kv.CompareAndDelete("lock:a", []byte("tok1")) {
		t.Fatalf("CompareAndDelete must succeed with matching token")
	}
	if !kv.SetNX("lock:a", []byte("tok2"), time.Minute) {
		t.Fatalf("expected SetNX to succeed after release")
	}
}

func TestKVHashOperations(t *testing.T) {
	kv := NewKV()
	if !kv.HSetNX("h:1", "f1", "v1", time.Minute) {
		t.Fatalf("expected HSetNX f1 to insert")
	}
	if kv.HSetNX("h:1", "f1", "v2", time.Minute) {
		t.Fatalf("expected HSetNX f1 to preserve existing value")
	}
	kv.HSetNX("h:1", "f2", "v2", time.Minute)

	all := kv.HGetAll("h:1")
	if len(all) != 2 || all["f1"] != "v1" || all["f2"] != "v2" {
		t.Fatalf("unexpected HGetAll result: %#v", all)
	}
	kv.Del("h:1")
	if got := kv.HGetAll("h:1"); got != nil {
		t.Fatalf("expected nil after Del, got %#v", got)
	}
}
