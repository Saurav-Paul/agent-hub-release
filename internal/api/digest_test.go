package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
	"agent-hub/internal/sessions"
	"agent-hub/internal/storage"
)

func TestDigestAndCleanup(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), rooms.Schema, sessions.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rs := rooms.New(db, nil)
	fresh, _ := rs.Create(ctx, "manager", "Fresh", "Do a thing", "")
	rs.Join(ctx, fresh.ID, "Otter", "claude", "")
	rs.Post(ctx, fresh.ID, "Otter", nil, "question", "Which one?")
	idle, _ := rs.Create(ctx, "manager", "Idle", "Old work", "")
	closed, _ := rs.Create(ctx, "manager", "Closed", "Older work", "")
	rs.Archive(ctx, closed.ID)
	long := time.Now().Add(-61 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	db.Exec(`UPDATE rooms SET created_at = ?, updated_at = ? WHERE id IN (?, ?)`, long, long, idle.ID, closed.ID)
	db.Exec(`UPDATE room_messages SET created_at = ? WHERE room IN (?, ?)`, long, idle.ID, closed.ID)
	db.Exec(`INSERT INTO captures (kind, agent, session, title, body, created_at) VALUES ('note', 'claude', 's1', 'Old idea', 'x', ?), ('note', 'claude', 's2', 'New idea', 'y', ?)`,
		long, time.Now().UTC().Format(time.RFC3339Nano))

	// A room whose board moved recently is not idle, however quiet its chat.
	busyBoard, _ := rs.Create(ctx, "manager", "Board", "Quiet chat", "")
	db.Exec(`UPDATE rooms SET created_at = ?, updated_at = ? WHERE id = ?`, long, long, busyBoard.ID)
	db.Exec(`INSERT INTO room_tasks (room, title, updated_at) VALUES (?, 'moving', ?)`, busyBoard.ID, time.Now().UTC().Format(time.RFC3339Nano))

	mux := http.NewServeMux()
	a := &API{Rooms: rs, Sessions: sessions.New(db, nil, nil, nil, nil, "")}
	a.Register(mux)

	get := func(path string, v any) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code == 200 {
			if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
				t.Fatal(err)
			}
		}
		return rec.Code
	}
	var d struct {
		Rooms      []rooms.DigestRoom `json:"rooms"`
		Waiting    int                `json:"waiting"`
		Drafts     []sessions.Capture `json:"drafts"`
		DraftsOpen int                `json:"drafts_open"`
	}
	if code := get("/api/digest", &d); code != 200 || len(d.Rooms) != 1 || d.Rooms[0].ID != fresh.ID || d.Waiting != 1 ||
		len(d.Drafts) != 1 || d.Drafts[0].Title != "New idea" || d.DraftsOpen != 2 {
		t.Fatalf("digest %d %+v", code, d)
	}
	if code := get("/api/digest?since=yesterday", &d); code != 400 {
		t.Fatalf("bad since: %d", code)
	}
	var c cleanupOut
	if code := get("/api/cleanup", &c); code != 200 || len(c.IdleRooms) != 1 || c.IdleRooms[0].ID != idle.ID ||
		len(c.OldRooms) != 1 || c.OldRooms[0].ID != closed.ID || len(c.OldDrafts) != 1 || c.OldDrafts[0].Title != "Old idea" {
		t.Fatalf("cleanup %+v", c)
	}

	// Reminders: the digest once a morning, the cleanup list once on a Monday.
	var sent []string
	notify := func(level rooms.Level, room, title, subtitle, body string) { sent = append(sent, subtitle+": "+body) }
	monday := time.Date(2026, 12, 21, 9, 30, 0, 0, time.Local)
	a.remind(ctx, monday.Add(-3*time.Hour), notify) // 06:30: too early for both
	a.remind(ctx, monday, notify)
	a.remind(ctx, monday.Add(time.Minute), notify)
	if len(sent) != 2 || !strings.HasPrefix(sent[0], "Your morning digest: ") || !strings.Contains(sent[0], "1 question for you") ||
		sent[1] != "Things to tidy this week: 1 idle room, 1 old closed room, 1 old draft" {
		t.Fatalf("sent %q", sent)
	}
	a.remind(ctx, monday.Add(24*time.Hour), notify) // Tuesday: the digest only
	if len(sent) != 3 || !strings.HasPrefix(sent[2], "Your morning digest") {
		t.Fatalf("sent %q", sent)
	}
}

func TestTaskReminders(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "hub.db")
	// Wednesday. The local calendar day differs from UTC at reminder time.
	morning := time.Date(2026, 12, 16, 8, 0, 0, 0, time.FixedZone("local", 10*3600))
	day := morning.Format(time.DateOnly)
	open := func() (*API, func()) {
		db, err := storage.Open(path, rooms.Schema, projects.Schema)
		if err != nil {
			t.Fatal(err)
		}
		ps := projects.New(db, nil)
		ps.Today = func() time.Time { return morning }
		return &API{Rooms: rooms.New(db, nil), Projects: ps}, func() { db.Close() }
	}
	a, closeDB := open()
	if err := a.Projects.AddExamples(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	add := func(status, title, due string) int64 {
		task, dup, err := a.Projects.AddTask(ctx, "shop", projects.TaskInput{Title: &title, Status: &status, Due: &due}, "manager", "")
		if err != nil || dup {
			t.Fatalf("add %s: %v, duplicate %v", title, err, dup)
		}
		return task.ID
	}
	id := add(projects.Todo, "Export invoices", day)
	old := add(projects.Doing, "Check last month", "2026-12-10")
	later := add(projects.Review, "Check new rates", "2026-12-17")
	for _, st := range []string{projects.Suggested, projects.Done, projects.Dismissed} {
		add(st, "Not due "+st, day)
	}
	add(projects.Todo, "No deadline", "")
	var got []string
	notify := func(level rooms.Level, room, title, subtitle, body string) {
		if subtitle == "Your morning digest" || subtitle == "Things to tidy this week" {
			return
		}
		if room != "" || title != "agent-hub" {
			t.Errorf("misdirected notification %q %q", room, title)
		}
		got = append(got, subtitle+": "+body)
	}
	check := func(want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("notifications %q, want %q", got, want)
		}
		got = nil
	}
	a.remind(ctx, morning.Add(-time.Minute), notify)
	check()
	a.remind(ctx, morning, notify)
	check(fmt.Sprintf("Overdue: shop #%d Check last month", old), fmt.Sprintf("Due today: shop #%d Export invoices", id))
	a.remind(ctx, morning.Add(time.Minute), notify)
	check()
	closeDB()
	a, closeDB = open()
	defer closeDB()
	a.remind(ctx, morning.Add(time.Hour), notify)
	check()
	// Next morning: overdue once for yesterday's task and a new deadline.
	a.remind(ctx, morning.AddDate(0, 0, 1), notify)
	check(fmt.Sprintf("Overdue: shop #%d Export invoices", id), fmt.Sprintf("Due today: shop #%d Check new rates", later))
	done := projects.Done
	if _, err := a.Projects.UpdateTask(ctx, later, projects.TaskInput{Status: &done}, "manager"); err != nil {
		t.Fatal(err)
	}
	a.remind(ctx, morning.AddDate(0, 0, 2), notify)
	check()
	// A later deadline gets its own reminder.
	newDue := "2026-12-19"
	if _, err := a.Projects.UpdateTask(ctx, id, projects.TaskInput{Due: &newDue}, "manager"); err != nil {
		t.Fatal(err)
	}
	a.remind(ctx, morning.AddDate(0, 0, 3), notify)
	check(fmt.Sprintf("Due today: shop #%d Export invoices", id))
}

func TestDigestStaleTasks(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), rooms.Schema, projects.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ps := projects.New(db, nil)
	if err := ps.AddExamples(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 12, 30, 0, 0, time.UTC)
	ps.Today = func() time.Time { return now }
	add := func(status, title string, created, updated int) int64 {
		t.Helper()
		task, _, err := ps.AddTask(ctx, "studio", projects.TaskInput{Title: &title, Status: &status}, "manager", "")
		if err != nil {
			t.Fatal(err)
		}
		stamp := func(days int) string { return now.AddDate(0, 0, -days).Format(time.RFC3339Nano) }
		if _, err := db.Exec(`UPDATE project_tasks SET created_at=?, updated_at=? WHERE id=?`, stamp(created), stamp(updated), task.ID); err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	todo := add(projects.Todo, "Follow up", 4, 3)
	doing := add(projects.Doing, "Write tests", 10, 8)
	suggested := add(projects.Suggested, "Decide later", 7, 1)
	add(projects.Suggested, "New suggestion", 6, 6)
	add(projects.Todo, "Recent edit", 7, 2)
	add(projects.Review, "Already reviewed", 8, 8)
	add(projects.Done, "Finished", 10, 10)
	add(projects.Dismissed, "Declined", 9, 9)
	a := &API{Rooms: rooms.New(db, nil), Projects: ps}
	mux := http.NewServeMux()
	a.registerDigest(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/digest?since="+now.Add(-time.Hour).Format(time.RFC3339), nil))
	var got struct {
		Tasks       []projects.Task `json:"stale_tasks"`
		Suggestions []projects.Task `json:"stale_suggestions"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Tasks) != 2 || got.Tasks[0].ID != doing || got.Tasks[1].ID != todo || len(got.Suggestions) != 1 || got.Suggestions[0].ID != suggested {
		t.Fatalf("digest %d %s", rec.Code, rec.Body.String())
	}
}

func TestWeekAndFocusInDigest(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), projects.Schema, rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Projects: projects.New(db, nil), Rooms: rooms.New(db, nil)}
	monday := time.Date(2026, 12, 21, 8, 0, 0, 0, time.FixedZone("local", 10*3600))
	a.Projects.Today = func() time.Time { return monday }
	_, err = a.Projects.SaveProject(ctx, projects.Project{Name: "Example", Summary: "Handwritten"}, true, "manager")
	if err != nil {
		t.Fatal(err)
	}
	title, due, status := "Fix it", "2026-12-27", projects.Todo
	_, _, err = a.Projects.AddTask(ctx, "example", projects.TaskInput{Title: &title, Due: &due, Status: &status}, "manager", "")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.registerDigest(mux)
	get := func(path string, dst any) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), dst) != nil {
			t.Fatalf("%d: %s", rec.Code, rec.Body.String())
		}
	}
	notify := func(level rooms.Level, room, title, subtitle, body string) {}
	var w *projects.Week
	a.remind(ctx, monday.Add(-time.Minute), notify)
	get("/api/projects/example/week", &w)
	if w != nil {
		t.Fatal("generated before 8 AM")
	}
	a.remind(ctx, monday, notify)
	get("/api/projects/example/week", &w)
	if w == nil || w.Start != "2026-12-21" || len(w.Due) != 1 {
		t.Fatalf("%+v", w)
	}
	var d digestOut
	get("/api/digest", &d)
	if len(d.Focus) != 1 || len(d.Weeks) != 1 || d.Weeks[0].Due[0].Title != title {
		t.Fatalf("%+v", d)
	}
	if p, err := a.Projects.Project(ctx, "example"); err != nil || p.Summary != "Handwritten" {
		t.Fatalf("%v %v", p, err)
	}
}

func TestMorningFocusNotice(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), projects.Schema, rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ps := projects.New(db, nil)
	if err := ps.AddExamples(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	a := &API{Projects: ps, Rooms: rooms.New(db, nil)}
	// Local 08:00 falls on the previous UTC day.
	morning := time.Date(2026, 12, 23, 8, 0, 0, 0, time.FixedZone("local", 10*3600))
	ps.Today = func() time.Time { return morning }
	add := func(board, title, status, due string, waits ...int64) int64 {
		t.Helper()
		task, _, err := ps.AddTask(ctx, board, projects.TaskInput{Title: &title, Status: &status, Due: &due, WaitsOn: &waits}, "manager", "")
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	wait := add("books", "Verify", projects.Review, "2026-12-23")
	add("books", "Blocked", projects.Todo, "", wait)
	add("books", "Waiting", projects.Doing, "2026-12-22", wait)
	add("books", "No longer open", projects.Done, "2026-12-20", wait)
	add("books", "Skip suggestion", projects.Suggested, "2026-12-23", wait)
	add("books", "Export data", projects.Todo, "2026-12-21")
	add("shop", "Check rates", projects.Doing, "2026-12-23")
	add("studio", "Review "+strings.Repeat("ö", 100), projects.Todo, "2026-12-24")
	add("studio", "Fourth", projects.Todo, "")
	var notices []string
	notify := func(level rooms.Level, room, title, subtitle, body string) {
		if subtitle == "Your morning digest" {
			notices = append(notices, body)
		}
	}
	a.remind(ctx, morning.Add(-time.Minute), notify)
	if len(notices) != 0 {
		t.Fatal("too early", notices)
	}
	a.remind(ctx, morning, notify)
	a.remind(ctx, morning.Add(time.Minute), notify)
	if len(notices) != 1 {
		t.Fatalf("expected one digest, got %q", notices)
	}
	body := notices[0]
	for _, want := range []string{"Export data", "Check rates", "Review ö", "2 due today", "2 overdue", "2 blocked"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %q", want, body)
		}
	}
	if len([]rune(body)) > 180 || strings.ContainsAny(body, "\n�") || strings.Contains(body, "Fourth") {
		t.Errorf("unexpected notice %q", body)
	}
	// Subsequent mornings compare with the prior snapshot, even after
	// a fresh API instance and intervening reads of the digest.
	add("books", "Another wait", projects.Review, "", wait)
	morning = morning.AddDate(0, 0, 1)
	a = &API{Projects: projects.New(db, nil), Rooms: rooms.New(db, nil)}
	a.Projects.Today = ps.Today
	if _, err := a.digest(ctx, morning.Add(-12*time.Hour)); err != nil {
		t.Fatal(err)
	}
	a.remind(ctx, morning, notify)
	if len(notices) != 2 || !strings.Contains(notices[1], "3 blocked (1 new)") {
		t.Fatalf("newly blocked %q", notices)
	}
	morning = morning.AddDate(0, 0, 1)
	a.remind(ctx, morning, notify)
	if len(notices) != 3 || strings.Contains(notices[2], " new)") {
		t.Fatalf("duplicate block %q", notices)
	}

}
