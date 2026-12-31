// Package phone sets up private access to a loopback agent-hub core.
package phone

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type daemon struct {
	socket string
	binary string
}

func discover() daemon {
	var d daemon
	if home, err := os.UserHomeDir(); err == nil {
		socket := filepath.Join(home, ".local", "share", "agent-hub-tailscale", "ts.sock")
		if info, err := os.Stat(socket); err == nil && info.Mode()&os.ModeSocket != 0 {
			d.socket = socket
		}
	}
	d.binary, _ = exec.LookPath("tailscale")
	if d.binary == "" && runtime.GOOS == "darwin" && d.socket == "" {
		d.binary = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"
	}
	return d
}

func (d daemon) run(ctx context.Context, args ...string) ([]byte, error) {
	if d.socket != "" {
		args = append([]string{"--socket=" + d.socket}, args...)
	}
	// Never relay raw daemon output (including prefs) to the agent.
	cmd := exec.CommandContext(ctx, d.binary, args...)
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

const localAPI = "http://local-tailscaled.sock/localapi/v0/"

// The per-user daemon is also readable by launchd jobs without a CLI on
// PATH. For the standard app, let its CLI locate and authenticate the socket.
func (d daemon) read(ctx context.Context, path string, out any, args ...string) error {
	if d.socket == "" {
		b, err := d.run(ctx, args...)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, out)
	}
	tr := http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", d.socket)
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", localAPI+path, nil)
	if err != nil {
		return err
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("Tailscale status unavailable")
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}

type status struct {
	BackendState string
	TailscaleIPs []string
	CertDomains  []string
	Self         struct {
		DNSName string
		UserID  int64
	}
	Peer map[string]struct {
		UserID     int64
		ShareeNode bool
	}
	User map[string]struct{ LoginName string }
}

// owner is the login of the user this Mac belongs to.
func (s status) owner() string {
	return s.User[strconv.FormatInt(s.Self.UserID, 10)].LoginName
}

func (d daemon) status(ctx context.Context) (status, error) {
	return readStatus(ctx, d, false)
}

func (s status) ip() string {
	var ip string
	for _, str := range s.TailscaleIPs {
		if a, err := netip.ParseAddr(str); err == nil {
			ip = a.String()
			if a.Is4() {
				break
			}
		}
	}
	return ip
}

var tailName = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+\.ts\.net$`)

func (s status) certified() bool {
	if !tailName.MatchString(s.Self.DNSName) {
		return false
	}
	for _, name := range s.CertDomains {
		if strings.EqualFold(strings.TrimSuffix(name, "."), s.Self.DNSName) {
			return true
		}
	}
	return false
}

type config struct {
	TCP map[string]struct {
		HTTPS, HTTP bool
		TCPForward  string
	}
	Web map[string]struct {
		Handlers map[string]struct{ Proxy, Path, Text string }
	}
	AllowFunnel map[string]bool
	Foreground  map[string]config
}

var conflict = errors.New("port 443 has a conflicting Serve or Funnel configuration; leave it unchanged")

// Only trust a private, exclusive origin: another handler on the same
// origin could read the key from web storage or intercept the app's API.
func (c config) route(host, target string) (bool, error) {
	for name, on := range c.AllowFunnel {
		if on && strings.HasSuffix(name, ":443") {
			return false, conflict
		}
	}
	for _, fg := range c.Foreground {
		if ok, err := fg.route(host, target); ok || err != nil {
			return false, conflict
		}
	}
	tcp, used := c.TCP["443"]
	for hp, web := range c.Web {
		if !strings.HasSuffix(hp, ":443") {
			continue
		}
		root := web.Handlers["/"]
		if hp != host+":443" || len(web.Handlers) != 1 || root.Proxy != target || root.Path != "" || root.Text != "" || !tcp.HTTPS || tcp.HTTP || tcp.TCPForward != "" {
			return false, conflict
		}
	}
	if !used {
		return false, nil
	}
	if _, ok := c.Web[host+":443"]; !ok {
		return false, conflict
	}
	return true, nil
}

func (d daemon) route(ctx context.Context, host, target string) (bool, error) {
	var c config
	if d.read(ctx, "serve-config", &c, "serve", "status", "--json") != nil {
		return false, errors.New("cannot read Tailscale Serve configuration")
	}
	return c.route(host, target)
}

// Address returns the network information used by the desktop QR code.
// Keep the existing IP fallback when private HTTPS isn't configured.
func Address(ctx context.Context, port string) (state, ip, https string) {
	d := discover()
	s, err := d.status(ctx)
	if err != nil {
		return "", "", ""
	}
	if s.BackendState == "Running" && s.certified() && port != "" {
		if ok, _ := d.route(ctx, s.Self.DNSName, "http://127.0.0.1:"+port); ok {
			https = "https://" + s.Self.DNSName + "/"
		}
	}
	return s.BackendState, s.ip(), https
}

// Dial through tailscaled's UserDial endpoint in userspace mode, where
// neither the tailnet route nor MagicDNS need exist in the host OS.
// The HTTP transport still verifies TLS against the original DNS name.
func (d daemon) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if d.socket == "" {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", d.socket)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(8 * time.Second))
	req, _ := http.NewRequestWithContext(ctx, "POST", localAPI+"dial", nil)
	// LocalAPI compares this token literally, including case.
	req.Header.Set("Connection", "upgrade")
	req.Header.Set("Upgrade", "ts-dial")
	req.Header.Set("Dial-Host", host)
	req.Header.Set("Dial-Port", port)
	req.Header.Set("Dial-Network", "tcp")
	if err := req.Write(conn); err != nil {
		conn.Close()
		return nil, err
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil || res.StatusCode != 101 {
		conn.Close()
		return nil, errors.New("Tailscale could not dial Serve")
	}
	conn.SetDeadline(time.Time{})
	return conn, nil
}
