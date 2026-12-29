package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"agent-hub/docs"
)

func TestManualRoutes(t *testing.T) {
	h, _ := newServer(t)
	for _, path := range []string{"/api/docs", "/api/docs?q=rotate+access"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", path, nil)
		req.Host = addr
		h.ServeHTTP(w, req)
		var list []docs.Page
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != 200 || len(list) == 0 || list[0].Body != "" {
			t.Fatalf("%s: %d %v", path, w.Code, err)
		}
	}
	path := "/api/docs/schedules"
	code, out := do(t, h, "GET", path, "")
	p, _, _ := docs.Get("schedules")
	if code != 200 || out["body"] != p.Body {
		t.Fatal(code)
	}
	if code, _ = do(t, h, "GET", "/api/docs/unknown", ""); code != 404 {
		t.Fatal(code)
	}
	if code, _ = do(t, h, "POST", path, "{}"); code != 405 {
		t.Fatal(code)
	}
}
