package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/rooms"
	"agent-hub/internal/settings"
	"agent-hub/internal/storage"
)

func TestDesktopConnectLocalOnly(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "Library/Application Support/Claude/claude_desktop_config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	a := API{Maintenance: &Maintenance{}, Settings: settings.New(nil, nil, home)}
	mux := http.NewServeMux()
	a.registerPreferences(mux)
	for _, tc := range []struct {
		host, peer, body string
		status           int
	}{
		{"100.100.1.1:7788", "127.0.0.1:42", `{"confirm":true}`, 403},
		{"localhost:7788", "100.100.1.1:42", `{"confirm":true}`, 403},
		{"localhost:7788", "127.0.0.1:42", `{}`, 400},
		{"localhost:7789", "127.0.0.1:42", `{"confirm":true}`, 400},
		{"127.0.0.1:7788", "127.0.0.1:42", `{"confirm":true}`, 200},
	} {
		req := httptest.NewRequest("POST", "/api/settings/connect/claude-desktop", strings.NewReader(tc.body))
		req.Host, req.RemoteAddr = tc.host, tc.peer
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%v: %d %v", tc, rec.Code, rec.Body)
		}
		_, err := os.Stat(path)
		if (err == nil) != (tc.status == 200) {
			t.Fatalf("unexpected config state: %v", err)
		}
	}
}

func TestSettingsBackupPreview(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.db")
	db, err := storage.Open(path, settings.Schema, rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	called := 0
	a := API{Rooms: rooms.New(db, nil), Maintenance: &Maintenance{DB: db, Path: path}, Settings: settings.New(db, nil, dir), Fallback: func(string, string, string, string) { called++ }}
	mux := http.NewServeMux()
	a.registerMaintenance(mux)
	check := func(method, path string, data any, want int) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(data)
		code, out := do(t, mux, method, "/api/settings/"+path, string(raw))
		if code != want {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		return out
	}
	p := check("GET", "preferences", nil, 200)
	if p["keep"] != float64(0) || p["awake"].(map[string]any)["minutes"] != float64(240) {
		t.Fatal(p)
	}
	check("POST", "test-notification", nil, 204)
	if called != 1 {
		t.Fatal(called)
	}
	check("PUT", "preferences", map[string]any{"awake": awakeDefaults{42, true}}, 400)
	check("PUT", "preferences", map[string]any{"awake": awakeDefaults{60, false}}, 200)
	list := func() []any { return check("GET", "backups", nil, 200)["backups"].([]any) }
	if len(list()) != 0 {
		t.Fatal("missing directory")
	}
	root := filepath.Join(dir, "backups")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, sec int64) {
		file := filepath.Join(root, name)
		if err := os.WriteFile(file, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, time.Unix(sec, 0), time.Unix(sec, 0)); err != nil {
			t.Fatal(err)
		}
	}
	write("hub-old.db", 100)
	write("hub-old.db-shm", 400)
	write("hub-new.db", 300)
	write("other.db", 1)
	write("hub-1.partial", 1)
	if err := os.Symlink(path, filepath.Join(root, "hub-link.db")); err != nil {
		t.Fatal(err)
	}
	files := list()
	if len(files) != 2 || files[0].(map[string]any)["name"] != "hub-new.db" {
		t.Fatal(files)
	}
	payload := map[string]any{"keep": 1, "files": files[1:], "confirm": true}
	check("POST", "backups/prune", payload, 409)
	p = check("PUT", "preferences", map[string]int{"keep": 1}, 200)
	if p["awake"].(map[string]any)["minutes"] != float64(60) || len(list()) != 2 {
		t.Fatal(p)
	}
	check("POST", "backups/prune", map[string]any{"keep": 1, "files": files[1:]}, 400)
	check("POST", "backups/prune", map[string]any{"keep": 1, "files": []any{map[string]string{"name": "../hub.db"}}, "confirm": true}, 409)
	write("hub-old.db", 150)
	check("POST", "backups/prune", payload, 409)
	payload["files"] = list()[1:]
	write("hub-old.db-wal", 160)
	check("POST", "backups/prune", payload, 409)
	if len(list()) != 2 {
		t.Fatal("removed unconfirmed backup")
	}
	payload["files"] = list()[1:]
	check("POST", "backups/prune", payload, 204)
	check("POST", "backups/prune", payload, 409)
	for _, n := range []string{"hub-old.db", "hub-old.db-shm", "hub-old.db-wal"} {
		if _, err := os.Stat(filepath.Join(root, n)); !os.IsNotExist(err) {
			t.Fatal(n, err)
		}
	}
	for _, n := range []string{"hub-new.db", "other.db", "hub-link.db", "hub-1.partial"} {
		if _, err := os.Stat(filepath.Join(root, n)); err != nil {
			t.Fatal(n, err)
		}
	}
}
