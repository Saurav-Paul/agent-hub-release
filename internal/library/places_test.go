package library

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type fixedFolders map[string][]string

func (f fixedFolders) Folders(_ context.Context, kind, name string) []string { return f[kind+"/"+name] }

func gitInit(t *testing.T, dir string) {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestScopeMovesInstalledCopies(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	scopes := fixedFolders{}
	s.Scopes = scopes
	if _, err := s.Save(ctx, Skill, "deploy", Fields{Description: "d", Body: "steps"}, 0); err != nil {
		t.Fatal(err)
	}
	for _, target := range Targets {
		if _, err := s.SetTarget(ctx, Skill, "deploy", target, true, false); err != nil {
			t.Fatal(err)
		}
	}
	homeCopy := filepath.Join(home, ".claude", "skills", "deploy", "SKILL.md")
	if !exists(homeCopy) {
		t.Fatal("not installed at home")
	}

	// Into one repository, in a subfolder of it.
	repo := filepath.Join(t.TempDir(), "app")
	gitInit(t, repo)
	api := filepath.Join(repo, "api")
	os.MkdirAll(api, 0o755)
	scopes["skill/deploy"] = []string{api}
	if err := s.ApplyScope(ctx, Skill, "deploy"); err != nil {
		t.Fatal(err)
	}
	if exists(homeCopy) {
		t.Fatal("home copy left behind")
	}
	for _, p := range []string{".claude/skills/deploy/SKILL.md", ".agents/skills/deploy/SKILL.md"} {
		if !exists(filepath.Join(api, p)) {
			t.Fatalf("missing %s", p)
		}
	}
	exclude, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if !strings.Contains(string(exclude), "/api/.claude/skills/deploy") {
		t.Fatalf("not excluded from git:\n%s", exclude)
	}
	if out, _ := exec.Command("git", "-C", repo, "status", "--porcelain").Output(); len(out) != 0 {
		t.Fatalf("git sees the copies: %s", out)
	}
	it, _ := s.Get(ctx, Skill, "deploy")
	if it.Targets[0].State != "synced" || len(it.Targets[0].Places) != 1 || it.Targets[0].Places[0].Folder != api {
		t.Fatalf("status %+v", it.Targets[0])
	}

	// Into a folder above two repositories: each gets a copy.
	work := t.TempDir()
	gitInit(t, filepath.Join(work, "one"))
	gitInit(t, filepath.Join(work, "group", "two"))
	scopes["skill/deploy"] = []string{work}
	if err := s.ApplyScope(ctx, Skill, "deploy"); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(api, ".claude")) {
		t.Fatal("old project copy and its folders left behind")
	}
	for _, d := range []string{work, filepath.Join(work, "one"), filepath.Join(work, "group", "two")} {
		if !exists(filepath.Join(d, ".claude", "skills", "deploy", "SKILL.md")) {
			t.Fatalf("no copy in %s", d)
		}
	}
	exclude, _ = os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if strings.Contains(string(exclude), "deploy") {
		t.Fatalf("exclude line left behind:\n%s", exclude)
	}

	// An edit carries to every copy.
	it, _ = s.Get(ctx, Skill, "deploy")
	if _, err := s.Save(ctx, Skill, "deploy", Fields{Description: "d", Body: "new steps"}, it.Version); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(work, "one", ".agents", "skills", "deploy", "SKILL.md"))
	if !strings.Contains(string(b), "new steps") {
		t.Fatal("edit not written to a project copy")
	}

	// A copy edited by hand stops a move, and nothing is lost.
	edited := filepath.Join(work, "one", ".claude", "skills", "deploy", "SKILL.md")
	os.WriteFile(edited, []byte("hand edit"), 0o644)
	delete(scopes, "skill/deploy")
	if err := s.ApplyScope(ctx, Skill, "deploy"); err == nil {
		t.Fatal("moved over a hand edit")
	}
	if b, _ := os.ReadFile(edited); string(b) != "hand edit" {
		t.Fatal("hand edit lost")
	}
	os.WriteFile(edited, b, 0o644)
	s.Overwrite(ctx, Skill, "deploy", "claude") // the user chooses agent-hub's copy
	if err := s.ApplyScope(ctx, Skill, "deploy"); err != nil {
		t.Fatal(err)
	}
	if !exists(homeCopy) || exists(filepath.Join(work, ".claude")) {
		t.Fatal("not back home")
	}
	it, _ = s.Get(ctx, Skill, "deploy")
	if it.Targets[0].Places != nil || it.Targets[0].State != "synced" {
		t.Fatalf("status %+v", it.Targets[0])
	}
}
