package rooms

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitRepo makes a repository with a committed file, a file with
// uncommitted changes, an untracked file and an ignored one.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write(t, dir, "clean.txt", "one\ntwo\n")
	write(t, dir, "dirty.txt", "a\n")
	write(t, dir, ".gitignore", "ignored.log\n")
	run("init", "-q")
	run("add", ".")
	run("commit", "-qm", "start")
	write(t, dir, "dirty.txt", "a\nb\n") // uncommitted before the turn
	write(t, dir, "untracked.txt", "u\n")
	write(t, dir, "ignored.log", "x\n")
	return dir
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// gitState is what a read-only comparison must leave alone.
func gitState(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	idx, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	b.Write(idx)
	fi, _ := os.Stat(filepath.Join(dir, ".git", "index"))
	b.WriteString(fi.ModTime().String())
	filepath.Walk(filepath.Join(dir, ".git", "objects"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			b.WriteString(p + "\n")
		}
		return nil
	})
	return b.String()
}

func TestChangesSinceComparesTheTurnsStartReadOnly(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	state := gitState(t, dir)
	before, err := takeSnapshot(ctx, dir)
	if err != nil || before == nil {
		t.Fatalf("snapshot %v %v", before, err)
	}
	time.Sleep(10 * time.Millisecond) // a new mtime even on coarse clocks
	write(t, dir, "clean.txt", "one\nTWO\n")
	write(t, dir, "dirty.txt", "a\nb\nc\n")
	os.Remove(filepath.Join(dir, "untracked.txt"))
	write(t, dir, "sub/new.txt", "fresh\n")
	write(t, dir, "ignored.log", "changed\n")
	write(t, dir, "bin.dat", "\x00\x01\x02")

	tc, err := before.changesSince(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]FileChange{}
	for _, f := range tc.Files {
		got[f.Path] = f
	}
	want := map[string]FileChange{
		"clean.txt":     {Path: "clean.txt", Status: "modified", Add: 1, Del: 1},
		"dirty.txt":     {Path: "dirty.txt", Status: "modified", Add: 1}, // against the turn's start, not the commit
		"untracked.txt": {Path: "untracked.txt", Status: "deleted", Del: 1},
		"sub/new.txt":   {Path: "sub/new.txt", Status: "added", Add: 1},
		"bin.dat":       {Path: "bin.dat", Status: "added", Binary: true},
	}
	if len(got) != len(want) {
		t.Fatalf("files %+v", tc.Files)
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s: got %+v, want %+v", p, got[p], w)
		}
	}
	for _, s := range []string{"-two\n+TWO", "+c\n", "--- /dev/null\n+++ b/sub/new.txt", "-u\n"} {
		if !strings.Contains(tc.Patch, s) {
			t.Errorf("patch lacks %q:\n%s", s, tc.Patch)
		}
	}
	if gitState(t, dir) != state {
		t.Fatal("reading the changes wrote to the repository")
	}
}

func TestChangesAreSkippedOutsideARepository(t *testing.T) {
	s, err := takeSnapshot(context.Background(), t.TempDir())
	if s != nil || err != nil {
		t.Fatalf("got %v %v", s, err)
	}
}

func TestAWritingMembersTurnLogsItsChanges(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	dir := gitRepo(t)
	room, err := s.Create(ctx, "Otter", "", "Build the thing", dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join(ctx, room.ID, "Otter", "claude", "t1"); err != nil {
		t.Fatal(err)
	}
	r.Command = func(ctx context.Context, t TurnSpec) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, "sh", "-c", `printf 'made\n' > built.txt
echo '{"type":"result","result":"Done.","session_id":"s"}'`)
		cmd.Dir = t.Folder
		return cmd, nil
	}
	if _, err := s.AddHeadlessSpec(ctx, room.ID, HeadlessSpec{Name: "Wren", Kind: "claude", Access: "write"}, "build"); err != nil {
		t.Fatal(err)
	}
	var tc TurnChanges
	eventually(t, "changes logged", func() bool {
		l, err := s.Log(ctx, room.ID, "Wren", 0)
		if err != nil {
			return false
		}
		for _, e := range l.Entries {
			if e.Type == "changes" {
				return json.Unmarshal([]byte(e.Text), &tc) == nil
			}
		}
		return false
	})
	if len(tc.Files) != 1 || tc.Files[0].Path != "built.txt" || tc.Files[0].Status != "added" {
		t.Fatalf("changes %+v", tc)
	}
	if !strings.Contains(tc.Patch, "+made") {
		t.Fatalf("patch %q", tc.Patch)
	}
}

func TestAReadingMembersTurnLogsNoChanges(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	dir := gitRepo(t)
	room, err := s.Create(ctx, "Otter", "", "Build the thing", dir)
	if err != nil {
		t.Fatal(err)
	}
	r.Command = func(ctx context.Context, t TurnSpec) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, "sh", "-c", `printf 'x\n' > other.txt
echo '{"type":"result","result":"Done.","session_id":"s"}'`)
		cmd.Dir = t.Folder
		return cmd, nil
	}
	if _, err := s.AddHeadless(ctx, room.ID, "Moth", "claude", "", "read", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "turn", func() bool { return turnsOf(memberOf(t, s, room.ID, "Moth")) == 1 && !r.Running(room.ID, "Moth") })
	l, _ := s.Log(ctx, room.ID, "Moth", 0)
	for _, e := range l.Entries {
		if e.Type == "changes" {
			t.Fatal("a read-only member's turn logged changes")
		}
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// A turn that commits its work still shows it against the turn's start.
func TestChangesSurviveATurnThatCommits(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	before, err := takeSnapshot(ctx, dir)
	if err != nil || before == nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	write(t, dir, "clean.txt", "one\ntwo\nthree\n")
	gitIn(t, dir, "commit", "-qam", "turn")
	tc, err := before.changesSince(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, f := range tc.Files {
		if f.Path == "clean.txt" {
			found = f.Add == 1 && f.Del == 0
		}
	}
	if !found || !strings.Contains(tc.Patch, "+three") {
		t.Fatalf("changes %+v\n%s", tc.Files, tc.Patch)
	}
}

// Only the room's folder counts when it is part of a larger repository.
func TestChangesStayInTheRoomsFolder(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	write(t, dir, "app/main.go", "package main\n")
	gitIn(t, dir, "add", "app")
	gitIn(t, dir, "commit", "-qm", "app")
	before, err := takeSnapshot(ctx, filepath.Join(dir, "app"))
	if err != nil || before == nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	write(t, dir, "app/main.go", "package main\n\nfunc main() {}\n")
	write(t, dir, "clean.txt", "outside\n")
	tc, err := before.changesSince(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tc.Files) != 1 || tc.Files[0].Path != "app/main.go" {
		t.Fatalf("files %+v", tc.Files)
	}
}

// A large untracked file deleted in a turn was never kept, so it is listed
// as not compared rather than shown as an empty file.
func TestALargeUnkeptFileIsListedNotCompared(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t)
	write(t, dir, "big.bin", strings.Repeat("x\n", maxFileBytes))
	before, err := takeSnapshot(ctx, dir)
	if err != nil || before == nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "big.bin"))
	tc, err := before.changesSince(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tc.Files) != 1 || !tc.Files[0].Large || tc.Files[0].Status != "deleted" || strings.Contains(tc.Patch, "big.bin") {
		t.Fatalf("files %+v patch %q", tc.Files, tc.Patch)
	}
}

func TestShowChangesOnlySummarizesTheLatestTurn(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	NewRunner(s) // Feed the log ourselves without starting the runner.
	id := headlessRoom(t, s)
	for _, name := range []string{"Jay", "Jaybird", "Wren"} {
		if _, err := s.AddHeadless(ctx, id, name, "claude", "", "write", "", ""); err != nil {
			t.Fatal(err)
		}
		s.turnLog(id, name, "turn", "start")
		s.turnLog(id, name, "changes", `{"files":[{"add":7,"del":3},{"add":13,"del":1}],"more":1,"patch":"private patch"}`)
	}
	s.turnLog(id, "Jay", "text", "Stopped by the manager.")
	s.turnLog(id, "Jaybird", "turn", "no changes")
	s.turnLog(id, "Wren", "changes", "{")
	s.turnLog("another-room", "Jay", "turn", "unrelated")

	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list[0].Members {
		if m.LastChanges != nil {
			t.Fatalf("unexpected summary on list for %s", m.Name)
		}
	}
	room := &list[0]
	s.ShowChanges(ctx, room)
	for _, m := range room.Members {
		if m.Name == "Jay" {
			if m.LastChanges == nil || *m.LastChanges != (ChangeSummary{Files: 3, Add: 20, Del: 4}) {
				t.Fatalf("Jay's changes: %+v", m.LastChanges)
			}
		} else if m.LastChanges != nil {
			t.Fatalf("unexpected summary for %s", m.Name)
		}
	}
}
