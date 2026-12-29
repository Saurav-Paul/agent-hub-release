package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
	"agent-hub/internal/settings"
	"agent-hub/internal/storage"
)

func TestAssistantConfirm(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	t.Setenv("HOME", home)
	testBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(testBin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(testBin, kind), []byte("#!/bin/sh\necho '{\"models\":[]}'\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	db, err := storage.Open(filepath.Join(home, "test.db"), rooms.Schema, settings.Schema, projects.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := rooms.New(db, nil)
	rooms.NewRunner(s)
	prefs := settings.New(db, nil, home)
	ask := s.EnableAssistant(home, prefs, nil)
	a := API{Rooms: s, Settings: prefs, Projects: projects.New(db, nil)}
	h := http.NewServeMux()
	a.registerAssistant(h)
	check := func(method, path, body string, want int) map[string]any {
		t.Helper()
		code, out := do(t, h, method, "/api/assistant"+path, body)
		if code != want {
			t.Fatal(code, out)
		}
		return out
	}
	check("PUT", "/defaults", `{"kind":"claude","model":"bad"}`, 400)
	check("PUT", "/defaults", `{"kind":"other","model":"opus"}`, 400)
	check("PUT", "/defaults", `{"kind":"claude","model":"opus"}`, 204)
	fresh := rooms.New(db, nil).EnableAssistant(home, settings.New(db, nil, home), nil)
	if v, err := fresh.View(ctx); err != nil || v.Model != "opus" || v.Kind != "claude" {
		t.Fatal(v, err)
	}
	check("POST", "/messages", `{"body":"Please set up a room"}`, 200)
	opts := check("GET", "/defaults", "", 200)
	if opts["model"] != "opus" || opts["messages"] != nil || opts["room"] != nil {
		t.Fatal(opts)
	}
	data, _ := json.Marshal(check("GET", "", "", 200))
	for _, key := range []string{"cap", "spent", "cost", "cost_cap", "token_cap", "capped"} {
		if strings.Contains(string(data), `"`+key+`":`) {
			t.Fatal(string(data))
		}
	}
	if _, err := db.Exec("UPDATE room_members SET prompted=(SELECT max(id) FROM room_messages)"); err != nil {
		t.Fatal(err)
	}
	propose := func(p rooms.AssistantAction) string {
		t.Helper()
		msg, err := ask.Propose(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("/decisions/%d", msg.ID)
	}
	create := rooms.AssistantAction{Action: "create_room", Title: "Test", Body: "Check it", Folder: home}
	cancelled := propose(create)
	check("POST", cancelled, `{"decision":"cancel"}`, 204)
	check("POST", cancelled, `{"decision":"confirm"}`, 400)
	path := propose(create)
	check("POST", path, `{}`, 400)
	check("POST", path, `{"decision":"approve"}`, 400)
	if list, err := s.List(ctx); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	check("POST", path, `{"decision":"confirm","title":"Changed"}`, 204)
	check("POST", path, `{"decision":"confirm"}`, 400)
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0].Title != "Test" {
		t.Fatal(list, err)
	}
	room := list[0].ID
	msg := propose(rooms.AssistantAction{Action: "post_message", Body: "Approved", Room: room})
	if ms, err := s.Messages(ctx, room, 0, 10); err != nil || len(ms) != 0 {
		t.Fatal(ms, err)
	}
	check("POST", msg, `{"decision":"confirm"}`, 204)
	if ms, err := s.Messages(ctx, room, 0, 10); err != nil || len(ms) != 1 || ms[0].Author != "manager" {
		t.Fatal(ms, err)
	}
	once := propose(rooms.AssistantAction{Action: "one_off", Folder: home, At: time.Now().Add(time.Hour).Format(time.RFC3339), Body: "Check logs"})
	if l, err := s.Schedules(ctx); err != nil || len(l) != 0 {
		t.Fatal(l, err)
	}
	check("PUT", "/defaults", `{"kind":"codex","model":""}`, 204)
	check("POST", once, `{"decision":"confirm"}`, 204)
	if l, err := s.Schedules(ctx); err != nil || len(l) != 1 || l[0].Agent.Access != "read" || l[0].Agent.CostCap != 0 || l[0].Agent.Kind != "claude" || l[0].Agent.Model != "opus" {
		t.Fatal(l, err)
	}
	if _, err := a.Projects.SaveProject(ctx, projects.Project{Name: "Example", Folders: []string{home}}, true, "manager"); err != nil {
		t.Fatal(err)
	}
	task := propose(rooms.AssistantAction{Action: "add_task", Project: "example", Title: "Test task", Body: "Check project"})
	if l, err := a.Projects.Tasks(ctx, "example"); err != nil || len(l) != 0 {
		t.Fatal(l, err)
	}
	check("POST", task, `{"decision":"confirm"}`, 204)
	if l, err := a.Projects.Tasks(ctx, "example"); err != nil || len(l) != 1 || l[0].Status != "todo" {
		t.Fatal(l, err)
	}
	if _, err := ask.Navigate(ctx, "/rooms/"+room); err != nil {
		t.Fatal(err)
	}
}
