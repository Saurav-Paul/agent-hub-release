package rooms

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAScheduleKeepsItsRuns(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	tpl, dir := scheduleFixture(t, s)
	c, err := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "03:00", Enabled: false, IdleHours: 2})
	if err != nil {
		t.Fatal(err)
	}
	run := func() *Room {
		t.Helper()
		r, err := s.RunSchedule(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	idle, byHand, gone, open := run(), run(), run(), run()
	s.Join(ctx, idle.ID, "Wren", "claude", "t9")
	s.db.ExecContext(ctx, `UPDATE room_members SET tokens = 1200, cost = 0.5 WHERE room = ?`, idle.ID)

	// The idle room ends itself; the scheduler then leaves the others,
	// which have someone in them talking, alone.
	for _, r := range []*Room{byHand, gone, open} {
		s.Join(ctx, r.ID, "Otter", "claude", "t1")
		s.Post(ctx, r.ID, "Otter", nil, "", "working on it")
	}
	now := time.Now().Add(3 * time.Hour)
	sc := &Scheduler{Store: s, now: func() time.Time { return now }}
	for _, r := range []*Room{byHand, gone, open} {
		s.db.ExecContext(ctx, `UPDATE room_messages SET created_at = ? WHERE room = ?`, now.UTC().Format(time.RFC3339Nano), r.ID)
	}
	sc.tick(ctx)
	if got, _ := s.Get(ctx, idle.ID); got.Status != "archived" {
		t.Fatalf("idle room %s", got.Status)
	}
	if err := s.Archive(ctx, byHand.ID); err != nil {
		t.Fatal(err)
	}
	s.Archive(ctx, gone.ID)
	if err := s.Delete(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	s.DeleteTemplate(ctx, tpl)
	if _, err := s.RunSchedule(ctx, c.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("ran without a template: %v", err)
	}

	runs, err := s.ScheduleHistory(ctx, c.ID, 0)
	if err != nil || len(runs) != 5 {
		t.Fatalf("%+v %v", runs, err)
	}
	want := []struct{ room, state string }{{"", "failed"}, {open.ID, "open"}, {gone.ID, "deleted"}, {byHand.ID, "by hand"}, {idle.ID, "idle"}}
	for i, w := range want {
		if runs[i].Room != w.room || runs[i].State != w.state {
			t.Fatalf("run %d: %+v, want %+v", i, runs[i], w)
		}
	}
	if r := runs[4]; r.Tokens != 1200 || r.Cost != 0.5 || r.EndedAt == "" || r.Why != "nothing happened for 2 hours" || r.Title != idle.Title {
		t.Fatalf("idle run %+v", r)
	}
	if runs[3].EndedAt == "" || runs[0].Result[:7] != "failed:" {
		t.Fatalf("%+v", runs)
	}

	if _, err := s.ScheduleHistory(ctx, "nope", 0); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	// Deleting the schedule drops its history.
	if err := s.DeleteSchedule(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM room_schedule_history`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d runs left", n)
	}
}

func TestKeepOpenIsNotAnEndInTheHistory(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	tpl, dir := scheduleFixture(t, s)
	c, _ := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "03:00", Enabled: false, AutoEnd: true})
	room, err := s.RunSchedule(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.KeepOpen(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	runs, _ := s.ScheduleHistory(ctx, c.ID, 0)
	if runs[0].State != "open" || runs[0].EndedAt != "" {
		t.Fatalf("kept open: %+v", runs[0])
	}
	s.Archive(ctx, room.ID)
	runs, _ = s.ScheduleHistory(ctx, c.ID, 0)
	if runs[0].State != "by hand" || runs[0].EndedAt == "" {
		t.Fatalf("closed: %+v", runs[0])
	}
	// Opened again: open, with no end.
	s.Join(ctx, room.ID, "Otter", "claude", "t1")
	runs, _ = s.ScheduleHistory(ctx, c.ID, 0)
	if runs[0].State != "open" || runs[0].EndedAt != "" {
		t.Fatalf("reopened: %+v", runs[0])
	}
}
