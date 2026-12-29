package rooms

import (
	"context"
	"testing"
	"time"
)

func TestTheDigestSaysWhatRoomsDidSince(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	str := func(v string) *string { return &v }

	// A quiet room from before: left out.
	quiet := room(t, s)
	old := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
	s.db.Exec(`UPDATE rooms SET created_at = ?, updated_at = ? WHERE id = ?`, old, old, quiet)
	s.db.Exec(`UPDATE room_messages SET created_at = ? WHERE room = ?`, old, quiet)
	since := time.Now().Add(-time.Hour)

	busy := room(t, s)
	s.Post(ctx, busy, "Otter", nil, "plan", "Let's go")
	s.Post(ctx, busy, "Lark", nil, "question", "Which port?")
	ui, _ := s.SaveTask(ctx, busy, "Otter", TaskInput{Title: str("UI"), Owner: str("Lark")})
	s.SaveTask(ctx, busy, "Otter", TaskInput{Title: str("API"), Owner: str("Otter")})
	s.SaveTask(ctx, busy, "Lark", TaskInput{ID: ui.ID, Status: str("done")})
	s.turnLog(busy, "Lark", "changes", `{"Files":[{"path":"a.go","add":3,"del":1},{"path":"b.go","add":2}],"More":0}`)
	s.turnLog(busy, "Lark", "changes", `{"Files":[{"path":"a.go","add":1,"del":1}],"More":2}`)
	s.db.Exec(`UPDATE room_members SET tokens = 500, cost = 0.25, mode = 'headless', last_error = 'it crashed' WHERE room = ? AND name = 'Lark'`, busy)

	ended := room(t, s)
	s.Archive(ctx, ended)

	d, err := s.Digest(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Rooms) != 2 || d.Rooms[0].ID != busy || d.Rooms[1].ID != ended {
		t.Fatalf("rooms %+v", d.Rooms)
	}
	b := d.Rooms[0]
	if !b.New || b.Waiting != 1 || d.Waiting != 1 || len(b.TasksDone) != 1 || b.TasksDone[0] != "UI" || b.TasksOpen != 1 {
		t.Fatalf("busy %+v", b)
	}
	if b.Changes != (ChangeSummary{Files: 4, Add: 6, Del: 2}) || b.Tokens != 500 || len(b.Errors) != 1 || b.Messages != 2 {
		t.Fatalf("busy %+v", b)
	}
	if d.Rooms[1].Ended != "by hand" || d.Rooms[1].Scheduled {
		t.Fatalf("ended %+v", d.Rooms[1])
	}
	if d.Totals.Rooms != 2 || d.Totals.TasksDone != 1 || d.Totals.Files != 4 {
		t.Fatalf("totals %+v", d.Totals)
	}

	// A quiet older room whose board or files changed since still counts.
	board := room(t, s)
	task, _ := s.SaveTask(ctx, board, "Otter", TaskInput{Title: str("Docs"), Owner: str("Otter")})
	diff := room(t, s)
	for _, id := range []string{board, diff} {
		s.db.Exec(`UPDATE rooms SET created_at = ?, updated_at = ? WHERE id = ?`, old, old, id)
		s.db.Exec(`UPDATE room_messages SET created_at = ? WHERE room = ?`, old, id)
	}
	s.db.Exec(`UPDATE room_tasks SET status = 'done' WHERE id = ?`, task.ID)
	s.turnLog(diff, "Otter", "changes", `{"Files":[{"path":"c.go","add":1}]}`)
	d, _ = s.Digest(ctx, since)
	found := map[string]bool{}
	for _, r := range d.Rooms {
		found[r.ID] = true
	}
	if !found[board] || !found[diff] || len(d.Rooms) != 4 {
		t.Fatalf("quiet rooms %+v", d.Rooms)
	}

	// Since now, only what still waits on the manager is left.
	d, _ = s.Digest(ctx, time.Now().Add(time.Minute))
	if len(d.Rooms) != 1 || d.Rooms[0].ID != busy || d.Rooms[0].Messages != 0 {
		t.Fatalf("later %+v", d.Rooms)
	}
}
