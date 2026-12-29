package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/activity"
	"agent-hub/internal/events"
	"agent-hub/internal/kb"
	"agent-hub/internal/memory"
	"agent-hub/internal/projects"
	"agent-hub/internal/scope"
	"agent-hub/internal/storage"
)

type fixture struct {
	s      *Service
	mem    *memory.Store
	notes  *kb.Store
	home   string
	prompt string // what the model was last asked
	schema string
	reply  string // replaces the answer given to setup, once set
	db     *sql.DB
}

func (f *fixture) answer(reply string) { f.reply = reply }

func setup(t *testing.T, answer string) *fixture {
	t.Helper()
	home := scope.Real(t.TempDir())
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), kb.Schema, memory.Schema, scope.Schema, activity.Schema, Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := errors.Join(kb.Migrate(db), Migrate(db)); err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus()
	scopes := scope.New(db, bus, home)
	f := &fixture{home: home, mem: memory.New(db, bus, home, scopes), notes: kb.New(db, bus), db: db}
	scopes.Check = func(ctx context.Context, kind, name string) error { _, err := f.mem.Get(ctx, name); return err }
	run := func(_ context.Context, prompt, schema string) (json.RawMessage, error) {
		f.prompt, f.schema = prompt, schema
		if f.reply != "" {
			return json.RawMessage(f.reply), nil
		}
		return json.RawMessage(answer), nil
	}
	f.s = New(db, bus, f.mem, f.notes, run, home)
	return f
}

func line(t *testing.T, v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// claudeSession writes a Claude Code transcript with n user messages.
func claudeSession(t *testing.T, dir string, n int) string {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var b strings.Builder
	b.WriteString(line(t, map[string]any{"type": "user", "isMeta": true, "cwd": dir, "message": map[string]any{"role": "user", "content": "<local-command-caveat>x</local-command-caveat>"}}))
	for i := 0; i < n; i++ {
		b.WriteString(line(t, map[string]any{"type": "user", "cwd": dir, "timestamp": now, "message": map[string]any{"role": "user", "content": "please never squash commits"}}))
		b.WriteString(line(t, map[string]any{"type": "assistant", "cwd": dir, "timestamp": now, "message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "text", "text": "Understood."},
			map[string]any{"type": "tool_use", "name": "Skill", "input": map[string]any{"skill": "team-message"}},
			map[string]any{"type": "tool_use", "name": "Agent", "input": map[string]any{"subagent_type": "Explore", "prompt": "look"}},
			map[string]any{"type": "tool_use", "name": "mcp__db__query", "input": map[string]any{"sql": "select 1"}},
			map[string]any{"type": "tool_use", "name": "mcp__agent-hub__get_note", "input": map[string]any{"slug": "x"}},
		}}}))
		// The skill's text, as Claude Code loads it: a use, not a message.
		b.WriteString(line(t, map[string]any{"type": "user", "isMeta": true, "cwd": dir, "timestamp": now, "message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": "Base directory for this skill: /home/x/.claude/skills/team-message\n\n# team-message"}}}}))
		// A subagent's own lines do not count as the person's.
		b.WriteString(line(t, map[string]any{"type": "user", "isSidechain": true, "message": map[string]any{"role": "user", "content": "subagent prompt"}}))
	}
	p := filepath.Join(t.TempDir(), "sess-1.jsonl")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadClaude(t *testing.T) {
	p := claudeSession(t, "/work/app", 2)
	tr, err := ReadClaude(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if tr.UserMessages != 2 || tr.Cwd != "/work/app" {
		t.Fatalf("user messages %d, cwd %q", tr.UserMessages, tr.Cwd)
	}
	got := map[string]int{}
	for _, u := range tr.Uses {
		got[u.Kind+"/"+u.Name]++
	}
	want := map[string]int{"skill/team-message": 2, "agent/Explore": 2, "server/db": 2}
	for k, n := range want {
		if got[k] != n {
			t.Fatalf("uses %v, want %v", got, want)
		}
	}
	if got["server/agent-hub"] != 0 {
		t.Fatal("agent-hub's own tools are logged elsewhere and must not count twice")
	}
	// Reading on from where it stopped finds nothing new.
	if again, _ := ReadClaude(p, tr.Lines); again.UserMessages != 0 || len(again.Uses) != 0 {
		t.Fatalf("re-read found %+v", again)
	}
}

func TestReadCodex(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	item := func(it map[string]any) string {
		return line(t, map[string]any{"timestamp": now, "type": "event_msg", "payload": map[string]any{"type": "item_completed", "item": it}})
	}
	var b strings.Builder
	b.WriteString(line(t, map[string]any{"type": "turn_context", "payload": map[string]any{"cwd": "/work/app"}}))
	b.WriteString(item(map[string]any{"type": "UserMessage", "content": []any{map[string]any{"type": "text", "text": "fix the build"}}}))
	b.WriteString(item(map[string]any{"type": "AgentMessage", "content": []any{map[string]any{"type": "Text", "text": "Done."}}}))
	b.WriteString(item(map[string]any{"type": "McpToolCall", "server": "oy-prod", "tool": "query", "arguments": map[string]any{"sql": "select 1"}}))
	b.WriteString(item(map[string]any{"type": "CommandExecution", "command": []any{"/bin/zsh", "-lc", "cat /home/x/.agents/skills/devctl/SKILL.md"}}))
	p := filepath.Join(t.TempDir(), "rollout.jsonl")
	os.WriteFile(p, []byte(b.String()), 0o600)
	tr, err := ReadCodex(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if tr.UserMessages != 1 || tr.Cwd != "/work/app" || len(tr.Uses) != 2 || tr.Uses[0].Name != "oy-prod" || tr.Uses[1].Name != "devctl" {
		t.Fatalf("%+v", tr)
	}
	if !strings.Contains(tr.Text(10_000), "USER: fix the build") {
		t.Fatal(tr.Text(10_000))
	}
}

func TestSessionProposesAndAccepts(t *testing.T) {
	f := setup(t, `{"items":[
		{"kind":"memory","type":"feedback","title":"Never squash commits","body":"Keep each commit.","scope":"everywhere","why":"the user said so"},
		{"kind":"note","title":"Build fix","body":"Run make clean.","area":"Terminal","tags":["build"],"why":"it fixed the build"},
		{"kind":"memory","title":"","body":"no title","why":"x"}
	]}`)
	ctx := context.Background()
	dir := filepath.Join(f.home, "app")
	os.MkdirAll(dir, 0o755)
	p := claudeSession(t, dir, MinMessages)
	if err := f.s.process(ctx, job{agent: "claude", session: "s1", path: p}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.prompt, "please never squash commits") || !strings.Contains(f.prompt, "Session folder: "+dir) {
		t.Fatalf("prompt lacks the session:\n%s", f.prompt)
	}
	open, _ := f.s.Captures(ctx, "open")
	if len(open) != 2 {
		t.Fatalf("want the 2 valid proposals, got %+v", open)
	}
	counts, _, _ := f.s.Counts(ctx)
	if counts["skill"]["team-message"].Uses != MinMessages || counts["server"]["db"].Uses != MinMessages {
		t.Fatalf("counts %+v", counts)
	}

	// The same session ending again (resumed, then closed) adds nothing.
	f.prompt = ""
	f.s.process(ctx, job{agent: "claude", session: "s1", path: p})
	if f.prompt != "" {
		t.Fatal("an already read session was sent to the model again")
	}

	var mem, note Capture
	for _, c := range open {
		if c.Kind == "memory" {
			mem = c
		} else {
			note = c
		}
	}
	title := "Never squash commits, not even small ones"
	got, err := f.s.Accept(ctx, mem.ID, Edit{Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	m, err := f.mem.Get(ctx, got.Result)
	if err != nil || m.Description != title || m.Type != "feedback" || len(m.Folders) != 0 || m.UpdatedBy != "claude-code" {
		t.Fatalf("memory %+v %v", m, err)
	}
	if _, err := f.s.Accept(ctx, mem.ID, Edit{}); err == nil {
		t.Fatal("accepted twice")
	}
	got, err = f.s.Accept(ctx, note.ID, Edit{})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := f.notes.Get(ctx, got.Result); err != nil || n.Area != "Terminal" {
		t.Fatalf("note %+v %v", n, err)
	}
	if open, _ := f.s.Captures(ctx, "open"); len(open) != 0 {
		t.Fatalf("still open: %+v", open)
	}
}

func setupBoard(t *testing.T, answer string) *fixture {
	t.Helper()
	f := setup(t, answer)
	if _, err := f.db.Exec(projects.Schema); err != nil {
		t.Fatal(err)
	}
	f.s.Projects = projects.New(f.db, f.s.bus)
	p := projects.Project{Name: "App", Folders: []string{filepath.Join(f.home, "app")}}
	if _, err := f.s.Projects.SaveProject(t.Context(), p, true, "manager"); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestSessionSuggestsProjectTasks(t *testing.T) {
	f := setupBoard(t, `{"items":[
		{"kind":"task","title":"Bad deadline","body":"Invalid","due":"2026-02-30"},
		{"kind":"task","title":"Check release","body":"The user asked for a rollout check.","due":"2026-12-19","priority":"high"},
		{"kind":"task","title":"Bad type","body":"Invalid","due":123},
		{"kind":"note","title":"Build fix","body":"Clean first.","why":"It worked."}
	]}`)
	ctx := t.Context()
	for _, status := range projects.Statuses {
		title := "Existing " + status
		if _, _, err := f.s.Projects.AddTask(ctx, "app", projects.TaskInput{Title: &title, Status: &status}, "manager", ""); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(f.home, "app", "src")
	j := job{agent: "claude", session: "s1", path: claudeSession(t, dir, MinMessages), ended: time.Date(2026, 12, 18, 23, 59, 0, 0, time.Local)}
	if err := f.s.process(ctx, j); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- task:", "2026-12-18", "Existing suggested", "Existing todo", "Existing doing", "Existing review"} {
		if !strings.Contains(f.prompt, want) {
			t.Errorf("missing %q from prompt", want)
		}
	}
	if strings.Contains(f.prompt, "Existing done") || strings.Contains(f.prompt, "Existing dismissed") {
		t.Error("closed tasks in prompt")
	}
	if !json.Valid([]byte(f.schema)) || !strings.Contains(f.schema, `"task"`) || !strings.Contains(f.schema, `"maxItems": 11`) {
		t.Fatalf("unexpected project schema: %s", f.schema)
	}
	tasks, err := f.s.Projects.Tasks(ctx, "app", projects.Suggested)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("want existing suggestion plus one valid task, got %+v, %v", tasks, err)
	}
	got := tasks[0] // high priority comes first
	if got.Title != "Check release" || got.Details != "The user asked for a rollout check." || got.Due != "2026-12-19" ||
		got.Priority != "high" || got.Source != "session" || got.SourceRef != j.session {
		t.Fatalf("unexpected suggestion: %+v", got)
	}
	if open, err := f.s.Captures(ctx, "open"); err != nil || len(open) != 1 || open[0].Kind != "note" {
		t.Fatalf("want only the note in captures, got %+v, %v", open, err)
	}
}

func TestSessionOutsideProjectsOmitsTasks(t *testing.T) {
	f := setupBoard(t, `{"items":[{"kind":"task","title":"Stray task","body":"Drop this."}]}`)
	ctx := t.Context()
	path := claudeSessionAsCodex(t, filepath.Join(f.home, "app-other"))
	if err := f.s.process(ctx, job{agent: "codex", session: "c1", path: path}); err != nil {
		t.Fatal(err)
	}
	if f.prompt == "" || strings.Contains(f.prompt, "- task:") || strings.Contains(f.prompt, "Open board titles") ||
		!json.Valid([]byte(f.schema)) || strings.Contains(f.schema, `"task"`) || strings.Contains(f.schema, `"due"`) {
		t.Fatalf("unexpected prompt or schema: %s\n%s", f.prompt, f.schema)
	}
	if tasks, err := f.s.Projects.Tasks(ctx, "app"); err != nil || len(tasks) != 0 {
		t.Fatalf("unexpected tasks: %+v, %v", tasks, err)
	}
	if open, err := f.s.Captures(ctx, "open"); err != nil || len(open) != 0 {
		t.Fatalf("unexpected captures: %+v, %v", open, err)
	}
}

func TestSessionPicksAmongProjectsSharingAFolder(t *testing.T) {
	f := setupBoard(t, `{"items":[
		{"kind":"task","project":"rentals","title":"Rental follow-up","body":"For rentals."},
		{"kind":"task","project":"app","title":"App follow-up","body":"For the app."},
		{"kind":"task","project":"elsewhere","title":"Stray","body":"No such board here."},
		{"kind":"task","title":"No project","body":"Unplaced."}
	]}`)
	ctx := t.Context()
	p := projects.Project{Name: "Rentals", Summary: "Rental work in the same repo.", Folders: []string{filepath.Join(f.home, "app")}}
	if _, err := f.s.Projects.SaveProject(ctx, p, true, "manager"); err != nil {
		t.Fatal(err)
	}
	path := claudeSessionAsCodex(t, filepath.Join(f.home, "app"))
	if err := f.s.process(ctx, job{agent: "codex", session: "c3", path: path}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Project app (App)", "Project rentals (Rentals): Rental work in the same repo.", "Several projects share this folder"} {
		if !strings.Contains(f.prompt, want) {
			t.Errorf("missing %q from prompt", want)
		}
	}
	if !json.Valid([]byte(f.schema)) || !strings.Contains(f.schema, `"enum": ["app","rentals"]`) {
		t.Fatalf("unexpected schema: %s", f.schema)
	}
	for slug, title := range map[string]string{"app": "App follow-up", "rentals": "Rental follow-up"} {
		if tasks, err := f.s.Projects.Tasks(ctx, slug); err != nil || len(tasks) != 1 || tasks[0].Title != title {
			t.Fatalf("%s board: %+v, %v", slug, tasks, err)
		}
	}
}

func TestSessionKeepsItsTasksCurrent(t *testing.T) {
	f := setupBoard(t, "")
	ctx := t.Context()
	add := func(title, status string) projects.Task {
		task, _, err := f.s.Projects.AddTask(ctx, "app", projects.TaskInput{Title: &title, Status: &status}, "manager", "")
		if err != nil {
			t.Fatal(err)
		}
		return *task
	}
	doing, todo, sug, done := add("Fix export", projects.Doing), add("Write docs", projects.Todo), add("Maybe later", projects.Suggested), add("Shipped", projects.Done)
	review, blank := add("Ready to check", projects.Review), add("Untouched", projects.Todo)
	f.answer(fmt.Sprintf(`{"items":[
		{"kind":"update","id":%d,"status":"review","note":"Export fixed and tested."},
		{"kind":"update","id":%d,"status":"doing","note":"Started the outline."},
		{"kind":"update","id":%d,"status":"doing","note":"Not allowed."},
		{"kind":"update","id":%d,"status":"review","note":"Closed already."},
		{"kind":"update","id":999,"status":"review","note":"No such task."},
		{"kind":"update","id":%d,"status":"done","note":"Not the pass's call."},
		{"kind":"update","id":%d,"status":"doing","note":"Backwards."},
		{"kind":"update","id":%d,"status":"doing","note":"  "}
	]}`, doing.ID, todo.ID, sug.ID, done.ID, todo.ID, review.ID, blank.ID))
	path := claudeSessionAsCodex(t, filepath.Join(f.home, "app"))
	if err := f.s.process(ctx, job{agent: "codex", session: "c4", path: path}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.prompt, fmt.Sprintf("#%d [doing] Fix export", doing.ID)) || !strings.Contains(f.prompt, "- update:") {
		t.Fatalf("prompt lacks the board ids or the update kind:\n%s", f.prompt)
	}
	for _, c := range []struct {
		id           int64
		status, note string
	}{{doing.ID, projects.Review, "Export fixed and tested."}, {todo.ID, projects.Doing, "Started the outline."}, {sug.ID, projects.Suggested, ""}, {done.ID, projects.Done, ""}, {review.ID, projects.Review, ""}, {blank.ID, projects.Todo, ""}} {
		got, err := f.s.Projects.Task(ctx, c.id)
		if err != nil || got.Status != c.status || got.Note != c.note {
			t.Errorf("#%d: %+v %v, want %s %q", c.id, got, err, c.status, c.note)
		}
	}
}

func TestSessionTaskLimitIsSeparate(t *testing.T) {
	// Deliberately exceed the model's limit. Only new, valid suggestions count.
	f := setupBoard(t, `{"items":[
		{"kind":"note","title":"One","body":"a"},
		{"kind":"note","title":"Two","body":"b"},
		{"kind":"note","title":"Three","body":"c"},
		{"kind":"note","title":"Four","body":"d"},
		{"kind":"task","title":"First","body":"a"},
		{"kind":"task","title":"first","body":"duplicate"},
		{"kind":"task","title":"Invalid","body":"bad priority","priority":"urgent"},
		{"kind":"task","title":"Second","body":"b"},
		{"kind":"task","title":"Third","body":"c"},
		{"kind":"task","title":"Fourth","body":"d"}
	]}`)
	ctx := t.Context()
	path := claudeSessionAsCodex(t, filepath.Join(f.home, "app"))
	if err := f.s.process(ctx, job{agent: "codex", session: "c2", path: path}); err != nil {
		t.Fatal(err)
	}
	if tasks, err := f.s.Projects.Tasks(ctx, "app"); err != nil || len(tasks) != 3 || tasks[2].Title != "Third" {
		t.Fatalf("unexpected tasks: %+v, %v", tasks, err)
	}
	if open, err := f.s.Captures(ctx, "open"); err != nil || len(open) != MaxProposals {
		t.Fatalf("unexpected captures: %+v, %v", open, err)
	}
}

func TestShortSessionsAndBackfillProposeNothing(t *testing.T) {
	f := setup(t, `{"items":[{"kind":"memory","title":"x","body":"y","why":"z"}]}`)
	ctx := context.Background()
	p := claudeSession(t, f.home, MinMessages-1)
	f.s.process(ctx, job{agent: "claude", session: "short", path: p})
	p2 := claudeSession(t, f.home, MinMessages)
	f.s.process(ctx, job{agent: "claude", session: "old", path: p2, backfill: true})
	if f.prompt != "" {
		t.Fatal("asked the model about a short or backfilled session")
	}
	if counts, _, _ := f.s.Counts(ctx); counts["agent"]["Explore"].Uses != 2*MinMessages-1 {
		t.Fatalf("usage still counts: %+v", counts)
	}
}

func TestProjectScopedMemoryGoesToTheRepository(t *testing.T) {
	f := setup(t, `{"items":[{"kind":"memory","type":"project","title":"Deploys go out on Thursdays","body":"x","scope":"project","why":"y"}]}`)
	ctx := context.Background()
	dir := filepath.Join(f.home, "app")
	os.MkdirAll(dir, 0o755)
	if err := f.s.process(ctx, job{agent: "codex", session: "c1", path: claudeSessionAsCodex(t, dir)}); err != nil {
		t.Fatal(err)
	}
	open, _ := f.s.Captures(ctx, "open")
	if len(open) != 1 {
		t.Fatalf("%+v", open)
	}
	got, err := f.s.Accept(ctx, open[0].ID, Edit{})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := f.mem.Get(ctx, got.Result)
	if len(m.Folders) != 1 || m.Folders[0] != dir || m.UpdatedBy != "codex-mcp-client" {
		t.Fatalf("%+v", m)
	}
}

func claudeSessionAsCodex(t *testing.T, dir string) string {
	var b strings.Builder
	b.WriteString(line(t, map[string]any{"type": "session_meta", "payload": map[string]any{"cwd": dir}}))
	for i := 0; i < MinMessages; i++ {
		b.WriteString(line(t, map[string]any{"type": "event_msg", "payload": map[string]any{"type": "item_completed", "item": map[string]any{
			"type": "UserMessage", "content": []any{map[string]any{"type": "text", "text": "we deploy on thursdays"}}}}}))
	}
	p := filepath.Join(t.TempDir(), "rollout.jsonl")
	os.WriteFile(p, []byte(b.String()), 0o600)
	return p
}

func TestResumedSessionAddsUp(t *testing.T) {
	f := setup(t, `{"items":[]}`)
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	turn := func() {
		fh, _ := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fh.WriteString(line(t, map[string]any{"type": "user", "cwd": f.home, "message": map[string]any{"role": "user", "content": "one more thing"}}))
		fh.Close()
	}
	for i := 1; i <= MinMessages; i++ {
		turn()
		f.prompt = ""
		if err := f.s.process(ctx, job{agent: "claude", session: "r", path: p}); err != nil {
			t.Fatal(err)
		}
		if asked := f.prompt != ""; asked != (i == MinMessages) {
			t.Fatalf("after %d messages asked=%v", i, asked)
		}
	}
	if n := strings.Count(f.prompt, "USER: one more thing"); n != MinMessages {
		t.Fatalf("the review should see all %d messages, saw %d", MinMessages, n)
	}
	turn()
	f.prompt = ""
	f.s.process(ctx, job{agent: "claude", session: "r", path: p})
	if f.prompt != "" {
		t.Fatal("reviewed again after one more message")
	}
}

// The activity log keeps days, usage keeps 90: pruning the log moves what
// agents read into usage, so the counts do not change.
func TestPruningActivityKeepsTheUsageCounts(t *testing.T) {
	f := setup(t, `{"items":[]}`)
	ctx := context.Background()
	ago := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339Nano) }
	day := 24 * time.Hour
	for _, r := range []struct{ at, tool, server, target string }{
		{ago(10 * day), "get_note", "", "build-fix"},
		{ago(10 * day), "get_skill", "", "room"},
		{ago(5 * day), "get_memory", "", "no-squash"},
		{ago(5 * day), "call_tool", "db", "query"},
		{ago(5 * day), "describe_server", "db", ""},
		{ago(5 * day), "search_knowledge", "", "x"}, // not a read of one item
		{ago(100 * day), "get_note", "", "ancient"}, // past usage's own 90 days
		{ago(time.Hour), "get_note", "", "build-fix"},
	} {
		if _, err := f.db.Exec(`INSERT INTO activity (at, kind, actor, session, tool, server, target, output) VALUES (?, 'call', 'codex', 's', ?, ?, ?, 'big')`,
			r.at, r.tool, r.server, r.target); err != nil {
			t.Fatal(err)
		}
	}
	before, _, err := f.s.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	logs := activity.New(f.db, nil)

	// A failing BeforePrune deletes nothing.
	logs.BeforePrune = func(context.Context, *sql.Tx, string) error { return errors.New("boom") }
	if _, err := logs.Prune(ctx); err == nil {
		t.Fatal("prune ignored its BeforePrune error")
	}
	var n int
	f.db.QueryRow(`SELECT count(*) FROM activity`).Scan(&n)
	if n != 8 {
		t.Fatalf("a failed prune deleted entries: %d left", n)
	}

	logs.BeforePrune = f.s.KeepActivityUsage
	if pruned, err := logs.Prune(ctx); err != nil || pruned != 7 {
		t.Fatalf("pruned %d %v", pruned, err)
	}
	after, _, _ := f.s.Counts(ctx)
	for _, k := range [][2]string{{"note", "build-fix"}, {"skill", "room"}, {"memory", "no-squash"}, {"server", "db"}} {
		b, a := before[k[0]][k[1]], after[k[0]][k[1]]
		if a.Uses != b.Uses || a.Last != b.Last || a.Uses == 0 {
			t.Fatalf("%v: before %+v after %+v", k, b, a)
		}
	}
	if after["server"]["db"].Uses != 2 || after["note"]["build-fix"].Uses != 2 {
		t.Fatalf("counts %+v", after)
	}
	// A second prune copies nothing again.
	logs.Prune(ctx)
	if again, _, _ := f.s.Counts(ctx); again["note"]["build-fix"].Uses != 2 {
		t.Fatalf("copied twice %+v", again["note"])
	}
	// Usage's own prune still drops what is past 90 days.
	if err := f.s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := f.s.Counts(ctx); c["note"]["ancient"].Uses != 0 {
		t.Fatalf("ancient kept %+v", c["note"]["ancient"])
	}
}
