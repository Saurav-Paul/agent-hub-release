package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/events"
)

func TestSuggestAcceptAndRestore(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	it, err := s.Save(ctx, Skill, "deploy", Fields{Description: "Deploys.", Body: "\n1. Run make deploy\n2. Check the logs\n"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if it, err = s.SetTarget(ctx, Skill, "deploy", "claude", true, false); err != nil {
		t.Fatal(err)
	}

	agent := events.WithSource(ctx, "claude-code")
	if _, err := s.Suggest(agent, Skill, "deploy", "x", []Edit{{Old: "nope", New: "y"}}, nil, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad old_text accepted: %v", err)
	}
	if _, err := s.Suggest(agent, Skill, "deploy", "", []Edit{{Old: "make deploy", New: "make ship"}}, nil, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing reason accepted: %v", err)
	}
	p, err := s.Suggest(agent, Skill, "deploy", "the target was renamed",
		[]Edit{{Old: "make deploy", New: "make ship"}, {File: "scripts/check.sh", New: "#!/bin/sh\n"}}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Error != "" || !strings.Contains(p.After.Body, "make ship") || p.After.Files["scripts/check.sh"] != "#!/bin/sh\n" {
		t.Fatalf("preview %+v", p)
	}
	if n := s.OpenCounts(ctx)["skill/deploy"]; n != 1 {
		t.Fatalf("open count %d", n)
	}
	// Nothing is installed before it is accepted.
	installed := filepath.Join(home, ".claude", "skills", "deploy", "SKILL.md")
	if strings.Contains(read(t, installed), "make ship") {
		t.Fatal("suggestion installed before acceptance")
	}

	// An unrelated edit in between does not stop it applying.
	it, _ = s.Get(ctx, Skill, "deploy")
	if _, err := s.Save(ctx, Skill, "deploy", Fields{Description: "Deploys the app.", Body: it.Body}, it.Version); err != nil {
		t.Fatal(err)
	}
	it, err = s.Accept(ctx, p.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if it.UpdatedBy != "claude-code" || it.Description != "Deploys the app." || !strings.Contains(read(t, installed), "make ship") {
		t.Fatalf("accepted: by %q desc %q", it.UpdatedBy, it.Description)
	}
	if info, err := os.Stat(filepath.Join(home, ".claude", "skills", "deploy", "scripts", "check.sh")); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("new script: %v", err)
	}
	if _, err := s.Accept(ctx, p.ID, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepted twice: %v", err)
	}

	hist, _ := s.History(ctx, Skill, "deploy")
	if len(hist) < 3 || hist[0].Note != "the target was renamed" || hist[0].Source != "claude-code" {
		t.Fatalf("history %+v", hist)
	}
	// Undo: restore the version before the suggestion.
	it, err = s.Restore(ctx, Skill, "deploy", hist[1].Version, it.Version)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(it.Body, "make ship") || len(it.Files) != 0 || strings.Contains(read(t, installed), "make ship") {
		t.Fatalf("restore: %q files %v", it.Body, it.Files)
	}

	// A stale suggestion reports why instead of applying.
	p2, _ := s.Suggest(agent, Skill, "deploy", "typo", []Edit{{Old: "Check the logs", New: "Check the log"}}, nil, "")
	it, _ = s.Get(ctx, Skill, "deploy")
	s.Save(ctx, Skill, "deploy", Fields{Description: it.Description, Body: "\nRewritten.\n"}, it.Version)
	if p2, _ = s.Proposal(ctx, p2.ID); p2.Error == "" {
		t.Fatal("stale suggestion looks applicable")
	}
	if _, err := s.Accept(ctx, p2.ID, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale accept: %v", err)
	}
	if err := s.Dismiss(ctx, p2.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSuggestNewSkill(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	d := "Formats SQL."
	p, err := s.Suggest(ctx, Skill, "sql-format", "kept doing this by hand", nil, &d, "\nUse pg_format.\n")
	if err != nil || !p.New {
		t.Fatalf("%v %+v", err, p)
	}
	it, err := s.Accept(ctx, p.ID, []string{"claude", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if it.Body != "\nUse pg_format.\n" || !strings.Contains(read(t, filepath.Join(home, ".agents", "skills", "sql-format", "SKILL.md")), "pg_format") {
		t.Fatalf("new skill %+v", it)
	}
}

func TestSearchFindsInstructions(t *testing.T) {
	ctx := context.Background()
	s, _ := newStore(t)
	s.Save(ctx, Skill, "editor", Fields{Description: "Opens files.", Body: "Launch nvim in a herdr tab."}, 0)
	s.Save(ctx, Agent, "dba", Fields{Description: "Runs SQL.", Body: "Use dbq.sh."}, 0)
	hits, err := s.Search(ctx, "herdr", "", 10)
	if err != nil || len(hits) != 1 || hits[0].Name != "editor" || !strings.Contains(hits[0].Snippet, "\x02herdr\x03") {
		t.Fatalf("%v %+v", err, hits)
	}
	if hits, _ = s.Search(ctx, "dbq", Agent, 10); len(hits) != 1 {
		t.Fatalf("prefix search: %+v", hits)
	}
}

func TestCodexTranslationAndManualSkills(t *testing.T) {
	b, err := renderCodexAgent("r", "Reviews.", "model: opus\ntools: Read, Grep, Glob\ncolor: red\n", "Review.")
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, `model_reasoning_effort = "high"`) || !strings.Contains(got, `sandbox_mode = "read-only"`) || strings.Contains(got, "red") {
		t.Fatalf("translated:\n%s", got)
	}
	b, _ = renderCodexAgent("r", "Reviews.", "model: haiku\ntools: Read, Bash\ncodex:\n  model: gpt-5.5\n  model_reasoning_effort: xhigh\n", "Review.")
	got = string(b)
	if !strings.Contains(got, `model = "gpt-5.5"`) || !strings.Contains(got, `model_reasoning_effort = "xhigh"`) || strings.Contains(got, `"low"`) || strings.Contains(got, "sandbox_mode") {
		t.Fatalf("explicit:\n%s", got)
	}
	// Claude never sees the codex: block.
	it := &Item{Kind: Agent, Name: "r", Description: "d", Extra: "model: haiku\ncodex:\n  model: gpt-5.5\n", Body: "x"}
	out, _ := render(it, nil, "claude")
	if strings.Contains(string(out[""]), "gpt-5.5") || !strings.Contains(string(out[""]), "model: haiku") {
		t.Fatalf("claude agent:\n%s", out[""])
	}

	sk := &Item{Kind: Skill, Name: "ship", Description: "d", Extra: "disable-model-invocation: true\n", Body: "x"}
	cx, _ := render(sk, nil, "codex")
	cl, _ := render(sk, nil, "claude")
	if string(cx[codexPolicyFile]) == "" || cl[codexPolicyFile] != nil {
		t.Fatalf("manual-only: codex %q claude %q", cx[codexPolicyFile], cl[codexPolicyFile])
	}
	// Reading it back drops what agent-hub added.
	f, files, err := parseDisk(Skill, cx, nil)
	if err != nil || f.Body != "x\n" || len(files) != 0 {
		t.Fatalf("read back %q %v %v", f.Body, files, err)
	}
}

func TestRefreshRewritesOnlyUntouchedCopies(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	for _, n := range []string{"a", "b"} {
		write(t, filepath.Join(home, ".agents", "skills", n, "SKILL.md"), "---\nname: "+n+"\ndescription: d\n---\nbody\n")
	}
	if _, err := s.Import(ctx); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, ".agents", "skills", "b", "SKILL.md"), "hand edit\n")
	s.Refresh(ctx)
	if a := read(t, filepath.Join(home, ".agents", "skills", "a", "SKILL.md")); !strings.Contains(a, "suggest_improvement") {
		t.Fatalf("a not refreshed:\n%s", a)
	}
	if b := read(t, filepath.Join(home, ".agents", "skills", "b", "SKILL.md")); b != "hand edit\n" {
		t.Fatalf("b overwritten:\n%s", b)
	}
}

func TestServedSkillsAndScriptCache(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	if _, err := s.Save(ctx, Skill, "sum", Fields{Description: "Adds numbers.", Body: "Run scripts/sum.sh 2 3."}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutFile(ctx, Skill, "sum", "scripts/sum.sh", []byte("echo $(($1+$2))\n"), true, 0); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ServedSkills(ctx); len(list) != 0 {
		t.Fatal("served before switching on")
	}
	it, err := s.SetServed(ctx, Skill, "sum", true)
	if err != nil || !it.Served {
		t.Fatalf("serve: %v %+v", err, it)
	}
	if list, _ := s.ServedSkills(ctx); len(list) != 1 || list[0].Name != "sum" {
		t.Fatalf("served list %+v", list)
	}
	dir, err := s.SkillDir(ctx, "sum")
	if err != nil || !strings.HasPrefix(dir, home) {
		t.Fatalf("dir %q %v", dir, err)
	}
	info, err := os.Stat(filepath.Join(dir, "scripts", "sum.sh"))
	if err != nil || info.Mode()&0o100 == 0 {
		t.Fatalf("script not written executable: %v", err)
	}
	// A new version replaces the cached copy.
	cur, _ := s.Get(ctx, Skill, "sum")
	if _, err := s.PutFile(ctx, Skill, "sum", "scripts/sum.sh", []byte("echo changed\n"), true, cur.Version); err != nil {
		t.Fatal(err)
	}
	s.SkillDir(ctx, "sum")
	if b, _ := os.ReadFile(filepath.Join(dir, "scripts", "sum.sh")); string(b) != "echo changed\n" {
		t.Fatalf("stale cache: %q", b)
	}
	if _, err := s.SetServed(ctx, Agent, "sum", true); !errors.Is(err, ErrInvalid) {
		t.Fatal("agents can't be served")
	}
	s.SetServed(ctx, Skill, "sum", false)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("cache left after unserving")
	}
}
