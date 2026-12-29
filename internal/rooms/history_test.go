package rooms

import (
	"errors"
	"slices"
	"testing"
)

func TestHistoryPages(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	id := room(t, s)
	// Interleave two rooms beyond the normal messages endpoint's 1,000 row limit.
	if _, err := s.db.Exec(`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<2020)
		INSERT INTO room_messages (room,author,body,created_at)
		SELECT CASE WHEN i%2=0 THEN ? ELSE 'other' END, 'manager', i, 'x' FROM seq`, id); err != nil {
		t.Fatal(err)
	}
	page, err := s.History(ctx, id, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 40 || page.Earlier != 973 || page.Messages[39].Body != "2020" {
		t.Fatalf("latest: %d messages, %d earlier", len(page.Messages), page.Earlier)
	}
	for page.Earlier > 0 {
		before := page.Messages[0].ID
		prev, err := s.History(ctx, id, before, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if len(prev.Messages) != min(100, page.Earlier) || prev.Earlier+len(prev.Messages) != page.Earlier {
			t.Fatalf("before %d: %d messages, %d earlier", before, len(prev.Messages), prev.Earlier)
		}
		for i := len(prev.Messages) - 1; i >= 0; i-- {
			m := prev.Messages[i]
			if m.ID >= before || m.Room != id {
				t.Fatalf("unexpected message %+v before %d", m, before)
			}
			before = m.ID
		}
		page = prev
	}
	if _, err := s.History(ctx, id, -1, 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative before: %v", err)
	}
}

func TestUnreadPagesSkipOwnPosts(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	id := room(t, s)
	me, err := s.Member(ctx, id, "Lark", "codex")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 85 {
		author := "manager"
		if i%2 == 0 {
			author = "Lark"
		}
		if _, err := s.db.Exec(`INSERT INTO room_messages(room,author,body,created_at) VALUES (?,?,?,'x')`, id, author, i); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.Messages(ctx, id, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	first, last, left, err := s.unreadPage(ctx, id, me)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 40 || left != 5 || last != first[39].ID {
		t.Fatalf("first: %d, last %d, remaining %d", len(first), last, left)
	}
	me.LastRead = last
	second, last, left, err := s.unreadPage(ctx, id, me)
	if err != nil {
		t.Fatal(err)
	}
	if left != 0 || last != all[len(all)-1].ID {
		t.Fatalf("second: last %d, remaining %d", last, left)
	}
	want := slices.DeleteFunc(all, func(m Message) bool { return m.Author == "Lark" })
	if !slices.EqualFunc(append(first, second...), want, func(a, b Message) bool { return a.ID == b.ID && a.Body == b.Body }) {
		t.Fatal("pages did not cover unread messages exactly once")
	}
}
