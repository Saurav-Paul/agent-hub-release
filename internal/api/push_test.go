package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/push"
	"agent-hub/internal/storage"
)

func TestPushRoutes(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "db"), push.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s, err := push.New(db, func() (string, context.Context) { return "test", t.Context() })
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a := &API{Push: s, DisableNative: true}
	a.registerPush(mux)
	call := func(method, path, data string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/push/"+path, strings.NewReader(data)))
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return strings.TrimSpace(w.Body.String())
	}
	if got := call("GET", "key", "", 200); got != `{"public_key":"`+s.PublicKey()+`"}` {
		t.Error("expected public key only")
	}
	call("POST", "subscriptions", "{}", 400)
	call("POST", "banner", `{"device":1,"notification_id":42}`, 204)
	call("POST", "banner", "{}", 400)
	body := fmt.Sprintf(`{"label":"phone","endpoint":"https://web.push.apple.com/test","keys":{"auth":"AAAAAAAAAAAAAAAAAAAAAA","p256dh":%q}}`, s.PublicKey())
	result := call("POST", "subscriptions", body, 200)
	var d push.Device
	if err := json.Unmarshal([]byte(result), &d); err != nil || d.ID == 0 || d.Label != "phone" {
		t.Fatal(result)
	}
	list := call("GET", "subscriptions", "", 200)
	if list != "["+result+"]" || strings.Contains(list, "endpoint") || strings.Contains(list, "auth") || strings.Contains(list, "p256dh") {
		t.Error("device list exposed credentials or lost devices")
	}
	call("DELETE", "subscriptions/0", "", 400)
	call("DELETE", fmt.Sprintf("subscriptions/%d", d.ID), "", 204)
	if got := call("GET", "subscriptions", "", 200); got != "[]" {
		t.Fatal(got)
	}
}
