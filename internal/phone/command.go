package phone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type device struct {
	ID        int64  `json:"id"`
	Label     string `json:"label"`
	CreatedAt string `json:"created_at"`
	LastOK    string `json:"last_ok,omitempty"`
}

type report struct {
	Tailscale    bool     `json:"tailscale"`
	ShieldsDown  bool     `json:"shields_down"`
	Certificates bool     `json:"certificates"`
	Core         bool     `json:"core"`
	Route        bool     `json:"route"`
	HTTPS        bool     `json:"https"`
	Subscribed   bool     `json:"subscribed"`
	PushAccepted bool     `json:"push_accepted"`
	URL          string   `json:"url,omitempty"`
	Devices      []device `json:"devices"`
	Next         string   `json:"next"`
	Error        string   `json:"error,omitempty"`
}

func Command(args []string, out io.Writer) error {
	usage := errors.New("usage: agent-hub phone setup|status|off [--json] [--port 7788]")
	if len(args) == 0 || (args[0] != "setup" && args[0] != "status" && args[0] != "off") {
		return usage
	}
	fs := flag.NewFlagSet("phone", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output a machine-readable status")
	port := fs.Int("port", 7788, "loopback core port")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *port < 1 || *port > 65535 {
		return usage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	d := discover()
	local := &http.Transport{DisableKeepAlives: true}
	remote := &http.Transport{DisableKeepAlives: true, DialContext: d.dial, TLSHandshakeTimeout: 15 * time.Second}
	result := report{Devices: []device{}}
	err := result.check(ctx, d, args[0], "http://127.0.0.1:"+strconv.Itoa(*port), local, remote)
	if err != nil {
		result.Error = err.Error()
		result.Next = result.Error
	}
	if *asJSON {
		if encErr := json.NewEncoder(out).Encode(result); encErr != nil {
			return encErr
		}
	} else {
		if args[0] != "off" {
			fmt.Fprintf(out, "Tailscale: %t\nShields down: %t\nHTTPS certificates: %t\nCore and web app: %t\nPrivate route: %t\nHTTPS verified: %t\nPhone subscribed: %t\nPush accepted: %t\n", result.Tailscale, result.ShieldsDown, result.Certificates, result.Core, result.Route, result.HTTPS, result.Subscribed, result.PushAccepted)
			for _, dev := range result.Devices {
				fmt.Fprintf(out, "Device %d %q, last accepted push %q\n", dev.ID, dev.Label, dev.LastOK)
			}
		}
		if result.URL != "" {
			fmt.Fprintln(out, result.URL)
		}
		if err == nil {
			fmt.Fprintln(out, result.Next)
		}
	}
	return err
}

func (r *report) check(ctx context.Context, d daemon, action, target string, local, remote http.RoundTripper) error {
	s, err := d.status(ctx)
	if err != nil {
		return errors.New("cannot read Tailscale status; check the daemon and CLI")
	}
	host := s.Self.DNSName
	r.Tailscale = s.BackendState == "Running"
	r.Certificates = s.certified()
	if !r.Tailscale || !tailName.MatchString(host) {
		return errors.New("connect Tailscale, sign in and enable MagicDNS")
	}
	r.Route, err = d.route(ctx, host, target)
	if err != nil {
		return err
	}
	if action == "off" {
		if r.Route {
			if err := d.change(ctx, host, target, false); err != nil {
				return err
			}
			r.Route = false
		}
		r.Next = "The agent-hub HTTPS route is off."
		return nil
	}
	var prefs struct{ ShieldsUp *bool }
	if d.read(ctx, "prefs", &prefs, "debug", "prefs") != nil || prefs.ShieldsUp == nil {
		return errors.New("cannot check Tailscale Shields Up")
	}
	r.ShieldsDown = !*prefs.ShieldsUp
	r.Core = coreReady(ctx, local, target)
	if r.Core {
		body, ok := get(ctx, local, target+"/api/push/subscriptions", 200)
		if !ok || json.Unmarshal(body, &r.Devices) != nil {
			return errors.New("cannot read push subscriptions from this core")
		}
		for _, dev := range r.Devices {
			switch dev.Label {
			case "iPhone", "iPad", "Android":
				r.Subscribed = true
				r.PushAccepted = r.PushAccepted || dev.LastOK != ""
			}
		}
	}
	if !r.ShieldsDown {
		return errors.New("Shields Up is on; review incoming connections before enabling phone access")
	}
	if !r.Certificates {
		return errors.New("enable MagicDNS and HTTPS Certificates at https://login.tailscale.com/admin/dns and retry")
	}
	if !r.Core {
		return errors.New("start the loopback agent-hub core with its built web interface")
	}
	if !r.Route {
		if action == "status" {
			r.Next = "Run agent-hub phone setup to enable private HTTPS."
			return nil
		}
		if err := d.change(ctx, host, target, true); err != nil {
			return err
		}
		r.Route = true
	}
	r.URL = "https://" + host + "/"
	if err := verifyHTTPS(ctx, remote, r.URL); err != nil {
		return err
	}
	r.HTTPS = true
	switch {
	case !r.Subscribed:
		r.Next = "Scan the private QR code, tap Set up this phone, add to Home Screen, then turn on alerts from the icon."
	case !r.PushAccepted:
		r.Next = "Send a test with the phone locked and check that device’s last_ok."
	default:
		r.Next = "Confirm the intended phone received the test on its Lock Screen. Provider acceptance alone cannot verify delivery."
	}
	return nil
}

// Always name the root mount, including for off. Never reset Serve, change
// Tailscale preferences or turn on Funnel. Re-read before and after writing.
func (d daemon) change(ctx context.Context, host, target string, enable bool) error {
	current, err := d.route(ctx, host, target)
	if err != nil || current == enable {
		return err
	}
	args := []string{"serve", "--bg", "--https=443", "--set-path=/", target}
	if !enable {
		args = append(args, "off")
	}
	if _, err := d.run(ctx, args...); err != nil {
		return errors.New("could not update the private Serve route; check Tailscale CLI permissions and phone status")
	}
	if ok, err := d.route(ctx, host, target); err != nil || ok != enable {
		return errors.New("could not verify the Serve change; inspect Tailscale Serve status")
	}
	return nil
}

// RoundTrip never follows redirects. No access key or cookie is needed.
func get(ctx context.Context, tr http.RoundTripper, url string, status int) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, false
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		return nil, false
	}
	defer res.Body.Close()
	if res.StatusCode != status {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return b, err == nil
}

func app(ctx context.Context, tr http.RoundTripper, url string) bool {
	b, ok := get(ctx, tr, url, 200)
	return ok && bytes.Contains(b, []byte("<title>agent-hub</title>"))
}

func coreReady(ctx context.Context, tr http.RoundTripper, target string) bool {
	var v struct {
		Version string
		API     int
	}
	b, ok := get(ctx, tr, target+"/api/version", 200)
	return ok && json.Unmarshal(b, &v) == nil && v.API > 0 && v.Version != "" && app(ctx, tr, target+"/")
}

func verifyHTTPS(ctx context.Context, tr http.RoundTripper, url string) error {
	health, ok := get(ctx, tr, url+"healthz", 200)
	if !ok || strings.TrimSpace(string(health)) != "ok" {
		return errors.New("HTTPS /healthz failed: expected 200 ok; check Serve and certificate readiness")
	}
	if !app(ctx, tr, url) {
		return errors.New("HTTPS / failed: expected the agent-hub web app")
	}
	b, ok := get(ctx, tr, url+"api/version", 401)
	var v struct{ Error string }
	if !ok || json.Unmarshal(b, &v) != nil || v.Error != "key required" {
		return errors.New("HTTPS /api/version failed: expected 401 key required; check access protection before pairing")
	}
	return nil
}
