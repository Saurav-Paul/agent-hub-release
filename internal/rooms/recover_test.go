package rooms

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// failingOnce makes the first turn fail and later ones succeed.
func failingOnce(f *fakeAgent) func(context.Context, TurnSpec) (*exec.Cmd, error) {
	first := true
	return func(ctx context.Context, t TurnSpec) (*exec.Cmd, error) {
		f.mu.Lock()
		f.turns = append(f.turns, t)
		fail := first
		first = false
		f.mu.Unlock()
		if fail {
			return exec.CommandContext(ctx, "sh", "-c", `echo 'overloaded' >&2; exit 1`), nil
		}
		return exec.CommandContext(ctx, "sh", "-c", `echo '{"type":"result","result":"Done.","session_id":"s"}'`), nil
	}
}

func TestRetryRunsAFailedMemberAgainOnAnotherModel(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	r.Command = failingOnce(f)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Wren", "claude", "", "", "sonnet", "build it"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed", func() bool { return memberOf(t, s, id, "Wren").LastError != "" && !r.Running(id, "Wren") })

	if err := s.Recover(ctx, id, "Wren", Recovery{Action: "model", Model: "sonnet"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("same model: %v", err)
	}
	if err := s.Recover(ctx, id, "Wren", Recovery{Action: "model", Model: "opus-5.6"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown model: %v", err)
	}
	if err := s.Recover(ctx, id, "Wren", Recovery{Action: "model", Model: "--dangerous"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad model: %v", err)
	}
	if err := s.Recover(ctx, id, "Wren", Recovery{Action: "model", Model: "opus"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "second turn", func() bool {
		return len(f.seen()) == 2 && !r.Running(id, "Wren") && memberOf(t, s, id, "Wren").LastError == ""
	})
	second := f.seen()[1]
	if second.Model != "opus" {
		t.Fatalf("second turn %+v", second)
	}
	if !roomSays(t, s, id, "The manager asked Wren to try again on opus.") {
		t.Fatal("no notice")
	}
}

func TestRetryOfACappedMemberNeedsTheCapRaised(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadlessSpec(ctx, id, HeadlessSpec{Name: "Moth", Kind: "claude", CostCap: 0.4}, "go"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "capped", func() bool { return memberOf(t, s, id, "Moth").Capped && !r.Running(id, "Moth") })
	if err := s.Recover(ctx, id, "Moth", Recovery{Action: "retry"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("retry at cap: %v", err)
	}
	raised := 2.0
	if err := s.Recover(ctx, id, "Moth", Recovery{Action: "retry", CostCap: &raised}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "ran again", func() bool { return len(f.seen()) == 2 && !r.Running(id, "Moth") })
	if m := memberOf(t, s, id, "Moth"); m.CostCap != 2 {
		t.Fatalf("cap %v", m.CostCap)
	}
}

func TestHandOffPostsTheUnfinishedTaskToAnother(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	r.Command = failingOnce(f)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Wren", "claude", "", "", "", "Fix the login bug\nin auth.go"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed", func() bool { return memberOf(t, s, id, "Wren").LastError != "" && !r.Running(id, "Wren") })

	for _, to := range []string{"", "Wren", "Nobody"} {
		if err := s.Recover(ctx, id, "Wren", Recovery{Action: "handoff", To: to}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("hand to %q: %v", to, err)
		}
	}
	if err := s.Recover(ctx, id, "Wren", Recovery{Action: "handoff", To: "lark"}); err != nil {
		t.Fatal(err)
	}
	msgs, err := s.Messages(ctx, id, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	last := msgs[len(msgs)-1]
	if last.Author != "manager" || last.To != "Lark" ||
		!strings.Contains(last.Body, "Wren's task, since it had its last turn fail") ||
		!strings.Contains(last.Body, "> Fix the login bug\n> in auth.go") {
		t.Fatalf("hand-off message %+v", last)
	}
}

func TestHandOffNeedsAnUnfinishedTask(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	r.Command = failingOnce(f)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Wren", "claude", "", "", "", "do it"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed", func() bool { return memberOf(t, s, id, "Wren").LastError != "" && !r.Running(id, "Wren") })
	if _, err := s.Post(ctx, id, "Wren", []string{"manager"}, "done", "Did it."); err != nil {
		t.Fatal(err)
	}
	if err := s.Recover(ctx, id, "Wren", Recovery{Action: "handoff", To: "Lark"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hand off a finished task: %v", err)
	}
}

func TestRecoverLeavesAHealthyMemberAlone(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Wren", "claude", "", "", "", "do it"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "turn", func() bool { return turnsOf(memberOf(t, s, id, "Wren")) == 1 && !r.Running(id, "Wren") })
	for _, rc := range []Recovery{{Action: "retry"}, {Action: "model", Model: "opus"}, {Action: "handoff", To: "Lark"}} {
		if err := s.Recover(ctx, id, "Wren", rc); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "not stuck") {
			t.Errorf("%s: %v", rc.Action, err)
		}
	}
}

// A manager's message to the whole room wakes every member (the lead
// first), so it is a task a stuck member can hand on.
func TestHandOffTakesTheManagersBroadcast(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	s.LeadWait = 100 * time.Millisecond // Wren is not the lead
	r.Command = func(ctx context.Context, _ TurnSpec) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "sh", "-c", `echo 'overloaded' >&2; exit 1`), nil // fails every time
	}
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Wren", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed", func() bool { return memberOf(t, s, id, "Wren").LastError != "" && !r.Running(id, "Wren") })
	if _, err := s.Post(ctx, id, "manager", nil, "", "Everyone: ship the release notes"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed again", func() bool {
		return turnsOf(memberOf(t, s, id, "Wren")) == 2 && !r.Running(id, "Wren") && memberOf(t, s, id, "Wren").LastError != ""
	})
	if err := s.Recover(ctx, id, "Wren", Recovery{Action: "handoff", To: "Lark"}); err != nil {
		t.Fatal(err)
	}
	if !roomSays(t, s, id, "> Everyone: ship the release notes") {
		t.Fatal("broadcast not handed on")
	}
}
