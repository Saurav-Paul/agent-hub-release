package rooms

import (
	"context"
	"errors"
	"testing"
)

func TestThreads(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter, Lark, Finch
	plan, err := s.Post(ctx, id, "Lark", nil, "plan", "I take the API.")
	if err != nil {
		t.Fatal(err)
	}
	// A reply goes to the people in the thread, not the room.
	r1, err := s.Reply(ctx, id, "Otter", plan.ID, nil, "", "Which endpoints?")
	if err != nil {
		t.Fatal(err)
	}
	if r1.To != "Lark" || r1.ReplyTo != plan.ID {
		t.Fatalf("reply to %q in %d", r1.To, r1.ReplyTo)
	}
	// A reply to a reply joins the same thread, for everyone in it.
	r2, err := s.Reply(ctx, id, "Lark", r1.ID, nil, "", "Rooms and marks.")
	if err != nil {
		t.Fatal(err)
	}
	if r2.To != "Otter" || r2.ReplyTo != plan.ID {
		t.Fatalf("second reply to %q in %d", r2.To, r2.ReplyTo)
	}
	r3, _ := s.Reply(ctx, id, "Finch", plan.ID, nil, "", "I can review it.")
	if r3.To != "Lark,Otter" {
		t.Fatalf("third reply to %q", r3.To)
	}
	// Finch was not woken by the first two; it is in the thread now.
	if l, _, _ := s.forMember(ctx, id, "Finch", plan.ID); l != 0 {
		t.Fatalf("Finch woken for #%d before joining the thread", l)
	}
	ms, err := s.Thread(ctx, id, r2.ID)
	if err != nil || len(ms) != 4 || ms[0].ID != plan.ID || ms[0].Replies != 3 {
		t.Fatalf("thread %v %+v", err, ms)
	}
	// A disagreement's reason lands in the thread.
	if _, err := s.SetMark(ctx, id, "Finch", MarkInput{Message: r2.ID, Mark: "disagree", Note: "marks can wait"}); err != nil {
		t.Fatal(err)
	}
	if ms, _ := s.Thread(ctx, id, plan.ID); len(ms) != 5 || ms[4].Author != "Finch" || ms[4].ReplyTo != plan.ID {
		t.Fatalf("reason not in the thread: %+v", ms[len(ms)-1])
	}
	// The manager's message: a reply goes back to the manager.
	ask, _ := s.Post(ctx, id, "manager", []string{"Otter"}, "", "Status?")
	if m, _ := s.Reply(ctx, id, "Otter", ask.ID, nil, "", "Halfway."); m.To != "manager" {
		t.Fatalf("reply to the manager went to %q", m.To)
	}
	if _, err := s.Reply(ctx, id, "Otter", 99999, nil, "", "?"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing message: %v", err)
	}
}

// Marks say things without messages: however many, they never count
// toward the leash, so reacting is always cheaper than replying.
func TestMarksDoNotCountTowardTheLeash(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s)
	s.Leash = 2
	a, _ := s.Post(ctx, id, "Otter", nil, "", "one")
	b, _ := s.Post(ctx, id, "Lark", nil, "", "two")
	for _, m := range []struct {
		by  string
		msg int64
	}{{"Lark", a.ID}, {"Finch", a.ID}, {"Otter", b.ID}, {"Finch", b.ID}} {
		for _, k := range []string{"approve", "agree", "looking"} {
			if _, err := s.SetMark(ctx, id, m.by, MarkInput{Message: m.msg, Mark: k}); err != nil {
				t.Fatalf("%s %s: %v", m.by, k, err)
			}
		}
	}
	if _, err := s.SetMark(ctx, id, "Finch", MarkInput{Message: a.ID, Mark: Pick}); err != nil {
		t.Fatalf("a pick at the leash: %v", err)
	}
	if r, _ := s.Get(ctx, id); r.Used != 2 {
		t.Fatalf("marks counted: used %d", r.Used)
	}
}

// Lark: an answer in one thread clears that thread's questions only; a
// question in a thread is the manager's unless it says otherwise; and the
// manager can always reply, even where nobody has yet.
func TestThreadQuestionsAndAnswers(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s)
	a, _ := s.Post(ctx, id, "Otter", nil, "plan", "Plan A")
	b, _ := s.Post(ctx, id, "Lark", nil, "plan", "Plan B")
	qa, err := s.Reply(ctx, id, "Finch", a.ID, nil, "question", "May I drop the cache?")
	if err != nil || qa.To != "manager" {
		t.Fatalf("question in a thread went to %q: %v", qa.To, err)
	}
	qb, _ := s.Reply(ctx, id, "Finch", b.ID, nil, "question", "Which port?")
	qm, _ := s.Post(ctx, id, "Finch", nil, "question", "Lunch?")
	waiting := func() []int64 { r, _ := s.Get(ctx, id); return r.WaitingIDs }
	if w := waiting(); len(w) != 3 {
		t.Fatalf("waiting %v", w)
	}
	if _, err := s.Reply(ctx, id, "manager", b.ID, []string{"Finch"}, "", "8080"); err != nil {
		t.Fatal(err)
	}
	if w := waiting(); len(w) != 2 || w[0] != qa.ID || w[1] != qm.ID {
		t.Fatalf("an answer in thread B cleared %v", w)
	}
	// A main-line answer clears main-line questions, not thread ones.
	s.Post(ctx, id, "manager", []string{"Finch"}, "", "Yes, lunch.")
	if w := waiting(); len(w) != 1 || w[0] != qa.ID {
		t.Fatalf("after the main-line answer: %v (qb %d)", w, qb.ID)
	}
	// Nobody left in a thread: a reply never widens to the room by itself;
	// it says who it is for.
	ask, _ := s.Post(ctx, id, "manager", []string{"Finch"}, "", "Thoughts?")
	s.Leave(ctx, id, "Finch", "")
	if _, err := s.Reply(ctx, id, "manager", ask.ID, nil, "", "Anyone?"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a reply with nobody in the thread: %v", err)
	}
	if m, err := s.Reply(ctx, id, "manager", ask.ID, []string{"Otter"}, "", "Otter?"); err != nil || m.To != "Otter" || m.ReplyTo != ask.ID {
		t.Fatalf("an explicit reply: %+v %v", m, err)
	}
}
