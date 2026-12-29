package rooms

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// writerTurn runs one turn of a headless writer in sub, a folder inside
// a repository, and returns the room, the folder and its changes entry.
func writerTurn(t *testing.T, script string, setup ...func(sub string)) (*Store, string, string, int64) {
	t.Helper()
	s, r, _, ctx := headlessStore(t)
	top := gitRepo(t)
	sub := filepath.Join(top, "sub")
	os.MkdirAll(sub, 0o755)
	write(t, sub, "code.go", "package a\n\nfunc A() {}\n")
	write(t, sub, "old.txt", "keep me\n")
	for _, f := range setup {
		f(sub)
	}
	gitIn(t, top, "add", ".")
	gitIn(t, top, "commit", "-qm", "sub")
	write(t, sub, "wip.txt", "w\n") // untracked work the manager had before the turn
	room, err := s.Create(ctx, "Otter", "", "Build", sub)
	if err != nil {
		t.Fatal(err)
	}
	r.Command = func(ctx context.Context, ts TurnSpec) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, "sh", "-c", script+"\necho '{\"type\":\"result\",\"result\":\"Done.\",\"session_id\":\"s\"}'")
		cmd.Dir = ts.Folder
		return cmd, nil
	}
	if _, err := s.AddHeadless(ctx, room.ID, "Moth", "claude", "", "write", "", ""); err != nil {
		t.Fatal(err)
	}
	var n int64
	eventually(t, "changes", func() bool {
		if r.Running(room.ID, "Moth") {
			return false
		}
		l, _ := s.Log(ctx, room.ID, "Moth", 0)
		for _, e := range l.Entries {
			if e.Type == "changes" {
				n = e.N
			}
		}
		return n > 0
	})
	return s, room.ID, sub, n
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

func TestUndoTurnPutsTheFilesBack(t *testing.T) {
	s, room, sub, n := writerTurn(t, `printf 'package a\n\nfunc A() { panic(1) }\n' > code.go
printf 'new\n' > new.txt
rm old.txt
printf 'w\nmore\n' > wip.txt`)
	ctx := context.Background()
	top := filepath.Dir(sub)
	gitIn(t, top, "add", "sub/new.txt")
	_ = 0 // staged after the turn: undo must not touch the index
	u, err := s.UndoTurn(ctx, room, "moth", n)
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Files) != 4 {
		t.Fatalf("undone %v", u.Files)
	}
	for f, want := range map[string]string{"code.go": "package a\n\nfunc A() {}\n", "old.txt": "keep me\n", "wip.txt": "w\n", "new.txt": "<missing>"} {
		if got := read(t, filepath.Join(sub, f)); got != want {
			t.Errorf("%s = %q, want %q", f, got, want)
		}
	}
	if got := read(t, filepath.Join(top, "dirty.txt")); got != "a\nb\n" {
		t.Errorf("a file outside the turn changed: %q", got)
	}
	out, _ := exec.Command("git", "-C", top, "diff", "--cached", "--name-only").Output()
	if strings.TrimSpace(string(out)) != "sub/new.txt" {
		t.Errorf("index changed: %q", out)
	}
	if _, err := s.UndoTurn(ctx, room, "Moth", n); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "already") {
		t.Errorf("second undo: %v", err)
	}
	h, _ := s.History(ctx, room, 0, 10)
	found := false
	for _, m := range h.Messages {
		found = found || (m.Author == "agent-hub" && strings.Contains(m.Body, "undid"))
	}
	if !found {
		t.Error("the room was not told")
	}
}

func TestUndoTurnRefusesWhenFilesChangedSince(t *testing.T) {
	s, room, sub, n := writerTurn(t, `printf 'turn\n' > old.txt`)
	write(t, sub, "old.txt", "the manager edited it after\n")
	_, err := s.UndoTurn(context.Background(), room, "Moth", n)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("err %v", err)
	}
	if got := read(t, filepath.Join(sub, "old.txt")); got != "the manager edited it after\n" {
		t.Fatalf("file touched: %q", got)
	}
	if _, err := s.UndoTurn(context.Background(), room, "Moth", n+999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing entry: %v", err)
	}
}

func TestNotUndoable(t *testing.T) {
	ok := []FileChange{{Path: "a"}}
	exact := func(tc TurnChanges) TurnChanges { tc.Exact = true; return tc }
	for _, c := range []struct {
		tc   TurnChanges
		want string
	}{
		{exact(TurnChanges{Files: ok}), ""},
		{TurnChanges{Files: ok}, "byte for byte"},
		{TurnChanges{}, "nothing"},
		{exact(TurnChanges{Files: ok, Clipped: true}), "more than"},
		{exact(TurnChanges{Files: ok, More: 1}), "more than"},
		{exact(TurnChanges{Files: ok, Others: []string{"Lark"}}), "Lark also"},
		{exact(TurnChanges{Files: []FileChange{{Path: "b", Binary: true}}}), "binary"},
		{exact(TurnChanges{Files: []FileChange{{Path: "b", Large: true}}}), "not compared"},
		{exact(TurnChanges{Files: []FileChange{{Path: "b", BeforeUnknown: true}}}), "not kept"},
	} {
		got := notUndoable(&c.tc)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q", c.tc, got)
		}
	}
}

func TestUndoTurnHandlesAwkwardNames(t *testing.T) {
	s, room, sub, n := writerTurn(t, `printf 'one\n' > 'sp ace ü.txt'
mkdir -p 'dir é'
printf 'two\n' > 'dir é/"quoted".txt'
printf 'changed\n' > old.txt`)
	if _, err := s.UndoTurn(context.Background(), room, "Moth", n); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]string{"sp ace ü.txt": "<missing>", `dir é/"quoted".txt`: "<missing>", "old.txt": "keep me\n"} {
		if got := read(t, filepath.Join(sub, f)); got != want {
			t.Errorf("%s = %q, want %q", f, got, want)
		}
	}
}

func TestUndoTurnRestoresModesAndRefusesLossyText(t *testing.T) {
	ctx := context.Background()
	s, room, sub, n := writerTurn(t, `rm run.sh`, func(sub string) {
		write(t, sub, "run.sh", "#!/bin/sh\n")
		os.Chmod(filepath.Join(sub, "run.sh"), 0o755)
	})
	if _, err := s.UndoTurn(ctx, room, "Moth", n); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(sub, "run.sh"))
	if err != nil || fi.Mode()&0o100 == 0 {
		t.Fatalf("run.sh restored without +x: %v %v", fi, err)
	}

	s2, room2, sub2, n2 := writerTurn(t, `rm latin1.txt`, func(sub string) {
		os.WriteFile(filepath.Join(sub, "latin1.txt"), []byte("a\xe9\n"), 0o644)
	})
	if _, err := s2.UndoTurn(ctx, room2, "Moth", n2); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "byte for byte") {
		t.Fatalf("lossy undo: %v", err)
	}
	if got := read(t, filepath.Join(sub2, "latin1.txt")); got != "<missing>" {
		t.Fatalf("refused undo touched files: %q", got)
	}
}
