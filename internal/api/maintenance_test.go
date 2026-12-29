package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/activity"
	"agent-hub/internal/events"
	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
	"agent-hub/internal/settings"
	"agent-hub/internal/storage"
	"agent-hub/internal/termhost"
)

func TestMaintenanceBackupAndExclusions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.db")
	db, err := storage.Open(path, rooms.Schema, activity.Schema, projects.Schema, termhost.Schema, settings.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	s := rooms.New(db, nil)
	// Kept rooms come from the stored setting, read inside the cleanup's own
	// transaction on the store's single connection.
	if err := settings.New(db, events.NewBus(), dir).SavePreference(ctx, "app-defaults", preferences{KeepRooms: []string{"lounge", "desk"}}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a := API{Rooms: s, Maintenance: &Maintenance{DB: db, Path: path}}
	a.registerMaintenance(mux)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().UTC().Add(-61 * 24 * time.Hour).Format(time.RFC3339)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, id := range []string{"lounge", "desk", "fresh", "busy", "scheduled", "follow", "run", "linked", "pane", "ended", "idle", "recent", "recentmark"} {
		exec("INSERT INTO rooms(id,title,task,status,budget,created_by,created_at,updated_at) VALUES(?,?,'test','archived',20,'manager',?,?)", id, id, old, old)
	}
	exec("UPDATE rooms SET status='open' WHERE id IN ('idle','pane','fresh')")
	exec("UPDATE rooms SET updated_at=? WHERE id='fresh'", time.Now().Add(-59*24*time.Hour).UTC().Format(time.RFC3339))
	exec("INSERT INTO room_members(room,name,kind,terminal,joined_at,cost) VALUES('pane','Jay','claude','t1',?,2.5),('idle','Wren','claude','',?,3.5)", old, old)
	exec("INSERT INTO room_messages(room,author,body,created_at) VALUES('idle','manager','keep in backup',?),('recent','manager','new',?)", old, now)
	exec("INSERT INTO room_marks(room,message,member,mark,created_at) VALUES('recentmark',1,'manager','pick',?)", now)
	exec("INSERT INTO room_turn_log(room,name,at,type,text) VALUES('busy','Jay',?,'turn','work')", now)
	exec("INSERT INTO room_schedules(id,template_id,folder,at,last_room,created_at) VALUES('s','t','/tmp','07:00','scheduled',?)", old)
	exec("INSERT INTO room_followups(schedule,room,proposal,due,task,thread,run_room) VALUES('s','follow',10,?,'task',1,'run')", old)
	exec("UPDATE rooms SET task='work depends on linked' WHERE id='fresh'")
	list, err := s.CleanupRooms(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "ended" || list[1].ID != "idle" || list[1].Messages != 1 || list[1].Cost != 3.5 {
		t.Fatal(list, err)
	}
	post := func(path string, data any, want int) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(data)
		code, r := do(t, mux, "POST", path, string(raw))
		if code != want {
			t.Fatalf("%d: %v", code, r)
		}
		return r
	}
	post("/api/room-cleanup", map[string]any{"rooms": list}, 400)
	post("/api/room-cleanup", map[string]any{"confirm": true, "rooms": []rooms.CleanupChoice{{ID: "lounge", Status: "archived", UpdatedAt: old}}}, 400)
	batch := map[string]any{"confirm": true, "rooms": list}
	exec("UPDATE rooms SET updated_at=? WHERE id='idle'", now)
	post("/api/room-cleanup", batch, 400)
	exec("UPDATE rooms SET updated_at=? WHERE id='idle'", old)
	if err := os.WriteFile(filepath.Join(dir, "backups"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	post("/api/room-cleanup", batch, 500)
	post("/api/database/compact", map[string]bool{"confirm": true}, 500)
	if err := os.Remove(filepath.Join(dir, "backups")); err != nil {
		t.Fatal(err)
	}
	saved := post("/api/room-cleanup", batch, 200)
	backup, err := storage.OpenReadOnly(filepath.Join(dir, saved["backup"].(string)))
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	var n int
	if err = backup.QueryRow("SELECT count(*) FROM rooms WHERE id IN ('ended','idle')").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if err = backup.QueryRow("SELECT count(*) FROM room_messages WHERE body='keep in backup'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err = db.QueryRow("SELECT count(*) FROM rooms WHERE id IN ('ended','idle')").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	activity.New(db, nil).Add(activity.Entry{Kind: "call", Output: strings.Repeat("x", 70000)})
	if err = db.QueryRow("SELECT length(output) FROM activity").Scan(&n); err != nil || n < 16384 || n > 16450 {
		t.Fatal(n, err)
	}
	u, err := storage.Usage(ctx, path)
	if err != nil || u.Activity < 16384 || u.Total < u.Activity {
		t.Fatal(u, err)
	}
	post("/api/database/compact", map[string]bool{"confirm": false}, 400)
	compact := post("/api/database/compact", map[string]bool{"confirm": true}, 200)
	if compact["backup"] == saved["backup"] {
		t.Fatal("overwrote a backup")
	}
	if err = db.QueryRow("SELECT count(*) FROM room_schedules WHERE id='s'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

// A kept room stays through a real cleanup on the store's one connection;
// reading the setting outside the cleanup's transaction would wait forever.
func TestCleanupKeepsStoredRooms(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.db")
	db, err := storage.Open(path, rooms.Schema, settings.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := API{Rooms: rooms.New(db, nil), Settings: settings.New(db, nil, dir)}
	old := time.Now().UTC().Add(-65 * 24 * time.Hour).Format(time.RFC3339)
	for _, id := range []string{"protected", "stale"} {
		if _, err := db.Exec("INSERT INTO rooms(id,title,task,status,budget,created_by,created_at,updated_at) VALUES(?,?,'test','archived',20,'manager',?,?)", id, id, old, old); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := a.Settings.SavePreference(ctx, "app-defaults", preferences{KeepRooms: []string{"protected"}}); err != nil {
		t.Fatal(err)
	}
	list, err := a.Rooms.CleanupRooms(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "stale" {
		t.Fatal(list, err)
	}
	if _, err = a.Rooms.CleanRooms(ctx, path, []rooms.CleanupChoice{{ID: "stale", Status: "archived", UpdatedAt: old}}); err != nil {
		t.Fatalf("cleanup: %v, db waits %d", err, db.Stats().WaitCount)
	}
	var id string
	if err := db.QueryRow("select id from rooms").Scan(&id); err != nil || id != "protected" {
		t.Fatal(id, err)
	}
}
