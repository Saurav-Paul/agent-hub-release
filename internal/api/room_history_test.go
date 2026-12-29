package api

import (
	"agent-hub/internal/events"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/kb"
	"agent-hub/internal/rooms"
	"agent-hub/internal/sessions"
	"agent-hub/internal/storage"
)

func TestRoomHistoryRoutes(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), kb.Schema, rooms.Schema, sessions.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := rooms.MigrateSearch(db); err != nil {
		t.Fatal(err)
	}
	rs := rooms.New(db, nil)
	r, err := rs.Create(ctx, "manager", "Kitchen", "Choose a colour", "")
	if err != nil {
		t.Fatal(err)
	}
	m, err := rs.Post(ctx, r.ID, "manager", nil, "", "Paint it blue")
	if err != nil {
		t.Fatal(err)
	}
	run := func(_ context.Context, prompt, schema string) (json.RawMessage, error) {
		if !strings.Contains(prompt, m.Body) || !json.Valid([]byte(schema)) {
			t.Error("missing message or invalid schema")
		}
		return json.RawMessage(`{"purpose":"Choose paint","decisions":"Blue","outcome":"Pending","open_items":"Paint"}`), nil
	}
	mux := http.NewServeMux()
	notes := kb.New(db, nil)
	bus := events.NewBus()
	captures, stop := bus.Subscribe()
	defer stop()
	service := sessions.New(db, bus, nil, notes, run, "")
	go service.Run(ctx)
	(&API{Rooms: rs, Store: notes, Sessions: service}).Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/rooms/search?q=blue", nil))
	var hits []rooms.SearchHit
	if err := json.Unmarshal(rec.Body.Bytes(), &hits); err != nil || len(hits) != 1 || hits[0].ID != m.ID {
		t.Fatalf("search: %d %v", rec.Code, rec.Body)
	}
	if code, out := do(t, mux, "POST", "/api/rooms/"+r.ID+"/note", "{}"); code != 204 {
		t.Fatalf("draft: %d %v", code, out)
	}
	select {
	case event := <-captures:
		list, err := service.Captures(ctx, "open")
		if event.Type != "capture.created" || err != nil || len(list) != 1 || list[0].Session != r.ID {
			t.Fatalf("draft %+v: %v", list, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no background draft")
	}
	if code, _ := do(t, mux, "POST", "/api/rooms/missing/note", "{}"); code != 404 {
		t.Fatalf("missing room: %d", code)
	}
}

func TestCloseRoomDraftOptIn(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), rooms.Schema, sessions.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rs := rooms.New(db, nil)
	r, err := rs.Create(ctx, "manager", "Close", "Test", "")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/rooms/" + r.ID + "/close"
	bus := events.NewBus()
	captures, stop := bus.Subscribe()
	defer stop()
	release := make(chan struct{})
	run := func(ctx context.Context, prompt, schema string) (json.RawMessage, error) {
		if !strings.Contains(prompt, "(archived)") {
			t.Error("draft started before archive")
		}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return json.RawMessage(`{"purpose":"Check","decisions":"None","outcome":"Done","open_items":"None"}`), nil
	}
	service := sessions.New(db, bus, nil, nil, run, "")
	go service.Run(ctx)
	mux := http.NewServeMux()
	(&API{Rooms: rs, Sessions: service}).registerRooms(mux)
	if code, _ := do(t, mux, "POST", path, `{"draft":"bad"}`); code != 400 {
		t.Fatalf("malformed close %d", code)
	}
	if room, err := rs.Get(ctx, r.ID); err != nil || room.Status != "open" {
		t.Fatal("invalid request ended room")
	}
	if code, _ := do(t, mux, "POST", path, `{"draft":true}`); code != 204 {
		t.Fatal(code)
	}
	close(release)
	select {
	case <-captures:
	case <-time.After(2 * time.Second):
		t.Fatal("missing draft")
	}
}
