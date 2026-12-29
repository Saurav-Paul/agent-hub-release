package library

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuiltinsShipTheRoomSkillsAndRoles(t *testing.T) {
	list, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, b := range list {
		names = append(names, string(b.Kind)+"/"+b.Name)
		if b.Fields.Description == "" || strings.TrimSpace(b.Fields.Body) == "" || strings.HasPrefix(b.Fields.Body, "---") {
			t.Fatalf("%s parsed as %+v", b.Name, b.Fields)
		}
	}
	for _, want := range []string{"skill/pair", "skill/room", "agent/planner", "agent/builder", "agent/reviewer", "agent/tester"} {
		if !slices.Contains(names, want) {
			t.Fatalf("%s not built in: %v", want, names)
		}
	}
}

func TestEnsureBuiltins(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()

	// A new user gets every built-in; skills are served over MCP.
	res, err := s.EnsureBuiltins(ctx)
	if err != nil || len(res.Added) != builtinCount(t) {
		t.Fatalf("first %+v %v", res, err)
	}
	room, err := s.Get(ctx, Skill, "room")
	if err != nil || !room.Served || !room.Builtin || room.UpdatedBy != "agent-hub" {
		t.Fatalf("room %+v %v", room, err)
	}
	if role, err := s.Get(ctx, Agent, "reviewer"); err != nil || !role.Builtin || role.Served {
		t.Fatalf("reviewer %+v %v", role, err)
	}
	if res, _ := s.EnsureBuiltins(ctx); len(res.Kept) != builtinCount(t) || len(res.Added)+len(res.Updated) != 0 {
		t.Fatalf("restart %+v", res)
	}

	// A newer build updates a copy nobody changed.
	s.db.Exec(`UPDATE library SET body = 'older text' WHERE name = 'pair'`)
	s.db.Exec(`UPDATE library_builtin SET hash = ? WHERE name = 'pair'`, fieldsHash(mustFields(t, s, Skill, "pair")))
	if res, _ := s.EnsureBuiltins(ctx); !slices.Contains(res.Updated, "skill/pair") {
		t.Fatalf("not updated %+v", res)
	}
	if p, _ := s.Get(ctx, Skill, "pair"); p.Body == "older text" {
		t.Fatal("pair still old")
	}

	// An edited copy is the user's: never overwritten, now or later.
	it, _ := s.Get(ctx, Agent, "tester")
	if _, err := s.Save(ctx, Agent, "tester", Fields{Description: it.Description, Body: it.Body + "\nAlso run the linter.\n"}, it.Version); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if res, _ := s.EnsureBuiltins(ctx); !slices.Contains(res.Edited, "agent/tester") {
			t.Fatalf("edited %+v", res)
		}
	}
	if it, _ := s.Get(ctx, Agent, "tester"); !strings.Contains(it.Body, "linter") {
		t.Fatal("edit overwritten")
	}

	// A deleted one stays deleted.
	if err := s.Delete(ctx, Agent, "planner", true); err != nil {
		t.Fatal(err)
	}
	if res, _ := s.EnsureBuiltins(ctx); !slices.Contains(res.Deleted, "agent/planner") {
		t.Fatalf("deleted %+v", res)
	}
	if _, err := s.Get(ctx, Agent, "planner"); err == nil {
		t.Fatal("planner came back")
	}
}

// A user who already had these items (as written before they shipped)
// keeps them: identical copies are adopted, different ones left alone.
func TestEnsureBuiltinsAdoptsExistingCopies(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	list, _ := Builtins()
	for _, b := range list {
		f := b.Fields
		if b.Name == "room" {
			f.Body = "my own room skill"
		}
		if _, err := s.Save(ctx, b.Kind, b.Name, f, 0); err != nil {
			t.Fatal(err)
		}
	}
	res, err := s.EnsureBuiltins(ctx)
	if err != nil || len(res.Kept) != builtinCount(t)-1 || !slices.Equal(res.Edited, []string{"skill/room"}) || len(res.Added) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if r, _ := s.Get(ctx, Skill, "room"); r.Body != "my own room skill" || r.Served {
		t.Fatalf("room %+v", r)
	}
}

func mustFields(t *testing.T, s *Store, kind Kind, name string) Fields {
	t.Helper()
	it, err := s.Get(context.Background(), kind, name)
	if err != nil {
		t.Fatal(err)
	}
	return Fields{Description: it.Description, Extra: it.Extra, Body: it.Body}
}

// copyBuiltins puts this build's built-in folder in a temporary directory.
func copyBuiltins(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	err := fs.WalkDir(builtinFS, "builtin", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := builtinFS.ReadFile(p)
		if err != nil {
			return err
		}
		out := filepath.Join(dir, strings.TrimPrefix(p, "builtin/"))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSyncBuiltinsCopiesTheLibraryIntoTheRepo(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	dir := copyBuiltins(t)
	if _, err := s.EnsureBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SyncBuiltins(ctx, filepath.Join(dir, "nope"), nil, false); err == nil {
		t.Fatal("synced into a missing folder")
	}
	if res, err := s.SyncBuiltins(ctx, dir, nil, false); err != nil || len(res.Same) != builtinCount(t) || len(res.Changed) != 0 {
		t.Fatalf("fresh %+v %v", res, err)
	}

	// An improvement in the library is reported, then copied.
	it, _ := s.Get(ctx, Agent, "tester")
	if _, err := s.Save(ctx, Agent, "tester", Fields{Description: it.Description, Body: it.Body + "\nAlso run the linter.\n"}, it.Version); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "agents", "tester.md")
	res, _ := s.SyncBuiltins(ctx, dir, nil, false)
	if !slices.Equal(res.Changed, []string{"agent/tester"}) {
		t.Fatalf("check %+v", res)
	}
	if b, _ := os.ReadFile(file); strings.Contains(string(b), "linter") {
		t.Fatal("check wrote the file")
	}
	if _, err := s.SyncBuiltins(ctx, dir, nil, true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	d, _, body, err := parseMarkdown(string(b))
	if err != nil || d != it.Description || !strings.Contains(body, "linter") {
		t.Fatalf("written %q %v", b, err)
	}
	if res, _ := s.SyncBuiltins(ctx, dir, nil, false); len(res.Same) != builtinCount(t) {
		t.Fatalf("after write %+v", res)
	}

	// A new item can start shipping; a deleted one keeps its shipped copy.
	if _, err := s.Save(ctx, Skill, "shipdemo", Fields{Description: "Deploys.", Body: "# Deploy\n"}, 0); err != nil {
		t.Fatal(err)
	}
	s.Delete(ctx, Agent, "planner", true)
	res, err = s.SyncBuiltins(ctx, dir, []string{"skill/shipdemo"}, true)
	if err != nil || !slices.Equal(res.Changed, []string{"skill/shipdemo"}) || !slices.Equal(res.Missing, []string{"agent/planner"}) {
		t.Fatalf("add %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "shipdemo", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "agents", "planner.md")); err != nil {
		t.Fatal("shipped planner removed")
	}
	if _, err := s.SyncBuiltins(ctx, dir, []string{"deploy"}, false); err == nil {
		t.Fatal("accepted an add without a kind")
	}
}

// Review cases: an added item counts before a rebuild, explicit requests
// fail whole, and line endings or YAML style alone are never a change.
func TestSyncBuiltinsEdgeCases(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	dir := copyBuiltins(t)
	if _, err := s.EnsureBuiltins(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(ctx, Skill, "edgedemo", Fields{Description: "Deploys.", Body: "# Deploy\r\nStep one.\r\n",
		Extra: "metadata: {id: 42, tag: [one, two]}\ncategory: local\n"}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SyncBuiltins(ctx, dir, []string{"skill/edgedemo"}, true); err != nil {
		t.Fatal(err)
	}
	// Written once, then the same: CRLF and flow-style YAML are not a diff.
	if res, _ := s.SyncBuiltins(ctx, dir, nil, false); len(res.Changed) != 0 || !slices.Contains(res.Same, "skill/edgedemo") {
		t.Fatalf("after add %+v", res)
	}
	// The same value quoted differently in the file is still the same.
	file := filepath.Join(dir, "skills", "edgedemo", "SKILL.md")
	b, _ := os.ReadFile(file)
	os.WriteFile(file, []byte(strings.Replace(string(b), "category: local", `category: "local"`, 1)), 0o644)
	if res, _ := s.SyncBuiltins(ctx, dir, nil, false); len(res.Changed) != 0 {
		t.Fatalf("quoting counted %+v", res)
	}
	// Edited again in the library: seen without -add, from the folder.
	it, _ := s.Get(ctx, Skill, "edgedemo")
	s.Save(ctx, Skill, "edgedemo", Fields{Description: it.Description, Extra: it.Extra, Body: it.Body + "Step two.\n"}, it.Version)
	if res, _ := s.SyncBuiltins(ctx, dir, nil, false); !slices.Equal(res.Changed, []string{"skill/edgedemo"}) {
		t.Fatalf("edit not seen %+v", res)
	}

	// An explicit request that cannot be met fails, and writes nothing.
	before, _ := os.ReadFile(file)
	if _, err := s.SyncBuiltins(ctx, dir, []string{"skill/nope"}, true); err == nil {
		t.Fatal("shipped a missing item")
	}
	if _, err := s.Save(ctx, Skill, "multi", Fields{Description: "M.", Body: "x"}, 0); err != nil {
		t.Fatal(err)
	}
	m, _ := s.Get(ctx, Skill, "multi")
	if _, err := s.PutFile(ctx, Skill, "multi", "scripts/run.sh", []byte("#!/bin/sh\n"), true, m.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SyncBuiltins(ctx, dir, []string{"skill/multi"}, true); err == nil {
		t.Fatal("shipped a skill with files")
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Fatal("a failed request wrote files")
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "multi")); err == nil {
		t.Fatal("multi written")
	}
}

// builtinCount is how many items this build ships, so the tests keep
// passing when one is added.
func builtinCount(t *testing.T) int {
	t.Helper()
	all, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	return len(all)
}

func TestSyncBuiltinsRefusesAnUnrelatedFolder(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	if _, err := s.SyncBuiltins(ctx, t.TempDir(), nil, false); err == nil || !strings.Contains(err.Error(), "neither") {
		t.Fatalf("empty folder: %v", err)
	}
	dir := copyBuiltins(t)
	os.Chmod(filepath.Join(dir, "agents"), 0)
	defer os.Chmod(filepath.Join(dir, "agents"), 0o755)
	if _, err := s.SyncBuiltins(ctx, dir, nil, false); err == nil {
		t.Fatal("unreadable agents folder passed")
	}
}
