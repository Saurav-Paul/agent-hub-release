package rooms

import (
	"strings"
	"sync"
	"testing"
	"time"

	"agent-hub/internal/events"
)

func TestScheduleResultNotifiesOncePerRunAndLinksDigest(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	s.bus = events.NewBus()
	var mu sync.Mutex
	alerts := []string{}
	go s.NotifyManager(ctx, s.bus, func(level Level, room, title, subtitle, body string, message int64) {
		mu.Lock()
		defer mu.Unlock()
		alerts = append(alerts, subtitle+" | "+body)
	})
	settle()
	tpl, dir := scheduleFixture(t, s)
	c, err := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "10:00", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, kind := range []string{"done", "answer"} {
		r, err := s.RunSchedule(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Join(ctx, r.ID, "Finch", "codex", "t1"); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Post(ctx, r.ID, "Finch", nil, "plan", "Starting work"); err != nil {
			t.Fatal(err)
		}
		m, err := s.Post(ctx, r.ID, "Finch", []string{"manager"}, kind, "Checked\nall rows")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
		if _, err = s.Post(ctx, r.ID, "Finch", []string{"manager"}, "done", "An extra update"); err != nil {
			t.Fatal(err)
		}
		if err = s.Archive(ctx, r.ID); err != nil {
			t.Fatal(err)
		}
	}
	settle()
	mu.Lock()
	defer mu.Unlock()
	n := 0
	for _, a := range alerts {
		if strings.HasPrefix(a, "Scheduled room started") {
			continue
		}
		if a != "Scheduled result | Checked all rows" {
			t.Fatal(alerts)
		}
		n++
	}
	if n != 2 {
		t.Fatal(alerts)
	}
	d, err := s.Digest(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(d.FollowUps) != 2 || d.FollowUps[0].Message != ids[1] || d.FollowUps[1].Message != ids[0] {
		t.Fatal(d, err)
	}
	if d, err = s.Digest(ctx, time.Now().Add(time.Hour)); err != nil || len(d.FollowUps) != 0 {
		t.Fatal(d, err)
	}
}

func TestOneOffResultAndPreviousRunWithoutReplay(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	c, err := s.SaveSchedule(ctx, Schedule{At: time.Now().Add(time.Hour).Format(time.RFC3339), Enabled: true, Agent: &PresetAgent{Kind: "claude", Access: "read"}, Task: "Check payments", Folder: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.RunSchedule(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.alert.Store(func(level Level, room, title, subtitle, body string, message int64) {
		calls++
		if room != r.ID || title != "Check payments" || body != "All accepted" {
			t.Fatal(room, title, subtitle, body)
		}
	})
	m, err := s.Post(ctx, r.ID, r.Members[0].Name, []string{"manager"}, "done", "All accepted")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Archive(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		d, err := s.Digest(ctx, time.Now().Add(-time.Hour))
		if err != nil || len(d.FollowUps) != 1 || d.FollowUps[0].Message != m.ID || d.FollowUps[0].Task != "Check payments" || d.FollowUps[0].Verdict != "done" {
			t.Fatal(d, err)
		}
		// Simulate a historical run with messages but no new-style pointer.
		if _, err = s.db.Exec("DELETE FROM room_schedule_results WHERE room=?", r.ID); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestScheduledRunMissingOrFailedResult(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	tpl, dir := scheduleFixture(t, s)
	c, err := s.SaveSchedule(ctx, Schedule{TemplateID: tpl, Folder: dir, At: "10:00", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	s.alert.Store(func(level Level, room, title, subtitle, body string, message int64) {
		if subtitle == "Finished without a result" {
			count++
		}
	})
	for _, failed := range []bool{false, true} {
		r, err := s.RunSchedule(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if failed && !s.finishScheduled(ctx, r.ID, "Turn failed.") {
			t.Fatal("failed run missed")
		}
		if err = s.Archive(ctx, r.ID); err != nil {
			t.Fatal(err)
		}
	}
	d, err := s.Digest(ctx, time.Now().Add(-time.Hour))
	if err != nil || count != 2 || len(d.FollowUps) != 2 {
		t.Fatal(d, err, count)
	}
	for _, result := range d.FollowUps {
		if result.Message != 0 || result.Body == "" || result.Verdict != "problem" {
			t.Fatal(result)
		}
	}
}
