package rooms

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// alerts records what would reach the manager.
type alerts struct {
	mu     sync.Mutex
	got    []string
	levels []Level
}

func (a *alerts) add(level Level, room, title, subtitle, body string, message int64) {
	a.mu.Lock()
	a.got = append(a.got, subtitle+" | "+body)
	a.levels = append(a.levels, level)
	a.mu.Unlock()
}

func (a *alerts) all() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.got...)
}

func roomSays(t *testing.T, s *Store, room, text string) bool {
	t.Helper()
	ms, err := s.Messages(context.Background(), room, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if strings.Contains(m.Body, text) {
			return true
		}
	}
	return false
}

func TestACappedMemberTakesNoTurnsUntilTheCapIsRaised(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	var a alerts
	s.alert.Store(a.add)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	// Each fake turn costs $0.50, so one turn reaches a $0.50 cap.
	if err := s.SetCap(ctx, id, "Kestrel", 0.5, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, "capped after one turn", func() bool {
		return roomSays(t, s, id, "Kestrel reached its cap ($0.50 of $0.50)") && !r.Running(id, "Kestrel")
	})
	if m := memberOf(t, s, id, "Kestrel"); turnsOf(m) != 1 {
		t.Fatalf("turns %d", turnsOf(m))
	}
	if got := a.all(); len(got) != 1 || !strings.HasPrefix(got[0], "Kestrel reached its cap | $0.50 of $0.50") {
		t.Fatalf("alerts %q", got)
	}
	r2, _ := s.Get(ctx, id)
	for _, m := range r2.Members {
		if m.Name == "Kestrel" && (!m.Capped || m.CostCap != 0.5) {
			t.Fatalf("member %+v", m)
		}
	}

	// A message waits while it is capped...
	s.Post(ctx, id, "Otter", []string{"Kestrel"}, "", "more work")
	time.Sleep(200 * time.Millisecond)
	if turnsOf(memberOf(t, s, id, "Kestrel")) != 1 || r.Running(id, "Kestrel") {
		t.Fatal("a capped member took a turn")
	}
	// ...and starts a turn once the manager raises the cap.
	if err := s.SetCap(ctx, id, "Kestrel", 2, 0); err != nil {
		t.Fatal(err)
	}
	eventually(t, "second turn", func() bool { return turnsOf(memberOf(t, s, id, "Kestrel")) == 2 && !r.Running(id, "Kestrel") })
	if !roomSays(t, s, id, "The manager raised Kestrel's cap") {
		t.Fatal("no notice of the raised cap")
	}
	if err := s.SetCap(ctx, id, "Kestrel", -1, 0); err == nil {
		t.Fatal("negative cap accepted")
	}
	if err := s.SetCap(ctx, id, "Otter", 1, 0); err == nil {
		t.Fatal("a cap on a pane member accepted")
	}
}

func TestATokenCapHoldsTurnsToo(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Moth", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCap(ctx, id, "Moth", 0, 500); err != nil { // a fake turn uses 1,020 tokens
		t.Fatal(err)
	}
	eventually(t, "capped", func() bool {
		return roomSays(t, s, id, "Moth reached its cap (1.0k of 500 tokens)") && !r.Running(id, "Moth")
	})
}

func TestAFailedTurnTellsTheManager(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	var a alerts
	s.alert.Store(a.add)
	r.Command = func(ctx context.Context, _ TurnSpec) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "sh", "-c", "echo 'not logged in' >&2; exit 3"), nil
	}
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Wren", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "alert", func() bool { return len(a.all()) == 1 })
	if got := a.all()[0]; got != "Wren's turn failed | not logged in" {
		t.Fatalf("alert %q", got)
	}
}

func TestStoppingATurnDoesNotAlert(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	var a alerts
	s.alert.Store(a.add)
	f.setSleep("30")
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Wren", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "running", func() bool { return r.Running(id, "Wren") })
	r.Stop(id, "Wren")
	eventually(t, "stopped", func() bool { return !r.Running(id, "Wren") && turnsOf(memberOf(t, s, id, "Wren")) == 1 })
	time.Sleep(100 * time.Millisecond)
	if got := a.all(); len(got) != 0 {
		t.Fatalf("alerts %q", got)
	}
}

func TestLoweringACapBelowUseStopsTheTurn(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "first turn", func() bool { return turnsOf(memberOf(t, s, id, "Kestrel")) == 1 && !r.Running(id, "Kestrel") })
	f.setSleep("30")
	s.Post(ctx, id, "Otter", []string{"Kestrel"}, "", "more")
	eventually(t, "second turn running", func() bool { return r.Running(id, "Kestrel") })
	if err := s.SetCap(ctx, id, "Kestrel", 0.4, 0); err != nil { // it has used $0.50
		t.Fatal(err)
	}
	eventually(t, "stopped and told", func() bool {
		return !r.Running(id, "Kestrel") && roomSays(t, s, id, "Kestrel reached its cap ($0.50 of $0.40)")
	})
}

func TestAnErrorTheAgentReportsFailsTheTurn(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	var a alerts
	s.alert.Store(a.add)
	r.Command = func(ctx context.Context, _ TurnSpec) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "sh", "-c",
			`echo '{"type":"result","is_error":true,"result":"Credit balance is too low","session_id":"s"}'`), nil
	}
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Wren", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed", func() bool { return memberOf(t, s, id, "Wren").LastError == "Credit balance is too low" })
	eventually(t, "alert", func() bool { return len(a.all()) == 1 })
}

func TestCapsGivenWhenAddingHoldTheFirstTurn(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadlessSpec(ctx, id, HeadlessSpec{Name: "Moth", Kind: "claude", TokenCap: 100}, ""); err != nil {
		t.Fatal(err)
	}
	room, _ := s.Get(ctx, id)
	for _, m := range room.Members {
		if m.Name == "Moth" && m.TokenCap != 100 {
			t.Fatalf("token cap %d", m.TokenCap)
		}
	}
	eventually(t, "capped after its first turn", func() bool {
		return !r.Running(id, "Moth") && roomSays(t, s, id, "Moth reached its cap")
	})
}

// Codex reports stream errors it recovers from; only turn.failed fails a turn.
func TestARecoveredCodexErrorDoesNotFailTheTurn(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	r.Command = func(ctx context.Context, _ TurnSpec) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "sh", "-c", `echo '{"type":"error","message":"Reconnecting"}'
echo '{"type":"turn.completed","usage":{"input_tokens":42,"output_tokens":5}}'`), nil
	}
	if _, err := s.AddHeadless(ctx, id, "Birch", "codex", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "finished", func() bool { return turnsOf(memberOf(t, s, id, "Birch")) > 0 && !r.Running(id, "Birch") })
	if m := memberOf(t, s, id, "Birch"); m.LastError != "" {
		t.Fatalf("a recovered error failed the turn: %s", m.LastError)
	}
}
