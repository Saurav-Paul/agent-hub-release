package rooms

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// together runs two calls released at the same instant and returns how
// many succeeded.
func together(a, b func() error) int {
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, 2)
	for i, f := range []func() error{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = f()
		}()
	}
	close(start)
	wg.Wait()
	n := 0
	for _, err := range errs {
		if err == nil {
			n++
		} else if !errors.Is(err, ErrInvalid) {
			panic(err)
		}
	}
	return n
}

func TestRacesCannotPassTheChecksTwice(t *testing.T) {
	ctx := context.Background()
	str := func(v string) *string { return &v }
	t.Run("two members claim one file", func(t *testing.T) {
		for i := 0; i < 25; i++ {
			s := newStore(t)
			id := room(t, s)
			claim := func(who string) func() error {
				return func() error {
					_, err := s.SaveTask(ctx, id, who, TaskInput{Title: str("x"), Owner: str(who), Files: &[]string{"web/filea"}})
					return err
				}
			}
			if n := together(claim("Otter"), claim("Lark")); n != 1 {
				t.Fatalf("round %d: %d members claimed web/filea", i, n)
			}
		}
	})
	t.Run("two agents join on one pane", func(t *testing.T) {
		for i := 0; i < 25; i++ {
			s := newStore(t)
			id := room(t, s)
			join := func(name string) func() error {
				return func() error { _, err := s.Join(ctx, id, name, "codex", "t9"); return err }
			}
			if n := together(join("Loon"), join("Mole")); n != 1 {
				t.Fatalf("round %d: %d members joined on t9", i, n)
			}
		}
	})
	t.Run("two posts take the last message of the budget", func(t *testing.T) {
		for i := 0; i < 25; i++ {
			s := newStore(t)
			id := room(t, s)
			r, _ := s.Get(ctx, id)
			s.Leash = r.Used + 1
			post := func(who string) func() error {
				return func() error { _, err := s.Post(ctx, id, who, nil, "", "last one"); return err }
			}
			if n := together(post("Otter"), post("Lark")); n != 1 {
				t.Fatalf("round %d: %d posts passed a budget of one", i, n)
			}
		}
	})
}

// A member is woken for its message however much else is unread in the
// room: reading at most 1,000 messages used to miss it.
func TestWakeFindsAMessageBeyondAThousandUnread(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	for _, n := range []string{"Otter", "Lark", "Finch"} {
		s.Read(ctx, id, n)
	}
	tx, _ := s.db.Begin()
	for i := 0; i < 1000; i++ {
		tx.Exec(`INSERT INTO room_messages (room, author, to_whom, kind, body, created_at) VALUES (?, 'Finch', 'Otter', 'message', ?, ?)`, id, fmt.Sprint(i), now())
	}
	tx.Commit()
	w := &fakeWaker{}
	s.Waker = w
	m, err := s.Post(ctx, id, "manager", []string{"Lark"}, "", "for Lark")
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "Lark woken", func() bool {
		for _, x := range w.woke() {
			if x == "t2" {
				return true
			}
		}
		return false
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, line := range w.sent {
		if strings.HasPrefix(line, "t2:") && !strings.Contains(line, "from the manager.") {
			t.Fatalf("wake-up %q", line)
		}
	}
	var nudged int64
	s.db.QueryRow(`SELECT nudged FROM room_members WHERE room = ? AND name = 'Lark'`, id).Scan(&nudged)
	if nudged != m.ID {
		t.Fatalf("nudged %d, want %d", nudged, m.ID)
	}
}

// Names are matched whole and without wildcards: a message to Lark_2 is
// not for LarkX2, nor for Lark.
func TestWakeMatchesWholeNames(t *testing.T) {
	s, ctx := newStore(t), context.Background()
	id := room(t, s)
	s.Join(ctx, id, "Lark_2", "codex", "t5")
	s.Join(ctx, id, "LarkX2", "codex", "t6")
	for _, n := range []string{"Lark", "Lark_2", "LarkX2"} {
		s.Read(ctx, id, n)
	}
	s.Post(ctx, id, "Otter", []string{"Lark_2"}, "", "only you")
	for _, tc := range []struct {
		name string
		want bool
	}{{"Lark_2", true}, {"lark_2", true}, {"LarkX2", false}, {"Lark", false}} {
		latest, _, err := s.forMember(ctx, id, tc.name, 0)
		if err != nil {
			t.Fatal(err)
		}
		var lastRead int64
		s.db.QueryRow(`SELECT last_read FROM room_members WHERE room = ? AND name = ?`, id, tc.name).Scan(&lastRead)
		if got := latest > lastRead; got != tc.want {
			t.Fatalf("%s: woken %v, want %v", tc.name, got, tc.want)
		}
	}
}
