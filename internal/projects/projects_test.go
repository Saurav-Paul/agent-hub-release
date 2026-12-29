package projects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-hub/internal/storage"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db, nil)
	s.Today = func() time.Time { return time.Date(2026, 12, 18, 9, 0, 0, 0, time.Local) }
	return s
}

func p(s string) *string { return &s }

func TestProjectsAndFolders(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if err := s.AddExamples(ctx, "/home/x"); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Projects(ctx)
	if len(list) != 4 {
		t.Fatalf("seeded %d", len(list))
	}
	// Seeding again, or after a delete, adds nothing.
	s.db.Exec(`DELETE FROM projects WHERE slug = 'books'`)
	s.AddExamples(ctx, "/home/x")
	if list, _ := s.Projects(ctx); len(list) != 3 {
		t.Fatalf("seeded again: %d", len(list))
	}
	// The longest folder wins, on path boundaries only.
	s.SaveProject(ctx, Project{Name: "Shop UI", Folders: []string{"/home/x/Developments/Work/shop/ui"}}, true, "manager")
	for folder, want := range map[string]string{
		"/home/x/Developments/Work/shop/api":    "shop",
		"/home/x/Developments/Work/shop/ui/src": "shop-ui",
		"/home/x/Developments/Work/shop-old":    "",
		"/home/x/Developments/agent-hub":        "agent-hub",
		"/elsewhere":                            "",
	} {
		if got, _ := s.For(ctx, folder); got != want {
			t.Errorf("For(%s) = %q, want %q", folder, got, want)
		}
	}
	if _, err := s.SaveProject(ctx, Project{Name: "Shop"}, true, "manager"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a second shop: %v", err)
	}
	if _, err := s.SaveProject(ctx, Project{Name: "X", Folders: []string{"relative/path"}}, true, "manager"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a relative folder: %v", err)
	}
	// A summary written against an old version is refused.
	cur, _ := s.Project(ctx, "shop")
	if _, err := s.SetSummary(ctx, "shop", "New summary.", cur.UpdatedAt, "Lark"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSummary(ctx, "shop", "Stale.", cur.UpdatedAt, "Otter"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a stale summary: %v", err)
	}
}

func TestTheBoard(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	// An agent suggests; the manager adds straight to todo.
	sug, dup, err := s.AddTask(ctx, "shop", TaskInput{Title: p("Send  the statement to Alex"), Due: p("2026-12-20")}, "Lark", "room-1")
	if err != nil || dup || sug.Status != Suggested || sug.Title != "Send the statement to Alex" || sug.Source != "Lark" || sug.SourceRef != "room-1" {
		t.Fatalf("suggested %+v %v %v", sug, dup, err)
	}
	mine, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Credit note for agreement 223"), Priority: p("high")}, "manager", "")
	if mine.Status != Todo {
		t.Fatalf("the manager's task is %s", mine.Status)
	}
	// The same title again is the same task, not a second one.
	if again, dup, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("send the statement to alex")}, "Otter", ""); !dup || again.ID != sug.ID {
		t.Fatalf("a duplicate became %+v", again)
	}
	// Agents cannot accept suggestions or finish unstarted tasks.
	if _, err := s.UpdateTask(ctx, sug.ID, TaskInput{Status: p(Todo)}, "Lark"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an agent accepted: %v", err)
	}
	if _, err := s.UpdateTask(ctx, mine.ID, TaskInput{Status: p(Done)}, "Lark"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an agent finished a todo: %v", err)
	}
	if _, err := s.UpdateTask(ctx, mine.ID, TaskInput{Status: p(Doing), Note: p("Drafting it")}, "Lark"); err != nil {
		t.Fatalf("an agent moving its work: %v", err)
	}
	// A dismissed suggestion stays dismissed when suggested again.
	if _, err := s.UpdateTask(ctx, sug.ID, TaskInput{Status: p(Dismissed)}, "manager"); err != nil {
		t.Fatal(err)
	}
	if again, dup, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Send the statement to Alex")}, "session", "s1"); !dup || again.Status != Dismissed {
		t.Fatalf("a dismissed suggestion came back: %+v", again)
	}
	// A change based on an old version is refused, and says what is there now.
	cur, _ := s.Task(ctx, mine.ID)
	old := "2000-01-01T00:00:00Z"
	if got, err := s.UpdateTask(ctx, mine.ID, TaskInput{Title: p("x"), UpdatedAt: &old}, "manager"); !errors.Is(err, ErrConflict) || got.ID != mine.ID {
		t.Fatalf("a stale change: %v", err)
	}
	if _, err := s.UpdateTask(ctx, mine.ID, TaskInput{Due: p("2026-12-17"), UpdatedAt: &cur.UpdatedAt}, "manager"); err != nil {
		t.Fatal(err)
	}
	// Validation.
	for _, in := range []TaskInput{{Title: p(" ")}, {Status: p("later")}, {Due: p("20.12.2026")}, {Priority: p("urgent")}} {
		if _, err := s.UpdateTask(ctx, mine.ID, in, "manager"); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %+v: %v", in, err)
		}
	}
	// Board order and counts: overdue is open and past due.
	board, _ := s.Tasks(ctx, "shop")
	if len(board) != 2 || board[0].ID != mine.ID {
		t.Fatalf("board %+v", board)
	}
	pr, _ := s.Project(ctx, "shop")
	if pr.Overdue != 1 || pr.Counts[Doing] != 1 || pr.Counts[Dismissed] != 1 {
		t.Fatalf("counts %+v overdue %d", pr.Counts, pr.Overdue)
	}
	if due, _ := s.Upcoming(ctx, s.Today().AddDate(0, 0, 2)); len(due) != 1 || due[0].ID != mine.ID {
		t.Fatalf("upcoming %+v", due)
	}
}

func TestAgentFinishesActiveProjectTask(t *testing.T) {
	ctx, s := t.Context(), newStore(t)
	if err := s.AddExamples(ctx, "/home/x"); err != nil {
		t.Fatal(err)
	}
	for _, from := range Statuses {
		t.Run(from, func(t *testing.T) {
			task, _, err := s.AddTask(ctx, "agent-hub", TaskInput{Title: p("From " + from), Status: p(from)}, "manager", "")
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.UpdateTask(ctx, task.ID, TaskInput{Status: p(Done), Note: p("Verified")}, "Lark")
			if from != Doing && from != Review {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("finished from %s: %v", from, err)
				}
				return
			}
			if err != nil || got.Status != Done || got.Note != "Verified" || got.DoneAt == "" {
				t.Fatalf("completed %+v: %v", got, err)
			}
			if _, err := s.UpdateTask(ctx, task.ID, TaskInput{Status: p(Doing)}, "Lark"); !errors.Is(err, ErrInvalid) {
				t.Fatalf("reopened completed task: %v", err)
			}
		})
	}
}

func TestRoomsOnTasks(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	sug, _, _ := s.AddTask(ctx, "agent-hub", TaskInput{Title: p("Web tools for headless agents")}, "Heron", "")
	open := map[string]bool{}
	isOpen := func(r string) bool { return open[r] }
	if err := s.CanStart(ctx, sug.ID, isOpen); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a room on a suggestion: %v", err)
	}
	s.UpdateTask(ctx, sug.ID, TaskInput{Status: p(Todo)}, "manager")
	if err := s.CanStart(ctx, sug.ID, isOpen); err != nil {
		t.Fatal(err)
	}
	tk, _ := s.StartRoom(ctx, sug.ID, "room-1")
	open["room-1"] = true
	if tk.Status != Doing || tk.Room != "room-1" {
		t.Fatalf("started %+v", tk)
	}
	if err := s.CanStart(ctx, sug.ID, isOpen); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a second room while the first is open: %v", err)
	}
	// The room ends: review, for the manager to confirm.
	if err := s.RoomEnded(ctx, "room-1", "Done: both tools on, tests pass."); err != nil {
		t.Fatal(err)
	}
	open["room-1"] = false
	tk, _ = s.Task(ctx, sug.ID)
	if tk.Status != Review || tk.Note != "Done: both tools on, tests pass." {
		t.Fatalf("after the room %+v", tk)
	}
	// Sent back, it can get a new room.
	s.UpdateTask(ctx, sug.ID, TaskInput{Status: p(Todo)}, "manager")
	if err := s.CanStart(ctx, sug.ID, isOpen); err != nil {
		t.Fatalf("restart after review: %v", err)
	}
	s.UpdateTask(ctx, sug.ID, TaskInput{Status: p(Done)}, "manager")
	if tk, _ := s.Task(ctx, sug.ID); tk.DoneAt == "" {
		t.Fatal("no done_at")
	}
	if err := s.RoomEnded(ctx, "room-1", "late"); err != nil {
		t.Fatal(err)
	}
	if tk, _ := s.Task(ctx, sug.ID); tk.Status != Done {
		t.Fatalf("a done task reopened by a late room end: %s", tk.Status)
	}
}

func TestTwoClicksStartOneRoom(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	tk, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("One room only")}, "manager", "")
	var mu sync.Mutex
	open := map[string]bool{}
	started := 0
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// As the API does: begin, check, create the room, link it, end.
			s.BeginStart(tk.ID)
			defer s.EndStart()
			if err := s.CanStart(ctx, tk.ID, func(r string) bool { mu.Lock(); defer mu.Unlock(); return open[r] }); err != nil {
				return
			}
			room := fmt.Sprint("room-", i)
			mu.Lock()
			open[room] = true
			started++
			mu.Unlock()
			s.StartRoom(ctx, tk.ID, room)
		}(i)
	}
	wg.Wait()
	if started != 1 {
		t.Fatalf("%d rooms started", started)
	}
	// While a room starts, the task's status holds.
	held, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Held while starting")}, "manager", "")
	s.BeginStart(held.ID)
	if _, err := s.UpdateTask(ctx, held.ID, TaskInput{Status: p(Dismissed)}, "manager"); !errors.Is(err, ErrConflict) {
		t.Fatalf("dismissed while starting: %v", err)
	}
	if _, err := s.UpdateTask(ctx, held.ID, TaskInput{Note: p("fine")}, "manager"); err != nil {
		t.Fatalf("a note while starting: %v", err)
	}
	s.EndStart()
	if _, err := s.UpdateTask(ctx, held.ID, TaskInput{Status: p(Dismissed)}, "manager"); err != nil {
		t.Fatal(err)
	}
	// Dismissed while a start was on its way: the start is refused.
	other, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Dismissed meanwhile")}, "manager", "")
	s.UpdateTask(ctx, other.ID, TaskInput{Status: p(Dismissed)}, "manager")
	if _, err := s.StartRoom(ctx, other.ID, "room-x"); !errors.Is(err, ErrConflict) {
		t.Fatalf("started a dismissed task: %v", err)
	}
}

func TestAnAgentAddsWhatItWasAskedOrStarted(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	sug, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Send the statement to Alex")}, "Lark", "")
	if _, err := s.UpdateTask(ctx, sug.ID, TaskInput{Status: p(Dismissed)}, "manager"); err != nil {
		t.Fatal(err)
	}
	// Asked by the manager, an agent adds the dismissed task back as todo,
	// and adds work it has started as doing; it cannot add review or done.
	asked, dup, err := s.AddTask(ctx, "shop", TaskInput{Title: p("Send the statement to Alex"), Status: p(Todo)}, "Lark", "")
	if err != nil || dup || asked.Status != Todo || asked.ID == sug.ID {
		t.Fatalf("an asked-for task %+v %v %v", asked, dup, err)
	}
	if started, _, err := s.AddTask(ctx, "shop", TaskInput{Title: p("Fix the export"), Status: p(Doing)}, "Lark", ""); err != nil || started.Status != Doing {
		t.Fatalf("a started task %+v %v", started, err)
	}
	for _, st := range []string{Review, Done, Dismissed} {
		if _, _, err := s.AddTask(ctx, "shop", TaskInput{Title: p("Skip " + st), Status: p(st)}, "Lark", ""); !errors.Is(err, ErrInvalid) {
			t.Errorf("an agent added a %s task: %v", st, err)
		}
	}
}

func TestAskingForASuggestionMovesIt(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	// The manager's duplicate leaves the suggestion as it was.
	sug, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Export PDF"), Due: p("2026-12-20")}, "session", "s1")
	if got, dup, err := s.AddTask(ctx, "shop", TaskInput{Title: p("Export PDF"), Priority: p("high")}, "manager", ""); err != nil || !dup ||
		got.Status != Suggested || got.Priority != "" || got.UpdatedAt != sug.UpdatedAt {
		t.Fatalf("the manager's duplicate changed it: %+v %v %v", got, dup, err)
	}
	for i, st := range []string{Todo, Doing} {
		title, ticket := "Export CSV "+st, fmt.Sprintf("PRO-%d", i+1)
		sug, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p(title), Details: p("from the session"), Due: p("2026-12-20")}, "session", "s1")
		got, dup, err := s.AddTask(ctx, "shop", TaskInput{Title: p(title), Status: p(st), Priority: p("high"), Ticket: p(ticket)}, "Lark", "")
		if err != nil || !dup || got.ID != sug.ID || got.Status != st || got.Ticket != ticket || got.Details != "from the session" || got.Due != "2026-12-20" || got.Priority != "high" || got.Source != "session" {
			t.Fatalf("asked for as %s: %+v %v %v", st, got, dup, err)
		}
		// Suggesting it again leaves it where it is.
		if again, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p(title)}, "Otter", ""); again.Status != st {
			t.Fatalf("a suggestion moved it back: %+v", again)
		}
	}
}

func TestProjectsShareAFolder(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	for _, pr := range []Project{{Name: "Shop", Folders: []string{"/r/shop"}}, {Name: "Studio", Folders: []string{"/r/shop"}}, {Name: "UI", Folders: []string{"/r/shop/ui"}}} {
		if _, err := s.SaveProject(ctx, pr, true, "manager"); err != nil {
			t.Fatal(err)
		}
	}
	if all, _ := s.AllFor(ctx, "/r/shop/api"); len(all) != 2 || all[0] != "shop" || all[1] != "studio" {
		t.Fatalf("shared folder: %v", all)
	}
	if all, _ := s.AllFor(ctx, "/r/shop/ui/src"); len(all) != 1 || all[0] != "ui" {
		t.Fatalf("deeper folder: %v", all)
	}
	if all, _ := s.AllFor(ctx, "/r/other"); len(all) != 0 {
		t.Fatalf("no project: %v", all)
	}
}

func TestBrief(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	for _, pr := range []Project{{Name: "Shop", Summary: "Housing companies.", Folders: []string{"/r/shop"}}, {Name: "Studio", Folders: []string{"/r/shop"}}, {Name: "Solo", Folders: []string{"/r/solo"}}} {
		if _, err := s.SaveProject(ctx, pr, true, "manager"); err != nil {
			t.Fatal(err)
		}
	}
	s.AddTask(ctx, "shop", TaskInput{Title: p("Fix the export"), Status: p(Doing), Due: p("2026-12-20")}, "manager", "")
	gone, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Old thing")}, "manager", "")
	s.UpdateTask(ctx, gone.ID, TaskInput{Status: p(Done)}, "manager")
	got, err := s.Brief(ctx, "/r/shop/api")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"projects shop, studio", "Pass project", "status doing", "set done", "review only", "Shop (shop): Housing companies.", `[doing] "Fix the export" (due 2026-12-20)`, "Studio (studio)\nNothing open."} {
		if !strings.Contains(got, want) {
			t.Errorf("brief misses %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Old thing") {
		t.Error("a done task in the brief")
	}
	if one, _ := s.Brief(ctx, "/r/solo"); !strings.Contains(one, "this folder is project solo.") {
		t.Errorf("single project brief:\n%s", one)
	}
	if none, _ := s.Brief(ctx, "/elsewhere"); none != "" {
		t.Errorf("a brief outside projects: %q", none)
	}
}

func TestBriefPutsWorkInHandFirst(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if _, err := s.SaveProject(ctx, Project{Name: "Solo", Folders: []string{"/r/solo"}}, true, "manager"); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		s.AddTask(ctx, "solo", TaskInput{Title: p(fmt.Sprintf("Idea %d", i))}, "Lark", "")
	}
	long := strings.Repeat("Long title ", 14) // 154 characters
	sug, _, _ := s.AddTask(ctx, "solo", TaskInput{Title: p(long)}, "Lark", "")
	s.AddTask(ctx, "solo", TaskInput{Title: p("In hand"), Status: p(Doing)}, "manager", "")
	got, _ := s.Brief(ctx, "/r/solo")
	if !strings.Contains(got, `[doing] "In hand"`) || !strings.Contains(got, "and 2 more") {
		t.Fatalf("work in hand hidden or no overflow line:\n%s", got)
	}
	// An agent takes a suggestion by moving it to doing, but cannot accept it for later.
	if moved, err := s.UpdateTask(ctx, sug.ID, TaskInput{Status: p(Doing)}, "Lark"); err != nil || moved.Status != Doing {
		t.Fatalf("taking a suggestion: %+v %v", moved, err)
	}
	if full, _ := s.Brief(ctx, "/r/solo"); !strings.Contains(full, strings.TrimSpace(long)) {
		t.Fatalf("a long title was clipped:\n%s", full)
	}
}

func TestAWorktreeBelongsToItsRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	repo, wt := filepath.Join(dir, "repo"), filepath.Join(dir, "wt")
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "x"}, {"-C", repo, "worktree", "add", "-q", wt}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	s := newStore(t)
	ctx := context.Background()
	real, _ := filepath.EvalSymlinks(repo)
	if _, err := s.SaveProject(ctx, Project{Name: "Repo", Folders: []string{real}}, true, "manager"); err != nil {
		t.Fatal(err)
	}
	if all, err := s.AllFor(ctx, filepath.Join(wt, ".")); err != nil || len(all) != 1 || all[0] != "repo" {
		t.Fatalf("worktree: %v %v", all, err)
	}
}

func TestStale(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	old, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Old doing"), Status: p(Doing)}, "manager", "")
	oldSug, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Old idea")}, "Lark", "")
	s.AddTask(ctx, "shop", TaskInput{Title: p("Fresh"), Status: p(Todo)}, "manager", "")
	s.AddTask(ctx, "shop", TaskInput{Title: p("Fresh idea")}, "Lark", "")
	review, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Waiting on review"), Status: p(Doing)}, "manager", "")
	s.UpdateTask(ctx, review.ID, TaskInput{Status: p(Review)}, "Lark")
	// From the store's pinned today, not the clock: the test must pass on any date.
	back := s.Today().AddDate(0, 0, -8).UTC().Format(time.RFC3339Nano)
	s.db.Exec(`UPDATE project_tasks SET updated_at = ?, created_at = ? WHERE id IN (?, ?, ?)`, back, back, old.ID, oldSug.ID, review.ID)
	tasks, sugs, err := s.Stale(ctx, 3, 7)
	if err != nil || len(tasks) != 1 || tasks[0].ID != old.ID || len(sugs) != 1 || sugs[0].ID != oldSug.ID {
		t.Fatalf("stale %+v %+v %v", tasks, sugs, err)
	}
}

func TestTicket(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	task, _, err := s.AddTask(ctx, "shop", TaskInput{Title: p("Fix it"), Ticket: p(" PRO-1234 ")}, "Lark", "")
	if err != nil || task.Ticket != "PRO-1234" {
		t.Fatalf("add with ticket: %+v %v", task, err)
	}
	for _, bad := range []string{"pro-1", "PRO", "PRO-12a", "https://x/PRO-1"} {
		if _, err := s.UpdateTask(ctx, task.ID, TaskInput{Ticket: p(bad)}, "manager"); !errors.Is(err, ErrInvalid) {
			t.Errorf("ticket %q accepted: %v", bad, err)
		}
	}
	if got, err := s.UpdateTask(ctx, task.ID, TaskInput{Ticket: p("")}, "manager"); err != nil || got.Ticket != "" {
		t.Fatalf("clearing: %+v %v", got, err)
	}
	if err := Migrate(s.db); err != nil {
		t.Fatalf("migrating a current table: %v", err)
	}
}

func TestMigrateAddsTicket(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Skip(err)
	}
	defer db.Close()
	old := strings.Replace(Schema, "\tticket     TEXT NOT NULL DEFAULT '',   -- a tracker key such as PRO-1234, or empty\n", "", 1)
	old = strings.Replace(old, "\twaits_on   TEXT NOT NULL DEFAULT '[]', -- JSON ids of tasks in the same project this one waits for\n", "", 1)
	if old == Schema {
		t.Fatal("the ticket line is not in the schema")
	}
	if _, err := db.Exec(old); err != nil {
		t.Skip(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	var has int
	db.QueryRow(`SELECT count(*) FROM pragma_table_info('project_tasks') WHERE name IN ('ticket', 'waits_on')`).Scan(&has)
	if has != 2 {
		t.Fatal("no ticket column after migrating")
	}
}

func TestTasksWaitOnTasks(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	a, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Migrate")}, "manager", "")
	b, _, err := s.AddTask(ctx, "shop", TaskInput{Title: p("Backfill"), WaitsOn: &[]int64{a.ID, a.ID}}, "manager", "")
	if err != nil || len(b.WaitsOn) != 1 || !b.Blocked {
		t.Fatalf("waiting task %+v %v", b, err)
	}
	if a2, _ := s.Task(ctx, a.ID); a2.Blocked || len(a2.WaitsOn) != 0 {
		t.Fatalf("free task %+v", a2)
	}
	other, _, _ := s.AddTask(ctx, "books", TaskInput{Title: p("Elsewhere")}, "manager", "")
	for name, waits := range map[string][]int64{"itself": {b.ID}, "another project": {other.ID}, "missing": {9999}} {
		if _, err := s.UpdateTask(ctx, b.ID, TaskInput{WaitsOn: &waits}, "manager"); !errors.Is(err, ErrInvalid) {
			t.Errorf("waiting on %s: %v", name, err)
		}
	}
	// A circle through another task is refused.
	if _, err := s.UpdateTask(ctx, a.ID, TaskInput{WaitsOn: &[]int64{b.ID}}, "manager"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a circle: %v", err)
	}
	if err := s.CanStart(ctx, b.ID, func(string) bool { return false }); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a blocked task may start a room: %v", err)
	}
	s.UpdateTask(ctx, a.ID, TaskInput{Status: p(Done)}, "manager")
	if b2, _ := s.Task(ctx, b.ID); b2.Blocked {
		t.Fatal("still blocked after the task it waits on is done")
	}
	if b3, err := s.UpdateTask(ctx, b.ID, TaskInput{WaitsOn: &[]int64{}}, "manager"); err != nil || len(b3.WaitsOn) != 0 {
		t.Fatalf("clearing waits: %+v %v", b3, err)
	}
}

func TestSuggestedTwiceAtOnceIsOneTask(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s.AddTask(ctx, "books", TaskInput{Title: p("File the VAT return")}, fmt.Sprint("agent", i), "")
		}(i)
	}
	wg.Wait()
	if list, _ := s.Tasks(ctx, "books"); len(list) != 1 {
		t.Fatalf("%d tasks", len(list))
	}
}

func TestTicketNeverPromotesAnotherBoardsSuggestion(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	sug, _, _ := s.AddTask(ctx, "studio", TaskInput{Title: p("Imported"), Ticket: p("PRO-9")}, "taskdock", "PRO-9")
	got, dup, err := s.AddTask(ctx, "shop", TaskInput{Title: p("Mine"), Status: p(Doing), Ticket: p("PRO-9")}, "Lark", "")
	if err != nil || !dup || got.ID != sug.ID || got.Status != Suggested {
		t.Fatalf("another board's suggestion moved: %+v %v %v", got, dup, err)
	}
}

func TestMoveTask(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	s.AddExamples(ctx, "/home/x")
	a, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("Rental thing"), Status: p(Todo)}, "manager", "")
	b, _, _ := s.AddTask(ctx, "shop", TaskInput{Title: p("After it"), Status: p(Todo), WaitsOn: &[]int64{a.ID}}, "manager", "")
	if _, err := s.MoveTask(ctx, a.ID, "studio", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("moved a task others wait on: %v", err)
	}
	s.SetCheckout(ctx, b.ID, "/old/checkout")
	b, _ = s.Task(ctx, b.ID)
	if _, err := s.MoveTask(ctx, b.ID, "studio", "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a stale move went through: %v", err)
	}
	// b waits on a: moving b clears its waits and its checkout.
	got, err := s.MoveTask(ctx, b.ID, "studio", b.UpdatedAt)
	if err != nil || got.Project != "studio" || len(got.WaitsOn) != 0 || got.Blocked {
		t.Fatalf("move %+v %v", got, err)
	}
	if c, _ := s.Checkout(ctx, b.ID); c != "" {
		t.Fatalf("checkout kept: %q", c)
	}
	if got, err := s.MoveTask(ctx, a.ID, "studio", ""); err != nil || got.Project != "studio" {
		t.Fatalf("move once free %+v %v", got, err)
	}
	if _, err := s.MoveTask(ctx, a.ID, "nowhere", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("moved to no board: %v", err)
	}
}
