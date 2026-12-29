package kb_test

import (
	"errors"
	"path/filepath"
	"testing"

	"agent-hub/internal/kb"
	"agent-hub/internal/library"
	"agent-hub/internal/memory"
	"agent-hub/internal/rooms"
	"agent-hub/internal/sessions"
	"agent-hub/internal/storage"
)

func TestPruneImages(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), kb.Schema, kb.ImagesSchema, rooms.Schema, sessions.Schema, memory.Schema, library.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := kb.New(db, nil)
	if err := kb.Migrate(db); err != nil {
		t.Fatal(err)
	}
	paste := func(label string) string {
		t.Helper()
		id, err := s.SaveImage(ctx, []byte("GIF89a"+label))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	orphan, note, message, again := paste("unused"), paste("note"), paste("room"), paste("again")
	purpose := paste("purpose only")
	if _, err := db.Exec("UPDATE images SET created_at='2000-01-01T00:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	if paste("again") != again {
		t.Fatal("duplicate paste changed id")
	}
	fresh := paste("draft")
	if _, err := s.Save(ctx, "test", "Test", "![shot]("+kb.ImagePath+note+")", nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	rs := rooms.New(db, nil)
	r, err := rs.Create(ctx, "manager", "Images", "![purpose]("+kb.ImagePath+purpose+")", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Post(ctx, r.ID, "manager", nil, "", "http://localhost:7788"+kb.ImagePath+message+"?v=1"); err != nil {
		t.Fatal(err)
	}
	if err := rs.Archive(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	for _, linked := range []string{purpose, note, message} {
		if used, err := s.ImageUsed(ctx, linked); !used || err != nil {
			t.Fatalf("usage for %s: %v %v", linked, used, err)
		}
		if err := s.DeleteImage(ctx, linked); !errors.Is(err, kb.ErrImageInUse) {
			t.Fatalf("delete linked %s: %v", linked, err)
		}
	}
	if n, err := s.PruneImages(ctx); err != nil || n != 1 {
		t.Fatalf("pruned %d: %v", n, err)
	}
	if _, err := s.Image(ctx, orphan); !errors.Is(err, kb.ErrNoImage) {
		t.Fatalf("orphan: %v", err)
	}
	for _, id := range []string{purpose, note, message, again, fresh} {
		if _, err := s.Image(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := rs.Delete(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "test", 1); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PruneImages(ctx); err != nil || n != 3 {
		t.Fatalf("after deleting references pruned %d: %v", n, err)
	}
}

func TestImageIDFromALink(t *testing.T) {
	for in, want := range map[string]string{
		"abc.png":             "abc.png",
		"/api/images/abc.png": "abc.png",
		"http://127.0.0.1:7788/api/images/abc.png": "abc.png",
		"![shot](/api/images/abc.png)":             "abc.png",
		" /api/images/abc.png?x=1 ":                "abc.png",
	} {
		if got := kb.ImageID(in); got != want {
			t.Errorf("ImageID(%q) = %q, want %q", in, got, want)
		}
	}
}
