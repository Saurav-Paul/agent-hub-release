package api

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/projects"
	"agent-hub/internal/storage"
)

func TestImportTicketsAsTodo(t *testing.T) {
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
	feed := func(slug string, f *projects.TicketFeed) {
		if _, err := ps.SetTicketFeed(ctx, slug, f); err != nil {
			t.Fatal(err)
		}
	}
	feed("shop", &projects.TicketFeed{Assignee: "alex", Project: "pro"})
	feed("agent-hub", &projects.TicketFeed{Assignee: "alex", Project: "AH"})
	feed("books", &projects.TicketFeed{Assignee: "alex", Project: "PRO", Repo: "acme/books", Labels: []string{"books"}})
	feed("studio", &projects.TicketFeed{Assignee: "Alex", Project: "PRO", Labels: []string{"Rental", "studio"}})
	if _, err := ps.SetTicketFeed(ctx, "books", &projects.TicketFeed{}); err == nil {
		t.Fatal("a feed without an assignee was kept")
	}

	list := []OpenTicket{
		{Key: "PRO-1", Project: "PRO", Title: "Books fix", Description: "Repo: `acme/books`.", Assignee: "alex", Status: "in_progress", Priority: "high", Labels: []string{"rental"}},
		{Key: "PRO-2", Project: "PRO", Title: "Rental tasks", Assignee: "alex", Status: "todo", Priority: "medium", Labels: []string{"rental"}},
		{Key: "PRO-3", Project: "PRO", Title: "Dashboard", Assignee: "alex", Status: "todo", Priority: "low", Labels: []string{"api"}},
		{Key: "PRO-4", Project: "PRO", Title: "Already here", Assignee: "alex", Status: "todo"},
		{Key: "PRO-5", Project: "PRO", Title: "Dismissed before", Assignee: "alex", Status: "todo"},
		{Key: "PRO-6", Project: "PRO", Title: "Someone else's", Assignee: "otto", Status: "todo"},
		// Same title as PRO-3, different ticket: its own task.
		{Key: "PRO-7", Project: "PRO", Title: "Dashboard", Assignee: "alex", Status: "todo"},
		// Mentions the repo in passing, and a longer repo name: not OY.
		// No rental label, but its title says so.
		{Key: "PRO-9", Project: "PRO", Title: "Chat: promote rental chat to task", Assignee: "alex", Status: "todo", Labels: []string{"ui"}},
		// "rentals" is not the word "rental".
		{Key: "PRO-10", Project: "PRO", Title: "Rentals overview", Assignee: "alex", Status: "todo"},
		// Another taskdock project: only the board that takes it.
		{Key: "AH-1", Project: "AH", Title: "Send to the server", Assignee: "alex", Status: "todo", Labels: []string{"rental"}},
		{Key: "PRO-8", Project: "PRO", Title: "Tools", Description: "Repo: `acme/books-tools`. Unlike acme/books.", Assignee: "alex", Status: "todo"},
	}
	asked := 0
	a := &API{Projects: ps, ticketList: func(_ context.Context, who string) ([]OpenTicket, error) {
		asked++
		if who != "alex" {
			t.Errorf("asked for %q", who)
		}
		return list, nil
	}}
	title, todo, key := "Mine already", projects.Todo, "PRO-4"
	ps.AddTask(ctx, "shop", projects.TaskInput{Title: &title, Status: &todo, Ticket: &key}, "manager", "")
	title2, key2, dismissed := "Gone", "PRO-5", projects.Dismissed
	gone, _, _ := ps.AddTask(ctx, "shop", projects.TaskInput{Title: &title2, Ticket: &key2}, "agent", "")
	ps.UpdateTask(ctx, gone.ID, projects.TaskInput{Status: &dismissed}, "manager")

	n, err := a.importTickets(ctx)
	if err != nil || n != 8 || asked != 1 {
		t.Fatalf("added %d, asked %d: %v", n, asked, err)
	}
	where := map[string]string{}
	for _, slug := range []string{"shop", "books", "studio", "agent-hub"} {
		tasks, _ := ps.Tasks(ctx, slug)
		for _, task := range tasks {
			if task.Source == "taskdock" {
				where[task.Ticket] = slug
				if task.Status != projects.Todo || task.SourceRef != task.Ticket {
					t.Errorf("%s: %+v", task.Ticket, task)
				}
				if task.Ticket == "PRO-1" && (task.Priority != "high" || !strings.Contains(task.Details, "From taskdock PRO-1 (in progress, high priority)")) {
					t.Errorf("PRO-1: %q %q", task.Priority, task.Details)
				}
			}
		}
	}
	if where["PRO-1"] != "books" || where["PRO-2"] != "studio" || where["PRO-3"] != "shop" || where["PRO-7"] != "shop" || where["PRO-8"] != "shop" || where["PRO-9"] != "studio" || where["PRO-10"] != "shop" || where["AH-1"] != "agent-hub" || len(where) != 8 {
		t.Fatalf("routed %v", where)
	}
	// The next tick adds nothing: each ticket is on a board already.
	if n, err := a.importTickets(ctx); err != nil || n != 0 {
		t.Fatalf("second import added %d: %v", n, err)
	}
}
