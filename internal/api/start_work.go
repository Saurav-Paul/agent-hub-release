package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"agent-hub/internal/projects"
)

// workFolders are the folders a task's work may start in: the checkout a
// workspace run made for it, then its project's own. Only existing ones.
func (a *API) workFolders(ctx context.Context, t *projects.Task, p *projects.Project) []string {
	var out []string
	add := func(f string) {
		if fi, err := os.Stat(f); err == nil && fi.IsDir() && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	if f, err := a.Projects.Checkout(ctx, t.ID); err == nil && f != "" {
		add(f)
	}
	for _, f := range p.Folders {
		add(f)
	}
	return out
}

// startBusy holds a task while its tab opens, so two clicks open one.
var startBusy sync.Map // task id → struct{}

// workPrompt is the first thing the new session reads.
func workPrompt(t *projects.Task) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Work on the %s board's task #%d: %s\n", t.Project, t.ID, t.Title)
	if t.Ticket != "" {
		fmt.Fprintf(&b, "Ticket: %s\n", t.Ticket)
	}
	if d := strings.TrimSpace(t.Details); d != "" {
		fmt.Fprintf(&b, "\n%s\n", clipRunes(d, 6000))
	}
	if n := strings.TrimSpace(t.Note); n != "" {
		fmt.Fprintf(&b, "\nWhere it stands: %s\n", n)
	}
	fmt.Fprintf(&b, "\nKeep task #%d on the board current with project_task (project %s) as you go.", t.ID, t.Project)
	return b.String()
}

func (a *API) registerStartWork(mux *http.ServeMux) {
	task := func(w http.ResponseWriter, r *http.Request) (*projects.Task, *projects.Project, bool) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			fail(w, http.StatusBadRequest, "bad task id")
			return nil, nil, false
		}
		t, err := a.Projects.Task(r.Context(), id)
		if err != nil {
			fail(w, http.StatusNotFound, err.Error())
			return nil, nil, false
		}
		p, err := a.Projects.Project(r.Context(), t.Project)
		if err != nil {
			fail(w, http.StatusNotFound, err.Error())
			return nil, nil, false
		}
		return t, p, true
	}
	// Where work on the task can start, newest checkout first.
	mux.HandleFunc("GET /api/project-tasks/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		t, p, ok := task(w, r)
		if !ok {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"folders": a.workFolders(r.Context(), t, p), "prompt": workPrompt(t), "updated_at": t.UpdatedAt})
	})
	// Opens Claude Code in a new Herdr tab in the folder, with the task as
	// its first prompt. The manager's click only.
	mux.HandleFunc("POST /api/project-tasks/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		// The preview the manager saw: the task as it was then.
		var in struct {
			Folder    string `json:"folder"`
			UpdatedAt string `json:"updated_at"`
		}
		if !decode(w, r, &in) {
			return
		}
		t, p, ok := task(w, r)
		if !ok {
			return
		}
		switch {
		case in.UpdatedAt != t.UpdatedAt:
			fail(w, http.StatusConflict, "the task changed since the preview; check it again")
			return
		case t.Status != projects.Todo && t.Status != projects.Doing:
			fail(w, http.StatusConflict, fmt.Sprintf("#%d is %s; only todo and doing tasks start", t.ID, t.Status))
			return
		case t.Blocked:
			fail(w, http.StatusConflict, "the task waits on tasks that are still open")
			return
		case !slices.Contains(a.workFolders(r.Context(), t, p), in.Folder):
			fail(w, http.StatusConflict, "that folder is not a checkout of this task or its project")
			return
		case a.Rooms == nil || a.Rooms.Panes == nil:
			fail(w, http.StatusServiceUnavailable, "starting work needs the Herdr app")
			return
		}
		if _, busy := startBusy.LoadOrStore(t.ID, struct{}{}); busy {
			fail(w, http.StatusConflict, "work on this task is already starting")
			return
		}
		defer startBusy.Delete(t.ID)
		name := fmt.Sprintf("#%d %s", t.ID, clipRunes(t.Title, 30))
		if t.Ticket != "" {
			name = t.Ticket
		}
		claude := lookTool("claude")
		if claude == "" {
			claude = "claude"
		}
		_, terminal, err := a.Rooms.Panes.Tab(name, in.Folder, []string{claude, workPrompt(t)})
		if err != nil {
			fail(w, http.StatusBadGateway, "could not open the tab: "+err.Error())
			return
		}
		if t.Status == projects.Todo {
			doing := projects.Doing
			a.Projects.UpdateTask(r.Context(), t.ID, projects.TaskInput{Status: &doing,
				Note: withNote("Started in "+in.Folder+".", t.Note), UpdatedAt: &t.UpdatedAt}, "manager")
		}
		writeJSON(w, http.StatusOK, map[string]string{"folder": in.Folder, "terminal": terminal})
	})
}
