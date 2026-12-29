package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAccess(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	const key = "k3y-abc"
	keyed := GuardWith(Access{Addr: "0.0.0.0:7788", Key: key}, ok)
	local := Guard("127.0.0.1:7788", ok)
	cases := []struct {
		name   string
		h      http.Handler
		method string
		path   string
		peer   string
		host   string
		hdr    map[string]string
		want   int
		cors   bool
	}{
		{"local page", local, "GET", "/api/notes", "127.0.0.1:1", "127.0.0.1:7788", nil, 200, false},
		{"local ipv6", local, "GET", "/api/notes", "[::1]:1", "localhost:7788", nil, 200, false},
		{"remote without remote access", local, "GET", "/api/notes", "10.0.0.5:1", "127.0.0.1:7788", nil, 401, false},
		{"remote health without remote access", local, "GET", "/healthz", "10.0.0.5:1", "127.0.0.1:7788", nil, 401, false},
		{"remote no key", keyed, "GET", "/api/notes", "10.0.0.5:1", "mac.lan:7788", nil, 401, false},
		{"remote wrong key", keyed, "GET", "/api/notes", "10.0.0.5:1", "mac.lan:7788", map[string]string{"Authorization": "Bearer nope"}, 401, false},
		{"remote bearer", keyed, "GET", "/api/notes", "10.0.0.5:1", "mac.lan:7788", map[string]string{"Authorization": "Bearer " + key}, 200, false},
		{"remote query key", keyed, "GET", "/api/events?key=" + key, "10.0.0.5:1", "mac.lan:7788", nil, 200, false},
		{"remote query key on images", keyed, "GET", "/api/images/abc?key=" + key, "10.0.0.5:1", "mac.lan:7788", nil, 200, false},
		{"remote query key on a terminal view", keyed, "GET", "/api/terminals/ah-0123abcd/view?key=" + key, "10.0.0.5:1", "mac.lan:7788", nil, 200, false},
		{"query key on terminal input refused", keyed, "GET", "/api/terminals/ah-0123abcd?key=" + key, "10.0.0.5:1", "mac.lan:7788", nil, 401, false},
		{"query key elsewhere refused", keyed, "GET", "/api/notes?key=" + key, "10.0.0.5:1", "mac.lan:7788", nil, 401, false},
		{"query key on a write refused", keyed, "DELETE", "/api/images/abc?key=" + key, "10.0.0.5:1", "mac.lan:7788", nil, 401, false},
		{"remote mcp needs key", keyed, "POST", "/mcp", "10.0.0.5:1", "mac.lan:7788", nil, 401, false},
		{"remote health", keyed, "GET", "/healthz", "10.0.0.5:1", "mac.lan:7788", nil, 200, false},
		// The app's files load without the key; its data never does.
		{"remote app page", keyed, "GET", "/rooms/room-1", "10.0.0.5:1", "mac.lan:7788", nil, 200, false},
		{"remote app asset", keyed, "GET", "/assets/index.js", "10.0.0.5:1", "mac.lan:7788", nil, 200, false},
		{"remote app page without remote access", local, "GET", "/", "10.0.0.5:1", "127.0.0.1:7788", nil, 401, false},
		{"remote api root needs key", keyed, "GET", "/api", "10.0.0.5:1", "mac.lan:7788", nil, 401, false},
		{"remote mcp get needs key", keyed, "GET", "/mcp", "10.0.0.5:1", "mac.lan:7788", nil, 401, false},
		{"remote headless mcp needs key", keyed, "GET", "/mcp/headless", "10.0.0.5:1", "mac.lan:7788", nil, 401, false},
		{"remote post to a page needs key", keyed, "POST", "/rooms", "10.0.0.5:1", "mac.lan:7788", nil, 401, false},
		{"remote keyed write", keyed, "DELETE", "/api/notes/x", "10.0.0.5:1", "mac.lan:7788", map[string]string{"Authorization": "Bearer " + key, "Sec-Fetch-Site": "cross-site"}, 200, false},
		{"local still refuses rebinding", keyed, "GET", "/api/notes", "127.0.0.1:1", "evil.example:7788", nil, 401, false},
		// Tailscale in userspace mode relays a phone's request to loopback, addressed to the tailnet IP.
		{"relayed data needs key", keyed, "GET", "/api/notes", "127.0.0.1:1", "192.0.2.10:7788", nil, 401, false},
		{"relayed page loads", keyed, "GET", "/notes", "127.0.0.1:1", "192.0.2.10:7788", nil, 200, false},
		{"relayed with key", keyed, "GET", "/api/notes", "127.0.0.1:1", "192.0.2.10:7788", map[string]string{"Authorization": "Bearer " + key}, 200, false},
		{"local ipv6 name", keyed, "GET", "/api/notes", "[::1]:1", "[::1]:7788", nil, 200, false},
		{"local localhost name", keyed, "GET", "/api/notes", "127.0.0.1:1", "localhost:7788", nil, 200, false},
		{"app preflight", local, "OPTIONS", "/api/notes/x", "127.0.0.1:1", "127.0.0.1:7788", map[string]string{"Origin": "tauri://localhost"}, 204, true},
		{"app delete", local, "DELETE", "/api/notes/x", "127.0.0.1:1", "127.0.0.1:7788", map[string]string{"Origin": "tauri://localhost", "Sec-Fetch-Site": "cross-site"}, 200, true},
		{"app write needs json", local, "POST", "/api/notes", "127.0.0.1:1", "127.0.0.1:7788", map[string]string{"Origin": "http://tauri.localhost", "Content-Type": "text/plain"}, 415, true},
		{"other site delete", local, "DELETE", "/api/notes/x", "127.0.0.1:1", "127.0.0.1:7788", map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, 403, false},
		{"other site read gets no cors", local, "GET", "/api/notes", "127.0.0.1:1", "127.0.0.1:7788", map[string]string{"Origin": "https://evil.example"}, 200, false},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.path, nil)
		req.RemoteAddr = c.peer
		req.Host = c.host
		for k, v := range c.hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		c.h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%s: got %d, want %d (%s)", c.name, rec.Code, c.want, rec.Body)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin") != ""; got != c.cors {
			t.Errorf("%s: cors %v, want %v", c.name, got, c.cors)
		}
	}
}
