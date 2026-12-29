package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"agent-hub/internal/projects"
)

// TicketSync moves a todo or doing task to review once its taskdock
// ticket is done, so the board follows merged work without anyone
// touching it. The manager still confirms done.
func (a *API) TicketSync(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if a.Projects != nil {
			if n, err := a.importTickets(ctx); err != nil {
				log.Printf("tickets: import: %v", err)
			} else if n > 0 {
				log.Printf("tickets: suggested %d taskdock tickets", n)
			}
		}
		a.syncTickets(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *API) syncTickets(ctx context.Context) {
	if a.Projects == nil {
		return
	}
	tasks, err := a.Projects.Ticketed(ctx)
	if err != nil {
		log.Printf("tickets: %v", err)
		return
	}
	for _, task := range tasks {
		got, err := a.lookupTicket(ctx, task.Ticket)
		if err != nil {
			continue // taskdock away or the ticket unknown: try at the next tick
		}
		if !strings.EqualFold(got.Status, "done") {
			a.followBranch(ctx, task, got.Branch)
			continue
		}
		review, note := projects.Review, "Ticket "+task.Ticket+" is done in taskdock."
		// From where it was read: a task changed since is left for the next tick.
		in := projects.TaskInput{Status: &review, Note: withNote(note, task.Note), UpdatedAt: &task.UpdatedAt}
		if _, err := a.Projects.UpdateTask(ctx, task.ID, in, "taskdock"); err != nil && !errors.Is(err, projects.ErrConflict) {
			log.Printf("tickets: moving #%d to review: %v", task.ID, err)
		}
	}
}

// followBranch moves a task along with its ticket's branch: pushed or a
// pull request open takes a todo task to doing, and a merged pull request
// takes it to review. Never backwards, never to done.
func (a *API) followBranch(ctx context.Context, task projects.Task, branch string) {
	if branch == "" {
		return
	}
	p, err := a.Projects.Project(ctx, task.Project)
	if err != nil || len(p.Folders) == 0 {
		return
	}
	st, err := a.branchState(ctx, p.Folders[0], branch)
	if err != nil {
		log.Printf("tickets: branch of #%d: %v", task.ID, err)
		return
	}
	var status, event string
	switch {
	case st.PRState == "MERGED":
		status, event = projects.Review, fmt.Sprintf("PR #%d is merged.", st.PR)
	case task.Status != projects.Todo:
		return
	case st.PRState == "OPEN":
		status, event = projects.Doing, fmt.Sprintf("PR #%d is open.", st.PR)
	case st.Pushed && st.PRState == "":
		status, event = projects.Doing, "Branch "+branch+" is pushed."
	default:
		return
	}
	in := projects.TaskInput{Status: &status, Note: withNote(event, task.Note), UpdatedAt: &task.UpdatedAt}
	if _, err := a.Projects.UpdateTask(ctx, task.ID, in, "git"); err != nil && !errors.Is(err, projects.ErrConflict) {
		log.Printf("tickets: moving #%d with its branch: %v", task.ID, err)
	}
}
