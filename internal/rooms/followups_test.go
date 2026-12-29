package rooms

import (
	"strings"
	"testing"
	"time"
)

func TestFollowUpNeedsApprovalAndRunsOnce(t *testing.T) {
	for _, mode := range []string{"open", "deleted", "declined"} {
		t.Run(mode, func(t *testing.T) {
			s := newStore(t)
			NewRunner(s)
			ctx := t.Context()
			id := headlessRoom(t, s)
			root, _ := s.Post(ctx, id, "manager", []string{"Lark"}, "", "Report back")
			now := time.Now()
			at := now.Add(time.Hour).Format(time.RFC3339)
			propose := func() *FollowUp {
				f, err := s.ProposeFollowUp(ctx, id, "Lark", at, "check again", root.ID)
				if err != nil {
					t.Fatal(err)
				}
				return f
			}
			f := propose()
			if f.State != NeedsApproval || propose().Message != f.Message {
				t.Fatal("proposal duplicated")
			}
			if list, _ := s.Schedules(ctx); len(list) != 0 {
				t.Fatal("ran before approval")
			}
			state := Approved
			if mode == "declined" {
				state = ChangesRequested
			}
			if _, err := s.SetState(ctx, id, "manager", f.Message, state); err != nil {
				t.Fatal(err)
			}
			list, err := s.Schedules(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "declined" {
				if len(list) != 0 {
					t.Fatal("changes requested still ran")
				}
				return
			}
			if len(list) != 1 || !list[0].Enabled || list[0].TargetRoom != id {
				t.Fatal(list)
			}
			if _, err := s.RunSchedule(ctx, list[0].ID); err == nil {
				t.Fatal("premature run")
			}
			if mode == "deleted" {
				if err := s.Archive(ctx, id); err != nil {
					t.Fatal(err)
				}
				if err := s.Delete(ctx, id); err != nil {
					t.Fatal(err)
				}
			}
			sc := Scheduler{Store: s, now: func() time.Time { return now }}
			sc.tick(ctx)
			list, _ = s.Schedules(ctx)
			if list[0].LastRoom != "" {
				t.Fatal("ran early")
			}
			now = now.Add(3 * time.Hour)
			sc.tick(ctx)
			sc.tick(ctx)
			list, _ = s.Schedules(ctx)
			room := list[0].LastRoom
			if list[0].Enabled || room == "" || (room == id) != (mode == "open") {
				t.Fatal(list)
			}
			r := memberRoom(t, s, room)
			var checker string
			for _, m := range r.Members {
				if m.Headless {
					if checker != "" || m.Access != "read" || m.CostCap != 0 || !m.Checker {
						t.Fatalf("checker %+v", m)
					}
					checker = m.Name
				}
			}
			if checker == "" {
				t.Fatal("no checker")
			}
			if _, err := s.FollowUpResult(ctx, room, "Otter", "done", "wrong"); err == nil {
				t.Fatal("wrong reporter")
			}
			msg, err := s.FollowUpResult(ctx, room, checker, "not yet", "still queued")
			if err != nil || msg.To != "manager" || mode == "open" && msg.ReplyTo != root.ID || mode == "deleted" && msg.ReplyTo != 0 {
				t.Fatal(msg, err)
			}
			if _, err := s.FollowUpResult(ctx, room, checker, "done", "second"); err == nil {
				t.Fatal("duplicate result")
			}
			d, err := s.Digest(ctx, time.Now().Add(-time.Hour))
			if err != nil || len(d.FollowUps) != 1 || d.FollowUps[0].Message != msg.ID || d.FollowUps[0].Verdict != "not yet" || d.FollowUps[0].Body != "still queued" {
				t.Fatal(d, err)
			}
		})
	}
}

func TestFollowUpMissingVerdictIsProblem(t *testing.T) {
	s, _, fake, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	f, err := s.ProposeFollowUp(ctx, id, "Lark", time.Now().Add(time.Hour).Format(time.RFC3339), "look again", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetState(ctx, id, "manager", f.Message, Approved); err != nil {
		t.Fatal(err)
	}
	sc := Scheduler{Store: s, now: func() time.Time { return time.Now().Add(2 * time.Hour) }}
	sc.tick(ctx)
	eventually(t, "visible error", func() bool {
		d, err := s.Digest(ctx, time.Now().Add(-time.Hour))
		return err == nil && len(d.FollowUps) == 1 && d.FollowUps[0].Verdict == "problem"
	})
	seen := fake.seen()
	if len(seen) != 1 || seen[0].Access != "read" || !seen[0].Check || !strings.Contains(seen[0].Prompt, "look again") {
		t.Fatal(seen)
	}
}

func TestOneOffAgentDisablesItself(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	NewRunner(s)
	dir := t.TempDir()
	when := time.Now().Add(time.Hour)
	c, err := s.SaveSchedule(ctx, Schedule{Task: "Check the queue", Agent: &PresetAgent{Kind: "claude", Model: "sonnet", Access: "read", CostCap: 1.75}, Folder: dir, At: when.Format(time.RFC3339), Enabled: true})
	if err != nil || c.NextRun == "" {
		t.Fatal(c, err)
	}
	sc := Scheduler{Store: s, now: func() time.Time { return when.Add(time.Hour) }}
	sc.tick(ctx)
	sc.tick(ctx)
	list, _ := s.Schedules(ctx)
	if list[0].Enabled || list[0].LastRoom == "" || list[0].Task != "Check the queue" || list[0].Agent.CostCap != 1.75 {
		t.Fatal(list)
	}
}
