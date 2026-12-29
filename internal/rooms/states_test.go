package rooms

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMessageStates(t *testing.T) {
	s := newStore(t)
	var a alerts
	s.alert.Store(a.add)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter, Lark, Finch
	plan, _ := s.Post(ctx, id, "Lark", nil, "plan", "I take the API.")
	other, _ := s.Post(ctx, id, "Otter", nil, "", "I take the UI.")
	before, _ := s.Get(ctx, id)

	// Its author sets where it stands; others may not, unless they picked it.
	m, err := s.SetState(ctx, id, "Lark", plan.ID, "  In   Progress ")
	if err != nil || m.State != "in progress" || m.StateBy != "Lark" {
		t.Fatalf("author's state %+v %v", m, err)
	}
	if _, err := s.SetState(ctx, id, "Finch", plan.ID, "done"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("someone else's message: %v", err)
	}
	if _, err := s.SetMark(ctx, id, "Finch", MarkInput{Message: other.ID, Mark: Pick}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetState(ctx, id, "Finch", other.ID, "blocked"); err != nil {
		t.Fatalf("the picker's state: %v", err)
	}
	// Approving is the manager's; states are short; agent-hub's notices take none.
	if _, err := s.SetState(ctx, id, "Lark", plan.ID, Approved); !errors.Is(err, ErrInvalid) {
		t.Fatalf("self-approval: %v", err)
	}
	if _, err := s.SetState(ctx, id, "Lark", plan.ID, strings.Repeat("x", 41)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a long state: %v", err)
	}

	// States wake no one and use none of the leash.
	after, _ := s.Get(ctx, id)
	if after.Used != before.Used {
		t.Fatalf("states used the leash: %d to %d", before.Used, after.Used)
	}
	for _, n := range []string{"Otter", "Finch"} {
		if l, _, _ := s.forMember(ctx, id, n, other.ID); l != 0 {
			t.Fatalf("%s woken by a state for #%d", n, l)
		}
	}

	// needs approval waits for the manager and tells them, once.
	if _, err := s.SetState(ctx, id, "Lark", plan.ID, NeedsApproval); err != nil {
		t.Fatal(err)
	}
	s.SetState(ctx, id, "Lark", plan.ID, NeedsApproval)
	r, _ := s.Get(ctx, id)
	if r.Waiting != 1 || r.WaitingIDs[0] != plan.ID {
		t.Fatalf("waiting %v", r.WaitingIDs)
	}
	if got := a.all(); len(got) != 1 || !strings.Contains(got[0], "Lark needs your approval") || a.levels[0] != Urgent {
		t.Fatalf("alerts %q %v", got, a.levels)
	}
	// The manager's approve settles it; a disagree asks for changes.
	if _, err := s.SetMark(ctx, id, "manager", MarkInput{Message: plan.ID, Mark: "approve"}); err != nil {
		t.Fatal(err)
	}
	if m := messageOf(t, s, id, plan.ID); m.State != Approved || m.StateBy != "manager" {
		t.Fatalf("after approve %+v", m)
	}
	if r, _ := s.Get(ctx, id); r.Waiting != 0 {
		t.Fatalf("still waiting %v", r.WaitingIDs)
	}
	s.SetState(ctx, id, "Lark", plan.ID, NeedsApproval)
	if _, err := s.SetMark(ctx, id, "manager", MarkInput{Message: plan.ID, Mark: "disagree", Note: "Split it."}); err != nil {
		t.Fatal(err)
	}
	if m := messageOf(t, s, id, plan.ID); m.State != ChangesRequested {
		t.Fatalf("after disagree %+v", m)
	}
	// The manager can set any state, and clear it.
	if m, err := s.SetState(ctx, id, "manager", plan.ID, ""); err != nil || m.State != "" {
		t.Fatalf("cleared %+v %v", m, err)
	}
	if _, err := s.SetState(ctx, id, "manager", plan.ID+99, "done"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no such message: %v", err)
	}
}

func TestMemberStatus(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s)
	if err := s.SetStatus(ctx, id, "Lark", "  reviewing   the API "); err != nil {
		t.Fatal(err)
	}
	if m := memberOf(t, s, id, "Lark"); m.Status != "reviewing the API" {
		t.Fatalf("status %q", m.Status)
	}
	if err := s.SetStatus(ctx, id, "Lark", strings.Repeat("x", 81)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a long status: %v", err)
	}
	if err := s.SetStatus(ctx, id, "Nobody", "here"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("not a member: %v", err)
	}
	// Leaving clears it.
	s.Leave(ctx, id, "Lark", "")
	if m := memberOf(t, s, id, "Lark"); m.Status != "" {
		t.Fatalf("status after leaving %q", m.Status)
	}
}

func messageOf(t *testing.T, s *Store, room string, id int64) Message {
	t.Helper()
	ms, err := s.Thread(context.Background(), room, id)
	if err != nil || len(ms) == 0 {
		t.Fatalf("message #%d: %v", id, err)
	}
	return ms[0]
}

func TestApprovalDecisions(t *testing.T) {
	s := newStore(t)
	var a alerts
	s.alert.Store(a.add)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter, Lark, Finch
	plan, _ := s.Post(ctx, id, "Otter", nil, "plan", "Split the store.")
	// Finch picked Otter's plan and asks for approval.
	if _, err := s.SetMark(ctx, id, "Finch", MarkInput{Message: plan.ID, Mark: Pick}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetState(ctx, id, "Finch", plan.ID, NeedsApproval); err != nil {
		t.Fatal(err)
	}
	m, err := s.SetMark(ctx, id, "manager", MarkInput{Message: plan.ID, Mark: "approve"})
	if err != nil || m.State != Approved || m.StateBy != "manager" {
		t.Fatalf("the returned message %+v %v", m, err)
	}
	// The decision wakes the author and the one who asked, with one notice.
	for _, n := range []string{"Otter", "Finch"} {
		if l, _, _ := s.forMember(ctx, id, n, plan.ID); l == 0 {
			t.Fatalf("%s not woken by the decision", n)
		}
	}
	if !roomSays(t, s, id, "The manager approved #") {
		t.Fatal("no decision notice")
	}
	// A second request is decided too, though the manager's mark is already there.
	s.SetState(ctx, id, "Finch", plan.ID, NeedsApproval)
	if m, err := s.SetMark(ctx, id, "manager", MarkInput{Message: plan.ID, Mark: "approve"}); err != nil || m.State != Approved {
		t.Fatalf("the second approval %+v %v", m, err)
	}
	if r, _ := s.Get(ctx, id); r.Waiting != 0 {
		t.Fatalf("still waiting %v", r.WaitingIDs)
	}
	// A true duplicate says nothing more.
	before := countMessages(t, s, id)
	s.SetMark(ctx, id, "manager", MarkInput{Message: plan.ID, Mark: "approve"})
	if countMessages(t, s, id) != before {
		t.Fatal("a repeated approve posted again")
	}
	// The manager's State menu decides the same way.
	s.SetState(ctx, id, "Otter", plan.ID, NeedsApproval)
	if m, err := s.SetState(ctx, id, "manager", plan.ID, "done"); err != nil || m.State != "done" {
		t.Fatalf("set by the manager %+v %v", m, err)
	}
	if !roomSays(t, s, id, "The manager set #") {
		t.Fatal("no notice for the manager's state")
	}
	// A question to the manager already waits: it takes no approval.
	q, _ := s.Post(ctx, id, "Lark", []string{"manager"}, "question", "Which DB?")
	if _, err := s.SetState(ctx, id, "Lark", q.ID, NeedsApproval); !errors.Is(err, ErrInvalid) {
		t.Fatalf("approval on a question: %v", err)
	}
}

func TestAPendingApprovalShowsInTheDigest(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s)
	plan, _ := s.Post(ctx, id, "Otter", nil, "plan", "Split the store.")
	if _, err := s.SetState(ctx, id, "Otter", plan.ID, NeedsApproval); err != nil {
		t.Fatal(err)
	}
	// Quiet since: only the waiting approval brings the room in.
	d, err := s.Digest(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if d.Waiting != 1 || len(d.Rooms) != 1 {
		t.Fatalf("digest waiting %d in %d rooms", d.Waiting, len(d.Rooms))
	}
}

func countMessages(t *testing.T, s *Store, room string) int {
	t.Helper()
	var n int
	s.db.QueryRow(`SELECT count(*) FROM room_messages WHERE room = ?`, room).Scan(&n)
	return n
}

func TestAFailedNoticeLeavesTheApprovalWaiting(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s)
	plan, _ := s.Post(ctx, id, "Otter", nil, "plan", "Split the store.")
	s.SetMark(ctx, id, "Finch", MarkInput{Message: plan.ID, Mark: Pick})
	s.SetState(ctx, id, "Finch", plan.ID, NeedsApproval)
	if _, err := s.db.Exec(`CREATE TRIGGER no_notice BEFORE INSERT ON room_messages WHEN NEW.author = 'agent-hub' BEGIN SELECT RAISE(ABORT, 'no notice'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMark(ctx, id, "manager", MarkInput{Message: plan.ID, Mark: "approve"}); err == nil {
		t.Fatal("the approval went through without its notice")
	}
	if m := messageOf(t, s, id, plan.ID); m.State != NeedsApproval {
		t.Fatalf("decided without telling anyone: %+v", m)
	}
	s.db.Exec(`DROP TRIGGER no_notice`)
	// Tried again, it decides and tells both.
	if m, err := s.SetMark(ctx, id, "manager", MarkInput{Message: plan.ID, Mark: "approve"}); err != nil || m.State != Approved {
		t.Fatalf("retry %+v %v", m, err)
	}
	for _, n := range []string{"Otter", "Finch"} {
		if l, _, _ := s.forMember(ctx, id, n, plan.ID); l == 0 {
			t.Fatalf("%s not woken on the retry", n)
		}
	}
}
