package kb

import (
	"context"
	"testing"
)

func TestAreas(t *testing.T) {
	s, ctx := testStore(t), context.Background()
	str := func(v string) *string { return &v }
	n, err := s.Save(ctx, "tmux", "tmux", "body", nil, str("Terminal"), 0)
	if err != nil || n.Area != "Terminal" {
		t.Fatalf("create: %v %+v", err, n)
	}
	// nil keeps the area on update.
	if n, _ = s.Save(ctx, "tmux", "tmux", "new body", nil, nil, n.Version); n.Area != "Terminal" {
		t.Fatalf("area lost on update: %q", n.Area)
	}
	// Other spellings reuse the existing area.
	if n, _ := s.Save(ctx, "git", "git", "b", nil, str("  terminal "), 0); n.Area != "Terminal" {
		t.Fatalf("spelling not reused: %q", n.Area)
	}
	s.Save(ctx, "finnish", "Finnish", "b", nil, str("Personal"), 0)
	s.Save(ctx, "loose", "Loose", "b", nil, nil, 0)

	areas, _ := s.Areas(ctx)
	if len(areas) != 2 || areas[0] != (AreaCount{"Terminal", 2}) {
		t.Fatalf("areas: %+v", areas)
	}
	if l, _ := s.List(ctx, "", "terminal", 10); len(l) != 2 {
		t.Fatalf("list by area: %d", len(l))
	}
	if l, _ := s.List(ctx, "", NoArea, 10); len(l) != 1 || l[0].Slug != "loose" {
		t.Fatalf("list no area: %+v", l)
	}
	if h, _ := s.Search(ctx, "b", "Personal", 10); len(h) != 1 || h[0].Area != "Personal" {
		t.Fatalf("search in area: %+v", h)
	}

	// Renaming into an existing area merges, and bumps versions.
	before, _ := s.Get(ctx, "finnish")
	if moved, err := s.RenameArea(ctx, "personal", "terminal"); err != nil || moved != 1 {
		t.Fatalf("rename: %d %v", moved, err)
	}
	after, _ := s.Get(ctx, "finnish")
	if after.Area != "Terminal" || after.Version != before.Version+1 {
		t.Fatalf("merge: %+v", after)
	}
	if areas, _ = s.Areas(ctx); len(areas) != 1 || areas[0].Count != 3 {
		t.Fatalf("after merge: %+v", areas)
	}
	// Empty string takes a note out of its area.
	if n, _ := s.Save(ctx, "git", "git", "b", nil, str(""), 1); n.Area != "" {
		t.Fatalf("clear: %q", n.Area)
	}
	if _, err := s.RenameArea(ctx, "Nope", "X"); err != ErrNotFound {
		t.Fatalf("missing area: %v", err)
	}
}

func TestExcerptHidesLinkSyntax(t *testing.T) {
	got := excerpt("Managed via [[gnu-stow|GNU Stow]] from [[dotfiles]], see [docs](https://x.dev).")
	if want := "Managed via GNU Stow from dotfiles, see docs."; got != want {
		t.Fatalf("got %q", got)
	}
}
