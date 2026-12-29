package mcpserver

import (
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
	"agent-hub/internal/storage"
)

func TestAHeadlessMemberChangesOnlyItsRoomsTask(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), rooms.Schema, projects.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rs := rooms.New(db, nil)
	ps := projects.New(db, nil)
	if err := ps.AddExamples(ctx, "/home/x"); err != nil {
		t.Fatal(err)
	}
	title := func(s string) *string { return &s }
	mine, _, _ := ps.AddTask(ctx, "shop", projects.TaskInput{Title: title("Ours")}, "manager", "")
	other, _, _ := ps.AddTask(ctx, "shop", projects.TaskInput{Title: title("Not ours")}, "manager", "")
	r, err := rs.Create(ctx, "Lark", "Test", "Board task", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(ctx, r.ID, "Lark", "codex", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.StartRoom(ctx, mine.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	second, err := rs.Create(ctx, "manager", "Other", "Another task", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(ctx, second.ID, "Lark", "codex", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.StartRoom(ctx, other.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	for _, headless := range []bool{false, true} {
		server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
		addProjectTools(server, &Pairing{Rooms: rs, Projects: ps, Headless: headless, Room: r.ID, Member: "Lark"}, nil)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := server.Connect(ctx, st, nil); err != nil {
			t.Fatal(err)
		}
		client, err := mcp.NewClient(&mcp.Implementation{Name: "codex", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		call := func(args map[string]any) bool {
			res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "project_task", Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			return !res.IsError
		}
		for _, c := range []struct {
			name string
			args map[string]any
			ok   bool // when headless; a pane agent may do all
		}{
			{"its room's task", map[string]any{"id": mine.ID, "note": "half way", "room": r.ID, "as": "Lark"}, true},
			{"another task", map[string]any{"id": other.ID, "note": "x", "room": r.ID, "as": "Lark"}, false},
			{"no room", map[string]any{"id": mine.ID, "note": "x", "as": "Lark"}, false},
			{"not a member", map[string]any{"id": mine.ID, "note": "x", "room": r.ID, "as": "Otter"}, false},
			{"a suggestion", map[string]any{"project": "shop", "title": "Later", "as": "Lark"}, true},
			{"a task added as todo", map[string]any{"project": "shop", "title": "Asked for", "status": "todo", "as": "Lark"}, true},
			{"a task added as doing", map[string]any{"project": "shop", "title": "Started", "status": "doing", "as": "Lark"}, false},
		} {
			want := c.ok || !headless
			if got := call(c.args); got != want {
				t.Errorf("headless %v, %s: ok %v, want %v", headless, c.name, got, want)
			}
		}
		if !headless {
			if !call(map[string]any{"id": mine.ID, "status": "review", "room": r.ID, "as": "Lark"}) {
				t.Fatal("could not request review")
			}
		} else {
			if _, err := rs.Join(ctx, r.ID, "Otter", "codex", ""); err != nil {
				t.Fatal(err)
			}
			if call(map[string]any{"id": mine.ID, "status": "done", "room": r.ID, "as": "Otter"}) {
				t.Fatal("completed the task as a different room member")
			}
			if call(map[string]any{"id": other.ID, "status": "done", "room": second.ID, "as": "Lark"}) {
				t.Fatal("changed the bound room for completion")
			}
			if call(map[string]any{"id": other.ID, "status": "done", "room": r.ID, "as": "Lark"}) {
				t.Error("completed a task from another room")
			}
			if !call(map[string]any{"id": mine.ID, "status": "done", "room": r.ID, "as": "Lark", "note": "Verified"}) {
				t.Fatal("could not finish the room's task")
			}
			if err := ps.RoomEnded(ctx, r.ID, "late room summary"); err != nil {
				t.Fatal(err)
			}
			got, err := ps.Task(ctx, mine.ID)
			if err != nil || got.Status != projects.Done || got.DoneAt == "" || got.Note != "Verified" {
				t.Fatalf("after room closed: %+v %v", got, err)
			}
		}
		client.Close()
	}
}
