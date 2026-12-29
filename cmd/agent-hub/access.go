package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"

	"agent-hub/internal/api"
	"agent-hub/internal/storage"
)

// GET /api/version answers {version, api}. Like the rest of the API it
// needs the key from other machines; only /healthz answers without it.
//
// apiVersion is bumped when the HTTP API changes in a way an older app
// cannot follow. The desktop app warns when it expects another.
const apiVersion = 1

// Release snapshots carry the tag even when built outside a Git checkout.
//
//go:embed VERSION
var versionFile string

func buildVersion() string {
	if v := strings.TrimSpace(versionFile); v != "dev" && v != "" {
		return v
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	rev, dirty := "", false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if rev == "" {
		return "dev"
	}
	if dirty {
		rev += "+"
	}
	return rev
}

// isLoopback says whether addr listens on this machine only.
func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// remoteAddrError refuses a listen address that is neither loopback nor a
// wildcard: bound to one LAN address, this machine's own agents and hooks
// could not reach it without the key.
func remoteAddrError(addr string) error {
	if isLoopback(addr) {
		return nil
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		return nil
	}
	return fmt.Errorf("-addr %s: serve on this machine only (127.0.0.1:PORT) or on every address (0.0.0.0:PORT); one network address alone would lock out this machine's own agents", addr)
}

// localAddr is how processes on this machine reach a server on addr.
func localAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || isLoopback(addr) {
		return addr
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return addr
}

// keyPath is where the remote-access key lives, beside the database.
func keyPath(dbPath string) string { return filepath.Join(filepath.Dir(dbPath), "access.key") }

// accessKey reads the remote-access key, creating it the first time.
func accessKey(dbPath string) (string, error) {
	p := keyPath(dbPath)
	if b, err := os.ReadFile(p); err == nil {
		if k := strings.TrimSpace(string(b)); k != "" {
			return k, nil
		}
		return "", fmt.Errorf("%s is empty (an interrupted first start?); delete it and start agent-hub again to make a new key", p)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return writeKey(dbPath, false)
}

func writeKey(dbPath string, replace bool) (string, error) {
	p := keyPath(dbPath)
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	k := base64.RawURLEncoding.EncodeToString(raw)
	// Preserve the existing format for rotated keys.
	if replace {
		k = "ah1_" + k
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	// Written in full to a temporary file, then linked into place: the key
	// file is never seen half written, and of two starts at once the
	// first link wins and the other reads it.
	f, err := os.CreateTemp(filepath.Dir(p), ".access.key-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(k + "\n"); err != nil {
		f.Close()
		return "", err
	}
	if err := errors.Join(f.Chmod(0o600), f.Sync(), f.Close()); err != nil {
		return "", err
	}
	if replace {
		if err := os.Rename(f.Name(), p); err != nil {
			return "", err
		}
		return k, nil
	}
	if err := os.Link(f.Name(), p); errors.Is(err, os.ErrExist) {
		return accessKey(dbPath)
	} else if err != nil {
		return "", err
	}
	return k, nil
}

type accessKeys struct {
	mu       sync.Mutex
	key      string
	lifetime context.Context
	revoke   context.CancelFunc
}

func newAccessKeys(key string) *accessKeys {
	ctx, cancel := context.WithCancel(context.Background())
	return &accessKeys{key: key, lifetime: ctx, revoke: cancel}
}

func (k *accessKeys) current() (string, context.Context) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.key, k.lifetime
}

func (k *accessKeys) rotate(dbPath string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key, err := writeKey(dbPath, true)
	if err != nil {
		return "", err
	}
	k.revoke()
	k.key = key
	k.lifetime, k.revoke = context.WithCancel(context.Background())
	return key, nil
}

// accessHandlers serve the version, and what the app needs to connect
// from elsewhere: the key is shown only to this machine.
func accessHandlers(mux *http.ServeMux, addr, dbPath string, keys *accessKeys) {
	// Both Reveal and the locally generated QR use this explicit request.
	// Keep the secret out of the app's normal connection checks.
	mux.HandleFunc("POST /api/access/reveal", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !api.IsLocal(r) {
			http.Error(w, "Available only on this Mac", http.StatusForbidden)
			return
		}
		key, _ := keys.current()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"key": key})
	})
	mux.HandleFunc("POST /api/access/rotate", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !api.IsLocal(r) {
			http.Error(w, "Only the local app can rotate the key", http.StatusForbidden)
			return
		}
		var in struct {
			Confirm bool `json:"confirm"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in) != nil || !in.Confirm {
			http.Error(w, "Confirm key rotation", http.StatusBadRequest)
			return
		}
		key, err := keys.rotate(dbPath)
		if err != nil {
			http.Error(w, "Could not save a new key", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"key": key})
	})
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"version": buildVersion(), "api": apiVersion})
	})
	mux.HandleFunc("GET /api/access", func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{"remote": !isLoopback(addr), "addr": addr}
		if api.IsLocal(r) {
			out["local"] = true
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(out)
	})
}

// keyCmd prints the key other machines use to reach this agent-hub.
func keyCmd(args []string) error {
	fs := flag.NewFlagSet("key", flag.ExitOnError)
	dbPath := fs.String("db", storage.DefaultPath(), "SQLite database file; the key lives beside it")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: agent-hub key [-db path]")
		fmt.Fprintln(fs.Output(), "Prints the key the desktop app asks for when it connects from another machine.")
		fmt.Fprintln(fs.Output(), "Other devices need it: over the network (serve -addr 0.0.0.0:7788) or relayed by Tailscale.")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected %q: key takes flags only", fs.Arg(0))
	}
	k, err := accessKey(*dbPath)
	if err != nil {
		return err
	}
	fmt.Println(k)
	return nil
}
