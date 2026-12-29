package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/scope"
	"agent-hub/internal/storage"
)

func setup(t *testing.T) (*Store, string, string) {
	t.Helper()
	home := scope.Real(t.TempDir())
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), Schema, scope.Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	scopes := scope.New(db, nil, home)
	s := New(db, nil, home, scopes)
	scopes.Check = func(ctx context.Context, kind, name string) error { _, err := s.Get(ctx, name); return err }
	// A git repository with a worktree, outside home (home itself cannot be a scope).
	proj := filepath.Join(home, "src", "my_app")
	git := func(dir string, args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	os.MkdirAll(proj, 0o755)
	git(proj, "init", "-q")
	git(proj, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init")
	git(proj, "worktree", "add", "-q", filepath.Join(home, "wt", "feature"))
	return s, home, proj
}

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeSyncAndSessionIndex(t *testing.T) {
	s, home, proj := setup(t)
	ctx := context.Background()
	dir := filepath.Join(home, ".claude", "projects", encodeProject(proj), "memory")
	file := filepath.Join(dir, "never-merge.md")
	write(t, file, "---\nname: never-merge\ndescription: Never merge PRs yourself\nmetadata:\n  type: feedback\n  originSessionId: abc\n---\n\nOpen it and hand over the link.\n")
	write(t, filepath.Join(dir, "MEMORY.md"), "- [Never merge](never-merge.md) — hand over\n- [Other](other.md) — x\n")

	if got := DecodeProject(encodeProject(proj)); got != proj {
		t.Fatalf("decode: %q want %q", got, proj)
	}
	if n, err := s.SyncClaude(ctx); err != nil || n != 1 {
		t.Fatalf("sync: %d %v", n, err)
	}
	m, _ := s.Get(ctx, "never-merge")
	if m.Type != "feedback" || len(m.Folders) != 1 || m.Folders[0] != proj || !strings.Contains(m.Body, "hand over") {
		t.Fatalf("imported: %+v", m)
	}
	if n, _ := s.SyncClaude(ctx); n != 0 {
		t.Fatalf("unchanged file synced again: %d", n)
	}

	// A global one made by another agent.
	none := []string{}
	if _, err := s.Save(ctx, Input{Description: "Prefers short answers", Type: "user", Folders: &none}); err != nil {
		t.Fatal(err)
	}

	names := func(cwd string) string {
		ms, _ := s.For(ctx, cwd)
		var n []string
		for _, m := range ms {
			n = append(n, m.Name)
		}
		return strings.Join(n, ",")
	}
	sub := filepath.Join(proj, "api")
	os.MkdirAll(sub, 0o755)
	wt := filepath.Join(home, "wt", "feature")
	elsewhere := filepath.Join(home, "elsewhere")
	os.MkdirAll(elsewhere, 0o755)
	for cwd, want := range map[string]int{proj: 2, sub: 2, wt: 2, elsewhere: 1, "": 1} {
		if got := names(cwd); len(strings.Split(got, ",")) != want {
			t.Errorf("%s: %q, want %d memories", cwd, got, want)
		}
	}
	if ProjectOf(sub) != proj || ProjectOf(wt) != proj {
		t.Fatalf("project of: %q %q", ProjectOf(sub), ProjectOf(wt))
	}

	// Claude loads its own file, so its index leaves that memory out; Codex gets both.
	ms, _ := s.For(ctx, sub)
	if idx := Index(ms, s.ClaudeDirFor(sub)...); strings.Contains(idx, "never-merge") || !strings.Contains(idx, "prefers-short-answers") {
		t.Fatalf("claude index: %s", idx)
	}
	if idx := Index(ms); !strings.Contains(idx, "never-merge") {
		t.Fatalf("codex index: %s", idx)
	}

	// Editing in agent-hub writes the file back, keeping its other frontmatter.
	if _, err := s.Save(ctx, Input{Name: "never-merge", Description: "Never merge PRs, not even small ones", Type: "feedback", Body: "Hand over the link."}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	if !strings.Contains(string(b), "not even small ones") || !strings.Contains(string(b), "originSessionId: abc") || !strings.Contains(string(b), "Hand over the link.") {
		t.Fatalf("write back: %s", b)
	}
	if n, _ := s.SyncClaude(ctx); n != 0 {
		t.Fatalf("own write-back synced as a change: %d", n)
	}

	// Claude editing its file updates the memory.
	write(t, file, strings.Replace(string(b), "Hand over the link.", "Give the link.", 1))
	if n, _ := s.SyncClaude(ctx); n != 1 {
		t.Fatalf("claude edit not synced: %d", n)
	}
	if m, _ := s.Get(ctx, "never-merge"); !strings.Contains(m.Body, "Give the link") {
		t.Fatalf("after claude edit: %q", m.Body)
	}

	// Forgetting removes the file and its index line.
	if err := s.Delete(ctx, "never-merge"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("file kept")
	}
	if idx, _ := os.ReadFile(filepath.Join(dir, "MEMORY.md")); strings.Contains(string(idx), "never-merge.md") || !strings.Contains(string(idx), "other.md") {
		t.Fatalf("index: %s", idx)
	}
}

func TestClaudeDeletingFileForgets(t *testing.T) {
	s, home, proj := setup(t)
	ctx := context.Background()
	file := filepath.Join(home, ".claude", "projects", encodeProject(proj), "memory", "x.md")
	write(t, file, "---\nname: x\ndescription: X\ntype: user\n---\nbody\n")
	s.SyncClaude(ctx)
	os.Remove(file)
	if n, _ := s.SyncClaude(ctx); n != 1 {
		t.Fatalf("removal not synced: %d", n)
	}
	if _, err := s.Get(ctx, "x"); err != ErrNotFound {
		t.Fatalf("still there: %v", err)
	}
}

func TestClaudeSyncSkipsGoneProjectsAndReadsOldFiles(t *testing.T) {
	s, home, proj := setup(t)
	ctx := context.Background()
	write(t, filepath.Join(home, ".claude", "projects", "-gone-project", "memory", "a.md"), "---\nname: a\ndescription: A\n---\nx\n")
	write(t, filepath.Join(home, ".claude", "projects", encodeProject(proj), "memory", "layout.md"), "# Project Structure\n\nsrc/ holds it.\n")
	if n, _ := s.SyncClaude(ctx); n != 1 {
		t.Fatalf("synced %d, want only the old-format file", n)
	}
	if m, err := s.Get(ctx, "layout"); err != nil || m.Description != "Project Structure" || len(m.Folders) != 1 {
		t.Fatalf("old format: %+v %v", m, err)
	}
}

func TestIndexFitsBudget(t *testing.T) {
	var ms []Memory
	for i := 0; i < 120; i++ {
		typ := "project"
		if i == 119 {
			typ = "feedback" // the last one, so only its rank puts it first
		}
		ms = append(ms, Memory{
			Name:        fmt.Sprintf("memory-%03d", i),
			Type:        typ,
			Description: strings.Repeat("a long description of something worth knowing ", 6),
			Folders:     []string{"/work/repo"},
			UpdatedAt:   fmt.Sprintf("2026-%02d-01T00:00:00Z", 1+i%12),
		})
	}
	idx := Index(ms)
	if len(idx) > IndexBudget {
		t.Fatalf("index is %d bytes, over the %d budget", len(idx), IndexBudget)
	}
	if !strings.Contains(idx, "In /work/repo:\n- memory-119 [feedback") {
		t.Fatalf("feedback should come first under its folder heading:\n%s", idx[:400])
	}
	if !strings.Contains(idx, "by name only") || !strings.Contains(idx, "more") {
		t.Fatalf("the rest should be listed by name:\n%s", idx[len(idx)-300:])
	}
	if strings.Count(idx, "/work/repo") != 1 {
		t.Fatal("the folder should appear once, as a heading")
	}
}

func TestReview(t *testing.T) {
	s, _, proj := setup(t)
	ctx := context.Background()
	save := func(name, desc, body string) {
		if _, err := s.Save(ctx, Input{Name: name, Description: desc, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	save("old-ci", "CI runs on the self-hosted pool", "")
	save("new-ci", "CI runs on GitHub-hosted runners", "")
	save("retired", "OUTDATED: the run-ci label gate", "")
	save("fresh", "Fresh and fine", "")
	save("used", "Old but read last week", "")
	long := time.Now().Add(-120 * 24 * time.Hour).UTC().Format(time.RFC3339)
	s.db.Exec(`UPDATE memories SET updated_at = ? WHERE name IN ('old-ci', 'new-ci', 'used')`, long)

	run := func(_ context.Context, prompt, _ string) (json.RawMessage, error) {
		if !strings.Contains(prompt, "old-ci") {
			t.Fatalf("prompt: %s", prompt)
		}
		return json.RawMessage(`{"pairs":[{"a":"old-ci","b":"new-ci","reason":"They disagree on where CI runs."},{"a":"made-up","b":"fresh","reason":"x"}]}`), nil
	}
	if n, err := s.CheckConflicts(ctx, run); err != nil || n != 1 {
		t.Fatalf("found %d, %v", n, err)
	}
	if n, _ := s.CheckConflicts(ctx, run); n != 0 {
		t.Fatal("the same pair was recorded twice")
	}
	recent := time.Now().Add(-7 * 24 * time.Hour).UTC().Format(time.RFC3339)
	items, err := s.Review(ctx, map[string]string{"used": recent})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.Name+":"+it.Reason)
	}
	if strings.Join(got, " ") != "new-ci:conflict retired:outdated" {
		t.Fatalf("review: %v", got)
	}

	// Confirming the outdated one and resolving the conflict empties the list,
	// except the two old ones, now unflagged by the conflict, which are stale.
	s.Confirm(ctx, "retired")
	s.ResolveConflict(ctx, items[0].ConflictID)
	items, _ = s.Review(ctx, map[string]string{"used": recent})
	got = nil
	for _, it := range items {
		got = append(got, it.Name+":"+it.Reason)
	}
	if strings.Join(got, " ") != "new-ci:stale old-ci:stale" && strings.Join(got, " ") != "old-ci:stale new-ci:stale" {
		t.Fatalf("after review: %v", got)
	}
	s.Confirm(ctx, "old-ci")
	s.Confirm(ctx, "new-ci")
	if items, _ = s.Review(ctx, nil); len(items) != 1 || items[0].Name != "used" {
		t.Fatalf("without its use, the read one is stale: %+v", items)
	}
	_ = proj
}

func TestOutdatedMarkIsASelfLabel(t *testing.T) {
	for text, want := range map[string]bool{
		"OUTDATED: the run-ci label gate":                         true,
		"Gate removed. **No longer true as of 2026-09-01.**":      true,
		"Surcharge rows are cumulative and superseded; never sum": false,
		"The October correction is superseded.":                   false,
		"an outdated dependency broke the build":                  false,
	} {
		if got := outdatedMark.MatchString(text); got != want {
			t.Errorf("%q: got %v", text, got)
		}
	}
}
