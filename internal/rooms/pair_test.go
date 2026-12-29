package rooms

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// One room per session: a second pair_start from the same terminal and
// folder gives the task to the room and partner it already has.
func TestASecondPairReusesTheSessionsRoom(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	s.Waker = &fakeWaker{}
	panes := &fakePanes{}
	s.Panes = panes
	chat := func(room string) []string { return []string{"agent-hub", "room", room} }
	dir := t.TempDir()

	first, err := s.Pair(ctx, "claude", "Otter", "codex", "t1", "", dir, "One", "First task", chat)
	if err != nil || first.Reused {
		t.Fatalf("first %+v %v", first, err)
	}
	if _, err := s.Join(ctx, first.Room.ID, "Lark", "codex", "t9"); err != nil {
		t.Fatal(err)
	}
	brief := panes.splits[0][4]
	s.Used(ctx, first.Room.ID, "Lark", strings.SplitN(strings.SplitN(brief, `invite: "`, 2)[1], `"`, 2)[0])
	splits := len(panes.splits)

	again, err := s.Pair(ctx, "claude", "Heron", "codex", "t1", "", dir, "Two", "Second task", chat)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Reused || again.Room.ID != first.Room.ID || again.Me != "Otter" || again.Mate != "Lark" {
		t.Fatalf("again %+v", again)
	}
	if len(panes.splits) != splits {
		t.Fatalf("opened panes %v", panes.splits[splits:])
	}
	in, _ := s.Read(ctx, first.Room.ID, "Lark")
	last := in.Messages[len(in.Messages)-1]
	if last.Author != "Otter" || !strings.Contains(last.Body, "New task from the manager:\n\nSecond task") {
		t.Fatalf("Lark reads %+v", last)
	}

	// The partner left: a new one is invited into the same room.
	if err := s.Leave(ctx, first.Room.ID, "Lark", ""); err != nil {
		t.Fatal(err)
	}
	third, err := s.Pair(ctx, "claude", "Otter", "codex", "t1", "", dir, "Three", "Third task", chat)
	if err != nil || !third.Reused || third.Room.ID != first.Room.ID || third.Mate != "" {
		t.Fatalf("third %+v %v", third, err)
	}
	if len(panes.splits) != splits+1 || panes.splits[splits][1] != "right" {
		t.Fatalf("splits %v", panes.splits[splits:])
	}
	// Asked again before that partner joins: no second partner.
	if p, err := s.Pair(ctx, "claude", "Otter", "codex", "t1", "", dir, "Four", "Fourth task", chat); err != nil || !p.Reused || len(panes.splits) != splits+1 {
		t.Fatalf("fourth %+v %v splits %d", p, err, len(panes.splits))
	}
	// A Codex in that terminal now is not this Claude.
	var check *CheckNeeded
	if _, err := s.Pair(ctx, "codex", "Moth", "claude", "t1", "", dir, "Five", "Fifth task", chat); !errors.As(err, &check) {
		t.Fatalf("codex not asked for a check: %v", err)
	}
	panes.screens = map[string]string{"t1": "pair-check-" + check.Code}
	if _, err := s.Pair(ctx, "codex", "Moth", "claude", "t1", check.Code, dir, "Five", "Fifth task", chat); err != nil {
		t.Fatal(err)
	}
	if rs, _ := s.List(ctx); len(rs) != 2 {
		t.Fatalf("codex in t1 reused the claude's room: %d rooms", len(rs))
	}

	// Another folder, or the room ended: a new room.
	other, err := s.Pair(ctx, "claude", "Otter", "codex", "t1", "", t.TempDir(), "Other", "Elsewhere", chat)
	if err != nil || other.Reused || strings.HasSuffix(other.Room.Folder, "/") {
		t.Fatalf("other folder %+v %v", other, err)
	}
}
