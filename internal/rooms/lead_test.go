package rooms

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAMessageNamesAMember(t *testing.T) {
	room := []string{"Wren", "Otter", "Kestrel", "Kestrel2", "Kestral", "Raven", "Ravens", "Finch"}
	for _, c := range []struct {
		body    string
		members []string
		want    string
	}{
		{"tell me todays weather kestral", []string{"Wren", "Kestrel"}, "Kestrel"}, // one letter wrong, one fit
		{"@Kestrel check this", room, "Kestrel"},                                   // exact wins: not Kestrel2 or Kestral
		{"Raven check this", room, "Raven"},                                        // not Ravens
		{"ask Kestrol", room, ""},                                                  // fits Kestrel and Kestral: the lead's
		{"Finch, over to you.", room, "Finch"},
		{"when is it done? the other one", room, ""}, // short names match exactly only
		{"ask Kesterl", []string{"Kestrel"}, ""},     // two letters off
		{"wren and FINCH", room, "Wren,Finch"},
	} {
		if got := strings.Join(named(c.body, c.members), ","); got != c.want {
			t.Errorf("named(%q) = %q, want %q", c.body, got, c.want)
		}
	}
}

func TestAMessageNamingAMemberIsNotHeld(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter leads
	ask, _ := s.Post(ctx, id, "manager", nil, "", "finch, what is the weather?")
	due := func(name string) bool { l, _, _ := s.forMember(ctx, id, name, 0); return l >= ask.ID }
	if !due("Finch") {
		t.Fatal("Finch, named in it, still waits for the lead")
	}
	if due("Lark") {
		t.Fatal("Lark, not named, does not wait for the lead")
	}
}

func TestALeadThatReadsAndStopsReleasesIt(t *testing.T) {
	s := newStore(t)
	w := &fakeWaker{busy: map[string]bool{"t1": true}}
	s.Waker = w
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter leads, in pane t1
	ask, _ := s.Post(ctx, id, "manager", nil, "", "What is going on?")
	due := func() bool { l, _, _ := s.forMember(ctx, id, "Finch", 0); return l >= ask.ID }
	if due() {
		t.Fatal("not held at first")
	}
	// Otter reads it while working: it may yet take it up.
	if _, err := s.Read(ctx, id, "Otter"); err != nil {
		t.Fatal(err)
	}
	if due() {
		t.Fatal("released while the lead was still working")
	}
	// Otter goes idle without marking, picking or replying: the rest get it now.
	w.mu.Lock()
	w.busy["t1"] = false
	w.mu.Unlock()
	s.busyLeads.Delete("t1") // a working answer is reused for a few seconds
	if !due() {
		t.Fatal("still held after the lead read it and stopped")
	}
}

func TestAHeadlessLeadThatReadsAndStopsReleasesIt(t *testing.T) {
	s := newStore(t)
	s.LeadWait = time.Hour
	r := NewRunner(s) // no Run loop: turns start only on tick, so nothing races
	f := &fakeAgent{sleep: "0.3"}
	r.Command = f.command
	ctx := context.Background()
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLead(ctx, id, "Kestrel"); err != nil {
		t.Fatal(err)
	}
	ask, _ := s.Post(ctx, id, "manager", nil, "", "What is going on?")
	due := func() bool { l, _, _ := s.forMember(ctx, id, "Finch", 0); return l >= ask.ID }
	r.tick(ctx)
	if !r.Running(id, "Kestrel") {
		t.Fatal("no turn started for the lead")
	}
	// Read during its turn (the fake agent does not read; this stands in):
	// it may yet take it up, so the hold stays.
	if _, err := s.Read(ctx, id, "Kestrel"); err != nil {
		t.Fatal(err)
	}
	if due() {
		t.Fatal("released while the lead's turn was still running")
	}
	r.Wait(5 * time.Second)
	if !due() {
		t.Fatal("still held after the headless lead's turn ended")
	}
}

// countingWaker counts presence probes.
type countingWaker struct {
	fakeWaker
	probes atomic.Int64
}

func (w *countingWaker) State(terminal string) string {
	w.probes.Add(1)
	return w.fakeWaker.State(terminal)
}

func TestAWorkingLeadIsAskedOncePerSweep(t *testing.T) {
	s := newStore(t)
	w := &countingWaker{fakeWaker: fakeWaker{busy: map[string]bool{"t1": true}}}
	s.Waker = w
	ctx := context.Background()
	id := headlessRoom(t, s) // Otter leads, in pane t1, and is working
	for i := 0; i < 8; i++ {
		s.Post(ctx, id, "manager", nil, "", fmt.Sprint("Broadcast ", i))
	}
	s.Read(ctx, id, "Otter")
	// The posts' own wakes ask the panes too; count only what follows.
	time.Sleep(300 * time.Millisecond)
	start := w.probes.Load()
	for _, n := range []string{"Lark", "Finch", "Lark", "Finch"} {
		if l, _, _ := s.forMember(ctx, id, n, 0); l != 0 {
			t.Fatalf("%s woken while the lead works", n)
		}
	}
	if n := w.probes.Load() - start; n > 1 {
		t.Fatalf("asked the lead's pane %d times", n)
	}
	// Idle: released, and remembered, so it is not asked again.
	w.mu.Lock()
	w.busy["t1"] = false
	w.mu.Unlock()
	s.busyLeads.Delete("t1") // as if the few seconds had passed
	if l, _, _ := s.forMember(ctx, id, "Lark", 0); l == 0 {
		t.Fatal("not released once the lead was idle")
	}
	before := w.probes.Load()
	s.forMember(ctx, id, "Finch", 0)
	if w.probes.Load() > before {
		t.Fatal("released messages asked about again")
	}
}
