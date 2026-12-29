package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
	"agent-hub/internal/storage"
)

type fakePanes struct {
	rooms.Panes
	name, folder string
	argv         []string
}

func (f *fakePanes) Tab(name, folder string, argv []string) (string, string, error) {
	f.name, f.folder, f.argv = name, folder, argv
	return "p1", "t1", nil
}

func TestStartWork(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), projects.Schema, rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	home := t.TempDir()
	ps := projects.New(db, nil)
	if err := ps.AddExamples(ctx, home); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(home, "Developments/Work/shop")
	made := filepath.Join(t.TempDir(), "_worktrees", "feature", "pro-7")
	for _, d := range []string{repo, made} {
		os.MkdirAll(d, 0o755)
	}
	title, details, todo, key := "Fix the thing", "The details.", projects.Todo, "PRO-7"
	task, _, _ := ps.AddTask(ctx, "shop", projects.TaskInput{Title: &title, Details: &details, Status: &todo, Ticket: &key}, "manager", "")
	// A folder written into the note is not trusted: only the run's own.
	note := "Workspace ready at " + t.TempDir() + ". Halfway"
	task, _ = ps.UpdateTask(ctx, task.ID, projects.TaskInput{Note: &note}, "manager")
	if err := ps.SetCheckout(ctx, task.ID, made); err != nil {
		t.Fatal(err)
	}

	panes := &fakePanes{}
	rs := rooms.New(db, nil)
	rs.Panes = panes
	mux := http.NewServeMux()
	(&API{Projects: ps, Rooms: rs}).registerStartWork(mux)
	call := func(method, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, "/api/project-tasks/"+itoa(task.ID)+"/start", bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, plan := call("GET", "")
	folders, _ := plan["folders"].([]any)
	if code != http.StatusOK || len(folders) != 2 || folders[0] != made || folders[1] != repo {
		t.Fatalf("plan %d %v", code, plan)
	}
	version := plan["updated_at"].(string)
	if code, _ := call("POST", `{"folder":"`+made+`","updated_at":"old"}`); code != http.StatusConflict {
		t.Fatalf("a stale preview opened: %d", code)
	}
	if code, _ := call("POST", `{"folder":"/tmp","updated_at":"`+version+`"}`); code != http.StatusConflict {
		t.Fatalf("a strange folder opened: %d", code)
	}
	if panes.folder != "" {
		t.Fatal("a tab opened for a refused folder")
	}
	if code, out := call("POST", `{"folder":"`+made+`","updated_at":"`+version+`"}`); code != http.StatusOK || out["terminal"] != "t1" {
		t.Fatalf("start %d %v", code, out)
	}
	if panes.name != "PRO-7" || panes.folder != made || len(panes.argv) != 2 ||
		!strings.Contains(panes.argv[1], "task #"+itoa(task.ID)+": Fix the thing") || !strings.Contains(panes.argv[1], "The details.") {
		t.Fatalf("tab %q %q %q", panes.name, panes.folder, panes.argv)
	}
	got, _ := ps.Task(ctx, task.ID)
	if got.Status != projects.Doing || !strings.HasPrefix(got.Note, "Started in "+made+". Workspace ready at") {
		t.Fatalf("task %s %q", got.Status, got.Note)
	}
}
