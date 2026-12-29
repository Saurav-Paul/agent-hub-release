package api

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/projects"
	"agent-hub/internal/storage"
)

func TestTicketSyncMovesDoneTicketsToReview(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), projects.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ps := projects.New(db, nil)
	if err := ps.AddExamples(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	add := func(title, status, ticket string) *projects.Task {
		task, _, err := ps.AddTask(ctx, "shop", projects.TaskInput{Title: &title, Status: &status, Ticket: &ticket}, "manager", "")
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	done := add("Merged", projects.Doing, "PRO-1")
	open := add("Still open", projects.Todo, "PRO-2")
	away := add("Taskdock away", projects.Doing, "PRO-3")
	review := add("Already in review", projects.Review, "PRO-4")
	plain := add("No ticket", projects.Doing, "")
	status := map[string]string{"PRO-1": "done", "PRO-2": "in_progress", "PRO-4": "done"}
	a := &API{Projects: ps, ticketLookup: func(_ context.Context, key string) (Ticket, error) {
		if s, ok := status[key]; ok {
			return Ticket{Key: key, Status: s}, nil
		}
		return Ticket{}, errors.New("unreachable")
	}}
	a.syncTickets(ctx)
	for _, c := range []struct {
		task *projects.Task
		want string
	}{{done, projects.Review}, {open, projects.Todo}, {away, projects.Doing}, {review, projects.Review}, {plain, projects.Doing}} {
		got, _ := ps.Task(ctx, c.task.ID)
		if got.Status != c.want {
			t.Errorf("%s: %s, want %s", got.Title, got.Status, c.want)
		}
	}
	if got, _ := ps.Task(ctx, done.ID); got.Note != "Ticket PRO-1 is done in taskdock." {
		t.Errorf("note %q", got.Note)
	}
}

func TestTasksFollowTheirBranch(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), projects.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ps := projects.New(db, nil)
	if err := ps.AddExamples(ctx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	add := func(title, status, ticket, note string) *projects.Task {
		task, _, err := ps.AddTask(ctx, "shop", projects.TaskInput{Title: &title, Status: &status, Ticket: &ticket}, "manager", "")
		if err != nil {
			t.Fatal(err)
		}
		if note != "" {
			task, _ = ps.UpdateTask(ctx, task.ID, projects.TaskInput{Note: &note}, "manager")
		}
		return task
	}
	pushed := add("Pushed", projects.Todo, "PRO-1", "")
	open := add("PR open", projects.Todo, "PRO-2", "Started on the API.")
	merged := add("Merged", projects.Doing, "PRO-3", "")
	doingOpen := add("Doing, PR open", projects.Doing, "PRO-4", "")
	nothing := add("Not pushed", projects.Todo, "PRO-5", "")
	long := add("Long note", projects.Todo, "PRO-6", strings.Repeat("x", 1995))
	states := map[string]BranchState{
		"b1": {Pushed: true},
		"b2": {Pushed: true, PR: 12, PRState: "OPEN"},
		"b3": {Pushed: true, PR: 13, PRState: "MERGED"},
		"b4": {Pushed: true, PR: 14, PRState: "OPEN"},
		"b5": {},
		"b6": {Pushed: true, PR: 16, PRState: "OPEN"},
	}
	var dirs []string
	a := &API{Projects: ps,
		ticketLookup: func(_ context.Context, key string) (Ticket, error) {
			return Ticket{Key: key, Status: "in_progress", Branch: "b" + strings.TrimPrefix(key, "PRO-")}, nil
		},
		gitState: func(_ context.Context, dir, branch string) (BranchState, error) {
			dirs = append(dirs, dir)
			return states[branch], nil
		}}
	a.syncTickets(ctx)
	for _, c := range []struct {
		task       *projects.Task
		want, note string
	}{
		{pushed, projects.Doing, "Branch b1 is pushed."},
		{open, projects.Doing, "PR #12 is open. Started on the API."},
		{merged, projects.Review, "PR #13 is merged."},
		{doingOpen, projects.Doing, ""},
		{nothing, projects.Todo, ""},
		{long, projects.Doing, strings.Repeat("x", 1995)},
	} {
		got, _ := ps.Task(ctx, c.task.ID)
		if got.Status != c.want || got.Note != c.note {
			t.Errorf("%s: %s %q, want %s %q", got.Title, got.Status, got.Note, c.want, c.note)
		}
	}
	if len(dirs) == 0 || !strings.HasSuffix(dirs[0], "Developments/Work/shop") {
		t.Errorf("asked in %v", dirs)
	}
}
