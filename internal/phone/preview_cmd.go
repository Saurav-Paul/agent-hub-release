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

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

// PreviewCommand asks the loopback core to share, list or stop previews.
func PreviewCommand(args []string, out io.Writer) error {
	usage := errors.New(`usage: agent-hub preview check|list [--json]
       agent-hub preview start --name NAME --ui PORT [--api PORT] [--api-path /api/]... [--fs-allow DIR]... [--minutes 120] [--json]
       agent-hub preview stop ID [--json]`)
	if len(args) == 0 {
		return usage
	}
	sub, args := args[0], args[1:]
	var id string
	if sub == "stop" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		id, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("preview "+sub, flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	port := fs.Int("port", 7788, "loopback core port")
	var spec PreviewSpec
	var apiPaths, fsAllow listFlag
	if sub == "start" {
		fs.StringVar(&spec.Name, "name", "", "what is shared, e.g. the worktree's branch")
		fs.IntVar(&spec.UI, "ui", 0, "loopback port of the web UI")
		fs.IntVar(&spec.API, "api", 0, "loopback port of the API")
		fs.Var(&apiPaths, "api-path", "path prefix sent to the API (repeatable; default /api/)")
		fs.Var(&fsAllow, "fs-allow", "folder that Vite /@fs/ URLs may read (repeatable)")
		fs.IntVar(&spec.Minutes, "minutes", 0, "minutes until it closes by itself (default 120, at most 480)")
	}
	if fs.Parse(args) != nil || fs.NArg() != 0 || *port < 1 || *port > 65535 {
		return usage
	}
	spec.APIPaths, spec.FSAllow = apiPaths, fsAllow
	base := "http://127.0.0.1:" + strconv.Itoa(*port) + "/api/previews"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var method, url string
	var body any
	switch {
	case sub == "check" && id == "":
		method, url = "GET", base+"/access"
	case sub == "list":
		method, url = "GET", base
	case sub == "start":
		method, url, body = "POST", base, spec
	case sub == "stop" && id != "":
		method, url = "DELETE", base+"/"+id
	default:
		return usage
	}
	raw, err := call(ctx, method, url, body)
	if err != nil {
		return err
	}
	if *asJSON {
		_, err := out.Write(raw)
		return err
	}
	switch sub {
	case "check":
		var a PreviewAccess
		json.Unmarshal(raw, &a)
		fmt.Fprintf(out, "Tailscale: %t\nHTTPS certificates: %t\nShields down: %t\nFunnel off: %t\nPeers of other users: %d\n", a.Tailscale, a.Certificates, a.ShieldsDown, a.FunnelOff, a.OtherUsers)
		if a.Error != "" {
			fmt.Fprintln(out, "Not ready:", a.Error)
		} else {
			fmt.Fprintln(out, "Ready to share previews.")
		}
	case "list":
		var list []Preview
		json.Unmarshal(raw, &list)
		if len(list) == 0 {
			fmt.Fprintln(out, "No previews.")
		}
		for _, p := range list {
			fmt.Fprintf(out, "%s %q %s until %s\n", p.ID, p.Name, p.URL, p.Expires.Local().Format("15:04"))
		}
	case "start":
		var p Preview
		json.Unmarshal(raw, &p)
		fmt.Fprintf(out, "%s %q until %s\n%s\n", p.ID, p.Name, p.Expires.Local().Format("15:04"), p.URL)
	case "stop":
		fmt.Fprintln(out, "Stopped", id)
	}
	return nil
}

func call(ctx context.Context, method, url string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
	if err != nil {
		return nil, errors.New("the agent-hub core does not answer on loopback; start it first")
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusNotFound && strings.HasSuffix(url, "/access") {
		return nil, errors.New("this core has no previews (a test copy, or an older version)")
	}
	if res.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return nil, errors.New(e.Error)
		}
		return nil, fmt.Errorf("the core answered %d", res.StatusCode)
	}
	return raw, nil
}
