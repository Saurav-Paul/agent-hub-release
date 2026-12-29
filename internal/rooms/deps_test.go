package rooms

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/storage"
)

func TestATaskWaitsOnOthersAndWakesItsOwner(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	w := &fakeWaker{}
	s.Waker = w
	id := room(t, s)
	str := func(v string) *string { return &v }
	ids := func(v ...int64) *[]int64 { return &v }

	api, err := s.SaveTask(ctx, id, "Otter", TaskInput{Title: str("API"), Owner: str("Otter"), Status: str("doing")})
	if err != nil {
		t.Fatal(err)
	}
	schema, _ := s.SaveTask(ctx, id, "Otter", TaskInput{Title: str("Schema"), Owner: str("Finch")})
	ui, err := s.SaveTask(ctx, id, "Otter", TaskInput{Title: str("UI"), Owner: str("Lark"), After: ids(api.ID, schema.ID, api.ID)})
	if err != nil || !ui.Blocked || len(ui.After) != 2 {
		t.Fatalf("%+v %v", ui, err)
	}
	docs, _ := s.SaveTask(ctx, id, "Otter", TaskInput{Title: str("Docs"), After: ids(ui.ID)})

	// Bad waits are refused: itself, a missing task, a loop.
	for _, bad := range []TaskInput{
		{ID: ui.ID, After: ids(ui.ID)},
		{ID: ui.ID, After: ids(999)},
		{ID: api.ID, After: ids(docs.ID)}, // docs waits on ui, which waits on api
	} {
		if _, err := s.SaveTask(ctx, id, "Otter", bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}

	// API done: UI still waits on Schema, so nobody is told.
	w.reset()
	if _, err := s.SaveTask(ctx, id, "Otter", TaskInput{ID: api.ID, Status: str("done")}); err != nil {
		t.Fatal(err)
	}
	settle()
	if len(w.woke()) != 0 {
		t.Fatalf("woke %v", w.woke())
	}
	board, _ := s.Tasks(ctx, id)
	if !board[2].Blocked || board[0].Blocked {
		t.Fatalf("board %+v", board)
	}

	// Schema done: Lark, who owns UI, is told and woken.
	if _, err := s.SaveTask(ctx, id, "Finch", TaskInput{ID: schema.ID, Status: str("done")}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Lark woken", func() bool { return len(w.woke()) == 1 && w.woke()[0] == "t2" })
	msgs, _ := s.Messages(ctx, id, 0, 0)
	last := msgs[len(msgs)-1]
	if last.Author != "agent-hub" || last.To != "Lark" || !strings.Contains(last.Body, "#2 (Schema) is done") || !strings.Contains(last.Body, "#3 (UI)") {
		t.Fatalf("last %+v", last)
	}
	if in, _ := s.Read(ctx, id, "Lark"); len(in.Messages) == 0 || in.Messages[len(in.Messages)-1].ID != last.ID {
		t.Fatalf("Lark does not see it")
	}
	board, _ = s.Tasks(ctx, id)
	if board[2].Blocked || !board[3].Blocked {
		t.Fatalf("board %+v", board)
	}

	// Done again is not news; marking it done twice tells no one twice.
	before := len(msgs)
	s.SaveTask(ctx, id, "Finch", TaskInput{ID: schema.ID, Note: str("again")})
	if msgs, _ = s.Messages(ctx, id, 0, 0); len(msgs) != before {
		t.Fatalf("told again: %+v", msgs[len(msgs)-1])
	}

	// UI done: Docs has no owner, so the room is told, without waking anyone.
	w.reset()
	s.SaveTask(ctx, id, "Lark", TaskInput{ID: ui.ID, Status: str("done")})
	settle()
	msgs, _ = s.Messages(ctx, id, 0, 0)
	if last := msgs[len(msgs)-1]; last.To != "all" || !strings.Contains(last.Body, "no one in the room owns it yet") || len(w.woke()) != 0 {
		t.Fatalf("last %+v woke %v", last, w.woke())
	}

	// An empty list clears the wait.
	if d, err := s.SaveTask(ctx, id, "Otter", TaskInput{ID: docs.ID, After: ids()}); err != nil || len(d.After) != 0 || d.Blocked {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestOldBoardsGainWaits(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"),
		`CREATE TABLE room_tasks (id INTEGER PRIMARY KEY, room TEXT NOT NULL, title TEXT NOT NULL, owner TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'todo', files TEXT NOT NULL DEFAULT '[]', note TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.Exec(`INSERT INTO room_tasks (room, title, updated_at) VALUES ('r', 'old', 'x')`)
	for range 2 {
		if err := addTaskAfter(db); err != nil {
			t.Fatal(err)
		}
	}
	var w sql.NullString
	if err := db.QueryRow(`SELECT waits_on FROM room_tasks`).Scan(&w); err != nil || w.String != "[]" {
		t.Fatalf("%v %v", w, err)
	}
}
