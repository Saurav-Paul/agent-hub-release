package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"agent-hub/internal/projects"
	"agent-hub/internal/storage"
)

func TestWorkspaceFromATask(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), projects.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ps := projects.New(db, nil)
	repo := t.TempDir()
	os.MkdirAll(filepath.Join(repo, "ops"), 0o755)
	made := filepath.Join(t.TempDir(), "wt")
	os.MkdirAll(made, 0o755)
	// The setup script prints where it made the checkout, as some setup scripts do.
	script := "#!/bin/sh\necho \"args: $@\"\necho \"Worktree     : " + made + "\"\necho \"cd " + repo + "\"\n"
	os.WriteFile(filepath.Join(repo, "ops", "setup.sh"), []byte(script), 0o755)
	if _, err := ps.SaveProject(ctx, projects.Project{Name: "App", Folders: []string{repo}}, true, "manager"); err != nil {
		t.Fatal(err)
	}
	title, ticket := "Fix it", "PRO-7"
	task, _, _ := ps.AddTask(ctx, "app", projects.TaskInput{Title: &title, Ticket: &ticket}, "manager", "")
	branch := "feature/pro-7-fix-it"
	a := &API{Projects: ps, ticketLookup: func(_ context.Context, key string) (Ticket, error) {
		return Ticket{Key: key, Branch: branch}, nil
	}}
	mux := http.NewServeMux()
	a.registerProjects(mux)
	call := func(method, path, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	path := "/api/project-tasks/" + itoa(task.ID) + "/workspace"
	if code, _ := call("GET", path, ""); code != http.StatusNotFound {
		t.Fatalf("no workspace set: %d", code)
	}
	for _, bad := range []string{`{"dir":"../x","command":"./setup.sh"}`, `{"dir":"ops","command":"./setup.sh {evil}"}`, `{"dir":"/etc","command":"ls"}`} {
		if code, _ := call("PUT", "/api/projects/app/workspace", bad); code != http.StatusBadRequest {
			t.Errorf("accepted %s: %d", bad, code)
		}
	}
	if code, out := call("PUT", "/api/projects/app/workspace", `{"dir":"ops","command":"./setup.sh {branch} --id {id}"}`); code != http.StatusOK {
		t.Fatalf("set: %d %v", code, out)
	}
	code, plan := call("GET", path, "")
	if code != http.StatusOK || plan["branch"] != branch || plan["problem"] != nil {
		t.Fatalf("plan %d %v", code, plan)
	}
	saw, _ := json.Marshal(map[string]any{"dir": plan["dir"], "args": plan["args"]})
	if code, _ := call("POST", path, `{"dir":"`+plan["dir"].(string)+`","args":["./setup.sh","other"]}`); code != http.StatusConflict {
		t.Fatalf("a changed preview ran: %d", code)
	}
	ps.UpdateTask(ctx, task.ID, projects.TaskInput{Note: strp("Halfway")}, "manager")
	stale, _ := json.Marshal(map[string]any{"dir": plan["dir"], "args": plan["args"], "updated_at": "old"})
	if code, _ := call("POST", path, string(stale)); code != http.StatusConflict {
		t.Fatalf("a stale task version ran: %d", code)
	}
	code, run := call("POST", path, string(saw))
	if code != http.StatusOK || run["exit"] != float64(0) || run["folder"] != made ||
		!strings.Contains(run["output"].(string), "args: "+branch+" --id "+itoa(task.ID)) {
		t.Fatalf("run %d %v", code, run)
	}
	got, _ := ps.Task(ctx, task.ID)
	if got.Note != "Workspace ready at "+made+". Halfway" || run["updated_at"] != got.UpdatedAt || run["verified"] != true {
		t.Fatalf("note %q, run %v", got.Note, run)
	}
	if checkout, _ := ps.Checkout(ctx, task.ID); checkout != made {
		t.Fatalf("checkout %q", checkout)
	}
	// A branch that could become an option or leave the folder is refused.
	branch = "-rf"
	if code, plan := call("GET", path, ""); code != http.StatusOK || plan["problem"] == nil {
		t.Fatalf("unsafe branch planned: %v", plan)
	}
	if code, _ := call("POST", path, string(saw)); code != http.StatusConflict {
		t.Fatalf("unsafe branch ran: %d", code)
	}
	// A task waiting on open work gets no workspace.
	branch = "feature/pro-7-fix-it"
	blocker, _, _ := ps.AddTask(ctx, "app", projects.TaskInput{Title: strp("First this")}, "manager", "")
	ps.UpdateTask(ctx, task.ID, projects.TaskInput{WaitsOn: &[]int64{blocker.ID}}, "manager")
	if code, plan := call("GET", path, ""); code != http.StatusOK || plan["problem"] == nil {
		t.Fatalf("a blocked task planned: %v", plan)
	}
}

func strp(s string) *string { return &s }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
