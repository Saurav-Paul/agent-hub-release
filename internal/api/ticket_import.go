package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"agent-hub/internal/projects"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// OpenTicket is a taskdock ticket as its list answer gives it.
type OpenTicket struct {
	Key         string   `json:"key"`
	Project     string   `json:"project"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Priority    string   `json:"priority"`
	Assignee    string   `json:"assignee"`
	Branch      string   `json:"branch"`
	Labels      []string `json:"labels"`
}

// openTickets lists an assignee's open taskdock tickets.
func (a *API) openTickets(ctx context.Context, assignee string) ([]OpenTicket, error) {
	if a.ticketList != nil {
		return a.ticketList(ctx, assignee)
	}
	if a.Gateway == nil {
		return nil, errors.New("no gateway to reach " + ticketServer)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := a.Gateway.Call(ctx, ticketServer, "taskdock_list_issues", map[string]any{
		"assignee": assignee, "status": []string{"todo", "in_progress", "in_review"}, "limit": 200})
	if err != nil {
		return nil, err
	}
	var text string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if res.IsError {
		return nil, errors.New(ticketServer + ": " + text)
	}
	var list []OpenTicket
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		return nil, fmt.Errorf("%s: unreadable list: %w", ticketServer, err)
	}
	return list, nil
}

// importTickets suggests each open ticket of a board's feed that no board
// has yet. A ticket goes to the board whose feed fits it best: one naming
// its repo, then one with its label, then a catch-all. Only suggestions:
// the manager accepts or dismisses them, and a dismissed ticket stays so.
func (a *API) importTickets(ctx context.Context) (int, error) {
	boards, err := a.Projects.Projects(ctx)
	if err != nil {
		return 0, err
	}
	byAssignee := map[string][]projects.Project{}
	for _, p := range boards {
		if p.Tickets != nil {
			who := strings.ToLower(p.Tickets.Assignee)
			byAssignee[who] = append(byAssignee[who], p)
		}
	}
	added := 0
	for who, feeds := range byAssignee {
		list, err := a.openTickets(ctx, who)
		if err != nil {
			return added, err
		}
		for _, t := range list {
			if t.Key == "" || t.Title == "" {
				continue
			}
			best, slug := -1, ""
			for _, p := range feeds {
				if m := p.Tickets.Match(t.Project, t.Assignee, t.Title, t.Labels, t.Description); m > best {
					best, slug = m, p.Slug
				}
			}
			if slug == "" {
				continue
			}
			if known, err := a.Projects.TicketKnown(ctx, t.Key); err != nil || known {
				continue
			}
			in := ticketTask(t)
			if _, dup, err := a.Projects.AddTask(ctx, slug, in, "taskdock", t.Key); err != nil {
				log.Printf("tickets: importing %s: %v", t.Key, err)
			} else if !dup {
				added++
			}
		}
	}
	return added, nil
}

func ticketTask(t OpenTicket) projects.TaskInput {
	title := clipRunes(strings.TrimSpace(t.Title), 200)
	details := clipRunes(strings.TrimSpace(t.Description), 15000)
	details += fmt.Sprintf("\n\n_From taskdock %s (%s, %s priority)._", t.Key, strings.ReplaceAll(t.Status, "_", " "), orDash(t.Priority))
	key := t.Key
	// A ticket on the user's tracker is work they have: it goes on the
	// board as todo, not as a suggestion to accept first.
	todo := projects.Todo
	in := projects.TaskInput{Title: &title, Details: &details, Ticket: &key, Status: &todo}
	switch t.Priority {
	case "high", "urgent":
		high := "high"
		in.Priority = &high
	case "low":
		low := "low"
		in.Priority = &low
	}
	return in
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func orDash(s string) string {
	if s == "" {
		return "no"
	}
	return s
}

func (a *API) registerTicketFeed(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/projects/{slug}/tickets", func(w http.ResponseWriter, r *http.Request) {
		var in *projects.TicketFeed
		if !decode(w, r, &in) {
			return
		}
		p, err := a.Projects.SetTicketFeed(r.Context(), r.PathValue("slug"), in)
		projectRespond(w, http.StatusOK, p, nil, err)
	})
	// Put a task on another board. The manager's only; not in MCP.
	mux.HandleFunc("PUT /api/project-tasks/{id}/project", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			fail(w, http.StatusBadRequest, "bad task id")
			return
		}
		var in struct {
			Project   string `json:"project"`
			UpdatedAt string `json:"updated_at"`
		}
		if !decode(w, r, &in) {
			return
		}
		_, starting := startBusy.Load(id)
		_, settingUp := workspaceBusy.Load(id)
		if starting || settingUp {
			fail(w, http.StatusConflict, "work on this task is starting or its workspace is being set up; move it after")
			return
		}
		t, err := a.Projects.MoveTask(r.Context(), id, in.Project, in.UpdatedAt)
		projectRespond(w, http.StatusOK, t, t, err)
	})
	// Import now, rather than at the next hourly tick.
	mux.HandleFunc("POST /api/projects/tickets/import", func(w http.ResponseWriter, r *http.Request) {
		n, err := a.importTickets(r.Context())
		if err != nil {
			fail(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"added": n})
	})
}
