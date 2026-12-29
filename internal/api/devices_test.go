package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/storage"
)

func TestSettingsDevices(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"), DeviceSchema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Maintenance{DB: db}
	mux := http.NewServeMux()
	m.registerDevices(mux)
	const secret = "secret-test-key"
	h := GuardWith(Access{Addr: "127.0.0.1:7788", Key: secret, Seen: m.RecordDevice}, mux)
	req := func(ip, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/access/devices?private=value", nil)
		r.Host = "example.tailnet:7788"
		r.RemoteAddr = ip + ":1234"
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("X-Forwarded-For", "100.88.99.111")
		r.Header.Set("User-Agent", "iPhone Safari/17.0 secret-header")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if req("100.75.1.1", "wrong").Code != 401 {
		t.Fatal("invalid key accepted")
	}
	out := req("100.90.10.2", secret)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "Safari on iOS") || !strings.Contains(out.Body.String(), "100.90.10.2") {
		t.Fatal(out.Body)
	}
	if _, err := db.Exec("UPDATE access_devices SET last_seen=last_seen-10"); err != nil {
		t.Fatal(err)
	}
	var first int64
	db.QueryRow("SELECT last_seen FROM access_devices").Scan(&first)
	req("100.90.10.2", secret)
	var next int64
	db.QueryRow("SELECT last_seen FROM access_devices").Scan(&next)
	if first != next {
		t.Fatal("updated within one minute")
	}
	body := req("127.0.0.1", secret).Body.String()
	for _, bad := range []string{"secret", "private", "value", "100.75.1.1", "100.88.99.111", "127.0.0.1", "Safari/17"} {
		if strings.Contains(body, bad) {
			t.Fatal(body)
		}
	}
	if strings.Count(body, "Safari on iOS") != 2 {
		t.Fatal(body)
	}
	if code, _ := do(t, mux, "DELETE", "/api/access/devices/1", ""); code != 204 {
		t.Fatal(code)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM access_devices").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}
