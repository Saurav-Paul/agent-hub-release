package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agent-hub/internal/projects"
)

// workspacePlan is what running a task's workspace command would do.
type workspacePlan struct {
	Dir     string   `json:"dir"`
	Args    []string `json:"args"`
	Branch  string   `json:"branch,omitempty"`
	Problem string   `json:"problem,omitempty"` // why it cannot run now
}

type workspaceRun struct {
	workspacePlan
	Exit   int    `json:"exit"`
	Output string `json:"output"`           // the end of what it printed
	Folder string `json:"folder,omitempty"` // the checkout it made, when its output names one
	// Verified says the output named it on a "Worktree:" line; otherwise
	// Folder is only the last existing folder the output mentions.
	Verified bool `json:"verified,omitempty"`
	// UpdatedAt is the task's version after the run, for Start work.
	UpdatedAt string `json:"updated_at"`
}

var workspaceBusy sync.Map // task id → struct{}: one run per task at a time

func (a *API) registerWorkspace(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/projects/{slug}/workspace", func(w http.ResponseWriter, r *http.Request) {
		var in *projects.Workspace
		if !decode(w, r, &in) {
			return
		}
		p, err := a.Projects.SetWorkspace(r.Context(), r.PathValue("slug"), in)
		projectRespond(w, http.StatusOK, p, nil, err)
	})
	mux.HandleFunc("GET /api/project-tasks/{id}/workspace", func(w http.ResponseWriter, r *http.Request) {
		plan, status, err := a.workspacePlan(r)
		if err != nil {
			fail(w, status, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, plan)
	})
	mux.HandleFunc("POST /api/project-tasks/{id}/workspace", a.runWorkspace)
}

func (a *API) workspacePlan(r *http.Request) (*workspacePlan, int, error) {
	plan, _, status, err := a.planFor(r)
	return plan, status, err
}

func (a *API) planFor(r *http.Request) (*workspacePlan, *projects.Task, int, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, nil, http.StatusBadRequest, errors.New("bad task id")
	}
	t, err := a.Projects.Task(r.Context(), id)
	if err != nil {
		return nil, nil, http.StatusNotFound, err
	}
	p, err := a.Projects.Project(r.Context(), t.Project)
	if err != nil {
		return nil, nil, http.StatusNotFound, err
	}
	if p.Workspace == nil {
		return nil, nil, http.StatusNotFound, fmt.Errorf("project %s has no workspace command; set one on the project", p.Slug)
	}
	if len(p.Folders) == 0 {
		return nil, nil, http.StatusConflict, fmt.Errorf("project %s has no folder to run it in", p.Slug)
	}
	plan := &workspacePlan{Dir: filepath.Join(p.Folders[0], p.Workspace.Dir)}
	if t.Blocked {
		plan.Problem = "the task waits on tasks that are still open"
		return plan, t, 0, nil
	}
	values := map[string]string{"id": strconv.FormatInt(t.ID, 10), "slug": p.Slug, "ticket": t.Ticket}
	if p.Workspace.Needs("branch") || p.Workspace.Needs("ticket") {
		if t.Ticket == "" {
			plan.Problem = "the task needs a taskdock ticket: the branch comes from it"
			return plan, t, 0, nil
		}
	}
	if p.Workspace.Needs("branch") {
		got, err := a.lookupTicket(r.Context(), t.Ticket)
		if err != nil {
			plan.Problem = "could not read the ticket's branch: " + err.Error()
			return plan, t, 0, nil
		}
		if got.Branch == "" {
			plan.Problem = "ticket " + t.Ticket + " has no branch in taskdock"
			return plan, t, 0, nil
		}
		plan.Branch, values["branch"] = got.Branch, got.Branch
	}
	if plan.Args, err = p.Workspace.Args(values); err != nil {
		plan.Problem = err.Error()
	}
	return plan, t, 0, nil
}

// runWorkspace runs the planned command for the manager and reports what
// it printed, and the checkout it made when its output names one.
func (a *API) runWorkspace(w http.ResponseWriter, r *http.Request) {
	// The manager confirms the preview they saw; anything changed since
	// (the command, the ticket's branch) is refused, not run.
	var saw struct {
		Dir  string   `json:"dir"`
		Args []string `json:"args"`
		// UpdatedAt, when given, is the task as the manager saw it.
		UpdatedAt string `json:"updated_at"`
	}
	if !decode(w, r, &saw) {
		return
	}
	plan, task, status, err := a.planFor(r)
	if err != nil {
		fail(w, status, err.Error())
		return
	}
	if plan.Problem != "" {
		fail(w, http.StatusConflict, plan.Problem)
		return
	}
	if saw.UpdatedAt != "" && saw.UpdatedAt != task.UpdatedAt {
		fail(w, http.StatusConflict, "the task changed since the preview; check it again")
		return
	}
	if saw.Dir != plan.Dir || !slices.Equal(saw.Args, plan.Args) {
		fail(w, http.StatusConflict, "the command changed since the preview; check it again")
		return
	}
	key := task.ID
	if _, busy := workspaceBusy.LoadOrStore(key, struct{}{}); busy {
		fail(w, http.StatusConflict, "a workspace is already being made for this task")
		return
	}
	defer workspaceBusy.Delete(key)
	if fi, err := os.Stat(plan.Dir); err != nil || !fi.IsDir() {
		fail(w, http.StatusConflict, "no folder "+plan.Dir)
		return
	}
	// Setup scripts run for minutes; the page going away must not kill one halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Minute)
	defer cancel()
	name := plan.Args[0]
	switch {
	case strings.ContainsRune(name, '/') && !filepath.IsAbs(name):
		name = filepath.Join(plan.Dir, name)
	case !strings.ContainsRune(name, '/'):
		// The service's own PATH lacks the user's tools: look there.
		if found := lookTool(name); found != "" {
			name = found
		}
	}
	cmd := exec.CommandContext(ctx, name, plan.Args[1:]...)
	cmd.Dir = plan.Dir
	cmd.Env = append(os.Environ(), "PATH="+toolPath(), "AGENT_HUB_INTERNAL=1")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	run := workspaceRun{workspacePlan: *plan}
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			fail(w, http.StatusBadGateway, "could not run it: "+err.Error())
			return
		}
		run.Exit = ee.ExitCode()
	}
	text := out.String()
	run.Output = tail(text, 8000)
	run.UpdatedAt = task.UpdatedAt
	if run.Exit == 0 {
		run.Folder, run.Verified = madeFolder(text, plan.Dir)
		if run.Folder != "" {
			// The page may be gone by now; the note still goes in, but only
			// onto the task as it was, ahead of what it said.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
			defer cancel()
			note := "Workspace ready at " + run.Folder + "."
			if task.Note != "" {
				note += " " + task.Note
			}
			// Never cut what someone wrote: a note too long to carry the
			// folder keeps its words, and the folder is in this answer.
			if run.Verified {
				// Start work opens only this, never a folder an edit named.
				a.Projects.SetCheckout(ctx, task.ID, run.Folder)
			}
			if utf8.RuneCountInString(note) <= 2000 {
				if got, err := a.Projects.UpdateTask(ctx, task.ID, projects.TaskInput{Note: &note, UpdatedAt: &task.UpdatedAt}, "manager"); err == nil {
					run.UpdatedAt = got.UpdatedAt
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, run)
}

// toolPath is PATH with the usual tool folders, which a service started by
// launchd does not have.
func toolPath() string {
	home, _ := os.UserHomeDir()
	extra := []string{"/opt/homebrew/bin", "/usr/local/bin", filepath.Join(home, ".local/bin")}
	return strings.Join(append(extra, os.Getenv("PATH")), ":")
}

// lookTool finds a bare command name in toolPath.
func lookTool(name string) string {
	for _, dir := range filepath.SplitList(toolPath()) {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

var worktreeLine = regexp.MustCompile(`(?mi)^[ \t]*worktree[ \t]*:?[ \t]*(/\S+)`)

var pathRe = regexp.MustCompile(`/[^\s'"` + "`" + `,;:()]+`)

// madeFolder is the last folder the output names that exists, other than
// where it ran: setup scripts print the checkout they made.
func madeFolder(output, dir string) (string, bool) {
	// A "Worktree: /path" line says it outright.
	if m := worktreeLine.FindAllStringSubmatch(output, -1); len(m) > 0 {
		p := filepath.Clean(m[len(m)-1][1])
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			return p, true
		}
	}
	found := ""
	for _, p := range pathRe.FindAllString(output, -1) {
		p = filepath.Clean(strings.TrimRight(p, "."))
		if p == filepath.Clean(dir) {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			found = p
		}
	}
	return found, false
}
