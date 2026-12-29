package api

import (
	"testing"

	"agent-hub/internal/rooms"
)

func TestRoomControls(t *testing.T) {
	s, h, _ := roomServer(t)
	rooms.NewRunner(s)
	r, err := s.Create(t.Context(), "manager", "Review", "Plan", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/rooms/" + r.ID
	code, out := do(t, h, "POST", path+"/agents", `{"name":"Jay","kind":"codex","access":"write","review_turns":true}`)
	if code != 200 || out["members"].([]any)[0].(map[string]any)["review_turns"] != true {
		t.Fatalf("add: %d %v", code, out)
	}
	for _, test := range []struct {
		path, body string
		want       int
	}{
		{path + "/agents/Jay/review", `{"action":"disable"}`, 204},
		{path + "/agents/Jay/review", `{"action":"approve","pending":"expired"}`, 400},
		{path + "/agents", `{"name":"Bee","kind":"codex","access":"read","review_turns":true}`, 400},
		{path + "/summary", "{}", 503},
		{"/api/rooms/missing/summary", "{}", 404},
	} {
		if code, out := do(t, h, "POST", test.path, test.body); code != test.want {
			t.Fatalf("%s %s: %d, %v", test.path, test.body, code, out)
		}
	}
}
