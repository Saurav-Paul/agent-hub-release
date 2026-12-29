package rooms

import (
	"errors"
	"testing"
)

// The phone can type only into agent panes on this Mac, and press only
// the keys that answer an agent's menus.
func TestPaneAgentInputIsNarrow(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	for _, bad := range []string{"", "../t1", "host/t5", "t1; rm -rf", "T1"} {
		if _, err := s.AgentScreen(ctx, bad); !errors.Is(err, ErrNotAgent) {
			t.Errorf("screen %q: %v", bad, err)
		}
	}
	if err := s.AgentPress(ctx, "t1", []string{"ctrl+c"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("ctrl+c: %v", err)
	}
	if err := s.AgentPress(ctx, "t1", nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("no keys: %v", err)
	}
	if err := s.AgentSend(ctx, "t1", "  "); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty message: %v", err)
	}
}

func TestAgentsListHeadlessMembers(t *testing.T) {
	s := newStore(t)
	NewRunner(s)
	ctx := t.Context()
	r, _ := s.Create(ctx, "manager", "Payouts", "Work", t.TempDir())
	if _, err := s.AddHeadless(ctx, r.ID, "Wren", "codex", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	agents, err := s.Agents(ctx) // no Herdr in tests: the headless member still comes
	if err != nil {
		t.Fatal(err)
	}
	var wren *PaneAgent
	for i := range agents {
		if agents[i].Headless && agents[i].Room.Member == "Wren" {
			wren = &agents[i]
		}
	}
	if wren == nil || wren.Agent != "codex" || wren.Status != "idle" || wren.Room.ID != r.ID || wren.Terminal != "" {
		t.Fatalf("agents %+v", agents)
	}
}
