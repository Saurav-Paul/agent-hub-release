package rooms

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// codeHome makes a scratch home with a repository on a branch off main:
// one commit on the branch, uncommitted and untracked work, an ignored
// file and secret-looking files.
func codeHome(t *testing.T) (home, repo string) {
	t.Helper()
	home, _ = filepath.EvalSymlinks(t.TempDir())
	homeDir = func() (string, error) { return home, nil }
	t.Cleanup(func() { homeDir = os.UserHomeDir })
	repo = filepath.Join(home, "code", "app")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write(t, repo, "main.go", "package main\n")
	write(t, repo, "old.go", "package old\n")
	write(t, repo, ".gitignore", "dist/\n")
	run("init", "-q", "-b", "main")
	run("add", ".")
	run("commit", "-qm", "start")
	run("checkout", "-qb", "feature")
	write(t, repo, "feature.go", "package feature\n")
	run("add", "feature.go")
	run("commit", "-qm", "add the feature")
	write(t, repo, "main.go", "package main\n\nfunc main() {}\n") // uncommitted
	write(t, repo, "notes.txt", "new\n")                          // untracked
	if err := os.Remove(filepath.Join(repo, "old.go")); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "dist/out.js", "built\n")
	write(t, repo, ".env", "TOKEN=x\n")
	write(t, repo, "config/credentials.json", "{}\n")
	write(t, repo, "keys/server.pem", "pem\n")
	write(t, repo, "bin.dat", "a\x00b")
	return home, repo
}

func TestCodeFoldersAndViews(t *testing.T) {
	_, repo := codeHome(t)
	s := newStore(t)
	ctx := context.Background()
	room, err := s.Create(ctx, "Otter", "", "Build", repo)
	if err != nil {
		t.Fatal(err)
	}
	before := gitState(t, repo)
	defer func() {
		if gitState(t, repo) != before {
			t.Error("reading the code changed the repository")
		}
	}()
	fs, err := s.Folders(ctx, room.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs.Folders) != 1 || fs.Folders[0].Path != repo || fs.Folders[0].Kind != "room" || fs.Folders[0].Branch != "feature" {
		t.Fatalf("folders = %+v", fs.Folders)
	}

	tree, err := s.CodeTree(ctx, room.ID, repo)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitignore", "bin.dat", "feature.go", "main.go", "notes.txt"}
	if !slices.Equal(tree.Files, want) || !tree.Git {
		t.Fatalf("tree = %v, want %v", tree.Files, want)
	}

	ch, err := s.CodeChanges(ctx, room.ID, repo)
	if err != nil {
		t.Fatal(err)
	}
	if ch.Base != "main" || ch.Branch != "feature" || len(ch.Commits) != 1 || ch.Commits[0].Subject != "add the feature" {
		t.Fatalf("changes = %+v", ch)
	}
	got := map[string]CodeChange{}
	for _, f := range ch.Files {
		got[f.Path] = f
	}
	for path, w := range map[string]CodeChange{
		"feature.go": {Status: "added"},
		"main.go":    {Status: "modified", Uncommitted: true},
		"notes.txt":  {Status: "added", Uncommitted: true},
		"old.go":     {Status: "deleted", Uncommitted: true},
		"bin.dat":    {Status: "added", Uncommitted: true},
	} {
		if g := got[path]; g.Status != w.Status || g.Uncommitted != w.Uncommitted {
			t.Errorf("%s = %+v, want %+v", path, g, w)
		}
	}
	if len(ch.Files) != 5 {
		t.Errorf("changed files = %+v", ch.Files)
	}

	d, err := s.CodeDiff(ctx, room.ID, repo, "main.go")
	if err != nil || d.Before != "package main\n" || d.After != "package main\n\nfunc main() {}\n" {
		t.Fatalf("diff = %+v, %v", d, err)
	}
	if d, err := s.CodeDiff(ctx, room.ID, repo, "old.go"); err != nil || d.Before != "package old\n" || d.After != "" {
		t.Fatalf("deleted diff = %+v, %v", d, err)
	}
	if d, err := s.CodeDiff(ctx, room.ID, repo, "bin.dat"); err != nil || !d.Binary || d.After != "" {
		t.Fatalf("binary diff = %+v, %v", d, err)
	}

	f, err := s.CodeFile(ctx, room.ID, repo, "feature.go")
	if err != nil || f.Content != "package feature\n" {
		t.Fatalf("file = %+v, %v", f, err)
	}
	if f, err := s.CodeFile(ctx, room.ID, repo, "bin.dat"); err != nil || !f.Binary || f.Content != "" {
		t.Fatalf("binary = %+v, %v", f, err)
	}
}

func TestCodeRefuses(t *testing.T) {
	home, repo := codeHome(t)
	s := newStore(t)
	ctx := context.Background()
	room, err := s.Create(ctx, "Otter", "", "Build", repo)
	if err != nil {
		t.Fatal(err)
	}
	outside, _ := filepath.EvalSymlinks(t.TempDir())
	write(t, outside, "secret.txt", "s\n")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(repo, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "out")); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "big.txt", string(make([]byte, maxCodeBytes+1)))

	for _, path := range []string{"../app/main.go", "/etc/hosts", ".env", "config/credentials.json", "keys/server.pem", "dist/out.js", "link.txt", "out/secret.txt", "", ".", ".git/config", "*.go"} {
		if _, err := s.CodeFile(ctx, room.ID, repo, path); err == nil {
			t.Errorf("CodeFile(%q) read it", path)
		}
	}
	if f, err := s.CodeFile(ctx, room.ID, repo, "big.txt"); err != nil || !f.Large || f.Content != "" {
		t.Errorf("big = %+v, %v", f, err)
	}
	for _, path := range []string{".env", "../app/.env", "config/credentials.json"} {
		if _, err := s.CodeDiff(ctx, room.ID, repo, path); err == nil {
			t.Errorf("CodeDiff(%q) read it", path)
		}
	}
	// A folder that is not the room's, even inside it or by a trick path.
	for _, folder := range []string{filepath.Join(repo, "config"), repo + "/../app", home, outside, ""} {
		if _, err := s.CodeTree(ctx, room.ID, folder); !errors.Is(err, ErrInvalid) {
			t.Errorf("CodeTree(%q) = %v", folder, err)
		}
	}
	// Folders added must be inside home, not home itself, not hidden.
	write(t, home, ".config/gh/hosts.yml", "token\n")
	write(t, home, ".ssh/id_ed25519", "k\n")
	for _, path := range []string{outside, home, filepath.Join(home, ".config"), filepath.Join(home, ".ssh"), "relative/path", filepath.Join(home, "missing"), filepath.Join(repo, "main.go")} {
		if _, err := s.AddFolder(ctx, room.ID, path, "manager"); err == nil {
			t.Errorf("AddFolder(%q) added it", path)
		}
	}
	// A link into home that leads outside it is judged by where it leads.
	if err := os.Symlink(outside, filepath.Join(home, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFolder(ctx, room.ID, filepath.Join(home, "elsewhere"), "manager"); err == nil {
		t.Error("added a link that leads outside home")
	}
}

func TestCodeAddedFolders(t *testing.T) {
	home, repo := codeHome(t)
	s := newStore(t)
	ctx := context.Background()
	room, err := s.Create(ctx, "Otter", "", "Build", repo)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(home, "notes")
	write(t, other, "todo.md", "- one\n")
	write(t, other, ".hidden/x", "h\n")
	write(t, other, "node_modules/pkg/index.js", "x\n")
	f, err := s.AddFolder(ctx, room.ID, other+"/", "Lark")
	if err != nil || f.Path != other || f.AddedBy != "Lark" {
		t.Fatalf("added = %+v, %v", f, err)
	}
	fs, _ := s.Folders(ctx, room.ID)
	if len(fs.Folders) != 2 || fs.Folders[1].Kind != "added" {
		t.Fatalf("folders = %+v", fs.Folders)
	}
	tree, err := s.CodeTree(ctx, room.ID, other)
	if err != nil || tree.Git || !slices.Equal(tree.Files, []string{"todo.md"}) {
		t.Fatalf("tree = %+v, %v", tree, err)
	}
	if c, err := s.CodeChanges(ctx, room.ID, other); err != nil || c.Git || len(c.Files) != 0 {
		t.Fatalf("changes outside git = %+v, %v", c, err)
	}

	// A pane's folder outside the room's folders is suggested once.
	s.PaneCwds = func(context.Context) map[string]string {
		return map[string]string{"t1": filepath.Join(home, "elsewhere"), "t2": filepath.Join(repo, "config")}
	}
	write(t, home, "elsewhere/a.txt", "a\n")
	if _, err := s.db.ExecContext(ctx, `INSERT INTO room_members(room, name, kind, terminal, joined_at) VALUES(?, 'Heron', 'claude', 't1', '2026-01-01'), (?, 'Lark', 'codex', 't2', '2026-01-01')`, room.ID, room.ID); err != nil {
		t.Fatal(err)
	}
	fs, _ = s.Folders(ctx, room.ID)
	if len(fs.Suggested) != 1 || fs.Suggested[0].Path != filepath.Join(home, "elsewhere") || fs.Suggested[0].Member != "Heron" {
		t.Fatalf("suggested = %+v", fs.Suggested)
	}

	if err := s.RemoveFolder(ctx, room.ID, other); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveFolder(ctx, room.ID, repo); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed the room's own folder: %v", err)
	}
	if _, err := s.CodeTree(ctx, room.ID, other); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a removed folder is still read: %v", err)
	}
}

func TestCodeWorktrees(t *testing.T) {
	home, repo := codeHome(t)
	wt := filepath.Join(home, "code", "app-wt")
	cmd := exec.Command("git", "worktree", "add", "-q", "-b", "other", wt, "main")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worktree: %v %s", err, out)
	}
	s := newStore(t)
	ctx := context.Background()
	room, err := s.Create(ctx, "Otter", "", "Build", repo)
	if err != nil {
		t.Fatal(err)
	}
	fs, _ := s.Folders(ctx, room.ID)
	if len(fs.Folders) != 2 || fs.Folders[1].Path != wt || fs.Folders[1].Kind != "worktree" || fs.Folders[1].Branch != "other" {
		t.Fatalf("folders = %+v", fs.Folders)
	}
	if c, err := s.CodeChanges(ctx, room.ID, wt); err != nil || c.Branch != "other" || len(c.Files) != 0 {
		t.Fatalf("worktree changes = %+v, %v", c, err)
	}
}

func TestCodeReviewEdges(t *testing.T) {
	home, repo := codeHome(t)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	s := newStore(t)
	ctx := context.Background()
	room, err := s.Create(ctx, "Otter", "", "Build", repo)
	if err != nil {
		t.Fatal(err)
	}
	// An empty file on main, deleted on the branch, still has a diff.
	git("checkout", "-q", "main")
	write(t, repo, "empty.txt", "")
	git("add", "empty.txt")
	git("commit", "-qm", "empty")
	git("checkout", "-q", "feature")
	git("merge", "-q", "--no-edit", "main")
	if err := os.Remove(filepath.Join(repo, "empty.txt")); err != nil {
		t.Fatal(err)
	}
	if d, err := s.CodeDiff(ctx, room.ID, repo, "empty.txt"); err != nil || d.Before != "" || d.After != "" {
		t.Fatalf("deleted empty file = %+v, %v", d, err)
	}

	// A link git shows that leads to a file git ignores is refused.
	if err := os.Symlink("dist/out.js", filepath.Join(repo, "shown.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CodeFile(ctx, room.ID, repo, "shown.js"); err == nil {
		t.Error("read an ignored file through a link")
	}

	// An added folder later replaced by a link elsewhere is no longer read.
	notes := filepath.Join(home, "notes")
	write(t, notes, "a.md", "a\n")
	if _, err := s.AddFolder(ctx, room.ID, notes, "manager"); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(home, "moved")
	if err := os.Rename(notes, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, notes); err != nil {
		t.Fatal(err)
	}
	fs, _ := s.Folders(ctx, room.ID)
	if f := fs.Folders[len(fs.Folders)-1]; f.Path != notes || !f.Missing {
		t.Fatalf("relinked folder = %+v", f)
	}
	if _, err := s.CodeTree(ctx, room.ID, notes); err == nil {
		t.Error("read a folder that now leads elsewhere")
	}
}

func TestCodeFoldersGoWithTheRoom(t *testing.T) {
	home, repo := codeHome(t)
	s := newStore(t)
	ctx := context.Background()
	room, err := s.Create(ctx, "Otter", "", "Build", repo)
	if err != nil {
		t.Fatal(err)
	}
	write(t, home, "notes/a.md", "a\n")
	if _, err := s.AddFolder(ctx, room.ID, filepath.Join(home, "notes"), "manager"); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM room_folders`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("folders left after delete: %d, %v", n, err)
	}
}
