package rooms

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestAToolCallRunsOnceAfterTheManagerApprovesIt(t *testing.T) {
	s := newStore(t)
	NewRunner(s) // runs no turns: Run is not started
	ctx := t.Context()
	r, err := s.Create(ctx, "manager", "Test", "Work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddHeadless(ctx, r.ID, "Wren", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"sql": "select 1", "limit": 5}
	state, msg, err := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", args)
	if err != nil || state != CallAsked {
		t.Fatalf("first call: %s %v", state, err)
	}
	var asked Message
	if err := s.db.QueryRow(`SELECT author, body, state FROM room_messages WHERE id = ?`, msg).Scan(&asked.Author, &asked.Body, &asked.State); err != nil {
		t.Fatal(err)
	}
	if asked.State != NeedsApproval || asked.Author != "Wren" || !strings.Contains(asked.Body, "select 1") {
		t.Fatalf("request %+v", asked)
	}
	if got, _ := s.Get(ctx, r.ID); !slices.Contains(got.WaitingIDs, msg) {
		t.Fatalf("the manager is not waited on: %+v", got)
	}
	// Asking again while undecided posts nothing new.
	if state, again, _ := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", map[string]any{"limit": 5, "sql": "select 1"}); state != CallWaiting || again != msg {
		t.Fatalf("waiting: %s #%d", state, again)
	}
	// Other arguments are another request: an approval covers only its own.
	if state, other, _ := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", map[string]any{"sql": "drop table x"}); state != CallAsked || other == msg {
		t.Fatalf("other args: %s #%d", state, other)
	}
	// The member cannot approve its own request.
	if _, err := s.SetState(ctx, r.ID, "Wren", msg, Approved); !errors.Is(err, ErrInvalid) {
		t.Fatalf("self-approval: %v", err)
	}
	if _, err := s.SetState(ctx, r.ID, "manager", msg, Approved); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", args); state != CallApproved {
		t.Fatalf("after approval: %s", state)
	}
	// Spent: the same call again asks again.
	if state, next, _ := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", args); state != CallAsked || next == msg {
		t.Fatalf("second run: %s #%d", state, next)
	}
}

func TestADeclinedToolCallDoesNotRun(t *testing.T) {
	s := newStore(t)
	NewRunner(s)
	ctx := t.Context()
	r, _ := s.Create(ctx, "manager", "Test", "Work", t.TempDir())
	if _, err := s.AddHeadless(ctx, r.ID, "Wren", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	_, msg, _ := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", nil)
	if _, err := s.SetState(ctx, r.ID, "manager", msg, ChangesRequested); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", nil); state != CallDeclined {
		t.Fatalf("declined: %s", state)
	}
	if state, _, _ := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", nil); state != CallAsked {
		t.Fatalf("asking after a refusal: %s", state)
	}
	// A pane member has someone at its terminal: it never asks here.
	if _, err := s.Join(ctx, r.ID, "Otter", "claude", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AskTool(ctx, r.ID, "Otter", "db", "r1", "query", nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("pane member: %v", err)
	}
}

func TestAnApprovalHoldsOnlyForWhatTheManagerSaw(t *testing.T) {
	s := newStore(t)
	NewRunner(s)
	ctx := t.Context()
	r, _ := s.Create(ctx, "manager", "Test", "Work", t.TempDir())
	if _, err := s.AddHeadless(ctx, r.ID, "Wren", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	// Too long to show in full: refused before anything is posted.
	long := map[string]any{"sql": strings.Repeat("x", maxShownArgs+1)}
	if _, _, err := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", long); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized: %v", err)
	}
	// The server's settings changed after approval: the approval does not carry over.
	_, msg, _ := s.AskTool(ctx, r.ID, "Wren", "db", "r1", "query", nil)
	if _, err := s.SetState(ctx, r.ID, "manager", msg, Approved); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := s.AskTool(ctx, r.ID, "Wren", "db", "r2", "query", nil); state != CallAsked {
		t.Fatalf("after a settings change: %s", state)
	}
}

func TestApprovalDisplayKeepsSQLAndCanonicalIdentity(t *testing.T) {
	args := map[string]any{"sql": "x < 3 AND y > 1 AND z & 1"}
	if !strings.Contains(shownArgs(args), "x < 3 AND y > 1 AND z & 1") || strings.HasSuffix(shownArgs(args), "\n") {
		t.Fatal(shownArgs(args))
	}
	got, err := CanonicalArgs(args)
	if err != nil || got != `{"sql":"x \u003c 3 AND y \u003e 1 AND z \u0026 1"}` {
		t.Fatal(got, err)
	}
}

func TestConnectionFailureRestoresOnlyThatApproval(t *testing.T) {
	s := newStore(t)
	NewRunner(s)
	ctx := t.Context()
	r, _ := s.Create(ctx, "manager", "Example", "Work", t.TempDir())
	if _, err := s.AddHeadless(ctx, r.ID, "Wren", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	ask := func(want string) int64 {
		t.Helper()
		state, id, err := s.AskTool(ctx, r.ID, "Wren", "db", "v1", "query", nil)
		if err != nil || state != want {
			t.Fatal(state, err)
		}
		return id
	}
	msg := ask(CallAsked)
	if _, err := s.SetState(ctx, r.ID, "manager", msg, Approved); err != nil {
		t.Fatal(err)
	}
	ask(CallApproved)
	if ok, err := s.RestoreToolApproval(ctx, r.ID, msg); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ask(CallApproved) != msg {
		t.Fatal("different grant")
	}
	ask(CallAsked)
	if ok, err := s.RestoreToolApproval(ctx, r.ID, msg); ok || err != nil {
		t.Fatal("superseded grant", ok, err)
	}
	ask(CallWaiting)
}
