//go:build !local_lite

package storage

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLocalStorePutKeyAndOpenDelete(t *testing.T) {
	dir := t.TempDir()
	st, err := NewLocalStore(dir)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	if st.BackendName() != "local" {
		t.Fatalf("expected backend local, got %q", st.BackendName())
	}

	payload := []byte("hello content-addressed world")
	key := ContentAddressedKey(SHA256Hex(payload))
	if err := st.PutKey(key, payload); err != nil {
		t.Fatalf("PutKey: %v", err)
	}

	rc, err := st.Open(key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != string(payload) {
		t.Fatalf("read mismatch: got %q want %q", got, payload)
	}

	// Path traversal must be rejected
	if err := st.PutKey("../escape.txt", []byte("x")); err == nil {
		t.Fatal("expected traversal key to fail")
	}

	if err := st.Delete(key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := st.Open(key); err == nil {
		t.Fatal("expected deleted key to return error")
	}
	if err := st.ProbeWritable(); err != nil {
		t.Fatalf("ProbeWritable on writable dir failed: %v", err)
	}
}

func TestS3StoreAgainstMockServer(t *testing.T) {
	var mu sync.Mutex
	objects := make(map[string][]byte)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			objects[key] = body
			mu.Unlock()
			w.Header().Set("ETag", `"mock-etag"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			mu.Lock()
			data, ok := objects[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			mu.Lock()
			delete(objects, key)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	st, err := NewS3Store(context.Background(), S3Config{
		Endpoint:        srv.URL,
		Bucket:          "bryfo-test",
		Region:          "auto",
		AccessKeyID:     "test-ak",
		SecretAccessKey: "test-sk",
		ForcePathStyle:  true,
		PresignDownload: true,
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}
	if st.BackendName() != "s3" {
		t.Fatalf("expected s3 backend, got %q", st.BackendName())
	}

	payload := []byte("cloudflare-r2-compatible-blob")
	key, err := st.Put("user1", "att", payload)
	if err != nil {
		t.Fatalf("S3 Put: %v", err)
	}

	rc, err := st.Open(key)
	if err != nil {
		t.Fatalf("S3 Open: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != string(payload) {
		t.Fatalf("S3 Open mismatch: got %q want %q", got, payload)
	}

	presigned, err := st.PresignGetURL(context.Background(), key, 5*time.Minute)
	if err != nil || !strings.Contains(presigned, "X-Amz-Signature=") {
		t.Fatalf("expected valid presigned URL, got %q err=%v", presigned, err)
	}

	if err := st.Delete(key); err != nil {
		t.Fatalf("S3 Delete: %v", err)
	}
	if _, err := st.Open(key); err == nil {
		t.Fatal("expected deleted S3 object to return error")
	}
}

func TestS3StoreWalkAndPresignHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
			token := r.URL.Query().Get("continuation-token")
			w.Header().Set("Content-Type", "application/xml")
			if token == "" {
				_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">
  <Name>bryfo-test</Name>
  <IsTruncated>true</IsTruncated>
  <NextContinuationToken>page2</NextContinuationToken>
  <Contents><Key>sha256/aa/bb/obj1</Key><LastModified>2026-01-01T00:00:00Z</LastModified><Size>123</Size></Contents>
</ListBucketResult>`)
				return
			}
			_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">
  <Name>bryfo-test</Name>
  <IsTruncated>false</IsTruncated>
  <Contents><Key>sha256/cc/dd/obj2</Key><LastModified>2026-01-02T00:00:00Z</LastModified><Size>456</Size></Contents>
</ListBucketResult>`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	st, err := NewS3Store(context.Background(), S3Config{
		Endpoint:        srv.URL,
		Bucket:          "bryfo-test",
		Region:          "auto",
		AccessKeyID:     "test-ak",
		SecretAccessKey: "test-sk",
		ForcePathStyle:  true,
		PresignDownload: true,
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}

	var _ WalkableStore = st
	walked := make(map[string]int64)
	if err := st.Walk(func(key string, modTime time.Time, size int64) error {
		if modTime.IsZero() {
			t.Errorf("expected modTime for %s", key)
		}
		walked[key] = size
		return nil
	}); err != nil {
		t.Fatalf("S3 Walk: %v", err)
	}
	if len(walked) != 2 || walked["sha256/aa/bb/obj1"] != 123 || walked["sha256/cc/dd/obj2"] != 456 {
		t.Fatalf("unexpected walked objects: %+v", walked)
	}

	// HTML/SVG must force attachment + sanitized Content-Type + RFC 5987 filename*
	rawURL, err := st.PresignGetURLWithHeaders(
		context.Background(),
		"sha256/aa/bb/obj1",
		5*time.Minute,
		"报告\r\n.html",
		"text/html; charset=utf-8\r\nX-Inject: 1",
		false,
	)
	if err != nil {
		t.Fatalf("PresignGetURLWithHeaders html: %v", err)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse presigned url: %v", err)
	}
	q := u.Query()
	disp := q.Get("response-content-disposition")
	if !strings.HasPrefix(disp, "attachment;") || !strings.Contains(disp, "filename*=UTF-8''") || strings.ContainsAny(disp, "\r\n") {
		t.Fatalf("unexpected response-content-disposition for html: %q", disp)
	}
	if ct := q.Get("response-content-type"); ct != "text/html" {
		t.Fatalf("expected sanitized response-content-type=text/html, got %q", ct)
	}

	// Safe raster image allows inline unless forceAttachment=true
	imgURL, err := st.PresignGetURLWithHeaders(context.Background(), "sha256/aa/bb/obj1", time.Minute, "photo.png", "image/png", false)
	if err != nil {
		t.Fatalf("PresignGetURLWithHeaders png: %v", err)
	}
	iu, _ := url.Parse(imgURL)
	if disp := iu.Query().Get("response-content-disposition"); !strings.HasPrefix(disp, "inline;") {
		t.Fatalf("expected inline disposition for safe png, got %q", disp)
	}
}

func TestDynamicStoreHotSwapAndProbe(t *testing.T) {
	localDir := t.TempDir()
	localSt, err := NewLocalStore(localDir)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	dyn := NewDynamicStore(localSt)
	if dyn.BackendName() != "local" {
		t.Fatalf("expected initial backend local, got %q", dyn.BackendName())
	}

	// Write a local blob before switching to S3
	localKey := ContentAddressedKey(SHA256Hex([]byte("local-before-s3")))
	if err := dyn.PutKey(localKey, []byte("local-before-s3")); err != nil {
		t.Fatalf("PutKey local: %v", err)
	}

	var mu sync.Mutex
	s3Objects := make(map[string][]byte)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			s3Objects[key] = body
			mu.Unlock()
			w.Header().Set("ETag", `"etag"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			mu.Lock()
			data, ok := s3Objects[key]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			mu.Lock()
			delete(s3Objects, key)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	s3Cfg := S3Config{
		Endpoint:        srv.URL,
		Bucket:          "bryfo-hot",
		Region:          "auto",
		AccessKeyID:     "ak",
		SecretAccessKey: "sk",
		ForcePathStyle:  true,
		PresignDownload: true,
	}
	s3St, err := NewSafeS3Store(context.Background(), s3Cfg, true)
	if err != nil {
		t.Fatalf("NewSafeS3Store: %v", err)
	}
	if err := ProbeS3Store(context.Background(), s3St); err != nil {
		t.Fatalf("ProbeS3Store failed: %v", err)
	}

	// Hot-swap DynamicStore to S3; new writes go to S3, while historical local blobs still open cleanly
	dyn.SetS3(s3St, s3Cfg, true)
	if dyn.BackendName() != "s3" {
		t.Fatalf("expected active backend s3, got %q", dyn.BackendName())
	}
	s3Key := ContentAddressedKey(SHA256Hex([]byte("s3-after-swap")))
	if err := dyn.PutKey(s3Key, []byte("s3-after-swap")); err != nil {
		t.Fatalf("PutKey s3: %v", err)
	}

	rcLocal, err := dyn.OpenFromBackend("local", localKey)
	if err != nil {
		t.Fatalf("OpenFromBackend(local) after swap failed: %v", err)
	}
	gotLocal, _ := io.ReadAll(rcLocal)
	_ = rcLocal.Close()
	if string(gotLocal) != "local-before-s3" {
		t.Fatalf("unexpected local blob content: %q", string(gotLocal))
	}

	rcS3, err := dyn.OpenFromBackend("s3", s3Key)
	if err != nil {
		t.Fatalf("OpenFromBackend(s3) failed: %v", err)
	}
	gotS3, _ := io.ReadAll(rcS3)
	_ = rcS3.Close()
	if string(gotS3) != "s3-after-swap" {
		t.Fatalf("unexpected s3 blob content: %q", string(gotS3))
	}

	// Local-backed blob must not receive an S3 presigned redirect URL
	if u, err := dyn.PresignFromBackend(context.Background(), "local", localKey, time.Minute, "a.txt", "text/plain", true); err != nil || u != "" {
		t.Fatalf("expected empty presigned URL for local blob, got %q err=%v", u, err)
	}

	// Switch back to local while retaining S3 credentials (`clearS3 = false`) so two-phase GC
	// can still delete historical S3 tombstones via DeleteFromBackend / DeleteDirectFromBackend.
	dyn.SetLocal(false)
	if dyn.BackendName() != "local" {
		t.Fatalf("expected active backend local after SetLocal(false), got %q", dyn.BackendName())
	}
	dedup := NewDedupStore(dyn, nil, nil)
	if err := dedup.DeleteDirectFromBackend("s3", s3Key); err != nil {
		t.Fatalf("DeleteDirectFromBackend(s3) after switching active backend to local failed: %v", err)
	}
	if _, err := dyn.OpenFromBackend("s3", s3Key); err == nil {
		t.Fatal("expected s3Key to be deleted from S3 backend via DeleteDirectFromBackend")
	}
}
