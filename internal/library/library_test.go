package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/storage"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	home := t.TempDir()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db, nil, home), home
}

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func state(it *Item, target string) string {
	for _, s := range it.Targets {
		if s.Target == target {
			return s.State
		}
	}
	return ""
}

const herdrSkill = `---
name: herdr
description: "Control Herdr: panes and agents."
allowed-tools: Bash
---

# Herdr

Use the CLI.
`

func TestImportThenEditInstallsEverywhere(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	// npx skills layout: the Codex folder, and a Claude symlink to it.
	codexDir := filepath.Join(home, ".agents", "skills", "herdr")
	write(t, filepath.Join(codexDir, "SKILL.md"), herdrSkill)
	write(t, filepath.Join(codexDir, "scripts", "run.sh"), "#!/bin/sh\necho hi\n")
	os.Chmod(filepath.Join(codexDir, "scripts", "run.sh"), 0o755)
	os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0o755)
	os.Symlink("../../.agents/skills/herdr", filepath.Join(home, ".claude", "skills", "herdr"))
	write(t, filepath.Join(home, ".claude", "agents", "db-query.md"), "---\nname: db-query\ndescription: Runs SQL.\nmodel: sonnet\n---\n\nYou run SQL.\n")

	res, err := s.Import(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Imported, ",") != "skill/herdr,agent/db-query" {
		t.Fatalf("imported %v, failed %v", res.Imported, res.Failed)
	}
	it, err := s.Get(ctx, Skill, "herdr")
	if err != nil {
		t.Fatal(err)
	}
	if it.Description != "Control Herdr: panes and agents." || it.Extra != "allowed-tools: Bash\n" || !strings.HasPrefix(it.Body, "\n# Herdr") {
		t.Fatalf("parsed %+v", it)
	}
	if len(it.Files) != 1 || !it.Files[0].Exec {
		t.Fatalf("files %+v", it.Files)
	}
	if state(it, "claude") != "synced" || state(it, "codex") != "synced" {
		t.Fatalf("after import: %+v", it.Targets)
	}
	if res, _ := s.Import(ctx); len(res.Skipped) != 2 || len(res.Imported) != 0 {
		t.Fatalf("second import: %+v", res)
	}

	// Editing writes both agents; the Claude symlink becomes a real folder.
	it, err = s.Save(ctx, Skill, "herdr", Fields{Description: it.Description, Extra: it.Extra, Body: "\n# Herdr\n\nNew text.\n"}, it.Version)
	if err != nil {
		t.Fatal(err)
	}
	if state(it, "claude") != "synced" || state(it, "codex") != "synced" {
		t.Fatalf("after save: %+v", it.Targets)
	}
	claudeMD := read(t, filepath.Join(home, ".claude", "skills", "herdr", "SKILL.md"))
	if !strings.Contains(claudeMD, "name: herdr\n") || !strings.Contains(claudeMD, "allowed-tools: Bash") || !strings.Contains(claudeMD, "New text.\n"+footerMark) || !strings.Contains(claudeMD, "suggest_improvement") {
		t.Fatalf("claude SKILL.md:\n%s", claudeMD)
	}
	if info, _ := os.Lstat(filepath.Join(home, ".claude", "skills", "herdr")); info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("claude skill is still a symlink")
	}
	if info, err := os.Stat(filepath.Join(codexDir, "scripts", "run.sh")); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("script lost its exec bit: %v", err)
	}

	// The agent goes to Codex as a role file once switched on.
	ag, err := s.SetTarget(ctx, Agent, "db-query", "codex", true, false)
	if err != nil {
		t.Fatal(err)
	}
	toml := read(t, filepath.Join(home, ".codex", "agents", "db-query.toml"))
	if !strings.Contains(toml, `name = "db-query"`) || !strings.Contains(toml, "developer_instructions = \"\"\"\nYou run SQL.\n\"\"\"") || strings.Contains(toml, "sonnet") {
		t.Fatalf("codex agent:\n%s", toml)
	}
	if state(ag, "codex") != "synced" {
		t.Fatalf("codex agent state %+v", ag.Targets)
	}
}

func TestDiskEditsAreNeverOverwrittenUnasked(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	it, err := s.Save(ctx, Agent, "reviewer", Fields{Description: "Reviews diffs.", Body: "Review it.\n"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if state(it, "claude") != "off" {
		t.Fatalf("new item should not be installed: %+v", it.Targets)
	}
	// Someone else's file with the same name is there already.
	p := filepath.Join(home, ".claude", "agents", "reviewer.md")
	write(t, p, "mine\n")
	if _, err := s.SetTarget(ctx, Agent, "reviewer", "claude", true, false); !errors.Is(err, ErrDiskChanged) {
		t.Fatalf("enable over a foreign file: %v", err)
	}
	if it, err = s.SetTarget(ctx, Agent, "reviewer", "claude", true, true); err != nil {
		t.Fatal(err)
	}

	// Edited on disk: the next save leaves it alone and reports it.
	write(t, p, "---\nname: reviewer\ndescription: Reviews diffs.\n---\nEdited by hand.\n")
	it, err = s.Save(ctx, Agent, "reviewer", Fields{Description: "Reviews diffs.", Body: "Hub text.\n"}, it.Version)
	if err != nil {
		t.Fatal(err)
	}
	if state(it, "claude") != "modified" || !strings.Contains(read(t, p), "Edited by hand.") {
		t.Fatalf("disk edit overwritten: %+v", it.Targets)
	}
	if _, err := s.SetTarget(ctx, Agent, "reviewer", "claude", false, false); !errors.Is(err, ErrDiskChanged) {
		t.Fatalf("disable deleted an edited file: %v", err)
	}

	// Adopting the disk version makes it the master copy.
	it, err = s.Adopt(ctx, Agent, "reviewer", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if it.Body != "Edited by hand.\n" || state(it, "claude") != "synced" {
		t.Fatalf("adopt: body %q, %+v", it.Body, it.Targets)
	}
	if err := s.Delete(ctx, Agent, "reviewer", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("delete left the installed file")
	}
}

func TestStaleVersionAndBadInput(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	it, err := s.Save(ctx, Skill, "notes", Fields{Description: "d", Body: "b"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(ctx, Skill, "notes", Fields{Body: "x"}, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate create: %v", err)
	}
	if _, err := s.Save(ctx, Skill, "notes", Fields{Body: "x"}, it.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(ctx, Skill, "notes", Fields{Body: "y"}, it.Version); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save: %v", err)
	}
	for _, p := range []string{"../x", "SKILL.md", ""} {
		if _, err := s.PutFile(ctx, Skill, "notes", p, []byte("x"), false, 2); !errors.Is(err, ErrInvalid) {
			t.Fatalf("path %q: %v", p, err)
		}
	}
	if _, err := s.Save(ctx, Skill, "Bad Name", Fields{}, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad name: %v", err)
	}
	if _, err := s.Save(ctx, Skill, "x", Fields{Extra: "name: y\n"}, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("name in extra: %v", err)
	}
}

func TestCodexMultilineEscaping(t *testing.T) {
	b, err := renderCodexAgent("a", "say \"hi\"", "", "path C:\\x and \"\"\"quoted\"\"\" end\"")
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, `description = "say \"hi\""`) || !strings.Contains(got, `C:\\x and ""\"quoted""\" end"`+"\n\"\"\"") {
		t.Fatalf("toml:\n%s", got)
	}
}
