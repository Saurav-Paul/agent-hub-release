package library

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportFromProject(t *testing.T) {
	s, home := newStore(t)
	ctx := context.Background()
	proj := t.TempDir()
	write(t, filepath.Join(proj, ".claude/skills/ui/SKILL.md"), "---\nname: ui\ndescription: Claude copy\n---\nClaude body\n")
	write(t, filepath.Join(proj, ".claude/skills/ui/ref/a.md"), "ref")
	write(t, filepath.Join(proj, ".agents/skills/ui/SKILL.md"), "---\nname: ui\ndescription: Codex copy\n---\nold\n")
	write(t, filepath.Join(proj, ".agents/skills/expo/SKILL.md"), "---\nname: expo\ndescription: Only for Codex\n---\nx\n")
	write(t, filepath.Join(proj, ".claude/commands/sync.md"), "# Sync the branch\n\nRun git fetch.\n")
	write(t, filepath.Join(proj, ".claude/commands/review.md"), "---\ndescription: Review the diff\n---\nLook.\n")
	write(t, filepath.Join(proj, ".claude/agents/tester.md"), "---\nname: tester\ndescription: Runs tests\ntools: Bash\n---\nTest it.\n")

	res, err := s.ImportFrom(ctx, proj)
	if err != nil || len(res.Imported) != 5 || len(res.Failed) != 0 {
		t.Fatalf("import: %v %+v", err, res)
	}
	ui, _ := s.Get(ctx, Skill, "ui")
	if ui.Description != "Claude copy" || len(ui.Files) != 1 {
		t.Fatalf("ui should come from .claude with its file: %+v", ui)
	}
	for _, st := range ui.Targets {
		if st.Enabled {
			t.Fatalf("imported from a project but installed: %+v", st)
		}
	}
	if sync, _ := s.Get(ctx, Skill, "sync"); sync.Description != "Sync the branch" || !strings.Contains(sync.Body, "git fetch") {
		t.Fatalf("command as skill: %+v", sync)
	}
	if r, _ := s.Get(ctx, Skill, "review"); r.Description != "Review the diff" {
		t.Fatalf("command description: %q", r.Description)
	}
	if a, _ := s.Get(ctx, Agent, "tester"); a.Description != "Runs tests" || !strings.Contains(a.Extra, "tools") {
		t.Fatalf("agent: %+v", a)
	}
	if again, _ := s.ImportFrom(ctx, proj); len(again.Imported) != 0 || len(again.Skipped) != 5 {
		t.Fatalf("second import should skip: %+v", again)
	}
	if exists(filepath.Join(home, ".claude/skills/ui")) {
		t.Fatal("nothing should be written to home")
	}
}
