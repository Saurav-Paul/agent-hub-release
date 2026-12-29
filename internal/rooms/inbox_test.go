package rooms

import (
	"context"
	"testing"
)

// The inbox holds what the rooms' waiting counts hold, with the text to act on.
func TestInboxListsWhatWaitsForTheManager(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter, Lark, Finch
	q, _ := s.Post(ctx, id, "Lark", []string{"manager"}, "question", "Keep the old API?")
	s.Post(ctx, id, "Otter", nil, "", "chatter")
	plan, _ := s.Post(ctx, id, "Finch", nil, "plan", "I take the UI.")
	if _, err := s.SetState(ctx, id, "Finch", plan.ID, NeedsApproval); err != nil {
		t.Fatal(err)
	}
	items, err := s.Inbox(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("%+v %v", items, err)
	}
	if items[0].Message != q.ID || items[0].Kind != "question" || items[0].Body != "Keep the old API?" || items[0].RoomTitle == "" {
		t.Fatalf("question %+v", items[0])
	}
	if items[1].Message != plan.ID || items[1].Kind != "approval" || items[1].Asks != "plan" {
		t.Fatalf("approval %+v", items[1])
	}
	r, _ := s.Get(ctx, id)
	if r.Waiting != len(items) {
		t.Fatalf("room waits for %d, inbox has %d", r.Waiting, len(items))
	}

	// The manager's answer and approval clear both.
	s.Post(ctx, id, "manager", []string{"Lark"}, "", "Yes, keep it.")
	if _, err := s.SetMark(ctx, id, "manager", MarkInput{Message: plan.ID, Mark: "approve"}); err != nil {
		t.Fatal(err)
	}
	if items, _ := s.Inbox(ctx); len(items) != 0 {
		t.Fatalf("after answers %+v", items)
	}
}
