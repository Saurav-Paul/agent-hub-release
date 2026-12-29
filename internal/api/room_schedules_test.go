package api

import (
	"encoding/json"
	"testing"
	"time"

	"agent-hub/internal/rooms"
)

func TestConvertRepeatingSchedule(t *testing.T) {
	s, h, _ := roomServer(t)
	rooms.NewRunner(s)
	ctx := t.Context()
	tpl, err := s.SaveTemplate(ctx, rooms.RoomTemplate{Title: "Daily", Purpose: "Review", Task: "Check the queue", Agents: []rooms.PresetAgent{{Kind: "claude", Access: "read", Model: "haiku"}, {Kind: "codex", Access: "write"}}})
	if err != nil {
		t.Fatal(err)
	}
	src, err := s.SaveSchedule(ctx, rooms.Schedule{TemplateID: tpl.ID, Folder: t.TempDir(), At: time.Now().Add(time.Hour).Format("15:04"), Days: []int{1, 4}, Enabled: true, AutoEnd: true, IdleHours: 4})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/room-schedules/" + src.ID + "/one-off"
	code, draft := do(t, h, "GET", path, "")
	if code != 200 {
		t.Fatal(code, draft)
	}
	once := draft["once"].(map[string]any)
	agent := once["agent"].(map[string]any)
	at, _ := time.Parse(time.RFC3339, once["at"].(string))
	next, _ := time.Parse(time.RFC3339, src.NextRun)
	if !at.Equal(next) || once["folder"] != src.Folder || once["task"] != tpl.Task || once["template_id"] != "" || once["id"] != nil || agent["model"] != "haiku" || agent["access"] != "read" || once["auto_end"] != true || once["idle_hours"] != float64(4) {
		t.Fatal(draft)
	}
	if rows, err := s.Schedules(ctx); err != nil || len(rows) != 1 || !rows[0].Enabled {
		t.Fatal("preview mutated source", rows, err)
	}
	once["task"] = "Edited prompt"
	body, _ := json.Marshal(draft)
	code, out := do(t, h, "POST", path, string(body))
	if code != 200 || out["id"] == src.ID || out["task"] != "Edited prompt" || out["template_id"] != "" || out["enabled"] != true {
		t.Fatal(code, out)
	}
	if code, _ := do(t, h, "POST", path, string(body)); code != 400 {
		t.Fatal("second conversion", code)
	}
	if code, _ := do(t, h, "GET", "/api/room-schedules/"+out["id"].(string)+"/one-off", ""); code != 400 {
		t.Fatal("converted a one-off", code)
	}
	rows, err := s.Schedules(ctx)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, r := range rows {
		if r.ID == src.ID && (r.Enabled || r.TemplateID != tpl.ID || r.At != src.At) {
			t.Fatal(r)
		}
	}
	if templates, err := s.Templates(ctx); err != nil || len(templates) != 1 || templates[0].Task != tpl.Task || len(templates[0].Agents) != 2 {
		t.Fatal(templates, err)
	}
}
