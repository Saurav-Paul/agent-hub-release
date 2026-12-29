package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHomeScreenPairing(t *testing.T) {
	const host = "machine.example.ts.net"
	key := "fixture"
	guard := GuardWith(Access{Addr: "127.0.0.1:7788", Current: func() (string, context.Context) { return key, nil }}, http.NotFoundHandler())
	request := func(path string, cookie *http.Cookie, change func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://"+host+path, strings.NewReader("{}"))
		req.RemoteAddr = "127.0.0.1:7654"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Origin", "https://"+host)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if change != nil {
			change(req)
		}
		w := httptest.NewRecorder()
		guard.ServeHTTP(w, req)
		return w
	}
	issue := func() *http.Cookie {
		t.Helper()
		w := request("/api/pair", nil, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) })
		if w.Code != 204 || w.Body.Len() != 0 || len(w.Result().Cookies()) != 1 {
			t.Fatalf("issue: %d %v", w.Code, w.Body)
		}
		c := w.Result().Cookies()[0]
		if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Domain != "" || c.Path != "/api/pair/redeem" || c.MaxAge != 600 || len(c.Value) < 32 {
			t.Fatal("unsafe cookie")
		}
		return c
	}
	if request("/api/pair", nil, nil).Code != 401 {
		t.Fatal("issued without a key")
	}
	c := issue()
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("X-Forwarded-Proto") },
		func(r *http.Request) { r.RemoteAddr = "192.0.2.1:1234" },
		func(r *http.Request) { r.Header.Set("Origin", "https://other.invalid") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		func(r *http.Request) { r.Header.Del("Content-Type") },
		func(r *http.Request) { r.Host = "another.example.ts.net"; r.Header.Set("Origin", "https://"+r.Host) },
		func(r *http.Request) { r.Method = "GET" },
	} {
		if w := request(c.Path, c, change); w.Code < 400 || strings.Contains(w.Body.String(), key) {
			t.Fatal("unsafe redemption")
		}
	}
	if request("/api/version", c, nil).Code != 401 {
		t.Fatal("pairing cookie authenticated another API")
	}
	w := request(c.Path, c, nil)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != fmt.Sprintf(`{"key":%q}`, key) || w.Header().Get("Cache-Control") != "no-store" || w.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatal("redemption failed")
	}
	if request(c.Path, c, nil).Code != 401 {
		t.Fatal("replay")
	}
	c = issue()
	key = "rotated"
	if request(c.Path, c, nil).Code != 401 {
		t.Fatal("rotation did not invalidate cookie")
	}
	c = issue()
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if request(c.Path, c, nil).Code == 200 {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("concurrent redemptions: %d", wins.Load())
	}
}

func TestPairingExpiry(t *testing.T) {
	var p phonePairings
	now := time.Now()
	token := p.issue("host", "key", now)
	if p.redeem("host", "key", token, now.Add(10*time.Minute)) {
		t.Fatal("expired ticket accepted")
	}
	if len(p.tickets) != 0 {
		t.Fatal("expired ticket retained")
	}
}
