package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"agent-hub/internal/rooms"
)

func TestRoomTemplateRoutes(t *testing.T) {
	s, h, _ := roomServer(t)
	rooms.NewRunner(s)
	path := "/api/room-templates"
	body := `{"title":"Build","purpose":"Make changes","agents":[{"kind":"codex","access":"write","token_cap":5000}],"task":"Begin"}`
	code, out := do(t, h, "POST", path, body)
	if code != 200 || out["id"] == nil {
		t.Fatalf("save %d %v", code, out)
	}
	id := out["id"].(string)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	var ts []rooms.RoomTemplate
	if err := json.Unmarshal(rec.Body.Bytes(), &ts); err != nil || len(ts) != 1 || ts[0].ID != id {
		t.Fatalf("list %v %v", ts, err)
	}
	out["folder"] = t.TempDir()
	data, _ := json.Marshal(out)
	code, r := do(t, h, "POST", "/api/rooms", string(data))
	if code != 200 || len(r["members"].([]any)) != 1 {
		t.Fatalf("create %d %v", code, r)
	}
	if code, _ := do(t, h, "DELETE", path+"/"+id, ""); code != 204 {
		t.Fatal(code)
	}
	if code, _ := do(t, h, "POST", path, fmt.Sprintf(`{"id":%q,"title":"Edit","purpose":"Plan"}`, id)); code != 404 {
		t.Fatal(code)
	}
	if code, _ := do(t, h, "POST", path, `{"title":"Bad","purpose":"Bad","agents":[{"kind":"claude","access":"admin"}]}`); code != 400 {
		t.Fatal(code)
	}
}
