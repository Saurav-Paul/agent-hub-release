package rooms

import (
	"errors"
	"strings"
	"testing"
)

func TestRoomTitle(t *testing.T) {
	ctx := t.Context()
	s := newStore(t)
	r, err := s.CreateWithTeam(ctx, RoomTemplate{Title: "Builder and reviewer", Purpose: "Review"}, t.TempDir())
	if err != nil || r.TitleBy != "" {
		t.Fatal(r, err)
	}
	id := r.ID
	if _, err = s.Join(ctx, id, "Wren", "claude", ""); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{" \t ", strings.Repeat("界", 81)} {
		if err := s.SetTitle(ctx, id, "Wren", title); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if err := s.SetTitle(ctx, id, "outsider", "No"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := s.SetTitle(ctx, id, "Wren", "  Review\n  exports  "); err != nil {
		t.Fatal(err)
	}
	named, err := s.Get(ctx, id)
	if err != nil || named.Title != "Review exports" || named.TitleBy != "Wren" || named.Used != 0 {
		t.Fatal(named, err)
	}
	if err := s.SetTitle(ctx, id, "Wren", "Review exports"); err != nil {
		t.Fatal(err)
	}
	title := strings.Repeat("界", 80)
	if err := s.SetTitle(ctx, id, "manager", title); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTitle(ctx, id, "Wren", "New name"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "the manager named this room; ask them to rename it") {
		t.Fatal(err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0].TitleBy != "manager" || list[0].Title != title {
		t.Fatal(list, err)
	}
	ms, err := s.Messages(ctx, id, 0, 100)
	if err != nil || len(ms) != 3 {
		t.Fatal(ms, err)
	}
	for i, want := range []string{`Wren renamed the room to "Review exports".`, `The manager renamed the room to "` + title + `".`} {
		m := ms[i+1]
		if m.Author != "agent-hub" || m.To != "all" || m.Body != want {
			t.Fatal(m)
		}
	}
	if n, _, err := s.forMember(ctx, id, "Wren", ms[0].ID); err != nil || n != 0 {
		t.Fatal("rename woke a member", n, err)
	}
}

func TestManagerNameAtCreationAndConfirmation(t *testing.T) {
	ctx := t.Context()
	s := newStore(t)
	for _, manual := range []bool{false, true} {
		r, err := s.CreateWithTeam(ctx, RoomTemplate{Title: "Task", Purpose: "Check", ManualTitle: manual}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if !manual {
			if err := s.SetTitle(ctx, r.ID, "manager", r.Title); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Join(ctx, r.ID, "Wren", "claude", ""); err != nil {
			t.Fatal(err)
		}
		if err := s.SetTitle(ctx, r.ID, "Wren", "Override"); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
		if err := s.SetTitle(ctx, r.ID, "manager", "Next"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRoomRenameRollsBackOnFailedNotice(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	r, err := s.Create(ctx, "manager", "Old", "Review", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Join(ctx, r.ID, "Wren", "claude", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER reject_notice BEFORE INSERT ON room_messages BEGIN SELECT RAISE(ABORT,'notice failed'); END`); err != nil {
		t.Fatal(err)
	}
	status := "Reviewing"
	if _, err = s.SetTitleAndStatus(ctx, r.ID, "Wren", "New", &status); err == nil {
		t.Fatal("expected notice failure")
	}
	after, err := s.Get(ctx, r.ID)
	if err != nil || after.Title != "Old" || after.TitleBy != "" || after.Members[0].Status != "" {
		t.Fatal(after, err)
	}
}
