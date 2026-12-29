package api

import (
	"net/http"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"agent-hub/internal/rooms"
	"agent-hub/internal/storage"
)

func roomServer(t *testing.T) (*rooms.Store, http.Handler, string) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := rooms.New(db, nil)
	r, err := s.Create(t.Context(), "Lark", "Test", "Work together", "")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&API{Rooms: s}).registerRooms(mux)
	return s, mux, r.ID
}

type testPresence struct{ calls atomic.Int32 }

func (*testPresence) Send(string, string) error { return nil }
func (*testPresence) Gone(string) bool          { return false }
func (p *testPresence) State(terminal string) string {
	p.calls.Add(1)
	return map[string]string{"t1": "blocked", "t2": "idle"}[terminal]
}

func TestRoomPresence(t *testing.T) {
	s, h, id := roomServer(t)
	ctx := t.Context()
	for name, term := range map[string]string{"Lark": "t1", "Otter": "t2", "Bee": ""} {
		if _, err := s.Join(ctx, id, name, "codex", term); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Leave(ctx, id, "Otter", "finished"); err != nil {
		t.Fatal(err)
	}
	p := &testPresence{}
	s.Waker = p
	for range 2 {
		code, out := do(t, h, "GET", "/api/rooms/"+id, "")
		if code != 200 {
			t.Fatalf("%d: %v", code, out)
		}
		members := out["room"].(map[string]any)["members"].([]any)
		for _, raw := range members {
			m := raw.(map[string]any)
			var want any
			if m["name"] == "Lark" {
				want = "blocked"
			}
			if m["state"] != want {
				t.Fatalf("unexpected state: %v", m)
			}
		}
	}
	if p.calls.Load() != 1 {
		t.Fatalf("queried Herdr %d times", p.calls.Load())
	}
}

func TestRoomManagerAnswers(t *testing.T) {
	s, h, id := roomServer(t)
	ctx := t.Context()
	path := "/api/rooms/" + id
	var pending []any
	for _, name := range []string{"Jay", "Jaybird", "Bee"} {
		if _, err := s.Join(ctx, id, name, "codex", ""); err != nil {
			t.Fatal(err)
		}
		q, err := s.Post(ctx, id, name, nil, "question", "Proceed?")
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, float64(q.ID))
	}
	check := func(want []any) {
		t.Helper()
		code, out := do(t, h, "GET", path, "")
		if code != 200 {
			t.Fatalf("%d: %v", code, out)
		}
		r := out["room"].(map[string]any)
		if r["waiting"] != float64(len(want)) || !slices.Equal(r["waiting_ids"].([]any), want) {
			t.Fatalf("waiting %v, want %v", r, want)
		}
	}
	if code, _ := do(t, h, "POST", path+"/messages", `{"kind":"plan","body":"No"}`); code != 400 {
		t.Fatalf("plan: %d", code)
	}
	check(pending)
	code, m := do(t, h, "POST", path+"/messages", `{"kind":"answer","to":["jaybird","Bee"],"body":"Yes"}`)
	if code != 200 || m["kind"] != "answer" {
		t.Fatalf("%d: %v", code, m)
	}
	check(pending[:1])
	code, m = do(t, h, "POST", path+"/messages", `{"body":"All clear"}`)
	if code != 200 || m["kind"] != "message" {
		t.Fatalf("%d: %v", code, m)
	}
	check(nil)
}

func TestRecoverRefusesWhatItCannotDo(t *testing.T) {
	s, h, id := roomServer(t)
	if _, err := s.Join(t.Context(), id, "Jay", "codex", "t1"); err != nil {
		t.Fatal(err)
	}
	path := "/api/rooms/" + id + "/agents/"
	for _, c := range []struct {
		who, body string
		want      int
	}{
		{"Jay", `{"action":"retry"}`, 400}, // not headless
		{"Jay", `{"action":`, 400},         // not JSON
		{"Nobody", `{"action":"retry"}`, 404},
	} {
		if code, out := do(t, h, "POST", path+c.who+"/recover", c.body); code != c.want {
			t.Errorf("%s %s: %d %v", c.who, c.body, code, out)
		}
	}
}
func TestRenameRoom(t *testing.T) {
	s, h, id := roomServer(t)
	path := "/api/rooms/" + id + "/title"
	if code, _ := do(t, h, "PUT", path, `{"title":"  "}`); code != 400 {
		t.Fatal(code)
	}
	if code, _ := do(t, h, "PUT", "/api/rooms/missing/title", `{"title":"Task"}`); code != 404 {
		t.Fatal(code)
	}
	if code, _ := do(t, h, "PUT", path, `{"title":"  Fix reports  "}`); code != 204 {
		t.Fatal(code)
	}
	r, err := s.Get(t.Context(), id)
	if err != nil || r.Title != "Fix reports" || r.TitleBy != "manager" {
		t.Fatal(r, err)
	}
}
