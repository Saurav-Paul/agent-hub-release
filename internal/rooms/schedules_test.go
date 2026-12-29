package rooms

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSlots(t *testing.T) {
	loc := time.FixedZone("x", 2*3600)
	wed := time.Date(2026, 12, 16, 10, 0, 0, 0, loc) // a Wednesday
	if got := latestSlot(wed, "09:30", nil); !got.Equal(time.Date(2026, 12, 16, 9, 30, 0, 0, loc)) {
		t.Fatalf("today %v", got)
	}
	if got := latestSlot(wed, "11:00", nil); !got.Equal(time.Date(2026, 12, 15, 11, 0, 0, 0, loc)) {
		t.Fatalf("yesterday %v", got)
	}
	if got := latestSlot(wed, "11:00", []int{1}); !got.Equal(time.Date(2026, 12, 14, 11, 0, 0, 0, loc)) {
		t.Fatalf("last monday %v", got)
	}
	if got := nextSlot(wed, "09:30", []int{1, 2, 3, 4, 5}); !got.Equal(time.Date(2026, 12, 17, 9, 30, 0, 0, loc)) {
		t.Fatalf("next weekday %v", got)
	}
	if got := nextSlot(wed, "09:30", []int{6}); !got.Equal(time.Date(2026, 12, 19, 9, 30, 0, 0, loc)) {
		t.Fatalf("next saturday %v", got)
	}
}

func scheduleFixture(t *testing.T, s *Store) (string, string) {
	t.Helper()
	ctx := context.Background()
	tpl, err := s.SaveTemplate(ctx, RoomTemplate{Title: "Nightly review", Purpose: "Review the day's commits."})
	if err != nil {
		t.Fatal(err)
	}
	return tpl.ID, t.TempDir()
}

func roomsTitled(t *testing.T, s *Store, prefix string) []Room {
	t.Helper()
	all, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []Room
	for _, r := range all {
		if len(r.Title) >= len(prefix) && r.Title[:len(prefix)] == prefix {
			out = append(out, r)
		}
	}
	return out
}

func TestAScheduleRunsEachSlotOnce(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	tpl, dir := scheduleFixture(t, s)
	at := time.Now().Add(-time.Minute).Format("15:04")
	c, err := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: at, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.NextRun == "" || c.TemplateTitle != "Nightly review" {
		t.Fatalf("saved %+v", c)
	}
	now := time.Now()
	sc := &Scheduler{Store: s, now: func() time.Time { return now }}

	// Saving never runs a slot already passed.
	sc.tick(ctx)
	if n := len(roomsTitled(t, s, "Nightly review")); n != 0 {
		t.Fatalf("ran a past slot: %d rooms", n)
	}
	// The next slot runs once, however often it is checked.
	now = now.Add(24 * time.Hour)
	sc.tick(ctx)
	sc.tick(ctx)
	got := roomsTitled(t, s, "Nightly review, ")
	if len(got) != 1 || got[0].Title != "Nightly review, "+latestSlot(now, at, nil).Format("2006-01-02") {
		t.Fatalf("rooms %+v", got)
	}
	// Three days down: only the latest missed slot runs, once.
	now = now.Add(72 * time.Hour)
	sc.tick(ctx)
	sc.tick(ctx)
	if n := len(roomsTitled(t, s, "Nightly review, ")); n != 2 {
		t.Fatalf("after downtime %d rooms", n)
	}
	list, _ := s.Schedules(ctx)
	if list[0].LastRoom == "" || list[0].LastResult != "started "+list[0].LastRoom {
		t.Fatalf("last %+v", list[0])
	}
	// Paused: nothing runs.
	c.Enabled = false
	if _, err := s.SaveSchedule(ctx, *c); err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour)
	sc.tick(ctx)
	if n := len(roomsTitled(t, s, "Nightly review, ")); n != 2 {
		t.Fatalf("paused ran: %d rooms", n)
	}
}

func TestAScheduleWithoutItsTemplateFailsAndSaysSo(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	tpl, dir := scheduleFixture(t, s)
	c, err := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "03:00", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var a alerts
	s.alert.Store(a.add)
	if err := s.DeleteTemplate(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunSchedule(ctx, c.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("ran without a template: %v", err)
	}
	list, _ := s.Schedules(ctx)
	if list[0].LastResult == "" || list[0].LastResult[:7] != "failed:" || len(a.all()) != 1 {
		t.Fatalf("result %q alerts %v", list[0].LastResult, a.all())
	}
}

func TestSchedulesRefuseBadInput(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	tpl, dir := scheduleFixture(t, s)
	for _, c := range []Schedule{
		{TemplateID: tpl, Folder: dir, At: "24:00"},
		{TemplateID: tpl, Folder: dir, At: "9:00"},
		{TemplateID: tpl, Folder: dir, At: "09:00", Days: []int{7}},
		{TemplateID: tpl, Folder: dir, At: "09:00", IdleHours: -1},
		{TemplateID: tpl, Folder: "relative", At: "09:00"},
		{TemplateID: "template-none", Folder: dir, At: "09:00"},
	} {
		if _, err := s.SaveSchedule(ctx, c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if err := s.DeleteSchedule(ctx, "schedule-none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
}

func TestAScheduledRoomEndsWhenEveryAgentIsDone(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	tpl, dir := scheduleFixture(t, s)
	c, err := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "03:00", Enabled: true, AutoEnd: true})
	if err != nil {
		t.Fatal(err)
	}
	room, err := s.RunSchedule(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddHeadless(ctx, room.ID, "Wren", "claude", "", "", "", "review it"); err != nil {
		t.Fatal(err)
	}
	ended := []string{}
	sc := &Scheduler{Store: s, OnEnd: func(id string) { ended = append(ended, id) }}
	eventually(t, "turn", func() bool { return turnsOf(memberOf(t, s, room.ID, "Wren")) == 1 && !r.Running(room.ID, "Wren") })
	sc.tick(ctx)
	if len(ended) != 0 {
		t.Fatal("ended before Wren was done")
	}
	if _, err := s.Post(ctx, room.ID, "Wren", []string{"manager"}, "done", "Reviewed."); err != nil {
		t.Fatal(err)
	}
	sc.tick(ctx)
	got, _ := s.Get(ctx, room.ID)
	if len(ended) != 1 || got.Status != "archived" || !roomSays(t, s, room.ID, "every agent has posted done") {
		t.Fatalf("ended %v status %s", ended, got.Status)
	}
	// Reopened by the manager: never ended again by the schedule.
	if _, err := s.AddHeadless(ctx, room.ID, "Moth", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "reopened turn", func() bool { return turnsOf(memberOf(t, s, room.ID, "Moth")) == 1 && !r.Running(room.ID, "Moth") })
	s.Post(ctx, room.ID, "Moth", []string{"manager"}, "done", "Done too.")
	sc.tick(ctx)
	if got, _ := s.Get(ctx, room.ID); got.Status != "open" || len(ended) != 1 {
		t.Fatalf("a reopened room was ended again: %s %v", got.Status, ended)
	}
}

func TestAnIdleScheduledRoomEndsButNotWhileBusy(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	tpl, dir := scheduleFixture(t, s)
	c, err := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "03:00", Enabled: false, IdleHours: 2})
	if err != nil {
		t.Fatal(err)
	}
	room, err := s.RunSchedule(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ended := 0
	sc := &Scheduler{Store: s, OnEnd: func(string) { ended++ }, now: func() time.Time { return now }}
	sc.tick(ctx)
	if ended != 0 {
		t.Fatal("ended a fresh room")
	}
	// A member waiting to be woken keeps it open.
	if _, err := s.Join(ctx, room.ID, "Otter", "claude", "t1"); err != nil {
		t.Fatal(err)
	}
	s.db.ExecContext(ctx, `UPDATE room_members SET wake = 'join' WHERE room = ? AND name = 'Otter'`, room.ID)
	now = now.Add(3 * time.Hour)
	sc.tick(ctx)
	if ended != 0 {
		t.Fatal("ended with a wake pending")
	}
	s.db.ExecContext(ctx, `UPDATE room_members SET wake = '' WHERE room = ?`, room.ID)
	sc.tick(ctx)
	if got, _ := s.Get(ctx, room.ID); ended != 1 || got.Status != "archived" || !roomSays(t, s, room.ID, "nothing happened for 2 hours") {
		t.Fatalf("ended %d status %s", ended, got.Status)
	}
}

func TestARoomClosedByHandIsNoLongerTheSchedules(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	tpl, dir := scheduleFixture(t, s)
	c, _ := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "03:00", Enabled: false, IdleHours: 1})
	room, err := s.RunSchedule(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Archive(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	// Reopened before the scheduler looked: still left alone.
	if _, err := s.Join(ctx, room.ID, "Otter", "claude", "t1"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(5 * time.Hour)
	sc := &Scheduler{Store: s, now: func() time.Time { return now }}
	sc.tick(ctx)
	if got, _ := s.Get(ctx, room.ID); got.Status != "open" {
		t.Fatalf("status %s", got.Status)
	}
}

func TestKeepOpenStopsTheScheduleEndingTheRoom(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	tpl, dir := scheduleFixture(t, s)
	c, _ := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "03:00", Enabled: false, IdleHours: 1})
	room, err := s.RunSchedule(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.ShowSchedule(ctx, room)
	if room.Schedule == nil || !room.Schedule.Ending || room.Schedule.Template != "Nightly review" || room.Schedule.IdleHours != 1 {
		t.Fatalf("schedule %+v", room.Schedule)
	}
	if err := s.KeepOpen(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.KeepOpen(ctx, room.ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("kept open twice: %v", err)
	}
	now := time.Now().Add(5 * time.Hour)
	(&Scheduler{Store: s, now: func() time.Time { return now }}).tick(ctx)
	got, _ := s.Get(ctx, room.ID)
	s.ShowSchedule(ctx, got)
	if got.Status != "open" || got.Schedule == nil || got.Schedule.Ending {
		t.Fatalf("after keep open %s %+v", got.Status, got.Schedule)
	}
}

func TestASchedulePausesAfterItsTemplateIsGone(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	tpl, dir := scheduleFixture(t, s)
	c, _ := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "03:00", Enabled: true})
	s.DeleteTemplate(ctx, tpl)
	c.Enabled = false
	got, err := s.SaveSchedule(ctx, *c)
	if err != nil || got.Enabled {
		t.Fatalf("paused %+v %v", got, err)
	}
	c.Enabled = true
	if _, err := s.SaveSchedule(ctx, *c); !errors.Is(err, ErrInvalid) {
		t.Fatalf("enabled without a template: %v", err)
	}
}

func TestOneOffValidatesAndClaimsExactConfiguration(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	c := Schedule{At: time.Now().Add(time.Hour).Format(time.RFC3339), Folder: t.TempDir(), Enabled: true, Task: "Read the log"}
	for _, agent := range []*PresetAgent{nil, {Kind: "claude", Pane: true}, {Kind: "other"}, {Kind: "claude", Model: "unknown"}, {Kind: "claude", CostCap: -1}} {
		c.Agent = agent
		if _, err := s.SaveSchedule(ctx, c); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid agent %+v: %v", agent, err)
		}
	}
	c.Agent = &PresetAgent{Kind: "claude", Model: "haiku", Access: "read", CostCap: 1}
	first, err := s.SaveSchedule(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	c.ID = first.ID
	c.Agent.Access = "write"
	c.Task = "Create a report"
	updated, err := s.SaveSchedule(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if s.claimOnce(ctx, *first) {
		t.Fatal("old task claimed a changed slot")
	}
	r, err := s.RunSchedule(ctx, updated.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Task != c.Task || len(r.Members) != 1 || r.Members[0].Access != "write" || r.Members[0].CostCap != 1 {
		t.Fatalf("wrong task or agent %+v", r)
	}
	if _, err = s.RunSchedule(ctx, updated.ID); !errors.Is(err, ErrInvalid) {
		t.Fatal("already ran", err)
	}
	runs, err := s.ScheduleHistory(ctx, updated.ID, 5)
	if err != nil || len(runs) != 1 || runs[0].Room != r.ID {
		t.Fatal(runs, err)
	}
	if err = s.DeleteSchedule(ctx, updated.ID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM room_schedule_once").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestOneOffConversionRollsBackAndRejectsStalePreview(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	tpl, dir := scheduleFixture(t, s)
	src, err := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "18:30", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.OneOffDraft(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Once.Task != "Review the day's commits." {
		t.Fatal("missing fallback prompt", d)
	}
	d.Once.Agent = &PresetAgent{Kind: "claude", Access: "read"}
	d.Once.At = time.Now().Add(time.Hour).Format(time.RFC3339)
	if _, err = s.db.ExecContext(ctx, "CREATE TRIGGER reject_once BEFORE INSERT ON room_schedule_once BEGIN SELECT RAISE(ABORT,'forced insert failure'); END;"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ConvertSchedule(ctx, src.ID, *d); err == nil || errors.Is(err, ErrInvalid) {
		t.Fatal("expected an insert error", err)
	}
	if rows, err := s.Schedules(ctx); err != nil || len(rows) != 1 || !rows[0].Enabled {
		t.Fatal("failed save changed schedules", rows, err)
	}
	if _, err = s.db.ExecContext(ctx, "DROP TRIGGER reject_once"); err != nil {
		t.Fatal(err)
	}
	src.At = "15:00"
	if _, err = s.SaveSchedule(ctx, *src); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ConvertSchedule(ctx, src.ID, *d); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted stale preview", err)
	}
	if rows, err := s.Schedules(ctx); err != nil || len(rows) != 1 || !rows[0].Enabled || rows[0].At != "15:00" {
		t.Fatal(rows, err)
	}
}
