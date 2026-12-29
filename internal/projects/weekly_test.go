package projects

import (
	"testing"
	"time"
)

func TestFocus(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	if err := s.AddExamples(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	add := func(board, title, status, due, priority string, waits ...int64) int64 {
		task, _, err := s.AddTask(ctx, board, TaskInput{Title: &title, Status: &status, Due: &due, Priority: &priority, WaitsOn: &waits}, "manager", "")
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	wait := add("shop", "Check", "review", "2026-12-01", "high")
	add("shop", "Blocked", Todo, "2026-12-01", "high", wait)
	add("shop", "Maybe", Suggested, "2026-12-02", "high")
	add("shop", "Normal", Todo, "", "")
	high := add("shop", "Important", Todo, "", "high")
	old := add("shop", "Old", Todo, "", "")
	if _, err := s.db.Exec(`UPDATE project_tasks SET updated_at='2026-12-01T10:00:00Z' WHERE id=?`, old); err != nil {
		t.Fatal(err)
	}
	today := add("studio", "Today", Doing, "2026-12-18", "low")
	focus, err := s.Focus(ctx)
	if err != nil || len(focus) != 3 || focus[0].ID != today || focus[1].ID != high || focus[2].ID != old {
		t.Fatalf("focus %v %v", focus, err)
	}
	if _, err := s.UpdateTask(ctx, wait, TaskInput{Status: p(Done)}, "manager"); err != nil {
		t.Fatal(err)
	}
	focus, err = s.Focus(ctx)
	if err != nil || len(focus) != 3 || focus[0].Title != "Blocked" {
		t.Fatalf("unblocked focus %v %v", focus, err)
	}
}

func TestWeeklySnapshot(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	if err := s.AddExamples(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	monday := time.Date(2026, 12, 21, 8, 0, 0, 0, time.FixedZone("local", 10*3600))
	for _, row := range [][4]string{
		{"New review", Review, "2026-12-21", "2026-12-20"},
		{"Old review", Review, "", "2026-12-10"},
		{"Finished", Done, "2026-12-22", "2026-12-15"},
		{"Waiting", Todo, "2026-12-27", "2026-12-12"},
		{"Next", Doing, "2026-12-28", "2026-12-20"},
	} {
		stamp := row[3] + "T08:00:00Z"
		if _, err := s.db.Exec(`INSERT INTO project_tasks(project,title,status,due,created_at,updated_at) VALUES('shop',?,?,?,?,?)`, row[0], row[1], row[2], stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE project_tasks SET updated_at='2026-12-20T08:00:00Z',status='review' WHERE title='Old review'`); err != nil {
		t.Fatal(err)
	}
	refresh := func(at time.Time) Week {
		if err := s.RefreshWeeks(ctx, at, at); err != nil {
			t.Fatal(err)
		}
		weeks, err := s.Weeks(ctx, "shop")
		if err != nil || len(weeks) != 1 {
			t.Fatalf("%v %v", weeks, err)
		}
		return weeks[0]
	}
	w := refresh(monday)
	if len(w.Review) != 1 || w.Review[0].Title != "New review" || len(w.Done) != 1 || len(w.Stale) != 1 || len(w.Due) != 2 || w.Due[1].Title != "Waiting" {
		t.Fatalf("%+v", w)
	}
	if _, err := s.db.Exec(`UPDATE project_tasks SET status='done',updated_at='2026-12-22T08:00:00Z' WHERE title='Waiting'`); err != nil {
		t.Fatal(err)
	}
	if w := refresh(monday.Add(time.Hour)); len(w.Stale) != 1 || !w.AsOf.Equal(monday) {
		t.Fatal(w)
	}
	if w := refresh(monday.AddDate(0, 0, 7)); len(w.Done) != 1 || w.Done[0].Title != "Waiting" || len(w.Review) != 0 || len(w.Due) != 1 {
		t.Fatal(w)
	}
}
