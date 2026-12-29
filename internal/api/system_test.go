package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"agent-hub/internal/sysinfo"
)

func TestSystemRetainsOtherSections(t *testing.T) {
	a := API{System: func(context.Context) sysinfo.Snapshot {
		return sysinfo.Snapshot{Storage: sysinfo.Storage{Error: "no Data volume"}, Battery: sysinfo.Battery{Percent: 43}, VPN: sysinfo.Network{State: "Connected", Up: true}}
	}}
	mux := http.NewServeMux()
	a.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/system", nil))
	var result sysinfo.Snapshot
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Storage.Error == "" || result.Battery.Percent != 43 || !result.VPN.Up {
		t.Fatal(w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/system", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatal(w.Code)
	}
}
