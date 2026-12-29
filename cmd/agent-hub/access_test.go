package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-hub/internal/api"
)

func TestAddresses(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:7788": true, "localhost:7788": true, "[::1]:7788": true, "0.0.0.0:7788": false, ":7788": false, "192.168.1.4:7788": false} {
		if isLoopback(addr) != want {
			t.Errorf("isLoopback(%s) != %v", addr, want)
		}
	}
	for addr, want := range map[string]string{"127.0.0.1:7788": "127.0.0.1:7788", "0.0.0.0:7788": "127.0.0.1:7788", ":7799": "127.0.0.1:7799", "[::]:7788": "127.0.0.1:7788", "192.168.1.4:7788": "192.168.1.4:7788"} {
		if got := localAddr(addr); got != want {
			t.Errorf("localAddr(%s) = %s, want %s", addr, got, want)
		}
	}
}

func TestRemoteModeNeedsAWildcard(t *testing.T) {
	for addr, ok := range map[string]bool{"127.0.0.1:7788": true, "0.0.0.0:7788": true, ":7788": true, "[::]:7788": true, "192.168.1.4:7788": false, "mac.lan:7788": false} {
		if (remoteAddrError(addr) == nil) != ok {
			t.Errorf("%s: %v", addr, remoteAddrError(addr))
		}
	}
}

func TestAccessKeyIsMadeOnceAndPrivate(t *testing.T) {
	db := filepath.Join(t.TempDir(), "sub", "hub.db")
	var wg sync.WaitGroup
	keys := make([]string, 8)
	for i := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			k, err := accessKey(db)
			if err != nil {
				t.Error(err)
			}
			keys[i] = k
		}()
	}
	wg.Wait()
	for _, k := range keys {
		if k != keys[0] || len(k) < 32 {
			t.Fatal("keys differ or are too short")
		}
	}
	st, err := os.Stat(keyPath(db))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("key file %v %v", st, err)
	}
	if k, _ := accessKey(db); k != keys[0] {
		t.Fatal("key changed on a later read")
	}
	os.WriteFile(keyPath(db), []byte("  \n"), 0o600)
	if _, err := accessKey(db); err == nil {
		t.Fatal("an empty key file was accepted")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(db), ".access.key-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestRotateLocalOnly(t *testing.T) {
	db := filepath.Join(t.TempDir(), "test.db")
	old, err := accessKey(db)
	if err != nil {
		t.Fatal(err)
	}
	keys := newAccessKeys(old)
	mux := http.NewServeMux()
	const addr = "0.0.0.0:7788"
	accessHandlers(mux, addr, db, keys)
	started := make(chan struct{})
	stopped := make(chan struct{})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(5 * time.Second):
		}
	})
	mux.HandleFunc("GET /api/terminals/ah-0123abcd/view", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := api.GuardWith(api.Access{Addr: addr, Current: keys.current}, mux)
	req := func(method, path, key string, local bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"confirm":true}`))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "127.0.0.1:50000"
		r.Host = "example.tailnet:7788"
		if local {
			r.Host = "localhost:7788"
		}
		if key != "" {
			if strings.HasSuffix(path, "/view") {
				r.Header.Set("Sec-WebSocket-Protocol", "agent-hub, agent-hub."+key)
			} else {
				r.Header.Set("Authorization", "Bearer "+key)
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const reveal = "/api/access/reveal"
	if got := req("POST", reveal, old, false); got.Code != 403 || strings.Contains(got.Body.String(), old) {
		t.Fatal("remote client received phone setup credentials")
	}
	if got := req("GET", "/api/access", "", true); strings.Contains(got.Body.String(), old) {
		t.Fatal("key in bootstrap")
	}
	const rotate = "/api/access/rotate"
	const view = "/api/terminals/ah-0123abcd/view"
	if req("POST", rotate, old, false).Code != 403 || req("GET", view, old, false).Code != 204 {
		t.Fatal("remote access policy")
	}
	go req("GET", "/api/events", old, false)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("stream did not open")
	}
	w := req("POST", rotate, "", true)
	var result struct{ Key string }
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Key == "" || result.Key == old {
		t.Fatal("rotation failed")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("old stream survived")
	}
	info := req("GET", "/api/access", "", true)
	if strings.Contains(info.Body.String(), result.Key) || !strings.Contains(info.Body.String(), `"local":true`) {
		t.Fatal("rotated key disclosed twice")
	}
	if got := req("POST", reveal, "", true); got.Code != 200 || got.Header().Get("Cache-Control") != "no-store" || !strings.Contains(got.Body.String(), result.Key) {
		t.Fatal("explicit local reveal unavailable")
	}
	if disk, err := accessKey(db); err != nil || disk != result.Key {
		t.Fatal("key not persisted")
	}
	if req("GET", "/api/version", old, false).Code != 401 || req("GET", view, old, false).Code != 401 || req("GET", "/api/version", result.Key, false).Code != 200 || req("GET", "/api/version", "", true).Code != 200 {
		t.Fatal("wrong key accepted or new access rejected")
	}
}
