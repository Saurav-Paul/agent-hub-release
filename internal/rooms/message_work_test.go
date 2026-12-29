package rooms

import (
	"context"
	"os/exec"
	"slices"
	"strconv"
	"testing"
	"time"
)

func expectWork(t *testing.T, s *Store, id string, message int64, want ...MessageWork) {
	t.Helper()
	r, err := s.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	s.ShowPresence(t.Context(), r)
	if err := s.ShowWork(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if got := r.Work[strconv.FormatInt(message, 10)]; !slices.Equal(got, want) {
		t.Fatalf("work on #%d = %v, want %v (room %v)", message, got, want, r.Work)
	}
}

func TestMessageWorkHeadless(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	r := NewRunner(s)
	f := &fakeAgent{sleep: "0"}
	r.Command = f.command
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Jay", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	send := func(name string) *Message {
		t.Helper()
		m, err := s.Post(ctx, id, "manager", []string{name}, "", "Check the report")
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	earlier := send("Jay")
	m := send("Jay")
	unrelated := send("Lark")
	release := make(chan struct{})
	r.Command = func(ctx context.Context, spec TurnSpec) (*exec.Cmd, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return f.command(ctx, spec)
	}
	r.tick(ctx)
	expectWork(t, s, id, earlier.ID)
	expectWork(t, s, id, unrelated.ID)
	expectWork(t, s, id, m.ID, MessageWork{"Jay", "working"})
	if _, err := s.Reply(ctx, id, "Jay", m.ID, []string{"manager"}, "answer", "Finished"); err != nil {
		t.Fatal(err)
	}
	expectWork(t, s, id, m.ID, MessageWork{"Jay", "replied"})
	close(release)
	r.Wait(3 * time.Second)
	follow, err := s.Reply(ctx, id, "manager", m.ID, []string{"Jay"}, "", "One more check")
	if err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	expectWork(t, s, id, follow.ID, MessageWork{"Jay", "stopped"})
	next := send("Jay")
	r.tick(ctx)
	r.Wait(3 * time.Second)
	expectWork(t, s, id, follow.ID, MessageWork{"Jay", "stopped"})
	expectWork(t, s, id, next.ID, MessageWork{"Jay", "stopped"})
	if _, err := s.Reply(ctx, id, "Jay", follow.ID, []string{"manager"}, "answer", "Here"); err != nil {
		t.Fatal(err)
	}
	expectWork(t, s, id, follow.ID, MessageWork{"Jay", "replied"})
	expectWork(t, s, id, next.ID, MessageWork{"Jay", "stopped"})
	// A done reply in the thread finishes the request and the thread's
	// earlier messages, without touching other messages.
	if _, err := s.Reply(ctx, id, "Jay", follow.ID, []string{"manager"}, "done", "Shipped"); err != nil {
		t.Fatal(err)
	}
	expectWork(t, s, id, m.ID, MessageWork{"Jay", "done"})
	expectWork(t, s, id, follow.ID, MessageWork{"Jay", "done"})
	expectWork(t, s, id, next.ID, MessageWork{"Jay", "stopped"})
	later, err := s.Reply(ctx, id, "manager", m.ID, []string{"Jay"}, "", "And this?")
	if err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	if got := func() string {
		rr, _ := s.Get(ctx, id)
		_ = s.ShowWork(ctx, rr)
		for _, w := range rr.Work[strconv.FormatInt(later.ID, 10)] {
			return w.State
		}
		return ""
	}(); got == "done" {
		t.Fatal("a later request in the thread counted as done by an earlier done reply")
	}
}

func TestMessageWorkPicker(t *testing.T) {
	s := newStore(t)
	id := headlessRoom(t, s)
	ctx := t.Context()
	m, err := s.Post(ctx, id, "manager", nil, "", "Review it")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(ctx, id, "Lark"); err != nil {
		t.Fatal(err)
	}
	expectWork(t, s, id, m.ID)
	if _, err := s.SetMark(ctx, id, "Otter", MarkInput{Message: m.ID, Mark: Pick}); err != nil {
		t.Fatal(err)
	}
	// Even a concurrent wake must not claim a broadcast the picker owns.
	s.startWork(ctx, id, "Lark", m.ID)
	expectWork(t, s, id, m.ID, MessageWork{"Otter", "working"})
	if _, err := s.Reply(ctx, id, "Otter", m.ID, nil, "answer", "Reviewed"); err != nil {
		t.Fatal(err)
	}
	expectWork(t, s, id, m.ID, MessageWork{"Otter", "replied"})
	if _, err := s.SetMark(ctx, id, "Otter", MarkInput{Message: m.ID, Mark: Done}); err != nil {
		t.Fatal(err)
	}
	expectWork(t, s, id, m.ID, MessageWork{"Otter", "done"})
}

func TestMessageWorkPickEndsWithPane(t *testing.T) {
	s := newStore(t)
	s.Waker = &fakeWaker{busy: map[string]bool{"t2": true}}
	id := headlessRoom(t, s)
	ctx := t.Context()
	m, err := s.Post(ctx, id, "manager", []string{"Lark"}, "", "Check")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMark(ctx, id, "Otter", MarkInput{Message: m.ID, Mark: Pick}); err != nil {
		t.Fatal(err)
	}
	expectWork(t, s, id, m.ID, MessageWork{"Otter", "working"})
	s.activeWork.Store(key(id, "Otter"), workTurn{m.ID, time.Now().Add(-time.Minute)})
	expectWork(t, s, id, m.ID, MessageWork{"Otter", "stopped"})
	if _, err := s.SetMark(ctx, id, "Otter", MarkInput{Message: m.ID, Mark: Pick, Remove: true}); err != nil {
		t.Fatal(err)
	}
	expectWork(t, s, id, m.ID)
}

func TestMessageWorkPane(t *testing.T) {
	s := newStore(t)
	s.Waker = &fakeWaker{busy: map[string]bool{"t2": true}}
	id := headlessRoom(t, s)
	m, err := s.Post(t.Context(), id, "manager", []string{"Otter", "Lark"}, "", "Check")
	if err != nil {
		t.Fatal(err)
	}
	s.wake(id, "Lark")
	s.wake(id, "Otter")
	expectWork(t, s, id, m.ID, MessageWork{"Otter", "working"})
	s.activeWork.Store(key(id, "Otter"), workTurn{m.ID, time.Now().Add(-time.Minute)})
	expectWork(t, s, id, m.ID, MessageWork{"Otter", "stopped"})
}
