package mcpserver

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agent-hub/internal/activity"
	"agent-hub/internal/events"
	"agent-hub/internal/kb"
	"agent-hub/internal/library"
	"agent-hub/internal/memory"
	"agent-hub/internal/scope"
	"agent-hub/internal/sessions"
	"agent-hub/internal/storage"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type suggestFixture struct {
	db    *sql.DB
	sess  *sessions.Service
	lib   *library.Store
	mem   *memory.Store
	notes *kb.Store
}

func newSuggestFixture(t *testing.T) *suggestFixture {
	t.Helper()
	home := scope.Real(t.TempDir())
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), kb.Schema, memory.Schema, scope.Schema, activity.Schema, sessions.Schema, library.Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := errors.Join(kb.Migrate(db), sessions.Migrate(db), library.Migrate(db), memory.Migrate(db)); err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus()
	scopes := scope.New(db, bus, home)
	mem := memory.New(db, bus, home, scopes)
	notes := kb.New(db, bus)
	sess := sessions.New(db, bus, mem, notes, nil, home)
	lib := library.New(db, bus, home)
	return &suggestFixture{db, sess, lib, mem, notes}
}

func addCapture(t *testing.T, db *sql.DB, kind, title, folder, scope, updateOf string) int64 {
	t.Helper()
	r, err := db.Exec(`INSERT INTO captures (kind, agent, session, folder, title, body, scope, update_of, tags, why, created_at)
		VALUES (?, 'claude', 's', ?, ?, 'body', ?, ?, '[]', 'because', '2026-12-17T10:00:00Z')`, kind, folder, title, scope, updateOf)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func TestSuggestionTools(t *testing.T) {
	ctx := t.Context()
	f := newSuggestFixture(t)
	db, sess, lib, mem, notes := f.db, f.sess, f.lib, f.mem, f.notes

	add := func(kind, title, body string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO captures (kind, agent, session, title, body, tags, why, created_at) VALUES (?, 'claude', 's', ?, ?, '["x"]', 'because', '2026-12-17T10:00:00Z')`, kind, title, body); err != nil {
			t.Fatal(err)
		}
	}
	add("note", "Paid tenant still reminded", "draft body") // 1
	add("note", "Not worth keeping", "noise")               // 2
	add("memory", "Never squash commits", "Keep history.")  // 3
	if _, err := db.Exec(`UPDATE captures SET folder = '/work/x', update_of = 'no-squash' WHERE id = 3`); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Save(ctx, library.Skill, "deploy", library.Fields{Description: "Deploy it", Body: "Run make deploy.\n"}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Suggest(ctx, library.Skill, "deploy", "the target is wrong", []library.Edit{{Old: "make deploy", New: "make release"}}, nil, ""); err != nil {
		t.Fatal(err)
	}
	desc := "Deploy to production"
	if _, err := lib.Suggest(ctx, library.Skill, "deploy", "say where", nil, &desc, ""); err != nil {
		t.Fatal(err)
	}

	s := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	addSuggestionTools(s, sess, lib)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(name string, args map[string]any) (*mcp.CallToolResult, string) {
		t.Helper()
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(res.StructuredContent)
		text := string(b)
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text += tc.Text
			}
		}
		return res, text
	}

	_, list := call("list_suggestions", map[string]any{})
	for _, want := range []string{`"ref":"note:1"`, `"ref":"note:2"`, `"ref":"skill:1"`, "make release", "the target is wrong",
		`"description":"Deploy to production"`, `"folder":"/work/x"`, `"update_of":"no-squash"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("list lacks %s: %s", want, list)
		}
	}

	// Edits are kept: the note is saved as the agent corrected it.
	if res, out := call("decide_suggestion", map[string]any{"ref": "note:1", "action": "accept", "title": "Paid tenant still gets reminders", "tags": []string{"case", "billing"}}); res.IsError {
		t.Fatal(out)
	}
	hits, _ := notes.Search(ctx, "tenant reminders", "", 5)
	if len(hits) != 1 || hits[0].Title != "Paid tenant still gets reminders" || !strings.Contains(strings.Join(hits[0].Tags, ","), "case") {
		t.Fatalf("saved note %+v", hits)
	}
	if res, out := call("decide_suggestion", map[string]any{"ref": "note:2", "action": "dismiss"}); res.IsError {
		t.Fatal(out)
	}
	if res, out := call("decide_suggestion", map[string]any{"ref": "skill:1", "action": "accept"}); res.IsError || !strings.Contains(out, "v2") {
		t.Fatalf("skill accept: %s", out)
	}
	if it, _ := lib.Get(ctx, library.Skill, "deploy"); !strings.Contains(it.Body, "make release") {
		t.Fatalf("skill body %q", it.Body)
	}

	// A scope on an update would do nothing: refused before anything is written.
	if res, out := call("decide_suggestion", map[string]any{"ref": "memory:3", "action": "accept", "scope": "everywhere"}); !res.IsError || !strings.Contains(out, "keeps its own scope") {
		t.Fatalf("bad scope: %s", out)
	}
	if n, _ := mem.List(ctx); len(n) != 0 {
		t.Fatalf("memory written despite the bad scope: %+v", n)
	}
	if res, out := call("decide_suggestion", map[string]any{"ref": "memory:3", "action": "dismiss"}); res.IsError {
		t.Fatal(out)
	}
	if res, out := call("decide_suggestion", map[string]any{"ref": "skill:2", "action": "dismiss"}); res.IsError {
		t.Fatal(out)
	}

	// Refusals.
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"ref": "note:1", "action": "accept"}, "no open note"},
		{map[string]any{"ref": "memory:2", "action": "accept"}, "no open memory"},
		{map[string]any{"ref": "skill:1", "action": "dismiss"}, "already"},
		{map[string]any{"ref": "bogus", "action": "accept"}, "ref must"},
		{map[string]any{"ref": "note:1", "action": "approve"}, "accept or dismiss"},
		{map[string]any{"ref": "skill:9", "action": "accept", "body": "x"}, "edits apply"},
		{map[string]any{"ref": "note:1", "action": "accept", "type": "user"}, "for memories"},
		{map[string]any{"ref": "memory:3", "action": "accept", "tags": []string{"x"}}, "for notes"},
	} {
		res, out := call("decide_suggestion", c.args)
		if !res.IsError || !strings.Contains(out, c.want) {
			t.Errorf("%v: %s", c.args, out)
		}
	}
	if _, list := call("list_suggestions", map[string]any{}); strings.Contains(list, `"ref"`) {
		t.Errorf("queue not empty: %s", list)
	}
}

// Two decisions on one suggestion at once: exactly one goes through.
func TestDecidingIsOneStep(t *testing.T) {
	ctx := t.Context()
	f := newSuggestFixture(t)
	if _, err := f.lib.Save(ctx, library.Skill, "deploy", library.Fields{Description: "d", Body: "Run make deploy.\n"}, 0); err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 10; round++ {
		id := addCapture(t, f.db, "note", fmt.Sprintf("Race note %d", round), "", "", "")
		p, err := f.lib.Suggest(ctx, library.Skill, "deploy", "r", nil, ptr(fmt.Sprintf("d%d", round)), "")
		if err != nil {
			t.Fatal(err)
		}
		var ok atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				var err error
				if i%2 == 0 {
					_, err = f.sess.Accept(ctx, id, sessions.Edit{})
				} else {
					err = f.sess.Dismiss(ctx, id)
				}
				if err == nil {
					ok.Add(1)
				}
			}()
			go func() {
				defer wg.Done()
				var err error
				if i%2 == 0 {
					_, err = f.lib.Accept(ctx, p.ID, nil)
				} else {
					err = f.lib.Dismiss(ctx, p.ID)
				}
				if err == nil {
					ok.Add(1)
				}
			}()
		}
		wg.Wait()
		if ok.Load() != 2 {
			t.Fatalf("round %d: %d decisions went through, want one per suggestion", round, ok.Load())
		}
	}
	var n int
	f.db.QueryRow(`SELECT count(*) FROM notes WHERE title LIKE 'Race note %'`).Scan(&n)
	if n > 10 {
		t.Fatalf("%d notes saved from 10 suggestions", n)
	}
}

func TestMemoryScopeIsChecked(t *testing.T) {
	ctx := t.Context()
	f := newSuggestFixture(t)
	project := t.TempDir()
	if err := os.Mkdir(filepath.Join(project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mem.Save(ctx, memory.Input{Name: "old", Description: "Old", Body: "x"}); err != nil {
		t.Fatal(err)
	}
	s := func(v string) *string { return &v }
	cases := []struct {
		name               string
		folder, scope, upd string
		edit               *string
		want               string // "" accepts
	}{
		{"typo", project, "", "", s("projet"), "scope must be"},
		{"explicit empty", project, "project", "", s(""), "scope must be"},
		{"project without a folder", "", "project", "", nil, "needs the session's project"},
		{"stored typo", project, "projet", "", nil, "scope must be"},
		{"project", project, "", "", s("project"), ""},
		{"everywhere without a folder", "", "", "", s("everywhere"), ""},
		{"update keeps its scope", "", "project", "old", s("project"), ""}, // the web sends its draft
	}
	for i, c := range cases {
		id := addCapture(t, f.db, "memory", fmt.Sprintf("Scope case %d", i), c.folder, c.scope, c.upd)
		_, err := f.sess.Accept(ctx, id, sessions.Edit{Scope: c.edit})
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}

func ptr[T any](v T) *T { return &v }

// A capture that can no longer be kept as asked is refused, and stays open
// with nothing written.
func TestAcceptRefusesWhatItCannotKeep(t *testing.T) {
	ctx := t.Context()
	f := newSuggestFixture(t)
	gone := filepath.Join(t.TempDir(), "worktree")
	if err := os.MkdirAll(filepath.Join(gone, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	folder := addCapture(t, f.db, "memory", "Worktree rule", gone, "project", "")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	update := addCapture(t, f.db, "memory", "Fix a deleted one", "", "", "deleted-memory")
	for _, id := range []int64{folder, update} {
		if _, err := f.sess.Accept(ctx, id, sessions.Edit{}); err == nil {
			t.Errorf("capture %d accepted", id)
		}
	}
	if ms, _ := f.mem.List(ctx); len(ms) != 0 {
		t.Fatalf("memories written: %+v", ms)
	}
	open, _ := f.sess.Captures(ctx, "open")
	if len(open) != 2 {
		t.Fatalf("%d captures still open, want 2", len(open))
	}

	// A failed lookup ends the decision instead of retrying forever under the
	// lock. Only the note lookup fails here: the capture itself still reads.
	note := addCapture(t, f.db, "note", "Lookup fails", "", "", "")
	if _, err := f.db.Exec(`ALTER TABLE notes RENAME TO notes_away`); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { _, err := f.sess.Accept(ctx, note, sessions.Edit{}); finished <- err }()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("accepted with the notes table gone")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Accept kept looping on a failed lookup")
	}
}
