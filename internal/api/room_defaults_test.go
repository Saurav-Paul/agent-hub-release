package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"

	"agent-hub/internal/rooms"
	"agent-hub/internal/settings"
	"agent-hub/internal/storage"
)

type defaultRoles struct{}

func (defaultRoles) RoleNames(context.Context) []string { return []string{"builder", "reviewer"} }
func (defaultRoles) Role(_ context.Context, name string) (string, string, error) {
	return name, "Test role", nil
}

func TestRoomDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	db, err := storage.Open(filepath.Join(home, "hub.db"), rooms.Schema, settings.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := rooms.New(db, nil)
	store.Roles = defaultRoles{}
	rooms.NewRunner(store) // Validate real room inputs without starting a turn.
	handler := func() http.Handler {
		h := http.NewServeMux()
		a := API{Rooms: store, Settings: settings.New(db, nil, home)}
		a.registerRooms(h)
		a.registerImprove(h)
		return h
	}
	h := handler()
	const path = "/api/settings/defaults"
	request := func(method, url string, body any, want int) map[string]any {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		code, got := do(t, h, method, url, string(raw))
		if code != want {
			t.Fatalf("%s %s: got %d %v", method, url, code, got)
		}
		return got
	}
	view := request("GET", path, nil, 200)
	d := view["defaults"].(map[string]any)
	if view["developments"] != filepath.Join(home, "Developments") || d["team"] != "build-pair" || d["kind"] != "claude" || d["access"] != "read" || d["claude_model"] != "sonnet" || d["cost_cap"] != 0.0 || d["token_cap"] != 0.0 || d["once"].(map[string]any)["cost_cap"] != nil {
		t.Fatal(view)
	}
	var writes int
	if err := db.QueryRow("SELECT count(*) FROM settings_written").Scan(&writes); err != nil || writes != 0 {
		t.Fatal(writes, err)
	}

	// The initial team and suggested agent are valid through the ordinary POSTs.
	team := []map[string]any{
		{"kind": "claude", "role": "builder", "access": "write", "model": d["claude_model"], "cost_cap": d["cost_cap"]},
		{"kind": "codex", "role": "reviewer", "access": "read", "token_cap": d["token_cap"]},
	}
	input := map[string]any{"title": "Builder and reviewer", "purpose": d["purpose"], "agents": team, "folder": home}
	room := request("POST", "/api/rooms", input, 200)
	id := room["id"].(string)
	added := request("POST", "/api/rooms/"+id+"/agents", map[string]any{"name": "Lark", "kind": d["kind"], "access": d["access"], "role": d["role"], "task": d["task"], "model": d["claude_model"], "cost_cap": d["cost_cap"]}, 200)
	if len(added["members"].([]any)) != 3 {
		t.Fatal(added)
	}

	ctx := t.Context()
	saved, err := store.SaveTemplate(ctx, rooms.RoomTemplate{Title: "Existing", Purpose: "Do not change"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := store.SaveSchedule(ctx, rooms.Schedule{TemplateID: saved.ID, Folder: home, At: "07:00"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	d["team"] = "second-opinions"
	d["folder"] = home
	d["recurring"] = saved.ID
	d["cost_cap"] = 0.0
	d["claude_model"] = "haiku"
	d["once"] = map[string]any{"kind": "codex", "access": "read", "role": "", "token_cap": 35000.0}
	request("PUT", path, d, 200)
	for key, bad := range map[string]any{"claude_model": "unknown", "team": "oops", "kind": "unknown", "role": "missing", "token_cap": -1, "cost_cap": -1, "access": "oops", "folder": "relative", "recurring": "unknown", "once": map[string]any{"kind": "claude", "access": "read", "pane": true}} {
		v := d[key]
		d[key] = bad
		request("PUT", path, d, 400)
		d[key] = v
	}
	h = handler()
	if got := request("GET", path, nil, 200)["defaults"]; !reflect.DeepEqual(got, d) {
		t.Fatalf("reload: %#v != %#v", got, d)
	}
	after, err := store.Get(ctx, id)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatal(after, err)
	}
	templates, err := store.Templates(ctx)
	if err != nil || !reflect.DeepEqual(templates, []rooms.RoomTemplate{*saved}) {
		t.Fatal(templates, err)
	}
	runs, err := store.Schedules(ctx)
	if err != nil || !reflect.DeepEqual(runs, []rooms.Schedule{*run}) {
		t.Fatal(runs, err)
	}
}
