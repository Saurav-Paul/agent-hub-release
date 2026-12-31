package phone

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testHost = "mac.example-tailnet.ts.net"
const testOwner = "owner@example.com"

// asOwner sends requests as Serve relays them from the owner's devices.
type asOwner struct{}

func (asOwner) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Tailscale-User-Login", testOwner)
	return http.DefaultTransport.RoundTrip(r)
}

var owner = &http.Client{Transport: asOwner{}}

// fakeTailscale keeps a Serve configuration in memory and never runs the CLI.
type fakeTailscale struct {
	mu       sync.Mutex
	serve    map[int]string // https port -> proxy target
	other    bool           // a peer of another user
	funnel   bool
	shields  bool
	failRun  bool
	commands [][]string
}

func newFake() *fakeTailscale {
	return &fakeTailscale{serve: map[int]string{443: "http://127.0.0.1:7788"}}
}

func (f *fakeTailscale) read(_ context.Context, path string, out any, _ ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var v any
	switch {
	case strings.HasPrefix(path, "status"):
		peers := map[string]any{"a": map[string]any{"UserID": 1}}
		if f.other {
			peers["b"] = map[string]any{"UserID": 2}
		}
		v = map[string]any{
			"BackendState": "Running",
			"CertDomains":  []string{testHost},
			"Self":         map[string]any{"DNSName": testHost + ".", "UserID": 1},
			"Peer":         peers,
			"User":         map[string]any{"1": map[string]any{"LoginName": testOwner}, "2": map[string]any{"LoginName": "other@example.com"}},
		}
	case path == "prefs":
		v = map[string]any{"ShieldsUp": f.shields}
	case path == "serve-config":
		tcp, web := map[string]any{}, map[string]any{}
		for port, target := range f.serve {
			p := strconv.Itoa(port)
			tcp[p] = map[string]any{"HTTPS": true}
			web[testHost+":"+p] = map[string]any{"Handlers": map[string]any{"/": map[string]any{"Proxy": target}}}
		}
		cfg := map[string]any{"TCP": tcp, "Web": web}
		if f.funnel {
			cfg["AllowFunnel"] = map[string]bool{testHost + ":443": true}
		}
		v = cfg
	default:
		return errors.New("unexpected read " + path)
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

func (f *fakeTailscale) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, args)
	if f.failRun {
		return nil, errors.New("refused")
	}
	if len(args) < 5 || args[0] != "serve" || args[1] != "--bg" || args[3] != "--set-path=/" {
		return nil, errors.New("unexpected command")
	}
	port, err := strconv.Atoi(strings.TrimPrefix(args[2], "--https="))
	if err != nil {
		return nil, err
	}
	if len(args) == 6 && args[5] == "off" {
		delete(f.serve, port)
	} else {
		f.serve[port] = args[4]
	}
	return nil, nil
}

func (f *fakeTailscale) target(port int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.serve[port]
}

func portOf(t *testing.T, srv *httptest.Server) int {
	u, _ := url.Parse(srv.URL)
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func backend(name string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Host", r.Host)
		w.Header().Set("X-Proto", r.Header.Get("X-Forwarded-Proto"))
		w.Header().Set("X-Login", r.Header.Get("Tailscale-User-Login"))
		io.WriteString(w, name+" "+r.URL.Path)
	}))
}

func fetch(t *testing.T, base, path string) (int, string, http.Header) {
	t.Helper()
	res, err := owner.Get(base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

func TestPreviewStartsProxiesAndStops(t *testing.T) {
	ui, api := backend("ui"), backend("api")
	defer ui.Close()
	defer api.Close()
	fake := newFake()
	state := filepath.Join(t.TempDir(), "previews.json")
	p := newPreviews(fake, state, 7788)

	pv, err := p.Start(context.Background(), PreviewSpec{Name: "feature/x", UI: portOf(t, ui), API: portOf(t, api)})
	if err != nil {
		t.Fatal(err)
	}
	if pv.Port != 8443 || pv.URL != "https://"+testHost+":8443/" || pv.APIPaths[0] != "/api/" {
		t.Fatalf("preview %+v", pv)
	}
	if time.Until(pv.Expires) < 119*time.Minute || time.Until(pv.Expires) > 121*time.Minute {
		t.Fatalf("expires %v, want about two hours", pv.Expires)
	}
	target := fake.target(8443)
	if !strings.HasPrefix(target, "http://127.0.0.1:") || fake.target(443) != "http://127.0.0.1:7788" {
		t.Fatalf("serve %v", fake.serve)
	}
	if b, _ := os.ReadFile(state); !strings.Contains(string(b), target) {
		t.Fatalf("state %s does not record %s", b, target)
	}

	req, _ := http.NewRequest("GET", target+"/api/things?x=1", nil)
	res, err := owner.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(body) != "api /api/things" || res.Header.Get("X-Login") != "" || res.Header.Get("X-Proto") != "https" {
		t.Fatalf("api got %q, headers %v", body, res.Header)
	}
	if res.Header.Get("X-Host") != strings.TrimPrefix(api.URL, "http://") {
		t.Fatalf("api saw host %q", res.Header.Get("X-Host"))
	}
	if _, body, h := fetch(t, target, "/src/main.tsx"); body != "ui /src/main.tsx" || h.Get("X-Host") != strings.TrimPrefix(ui.URL, "http://") {
		t.Fatalf("ui got %q host %q", body, h.Get("X-Host"))
	}
	if _, body, _ := fetch(t, target, "/apix"); body != "ui /apix" {
		t.Fatalf("a path that only starts like the API went to %q", body)
	}

	// A second preview takes the next port.
	pv2, err := p.Start(context.Background(), PreviewSpec{Name: "other", UI: portOf(t, ui)})
	if err != nil || pv2.Port != 8444 {
		t.Fatalf("second preview %+v %v", pv2, err)
	}
	if _, body, _ := fetch(t, fake.target(8444), "/api/things"); body != "ui /api/things" {
		t.Fatalf("without an API everything goes to the UI, got %q", body)
	}
	if list := p.List(); len(list) != 2 || list[0].ID != pv.ID {
		t.Fatalf("list %+v", list)
	}

	if err := p.Stop(context.Background(), pv.ID); err != nil {
		t.Fatal(err)
	}
	if fake.target(8443) != "" || fake.target(443) == "" {
		t.Fatalf("after stop serve is %v", fake.serve)
	}
	if _, err := owner.Get(target + "/"); err == nil {
		t.Fatal("the stopped preview still answers")
	}
	if err := p.Stop(context.Background(), pv.ID); !errors.Is(err, ErrPreviewNotFound) {
		t.Fatalf("stopping twice: %v", err)
	}
	p.Close(context.Background())
	if fake.target(8444) != "" || len(p.List()) != 0 {
		t.Fatal("close left a preview")
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("state file left after every preview stopped: %v", err)
	}
}

func TestPreviewRefuses(t *testing.T) {
	ui := backend("ui")
	defer ui.Close()
	port := portOf(t, ui)
	home, _ := os.UserHomeDir()
	cases := map[string]struct {
		spec  PreviewSpec
		setup func(*fakeTailscale)
		want  string
	}{
		"the core":          {PreviewSpec{Name: "x", UI: 7788}, nil, "never shared"},
		"a low port":        {PreviewSpec{Name: "x", UI: 80}, nil, "between 1024"},
		"no name":           {PreviewSpec{UI: port}, nil, "name"},
		"a bad API path":    {PreviewSpec{Name: "x", UI: port, API: port, APIPaths: []string{"/api"}}, nil, "API paths"},
		"the root API path": {PreviewSpec{Name: "x", UI: port, API: port, APIPaths: []string{"/"}}, nil, "API paths"},
		"the home folder":   {PreviewSpec{Name: "x", UI: port, FSAllow: []string{home}}, nil, "home folder"},
		"a relative folder": {PreviewSpec{Name: "x", UI: port, FSAllow: []string{"src"}}, nil, "absolute"},
		"too long":          {PreviewSpec{Name: "x", UI: port, Minutes: 481}, nil, "minutes"},
		"nothing running":   {PreviewSpec{Name: "x", UI: 1025}, nil, "start the app"},
		"another user":      {PreviewSpec{Name: "x", UI: port}, func(f *fakeTailscale) { f.other = true }, "another user"},
		"funnel":            {PreviewSpec{Name: "x", UI: port}, func(f *fakeTailscale) { f.funnel = true }, "Funnel"},
		"shields up":        {PreviewSpec{Name: "x", UI: port}, func(f *fakeTailscale) { f.shields = true }, "Shields Up"},
		"serve refuses":     {PreviewSpec{Name: "x", UI: port}, func(f *fakeTailscale) { f.failRun = true }, "could not add"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newFake()
			if c.setup != nil {
				c.setup(fake)
			}
			p := newPreviews(fake, filepath.Join(t.TempDir(), "previews.json"), 7788)
			_, err := p.Start(context.Background(), c.spec)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if len(fake.serve) != 1 || len(p.List()) != 0 {
				t.Fatalf("a refused preview changed serve %v", fake.serve)
			}
		})
	}
}

func TestPreviewTakesOnlyFreePorts(t *testing.T) {
	ui := backend("ui")
	defer ui.Close()
	fake := newFake()
	for port := firstPreviewPort; port < firstPreviewPort+maxPreviews; port++ {
		if port != 8447 {
			fake.serve[port] = "http://127.0.0.1:9"
		}
	}
	p := newPreviews(fake, filepath.Join(t.TempDir(), "previews.json"), 7788)
	pv, err := p.Start(context.Background(), PreviewSpec{Name: "x", UI: portOf(t, ui)})
	if err != nil || pv.Port != 8447 {
		t.Fatalf("got %+v %v", pv, err)
	}
	if _, err := p.Start(context.Background(), PreviewSpec{Name: "y", UI: portOf(t, ui)}); err == nil || !strings.Contains(err.Error(), "no free preview port") {
		t.Fatalf("got %v", err)
	}
	p.Close(context.Background())
	if fake.serve[8446] != "http://127.0.0.1:9" {
		t.Fatal("close removed a mapping it did not create")
	}
}

func TestPreviewExpires(t *testing.T) {
	ui := backend("ui")
	defer ui.Close()
	fake := newFake()
	p := newPreviews(fake, filepath.Join(t.TempDir(), "previews.json"), 7788)
	pv, err := p.Start(context.Background(), PreviewSpec{Name: "x", UI: portOf(t, ui), Minutes: 1})
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.live[pv.ID].timer.Reset(10 * time.Millisecond)
	p.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for len(p.List()) != 0 || fake.target(8443) != "" {
		if time.Now().After(deadline) {
			t.Fatal("the preview did not expire")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPreviewRecoverRemovesOnlyItsOwnLeftovers(t *testing.T) {
	fake := newFake()
	fake.serve[8443] = "http://127.0.0.1:40001" // left by a crashed run
	fake.serve[8444] = "http://127.0.0.1:40002" // changed by someone since
	state := filepath.Join(t.TempDir(), "previews.json")
	os.WriteFile(state, []byte(`[{"port":8443,"target":"http://127.0.0.1:40001"},{"port":8444,"target":"http://127.0.0.1:49999"}]`), 0o600)
	p := newPreviews(fake, state, 7788)
	if err := p.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fake.target(8443) != "" || fake.target(8444) != "http://127.0.0.1:40002" || fake.target(443) == "" {
		t.Fatalf("serve after recover %v", fake.serve)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("recover kept the state file")
	}
}

func TestPreviewProxyPaths(t *testing.T) {
	ui := backend("ui")
	defer ui.Close()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	allowed := filepath.Join(root, "proj", "ui")
	outside := filepath.Join(root, "other")
	for _, dir := range []string{filepath.Join(allowed, "node_modules"), outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(allowed, "node_modules", "x.js"), filepath.Join(outside, "x.js"), filepath.Join(outside, ".env")} {
		os.WriteFile(f, []byte("x"), 0o600)
	}
	os.Symlink(outside, filepath.Join(allowed, "node_modules", "out"))                      // a link that leaves the folder
	os.Symlink(filepath.Join(outside, ".env"), filepath.Join(allowed, "node_modules", "e")) // a link to a secret
	proxy := httptest.NewServer(NewPreviewProxy(testOwner, "https://"+testHost+":8443", portOf(t, ui), 0, nil, []string{allowed}))
	defer proxy.Close()
	home, _ := os.UserHomeDir()
	cases := map[string]int{
		"/":                                     200,
		"/@vite/client":                         200,
		"/@fs" + allowed + "/node_modules/x.js": 200,
		"/@fs" + allowed + "/node_modules/missing":  403,
		"/@fs" + allowed + "/node_modules/out/x.js": 403,
		"/@fs" + allowed + "/node_modules/e":        403,
		"/@fs" + outside + "/x.js":                  403,
		"/@fs" + home + "/.ssh/config":              403,
		"/@fs/etc/passwd":                           403,
		"/.env":                                     403,
		"/.env.local":                               403,
		"/src/.git/config":                          403,
		"/certs/server.pem":                         403,
		"/src/%2e%2e/%2e%2e/x":                      400,
		"/src/%252e%252e/x":                         400,
		"/@fs" + allowed + "/%2e%2e/secret":         400,
	}
	for path, want := range cases {
		res, err := owner.Get(proxy.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s: %d, want %d", path, res.StatusCode, want)
		}
	}
}

func TestPreviewProxyOnlyForTheOwner(t *testing.T) {
	ui := backend("ui")
	defer ui.Close()
	proxy := httptest.NewServer(NewPreviewProxy(testOwner, "https://"+testHost+":8443", portOf(t, ui), 0, nil, nil))
	defer proxy.Close()
	for who, want := range map[string]int{"": 403, "other@example.com": 403, "OWNER@example.com": 200, testOwner: 200} {
		req, _ := http.NewRequest("GET", proxy.URL+"/", nil)
		if who != "" {
			req.Header.Set("Tailscale-User-Login", who)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%q: %d, want %d", who, res.StatusCode, want)
		}
	}
	// No owner known: nobody gets through.
	closed := httptest.NewServer(NewPreviewProxy("", "https://"+testHost+":8443", portOf(t, ui), 0, nil, nil))
	defer closed.Close()
	res, err := http.Get(closed.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("without an owner: %d", res.StatusCode)
	}
}

func TestPreviewProxyRefusesOtherOrigins(t *testing.T) {
	ui := backend("ui")
	defer ui.Close()
	origin := "https://" + testHost + ":8443"
	proxy := httptest.NewServer(NewPreviewProxy(testOwner, origin, portOf(t, ui), 0, nil, nil))
	defer proxy.Close()
	cases := []struct {
		method, origin, upgrade string
		want                    int
	}{
		{"POST", origin, "", 200},
		{"POST", "", "", 200},
		{"POST", "https://evil.example", "", 403},
		{"DELETE", "https://" + testHost + ":8444", "", 403},
		{"GET", "https://evil.example", "", 200},
		{"GET", "https://evil.example", "websocket", 403},
		{"GET", origin, "websocket", 502}, // reaches the fixture, which speaks no WebSocket
	}
	for _, c := range cases {
		req, _ := http.NewRequest(c.method, proxy.URL+"/", nil)
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if c.upgrade != "" {
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", c.upgrade)
		}
		res, err := owner.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if c.want == 502 {
			if res.StatusCode == 403 {
				t.Errorf("%+v: refused its own origin", c)
			}
			continue
		}
		if res.StatusCode != c.want {
			t.Errorf("%+v: %d, want %d", c, res.StatusCode, c.want)
		}
	}
}
