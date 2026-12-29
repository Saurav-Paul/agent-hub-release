package scope

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"agent-hub/internal/storage"
)

func TestFoldersAndAllows(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, nil, home)
	work := filepath.Join(home, "work")
	os.MkdirAll(filepath.Join(work, "api", "deep"), 0o755)
	os.MkdirAll(filepath.Join(home, "workshop"), 0o755)

	// ~ expands, nested folders collapse into the outer one, symlinks resolve.
	got, err := s.Set(ctx, "server", "db", []string{"~/work/api", "~/work", " "})
	if err != nil || len(got) != 1 || got[0] != Real(work) {
		t.Fatalf("set %v %v", got, err)
	}
	f := s.Folders(ctx, "server", "db")
	for cwd, want := range map[string]bool{
		work:                               true,
		filepath.Join(work, "api", "deep"): true,
		filepath.Join(home, "workshop"):    false, // a prefix by name only
		home:                               false,
		"":                                 false, // unknown folder
	} {
		if Allows(f, cwd) != want {
			t.Errorf("Allows(%q) = %v", cwd, !want)
		}
	}
	if !Allows(nil, "") {
		t.Error("an item without folders must be allowed anywhere")
	}
	for _, bad := range [][]string{{"relative/path"}, {"~/missing"}, {"~"}, {"/"}} {
		if _, err := s.Set(ctx, "server", "db", bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %v", bad)
		}
	}
	if _, err := s.Set(ctx, "widget", "x", nil); !errors.Is(err, ErrInvalid) {
		t.Error("accepted a bad kind")
	}

	// A failed apply restores the old folders.
	s.Apply = func(context.Context, string, string) error { return errors.New("edited on disk") }
	if _, err := s.Set(ctx, "server", "db", []string{"~/workshop"}); err == nil {
		t.Fatal("apply error swallowed")
	}
	if f := s.Folders(ctx, "server", "db"); len(f) != 1 || f[0] != Real(work) {
		t.Fatalf("not restored: %v", f)
	}
	s.Apply = nil
	s.Set(ctx, "server", "db", nil)
	if s.Folders(ctx, "server", "db") != nil || len(s.All(ctx)) != 0 {
		t.Fatal("clearing left a scope")
	}
}
