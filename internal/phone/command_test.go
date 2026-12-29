package phone

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const node = "mac.example.ts.net"
const running = `{"BackendState":"Running","Self":{"DNSName":"mac.example.ts.net."},"TailscaleIPs":["fd7a::10","100.65.0.2"],"CertDomains":["mac.example.ts.net"]}`
const serving = `{"TCP":{"443":{"HTTPS":true},"8080":{"HTTP":true}},"Web":{"mac.example.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:7788"}}}}}`

func TestPrivateOrigin(t *testing.T) {
	for name, data := range map[string]string{
		"different app":  strings.Replace(serving, "7788", "8080", 1),
		"funnel":         strings.Replace(serving, `"TCP"`, `"AllowFunnel":{"mac.example.ts.net:443":true},"TCP"`, 1),
		"another path":   strings.Replace(serving, `"/":`, `"/assets/":{"Text":"untrusted"},"/":`, 1),
		"foreground":     `{"Foreground":{"id":` + serving + `}}`,
		"tcp":            `{"TCP":{"443":{"TCPForward":"other:123"}}}`,
		"wrong hostname": strings.Replace(serving, "mac.", "other.", 1),
		"http":           strings.Replace(serving, "HTTPS", "HTTP", 1),
	} {
		t.Run(name, func(t *testing.T) {
			var c config
			if err := json.Unmarshal([]byte(data), &c); err != nil {
				t.Fatal(err)
			}
			if ok, err := c.route(node, "http://127.0.0.1:7788"); ok || err == nil {
				t.Fatal("untrusted route")
			}
		})
	}
}

func fixture(t *testing.T, file, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), file), []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
}

func fakeCLI(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	fixture(t, "state", running)
	fixture(t, "prefs", `{"ShieldsUp":false}`)
	fixture(t, "config", `{"TCP":{"8080":{"HTTP":true}}}`)
	fixture(t, "tailscale", `#!/bin/sh
set -eu
case "$*" in
 "status --json --peers=false") /bin/cat "$HOME/state";;
 "debug prefs") /bin/cat "$HOME/prefs";;
 "serve status --json") /bin/cat "$HOME/config";;
 "serve --bg --https=443 --set-path=/ http://127.0.0.1:7788")
 echo add >> "$HOME/changes"
 echo '`+serving+`' > "$HOME/config";;
 "serve --bg --https=443 --set-path=/ http://127.0.0.1:7788 off")
 echo remove >> "$HOME/changes"
 echo '{"TCP":{"8080":{"HTTP":true}}}' > "$HOME/config";;
 *) echo unexpected >> "$HOME/changes"; exit 1;;
esac
`)
}

// Route to an isolated local fixture, preserving the request Host.
func toServer(s *httptest.Server) *http.Transport {
	tr := s.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.DisableKeepAlives = true
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", s.Listener.Addr().String())
	}
	if s.TLS != nil {
		tr.TLSClientConfig.ServerName = "example.com"
	} // httptest's certificate
	return tr
}

func TestLifecycle(t *testing.T) {
	fakeCLI(t)
	var public atomic.Bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("credential sent")
		}
		switch r.URL.Path {
		case "/healthz":
			fmt.Fprintln(w, "ok")
		case "/":
			fmt.Fprintln(w, "<title>agent-hub</title>")
		case "/api/version":
			if r.TLS != nil && !public.Load() {
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error":"key required"}`)
				return
			}
			fmt.Fprint(w, `{"version":"dev","api":1}`)
		case "/api/push/subscriptions":
			if r.TLS != nil {
				t.Error("remote subscription read")
			}
			fmt.Fprint(w, `[{"id":1,"label":"Mac browser","last_ok":"yesterday"},{"id":2,"label":"iPhone"}]`)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	})
	local := httptest.NewServer(handler)
	defer local.Close()
	remote := httptest.NewTLSServer(handler)
	defer remote.Close()
	check := func(action string, wantErr bool) report {
		t.Helper()
		var r report
		err := r.check(t.Context(), discover(), action, "http://127.0.0.1:7788", toServer(local), toServer(remote))
		if (err != nil) != wantErr {
			t.Fatalf("%s: %+v %v", action, r, err)
		}
		return r
	}
	if r := check("status", false); r.Route || !r.Subscribed || r.PushAccepted || !r.Core {
		t.Fatal(r)
	}
	fixture(t, "state", strings.Replace(running, `["mac.example.ts.net"]`, "[]", 1))
	if check("setup", true).Certificates {
		t.Fatal("certificate check")
	}
	fixture(t, "state", running)
	for _, prefs := range []string{`{"ShieldsUp":true}`, `{}`} {
		fixture(t, "prefs", prefs)
		check("setup", true)
	}
	fixture(t, "prefs", `{"ShieldsUp":false}`)
	if r := check("setup", false); !r.Route || !r.HTTPS || r.URL != "https://"+node+"/" {
		t.Fatal(r)
	}
	if state, ip, secure := Address(t.Context(), "7788"); state != "Running" || ip != "100.65.0.2" || secure != "https://"+node+"/" {
		t.Fatal(state, ip, secure)
	}
	check("setup", false)
	public.Store(true)
	var invalid report
	err := invalid.check(t.Context(), discover(), "status", "http://127.0.0.1:7788", toServer(local), toServer(remote))
	if invalid.HTTPS || err == nil || !strings.Contains(err.Error(), "/api/version") {
		t.Fatal("unprotected API did not identify failing probe", err)
	}
	check("off", false)
	check("off", false)
	fixture(t, "config", strings.Replace(serving, "7788", "8080", 1))
	check("off", true)
	check("setup", true)
	changes, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "changes"))
	if err != nil || string(changes) != "add\nremove\n" {
		t.Fatal(string(changes), err)
	}
	var out bytes.Buffer
	if Command([]string{"off", "--json"}, &out) == nil || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "conflicting") {
		t.Fatal(out.String())
	}
}

func TestUserSocket(t *testing.T) {
	fakeCLI(t)
	// Short name for the macOS Unix socket path limit.
	home, err := os.MkdirTemp("/tmp", "phone-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("HOME", home)
	socket := filepath.Join(home, ".local/share/agent-hub-tailscale/ts.sock")
	if err := os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/localapi/v0/status?peers=false":
			fmt.Fprint(w, running)
		case "/localapi/v0/serve-config":
			fmt.Fprint(w, serving)
		case "/localapi/v0/dial":
			if r.Header.Get("Dial-Host") != node || r.Header.Get("Dial-Port") != "443" || r.Header.Get("Upgrade") != "ts-dial" || r.Header.Get("Connection") != "upgrade" {
				t.Error("bad UserDial")
			}
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			fmt.Fprint(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: ts-dial\r\n\r\n")
			var buf [4]byte
			if _, err := io.ReadFull(c, buf[:]); err == nil {
				c.Write(buf[:])
			}
		default:
			t.Error(r.URL.Path)
		}
	})}
	go srv.Serve(l)
	defer srv.Close()
	if _, _, url := Address(t.Context(), "7788"); url != "https://"+node+"/" {
		t.Fatal(url)
	}
	if _, _, url := Address(t.Context(), "7799"); url != "" {
		t.Fatal("QR for another port")
	}
	d := discover()
	if d.socket != socket {
		t.Fatal("wrong daemon")
	}
	c, err := d.dial(t.Context(), "tcp", node+":443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprint(c, "ping")
	var buf [4]byte
	if _, err := io.ReadFull(c, buf[:]); err != nil || string(buf[:]) != "ping" {
		t.Fatal("dial failed", err)
	}
}
