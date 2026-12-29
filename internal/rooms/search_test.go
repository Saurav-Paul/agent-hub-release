package rooms

import (
	"strings"
	"testing"
)

func TestSearchMessages(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	post := func(body string) *Message {
		t.Helper()
		r, err := s.Create(ctx, "manager", "Search", "Test", "")
		if err != nil {
			t.Fatal(err)
		}
		m, err := s.Post(ctx, r.ID, "manager", nil, "", body)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	old := post("Check the café receipts")
	if err := s.Archive(ctx, old.Room); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := MigrateSearch(s.db); err != nil {
			t.Fatal(err)
		}
	}
	other := post("Check other receipts")
	find := func(room, query string, limit int) []SearchHit {
		t.Helper()
		hits, err := s.Search(ctx, room, query, limit)
		if err != nil {
			t.Fatal(err)
		}
		return hits
	}
	if h := find("", "cafe: (\"recei*\")", 0); len(h) != 1 || h[0].ID != old.ID || h[0].Room != old.Room || !strings.Contains(h[0].Snippet, "\x02café\x03") {
		t.Fatalf("archived: %+v", h)
	}
	if h := find("", "receipts", 0); len(h) != 2 {
		t.Fatalf("global: %+v", h)
	}
	if h := find(other.Room, "receipts", 0); len(h) != 1 || h[0].ID != other.ID {
		t.Fatalf("scope: %+v", h)
	}
	if h := find("", "receipts", 1); len(h) != 1 {
		t.Fatalf("limit: %+v", h)
	}
	if h := find("", "*:", 0); len(h) != 0 {
		t.Fatalf("punctuation: %+v", h)
	}
	if _, err := s.db.Exec("UPDATE room_messages SET body='corrected' WHERE id=?", other.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, old.Room); err != nil {
		t.Fatal(err)
	}
	if h := find("", "receipts", 0); len(h) != 0 {
		t.Fatalf("stale: %+v", h)
	}
	if h := find("", "corrected", 0); len(h) != 1 {
		t.Fatalf("updated: %+v", h)
	}
	if _, err := s.db.Exec("INSERT INTO room_messages_fts(room_messages_fts,rank) VALUES('integrity-check',1)"); err != nil {
		t.Fatal(err)
	}
}
