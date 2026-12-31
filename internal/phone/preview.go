package phone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A preview shares one app under development (its web UI and, under some
// paths, its API) on its own private HTTPS port of the tailnet, so the
// manager can try it from a phone. Each preview is a loopback proxy owned
// by the core, mapped by Tailscale Serve, and removed on stop or expiry.

const (
	firstPreviewPort = 8443
	maxPreviews      = 10
	defaultMinutes   = 120
	maxMinutes       = 480
)

// tailscale is the part of the daemon a preview needs; tests stand in for it.
type tailscale interface {
	read(ctx context.Context, path string, out any, args ...string) error
	run(ctx context.Context, args ...string) ([]byte, error)
}

// PreviewSpec is what an agent asks to share.
type PreviewSpec struct {
	Name     string   `json:"name"`
	UI       int      `json:"ui"`                  // loopback port of the web UI
	API      int      `json:"api,omitempty"`       // loopback port of the API, if any
	APIPaths []string `json:"api_paths,omitempty"` // path prefixes sent to the API; default /api/
	FSAllow  []string `json:"fs_allow,omitempty"`  // folders a Vite /@fs/ URL may read
	Minutes  int      `json:"minutes,omitempty"`   // until it closes by itself; default 120
}

// Preview is one shared app.
type Preview struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	URL      string    `json:"url"`
	Port     int       `json:"port"`
	UI       int       `json:"ui"`
	API      int       `json:"api,omitempty"`
	APIPaths []string  `json:"api_paths,omitempty"`
	Expires  time.Time `json:"expires"`
}

// PreviewAccess says whether sharing is safe on this tailnet now.
type PreviewAccess struct {
	Tailscale    bool   `json:"tailscale"`
	Certificates bool   `json:"certificates"`
	ShieldsDown  bool   `json:"shields_down"`
	FunnelOff    bool   `json:"funnel_off"`
	OtherUsers   int    `json:"other_users"` // peers owned by someone else or shared in
	Owner        bool   `json:"owner"`       // the Mac's user is known, so requests can be checked
	Host         string `json:"host,omitempty"`
	owner        string
	Error        string `json:"error,omitempty"`
}

var ErrPreviewInvalid = errors.New("invalid preview")
var ErrPreviewNotFound = errors.New("no such preview")

type livePreview struct {
	Preview
	target string
	srv    *http.Server
	cancel context.CancelFunc
	timer  *time.Timer
}

type mapping struct {
	Port   int    `json:"port"`
	Target string `json:"target"`
}

// Previews runs the shared apps of one core.
type Previews struct {
	ts    tailscale
	core  int    // the core's own port: never shared, it trusts loopback
	state string // the Serve mappings created, removed again after a crash
	now   func() time.Time
	check func(ctx context.Context, port int) bool

	mu   sync.Mutex
	live map[string]*livePreview
	seq  int
}

// NewPreviews returns the previews of a core on corePort, recording its
// Serve mappings in stateFile.
func NewPreviews(stateFile string, corePort int) *Previews {
	return newPreviews(discover(), stateFile, corePort)
}

func newPreviews(ts tailscale, stateFile string, corePort int) *Previews {
	return &Previews{ts: ts, core: corePort, state: stateFile, now: time.Now, check: answers, live: map[string]*livePreview{}}
}

// answers says whether something serves HTTP on the loopback port.
func answers(ctx context.Context, port int) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:"+strconv.Itoa(port)+"/", nil)
	if err != nil {
		return false
	}
	res, err := (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return true
}

func readStatus(ctx context.Context, ts tailscale, peers bool) (status, error) {
	var s status
	var err error
	if peers {
		err = ts.read(ctx, "status", &s, "status", "--json")
	} else {
		err = ts.read(ctx, "status?peers=false", &s, "status", "--json", "--peers=false")
	}
	s.Self.DNSName = strings.ToLower(strings.TrimSuffix(s.Self.DNSName, "."))
	return s, err
}

// Access checks the tailnet before anything is shared. Sharing needs
// HTTPS, no Shields Up, no Funnel anywhere, and no peer of another user:
// a dev app often signs in with test users and no password.
func (p *Previews) Access(ctx context.Context) PreviewAccess {
	var a PreviewAccess
	s, err := readStatus(ctx, p.ts, true)
	if err != nil {
		a.Error = "cannot read Tailscale status; check the daemon and CLI"
		return a
	}
	a.Tailscale = s.BackendState == "Running"
	a.owner = s.owner()
	a.Owner = a.owner != ""
	a.Certificates = s.certified()
	if a.Certificates {
		a.Host = s.Self.DNSName
	}
	for _, peer := range s.Peer {
		if peer.ShareeNode || peer.UserID != s.Self.UserID {
			a.OtherUsers++
		}
	}
	var prefs struct{ ShieldsUp *bool }
	if p.ts.read(ctx, "prefs", &prefs, "debug", "prefs") == nil && prefs.ShieldsUp != nil {
		a.ShieldsDown = !*prefs.ShieldsUp
	}
	var c config
	if p.ts.read(ctx, "serve-config", &c, "serve", "status", "--json") == nil {
		a.FunnelOff = !c.funnel()
	}
	switch {
	case !a.Tailscale:
		a.Error = "connect Tailscale and sign in"
	case !a.Certificates:
		a.Error = "enable MagicDNS and HTTPS Certificates in the Tailscale admin console"
	case !a.ShieldsDown:
		a.Error = "Shields Up is on; this Mac accepts no connections"
	case !a.FunnelOff:
		a.Error = "Funnel is on for this Mac; previews are never shared while anything is public"
	case !a.Owner:
		a.Error = "cannot tell which Tailscale user owns this Mac"
	case a.OtherUsers > 0:
		a.Error = fmt.Sprintf("%d peer(s) belong to another user or are shared in; previews are only for a tailnet of one person", a.OtherUsers)
	}
	return a
}

func (c config) funnel() bool {
	for _, on := range c.AllowFunnel {
		if on {
			return true
		}
	}
	for _, fg := range c.Foreground {
		if fg.funnel() {
			return true
		}
	}
	return false
}

// used says whether Serve has anything on the port.
func (c config) used(port int) bool {
	p := strconv.Itoa(port)
	if _, ok := c.TCP[p]; ok {
		return true
	}
	for hp := range c.Web {
		if strings.HasSuffix(hp, ":"+p) {
			return true
		}
	}
	for _, fg := range c.Foreground {
		if fg.used(port) {
			return true
		}
	}
	return false
}

// maps says whether the port serves exactly the target over HTTPS.
func (c config) maps(host string, port int, target string) bool {
	tcp, ok := c.TCP[strconv.Itoa(port)]
	web, wok := c.Web[host+":"+strconv.Itoa(port)]
	root := web.Handlers["/"]
	return ok && wok && tcp.HTTPS && !tcp.HTTP && tcp.TCPForward == "" && len(web.Handlers) == 1 && root.Proxy == target
}

func (p *Previews) serveConfig(ctx context.Context) (config, error) {
	var c config
	if err := p.ts.read(ctx, "serve-config", &c, "serve", "status", "--json"); err != nil {
		return c, errors.New("cannot read Tailscale Serve configuration")
	}
	return c, nil
}

var previewName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/-]{0,59}$`)

func (p *Previews) validate(spec *PreviewSpec) error {
	bad := func(msg string) error { return fmt.Errorf("%w: %s", ErrPreviewInvalid, msg) }
	spec.Name = strings.TrimSpace(spec.Name)
	if !previewName.MatchString(spec.Name) {
		return bad("name: letters, digits, spaces and ._/- only, at most 60")
	}
	ports := []int{spec.UI}
	if spec.API != 0 {
		ports = append(ports, spec.API)
	}
	for _, port := range ports {
		if port < 1024 || port > 65535 {
			return bad("ports must be between 1024 and 65535")
		}
		if port == p.core {
			return bad("the agent-hub core is never shared this way")
		}
		for _, lp := range p.live {
			if port == listenerPort(lp.target) {
				return bad("that port is another preview")
			}
		}
	}
	if spec.API == 0 {
		spec.APIPaths = nil
	} else if len(spec.APIPaths) == 0 {
		spec.APIPaths = []string{"/api/"}
	}
	if len(spec.APIPaths) > 10 {
		return bad("at most 10 API paths")
	}
	for _, ap := range spec.APIPaths {
		if !strings.HasPrefix(ap, "/") || !strings.HasSuffix(ap, "/") || ap == "/" || path.Clean(ap)+"/" != ap {
			return bad("API paths look like /api/")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	for i, dir := range spec.FSAllow {
		dir = filepath.Clean(dir)
		real, err := filepath.EvalSymlinks(dir)
		info, serr := os.Stat(real)
		if !filepath.IsAbs(dir) || err != nil || serr != nil || !info.IsDir() {
			return bad("fs_allow: existing absolute folders only")
		}
		if rel, err := filepath.Rel(home, real); err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			return bad("fs_allow: folders inside the home folder, not the home folder itself")
		}
		spec.FSAllow[i] = real
	}
	switch {
	case spec.Minutes == 0:
		spec.Minutes = defaultMinutes
	case spec.Minutes < 1 || spec.Minutes > maxMinutes:
		return bad(fmt.Sprintf("minutes: 1 to %d", maxMinutes))
	}
	return nil
}

func listenerPort(target string) int {
	u, err := url.Parse(target)
	if err != nil {
		return 0
	}
	port, _ := strconv.Atoi(u.Port())
	return port
}

// Start shares an app and returns its private link.
func (p *Previews) Start(ctx context.Context, spec PreviewSpec) (Preview, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.validate(&spec); err != nil {
		return Preview{}, err
	}
	if len(p.live) >= maxPreviews {
		return Preview{}, fmt.Errorf("%w: at most %d previews at once; stop one first", ErrPreviewInvalid, maxPreviews)
	}
	if !p.check(ctx, spec.UI) {
		return Preview{}, fmt.Errorf("%w: nothing answers on 127.0.0.1:%d; start the app first", ErrPreviewInvalid, spec.UI)
	}
	if spec.API != 0 && !p.check(ctx, spec.API) {
		return Preview{}, fmt.Errorf("%w: nothing answers on 127.0.0.1:%d; start the API first", ErrPreviewInvalid, spec.API)
	}
	access := p.Access(ctx)
	if access.Error != "" {
		return Preview{}, errors.New(access.Error)
	}
	host := access.Host
	c, err := p.serveConfig(ctx)
	if err != nil {
		return Preview{}, err
	}
	port := 0
	for candidate := firstPreviewPort; candidate < firstPreviewPort+maxPreviews; candidate++ {
		if !c.used(candidate) {
			port = candidate
			break
		}
	}
	if port == 0 {
		return Preview{}, errors.New("no free preview port between 8443 and 8452 in Tailscale Serve")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Preview{}, err
	}
	target := "http://" + ln.Addr().String()
	base, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler:           NewPreviewProxy(access.owner, "https://"+host+":"+strconv.Itoa(port), spec.UI, spec.API, spec.APIPaths, spec.FSAllow),
		ReadHeaderTimeout: 10 * time.Second,
		// Upgraded HMR sockets and event streams outlive Close; ending this
		// context ends them, as their proxied requests carry it.
		BaseContext: func(net.Listener) context.Context { return base },
	}
	go srv.Serve(ln)
	closeLocal := func() { cancel(); srv.Close() }

	// Record before mapping, so a crash in between is still cleaned up.
	if err := p.record(mapping{port, target}, true); err != nil {
		closeLocal()
		return Preview{}, err
	}
	if _, err := p.ts.run(ctx, "serve", "--bg", "--https="+strconv.Itoa(port), "--set-path=/", target); err != nil {
		p.unmap(ctx, host, port, target)
		closeLocal()
		return Preview{}, errors.New("could not add the preview to Tailscale Serve")
	}
	if c, err := p.serveConfig(ctx); err != nil || !c.maps(host, port, target) {
		p.unmap(ctx, host, port, target)
		closeLocal()
		return Preview{}, errors.New("could not verify the preview in Tailscale Serve")
	}

	p.seq++
	lp := &livePreview{
		Preview: Preview{
			ID:       "pv-" + strconv.Itoa(p.seq),
			Name:     spec.Name,
			URL:      "https://" + host + ":" + strconv.Itoa(port) + "/",
			Port:     port,
			UI:       spec.UI,
			API:      spec.API,
			APIPaths: spec.APIPaths,
			Expires:  p.now().Add(time.Duration(spec.Minutes) * time.Minute).UTC().Truncate(time.Second),
		},
		target: target,
		srv:    srv,
		cancel: cancel,
	}
	id := lp.ID
	lp.timer = time.AfterFunc(time.Duration(spec.Minutes)*time.Minute, func() {
		// Close at once, even while a slow Start or Stop holds the lock.
		closeLocal()
		ctx, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := p.Stop(ctx, id); err != nil && !errors.Is(err, ErrPreviewNotFound) {
			log.Printf("preview %s: %v", id, err)
		}
	})
	p.live[id] = lp
	log.Printf("preview %s %q shared on port %d until %s", id, spec.Name, port, lp.Expires.Format(time.RFC3339))
	return lp.Preview, nil
}

// unmap removes the port's Serve mapping, only while it is still ours.
func (p *Previews) unmap(ctx context.Context, host string, port int, target string) error {
	c, err := p.serveConfig(ctx)
	if err != nil {
		return err
	}
	if c.maps(host, port, target) {
		if _, err := p.ts.run(ctx, "serve", "--bg", "--https="+strconv.Itoa(port), "--set-path=/", target, "off"); err != nil {
			return errors.New("could not remove the preview from Tailscale Serve")
		}
		if c, err := p.serveConfig(ctx); err != nil || c.maps(host, port, target) {
			return errors.New("could not verify the preview's removal from Tailscale Serve")
		}
	}
	return p.record(mapping{port, target}, false)
}

// Stop ends a preview's connections, then removes its Serve mapping.
func (p *Previews) Stop(ctx context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	lp, ok := p.live[id]
	if !ok {
		return ErrPreviewNotFound
	}
	lp.timer.Stop()
	// End its connections first, so nothing waits on Tailscale. Should Serve
	// refuse the change, the route points at a closed loopback port, and the
	// state file keeps it to remove when the core starts again.
	lp.cancel()
	lp.srv.Close()
	delete(p.live, id)
	host := strings.TrimPrefix(lp.URL, "https://")
	host = host[:strings.LastIndex(host, ":")]
	err := p.unmap(ctx, host, lp.Port, lp.target)
	log.Printf("preview %s %q stopped", id, lp.Name)
	return err
}

// List returns the previews shared now, oldest first.
func (p *Previews) List() []Preview {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []Preview{}
	for i := 1; i <= p.seq; i++ {
		if lp, ok := p.live["pv-"+strconv.Itoa(i)]; ok {
			out = append(out, lp.Preview)
		}
	}
	return out
}

// Close stops every preview, as the core shuts down.
func (p *Previews) Close(ctx context.Context) {
	for _, pv := range p.List() {
		if err := p.Stop(ctx, pv.ID); err != nil {
			log.Printf("preview %s: %v", pv.ID, err)
		}
	}
}

// Recover removes the Serve mappings a previous run left behind.
func (p *Previews) Recover(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	left, err := p.load()
	if err != nil || len(left) == 0 {
		return err
	}
	s, err := readStatus(ctx, p.ts, false)
	if err != nil {
		return errors.New("cannot read Tailscale status")
	}
	var errs []error
	for _, m := range left {
		if p.isLive(m.Target) {
			continue // started since this core came up
		}
		errs = append(errs, p.unmap(ctx, s.Self.DNSName, m.Port, m.Target))
	}
	return errors.Join(errs...)
}

func (p *Previews) isLive(target string) bool {
	for _, lp := range p.live {
		if lp.target == target {
			return true
		}
	}
	return false
}

func (p *Previews) load() ([]mapping, error) {
	b, err := os.ReadFile(p.state)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []mapping
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("preview state %s: %w", p.state, err)
	}
	return out, nil
}

// record adds or drops a mapping in the state file.
func (p *Previews) record(m mapping, add bool) error {
	list, err := p.load()
	if err != nil {
		return err
	}
	out := []mapping{}
	for _, old := range list {
		if old != m {
			out = append(out, old)
		}
	}
	if add {
		out = append(out, m)
	}
	if len(out) == 0 {
		if err := os.Remove(p.state); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, _ := json.Marshal(out)
	tmp := p.state + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.state)
}

// NewPreviewProxy, serving origin, sends the API paths to the API and everything else to
// the UI, both on loopback, so the app runs on one origin and needs no
// CORS. Only the owner's own devices get through: Serve names the tailnet
// user of every request, and leaves the name out for tagged devices.
// Vite's /@fs/ URLs read only the allowed folders, and secret-looking files
// are never served.
func NewPreviewProxy(owner, origin string, ui, api int, apiPaths, fsAllow []string) http.Handler {
	uiProxy, apiProxy := upstream(ui), upstream(api)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if owner == "" || !strings.EqualFold(r.Header.Get("Tailscale-User-Login"), owner) {
			http.Error(w, "this preview is only for the owner of this Mac", http.StatusForbidden)
			return
		}
		// Another site open on the owner's phone must not write to the app
		// or open its sockets with the owner's identity.
		safe := (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.Header.Get("Upgrade") == ""
		if o := r.Header.Get("Origin"); o != "" && !safe && !strings.EqualFold(o, origin) {
			http.Error(w, "cross-site request refused", http.StatusForbidden)
			return
		}
		p := r.URL.Path
		if !cleanPath(p) || !cleanPath(r.URL.RawPath) {
			http.Error(w, "bad path", http.StatusBadRequest)
			return
		}
		if secretPath(p) {
			http.Error(w, "not shared in a preview", http.StatusForbidden)
			return
		}
		if file, ok := strings.CutPrefix(p, "/@fs"); ok && (file == "" || file[0] == '/') {
			if !allowedFile(file, fsAllow) {
				http.Error(w, "not shared in a preview", http.StatusForbidden)
				return
			}
		}
		if api != 0 {
			for _, prefix := range apiPaths {
				if strings.HasPrefix(p, prefix) || p == strings.TrimSuffix(prefix, "/") {
					apiProxy.ServeHTTP(w, r)
					return
				}
			}
		}
		uiProxy.ServeHTTP(w, r)
	})
}

// cleanPath rejects dot segments and NULs, decoded once more as Vite would.
func cleanPath(p string) bool {
	for range 2 {
		if strings.ContainsRune(p, 0) || strings.Contains(p, "\\") {
			return false
		}
		for _, seg := range strings.Split(p, "/") {
			if seg == ".." || seg == "." {
				return false
			}
		}
		if next, err := url.PathUnescape(p); err == nil {
			p = next
		} else {
			return !strings.Contains(p, "%2e") && !strings.Contains(p, "%2E")
		}
	}
	return true
}

var secretFile = regexp.MustCompile(`(?i)^(\.env.*|\.git|\.ssh|\.npmrc|\.netrc|id_[a-z0-9]+|.*\.(pem|key|crt|p12|pfx))$`)

func secretPath(p string) bool {
	if unescaped, err := url.PathUnescape(p); err == nil {
		p = unescaped
	}
	for _, seg := range strings.Split(p, "/") {
		if secretFile.MatchString(seg) {
			return true
		}
	}
	return false
}

func allowedFile(file string, allow []string) bool {
	if unescaped, err := url.PathUnescape(file); err == nil {
		file = unescaped
	}
	file = filepath.Clean(file)
	if !inside(file, allow) {
		return false
	}
	// A link inside an allowed folder may point anywhere: judge where it leads.
	real, err := filepath.EvalSymlinks(file)
	return err == nil && inside(real, allow) && !secretPath(real)
}

func inside(file string, allow []string) bool {
	for _, dir := range allow {
		if rel, err := filepath.Rel(dir, file); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			return true
		}
	}
	return false
}

func upstream(port int) *httputil.ReverseProxy {
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(port)}
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target) // Host too, which Vite's host check expects
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			// Serve names the tailnet user; the app has no need of it.
			for name := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(name), "tailscale-") {
					pr.Out.Header.Del(name)
				}
			}
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "the app does not answer on its loopback port", http.StatusBadGateway)
		},
	}
}
