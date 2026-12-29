package rooms

import (
	"errors"
	"testing"
	"time"
)

func TestWriteTurnReview(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	sp := HeadlessSpec{Name: "Wren", Kind: "claude", Access: "write", ReviewTurns: true}
	if _, err := s.AddHeadlessSpec(ctx, id, sp, "build"); err != nil {
		t.Fatal(err)
	}
	wait := func(turns int) string {
		t.Helper()
		var m Member
		eventually(t, "pending review", func() bool {
			m = memberOf(t, s, id, "Wren")
			return turnsOf(m) == turns && !r.Running(id, m.Name) && m.PendingReview != ""
		})
		return m.PendingReview
	}
	first := wait(1)
	if _, err := s.Post(ctx, id, "manager", []string{"Wren"}, "", "more"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if turnsOf(memberOf(t, s, id, "Wren")) != 1 || r.Running(id, "Wren") {
		t.Fatal("turn started before approval")
	}
	if !(&Scheduler{Store: s}).busy(ctx, id) {
		t.Fatal("scheduled room may close during review")
	}
	decide := func(action, pending string) error {
		return s.ReviewTurn(ctx, id, "Wren", TurnReview{Action: action, Pending: pending, Note: "Try again"})
	}
	if !errors.Is(decide("disable", ""), ErrInvalid) {
		t.Fatal("disabled with a pending turn")
	}
	if err := decide("approve", first); err != nil {
		t.Fatal(err)
	}
	second := wait(2)
	if !errors.Is(decide("approve", first), ErrInvalid) {
		t.Fatal("stale approval accepted")
	}
	if err := decide("reject", second); err != nil {
		t.Fatal(err)
	}
	third := wait(3)
	if !roomSays(t, s, id, "Try again") {
		t.Fatal("missing feedback")
	}
	if err := decide("approve", third); err != nil {
		t.Fatal(err)
	}
	if err := decide("disable", ""); err != nil {
		t.Fatal(err)
	}
	if m := memberOf(t, s, id, "Wren"); m.ReviewTurns || m.PendingReview != "" || turnsOf(m) != 3 {
		t.Fatalf("after disable %+v", m)
	}
	sp.Name, sp.Access = "Bee", "read"
	if _, err := s.AddHeadlessSpec(ctx, id, sp, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("read-only review: %v", err)
	}
}
