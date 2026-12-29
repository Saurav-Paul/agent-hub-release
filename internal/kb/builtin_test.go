package kb

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestBuiltinNotesParse(t *testing.T) {
	list, err := BuiltinNotes()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(n BuiltinNote) bool { return n.Slug == "agent-hub-guide" })
	if i < 0 {
		t.Fatalf("no guide in %+v", list)
	}
	g := list[i]
	for _, want := range []string{"[Docs](/docs)", "/docs/getting-started", "get_docs"} {
		if !strings.Contains(g.Body, want) {
			t.Errorf("guide lacks %q", want)
		}
	}
	if strings.HasPrefix(g.Body, "---") || g.Title == "" || !slices.Contains(g.Tags, "guide") {
		t.Fatalf("front matter not parsed: %q %v", g.Title, g.Tags)
	}
}

func TestEnsureBuiltinNotes(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	g := func() *Note {
		t.Helper()
		n, err := s.Get(ctx, "agent-hub-guide")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	ensure := func() *BuiltinResult {
		t.Helper()
		r, err := s.EnsureBuiltins(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	if r := ensure(); !slices.Contains(r.Added, "agent-hub-guide") {
		t.Fatalf("first start: %+v", r)
	}
	if n := g(); n.UpdatedBy != "agent-hub" || !strings.Contains(n.Body, "get_docs") {
		t.Fatalf("seeded note %+v", n)
	}
	if r := ensure(); !slices.Contains(r.Kept, "agent-hub-guide") {
		t.Fatalf("second start: %+v", r)
	}

	// An older build's guide nobody touched follows the new one.
	old := g()
	if _, err := s.Save(ctx, old.Slug, old.Title, "old guide", old.Tags, nil, old.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE notes_builtin SET hash = ? WHERE slug = 'agent-hub-guide'`, noteHash(old.Title, "old guide", old.Tags)); err != nil {
		t.Fatal(err)
	}
	if r := ensure(); !slices.Contains(r.Updated, "agent-hub-guide") || !strings.Contains(g().Body, "get_docs") {
		t.Fatalf("untouched old copy not updated: %+v", r)
	}

	// The user's edit wins.
	cur := g()
	if _, err := s.Save(ctx, cur.Slug, cur.Title, cur.Body+"\n\nMy own line.", cur.Tags, nil, cur.Version); err != nil {
		t.Fatal(err)
	}
	if r := ensure(); !slices.Contains(r.Edited, "agent-hub-guide") || !strings.Contains(g().Body, "My own line.") {
		t.Fatalf("edit overwritten: %+v", r)
	}

	// Deleted stays deleted.
	if err := s.Delete(ctx, "agent-hub-guide", g().Version); err != nil {
		t.Fatal(err)
	}
	if r := ensure(); !slices.Contains(r.Deleted, "agent-hub-guide") {
		t.Fatalf("deleted guide: %+v", r)
	}
	if _, err := s.Get(ctx, "agent-hub-guide"); err == nil {
		t.Fatal("deleted guide came back")
	}
}

// A note of the same slug that agent-hub never wrote is the user's own.
func TestBuiltinNotesLeaveTheUsersOwnNote(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	if _, err := s.Save(ctx, "agent-hub-guide", "Mine", "my words", nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r, err := s.EnsureBuiltins(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(r.Edited, "agent-hub-guide") {
			t.Fatalf("%+v", r)
		}
	}
	if n, _ := s.Get(ctx, "agent-hub-guide"); n.Body != "my words" {
		t.Fatalf("the user's note was changed: %q", n.Body)
	}
}

// Word for word the shipped guide, but saved by the user: still theirs, and
// a later build must not replace it.
func TestBuiltinNotesLeaveAnIdenticalUserNote(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	list, _ := BuiltinNotes()
	g := list[slices.IndexFunc(list, func(n BuiltinNote) bool { return n.Slug == "agent-hub-guide" })]
	if _, err := s.Save(ctx, g.Slug, g.Title, g.Body, g.Tags, nil, 0); err != nil {
		t.Fatal(err)
	}
	if r, err := s.EnsureBuiltins(ctx); err != nil || !slices.Contains(r.Edited, g.Slug) {
		t.Fatalf("%+v %v", r, err)
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM notes_builtin WHERE slug = ?`, g.Slug).Scan(&n)
	if n != 0 {
		t.Fatal("recorded the user's own note as agent-hub's")
	}
}
