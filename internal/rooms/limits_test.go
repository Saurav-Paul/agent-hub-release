package rooms

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLimitDecision(t *testing.T) {
	for _, choice := range []string{"approve", "pause", "disagree", "write"} {
		t.Run(choice, func(t *testing.T) {
			s, ctx := newStore(t), t.Context()
			id := headlessRoom(t, s)
			s.Leash = 1
			a, _ := s.Post(ctx, id, "Otter", nil, "", "last topic")
			r := memberRoom(t, s, id)
			if len(r.WaitingIDs) != 1 {
				t.Fatal(r.WaitingIDs)
			}
			prompt := r.WaitingIDs[0]
			check := func(err error) {
				if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("decision on #%d", prompt)) {
					t.Fatalf("expected same prompt: %v", err)
				}
			}
			_, err := s.Reply(ctx, id, "Lark", a.ID, []string{"Otter"}, "", "try")
			check(err)
			_, err = s.SetMark(ctx, id, "Finch", MarkInput{Message: a.ID, Mark: "unclear", Note: "why"})
			check(err)
			ms, _ := s.Messages(ctx, id, a.ID, 30)
			if len(ms) != 1 || ms[0].Kind != "limit" || ms[0].To != "manager" || ms[0].ReplyTo != 0 || !strings.Contains(ms[0].Body, "last topic") {
				t.Fatal(ms)
			}
			if _, err = s.SetMark(ctx, id, "Lark", MarkInput{Message: prompt, Mark: "approve"}); err == nil {
				t.Fatal("agent approved")
			}
			if choice != "write" {
				if _, err = s.SetMark(ctx, id, "manager", MarkInput{Message: prompt, Mark: choice}); err != nil {
					t.Fatal(err)
				}
				if _, err = s.SetMark(ctx, id, "manager", MarkInput{Message: prompt, Mark: choice}); err == nil {
					t.Fatal("repeated decision")
				}
				for _, n := range []string{"Lark", "Finch"} {
					l, _, err := s.forMember(ctx, id, n, 0)
					if err != nil || (choice == "pause" && l != 0) || (choice != "pause" && l <= prompt) {
						t.Fatal(n, l, err)
					}
				}
				if choice != "approve" {
					if _, err = s.Post(ctx, id, "Lark", nil, "", "keep looping"); err == nil {
						t.Fatal("still exchanging messages")
					}
				}
			}
			if choice != "approve" {
				if _, err = s.Post(ctx, id, "manager", []string{"Finch"}, "", "resume"); err != nil {
					t.Fatal(err)
				}
			}
			r = memberRoom(t, s, id)
			if r.Used != 0 || len(r.WaitingIDs) != 0 {
				t.Fatal(r)
			}
			if _, err = s.Post(ctx, id, "Finch", nil, "", "back"); err != nil {
				t.Fatal(err)
			}
			if r = memberRoom(t, s, id); len(r.WaitingIDs) != 1 || r.WaitingIDs[0] == prompt {
				t.Fatal("next allowance", r)
			}
		})
	}
}

func TestPauseSuppressesHeadlessWakeUntilManagerWrites(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	id := headlessRoom(t, s)
	r := NewRunner(s)
	f := &fakeAgent{sleep: "0"}
	r.Command = f.command
	s.Leash = 1
	if _, err := s.Post(ctx, id, "Otter", nil, "", "ask"); err != nil {
		t.Fatal(err)
	}
	prompt := memberRoom(t, s, id).WaitingIDs[0]
	if _, err := s.SetMark(ctx, id, "manager", MarkInput{Message: prompt, Mark: "pause"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddHeadless(ctx, id, "Jay", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	if r.Running(id, "Jay") || len(f.seen()) != 0 {
		t.Fatal("woke a paused room")
	}
	if _, err := s.Post(ctx, id, "manager", []string{"Jay"}, "", "resume"); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(4 * time.Second)
	if len(f.seen()) != 1 {
		t.Fatal("did not resume")
	}
}
