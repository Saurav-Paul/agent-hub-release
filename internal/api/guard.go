package api

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Guard protects a localhost server from web pages in the user's browser:
//   - Requests must name this server in Host, which defeats DNS rebinding
//     (a hostile domain re-pointed at 127.0.0.1).
//   - Writes to /api must be JSON. Another origin cannot send JSON without a
//     CORS preflight, which this server approves only for the desktop app.
func Guard(addr string, next http.Handler) http.Handler {
	return GuardWith(Access{Addr: addr}, next)
}

// Access says who may reach the server besides this machine's own pages.
type Access struct {
	Addr string
	// Key, when set, lets requests from other machines (or relayed through a
	// local proxy) in: they must send
	// it as "Authorization: Bearer <key>"; only the reads a page cannot
	// add a header to (GET /api/events, GET /api/images/{id} and the
	// terminal view, from EventSource, <img> and WebSocket) may pass it as
	// ?key=. Requests from this machine need
	// no key. Empty means this machine only, as when bound to loopback.
	Key string
	// Current supplies the live key and a lifetime cancelled on rotation.
	Current func() (string, context.Context)
	Seen    func(context.Context, string, string)
}

// AppOrigins are the origins of the agent-hub desktop app's bundled pages
// (Tauri: tauri://localhost on macOS, http(s)://tauri.localhost elsewhere).
// They may call the API across origins; no other origin may.
var AppOrigins = map[string]bool{
	"tauri://localhost":       true,
	"http://tauri.localhost":  true,
	"https://tauri.localhost": true,
}

// GuardWith is Guard with remote access and the desktop app's origins.
func GuardWith(acc Access, next http.Handler) http.Handler {
	var pairings phonePairings
	_, port, _ := net.SplitHostPort(acc.Addr)
	allowed := map[string]bool{
		"localhost:" + port: true, "127.0.0.1:" + port: true, "[::1]:" + port: true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app := AppOrigins[r.Header.Get("Origin")]
		if app {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
			h.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		key := acc.Key
		var lifetime context.Context
		if acc.Current != nil {
			key, lifetime = acc.Current()
		}
		keyed := key != "" && hasKey(r, key)
		if key != "" && r.Method == http.MethodPost && (r.URL.Path == "/api/pair" || r.URL.Path == redeemPath) {
			pairings.serve(w, r, key, keyed)
			return
		}
		if !IsLocal(r) && !keyed {
			// /healthz answers anyone who can reach the port, so the app
			// can tell "not running" from "needs a key".
			if r.URL.Path == "/healthz" && key != "" {
				next.ServeHTTP(w, r)
				return
			}
			// The web app's own files hold no data, so another machine may
			// load them without the key; the page then asks for it, and
			// sends it with every call to /api.
			if key != "" && appFile(r) {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"key required"}` + "\n"))
			return
		}
		// A request carrying the key comes from someone who knows it, not
		// from a page riding on this machine's access, so the host and
		// site checks that stop such pages do not apply to it.
		if !keyed && !allowed[r.Host] {
			http.Error(w, "unknown host", http.StatusMisdirectedRequest)
			return
		}
		// The private assistant has dedicated manager routes. Ordinary room
		// controls must never add a member or archive it.
		if r.URL.Path == "/api/rooms/assistant" || strings.HasPrefix(r.URL.Path, "/api/rooms/assistant/") {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Method != http.MethodHead {
			ct := r.Header.Get("Content-Type")
			if r.Method != http.MethodDelete && !strings.HasPrefix(ct, "application/json") {
				http.Error(w, "writes must be application/json", http.StatusUnsupportedMediaType)
				return
			}
			// DELETE and bodiless POSTs carry no content type, so check
			// Sec-Fetch-Site, which browsers always set.
			if site := r.Header.Get("Sec-Fetch-Site"); !keyed && !app && site != "" && site != "same-origin" && site != "none" {
				http.Error(w, "cross-site request refused", http.StatusForbidden)
				return
			}
		}
		// Revoke active remote streams as well as future requests.
		if lifetime != nil && keyed && !IsLocal(r) {
			ctx, cancel := context.WithCancel(r.Context())
			stop := context.AfterFunc(lifetime, cancel)
			defer stop()
			defer cancel()
			if lifetime.Err() != nil {
				http.Error(w, "key expired", http.StatusUnauthorized)
				return
			}
			r = r.WithContext(ctx)
		}
		if keyed && !IsLocal(r) && acc.Seen != nil {
			acc.Seen(r.Context(), r.RemoteAddr, r.UserAgent())
		}
		next.ServeHTTP(w, r)
	})
}

// appFile says whether r only reads the web app: anything outside /api and
// /mcp, which Static answers with a file of the built app.
func appFile(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p := r.URL.Path
	return !strings.HasPrefix(p, "/api/") && p != "/api" && p != "/mcp" && !strings.HasPrefix(p, "/mcp/")
}

// IsLocal says whether the request comes from this machine: from a loopback
// address and addressed to this machine by a loopback name. A request that a
// local proxy relays, such as Tailscale in userspace mode, arrives from
// loopback but names the proxy's address, and so counts as remote.
func IsLocal(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return false
	}
	name := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		name = h
	}
	name = strings.Trim(name, "[]")
	if name == "localhost" {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}

// terminalView is the WebSocket a page watches a terminal through, which
// cannot carry a header either.
var terminalView = regexp.MustCompile(`^/api/terminals/ah-[0-9a-f]{8}/view$`)

func hasKey(r *http.Request, key string) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	// Browsers cannot set Authorization on a WebSocket handshake. The
	// terminal client offers this protocol and the server never echoes it.
	if !ok && r.Method == http.MethodGet && terminalView.MatchString(r.URL.Path) {
		for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
			if got, ok = strings.CutPrefix(strings.TrimSpace(p), "agent-hub."); ok {
				break
			}
		}
	}
	// Older cached clients still use query keys on these three reads.
	if !ok && r.Method == http.MethodGet && (r.URL.Path == "/api/events" || strings.HasPrefix(r.URL.Path, "/api/images/") || terminalView.MatchString(r.URL.Path)) {
		got = r.URL.Query().Get("key")
	}
	return got != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(key)) == 1
}

// Static serves the built single-page app: real files when they exist,
// index.html for every other path so client-side routes survive a reload.
func Static(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" {
			http.NotFound(w, r)
			return
		}
		p := filepath.Join(dir, filepath.Clean("/"+r.URL.Path))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				// Vite fingerprints these, so they never change.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fs.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
	})
}
