package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
)

func (a *API) registerProjects(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		list, err := a.Projects.Projects(r.Context())
		projectRespond(w, http.StatusOK, list, nil, err)
	})
	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		var in projects.Project
		if !decode(w, r, &in) {
			return
		}
		p, err := a.Projects.SaveProject(r.Context(), in, true, "manager")
		projectRespond(w, http.StatusCreated, p, nil, err)
	})
	mux.HandleFunc("GET /api/projects/{slug}", func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Projects.Project(r.Context(), r.PathValue("slug"))
		projectRespond(w, http.StatusOK, p, nil, err)
	})
	mux.HandleFunc("PUT /api/projects/{slug}", func(w http.ResponseWriter, r *http.Request) {
		var in projects.Project
		if !decode(w, r, &in) {
			return
		}
		in.Slug = r.PathValue("slug")
		p, err := a.Projects.SaveProject(r.Context(), in, false, "manager")
		projectRespond(w, http.StatusOK, p, p, err)
	})
	mux.HandleFunc("GET /api/projects/{slug}/tasks", func(w http.ResponseWriter, r *http.Request) {
		var statuses []string
		if v := r.URL.Query().Get("status"); v != "" {
			statuses = strings.Split(v, ",")
		}
		list, err := a.Projects.Tasks(r.Context(), r.PathValue("slug"), statuses...)
		projectRespond(w, http.StatusOK, list, nil, err)
	})
	mux.HandleFunc("POST /api/projects/{slug}/tasks", func(w http.ResponseWriter, r *http.Request) {
		var in projects.TaskInput
		if !decode(w, r, &in) {
			return
		}
		t, dup, err := a.Projects.AddTask(r.Context(), r.PathValue("slug"), in, "manager", "")
		if err == nil && dup {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "already on the board as #" + strconv.FormatInt(t.ID, 10), "current": t})
			return
		}
		projectRespond(w, http.StatusCreated, t, nil, err)
	})
	mux.HandleFunc("PATCH /api/project-tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			fail(w, http.StatusBadRequest, "bad task id")
			return
		}
		var in projects.TaskInput
		if !decode(w, r, &in) {
			return
		}
		t, err := a.Projects.UpdateTask(r.Context(), id, in, "manager")
		projectRespond(w, http.StatusOK, t, t, err)
	})
	mux.HandleFunc("GET /api/project-tasks/{id}/ticket", a.taskTicket)
	a.registerWorkspace(mux)
	a.registerTicketFeed(mux)
	a.registerStartWork(mux)
}

// Ticket is what the tracker says about a task's ticket.
type Ticket struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Priority string `json:"priority,omitempty"`
	Assignee string `json:"assignee,omitempty"`
	Branch   string `json:"branch,omitempty"`
}

// ticketServer is the gateway server that knows the tickets.
const ticketServer = "taskdock"

var ticketCache = struct {
	sync.Mutex
	at  map[string]time.Time
	got map[string]Ticket
}{at: map[string]time.Time{}, got: map[string]Ticket{}}

// taskTicket looks a task's ticket up in taskdock through the gateway,
// keeping an answer two minutes so an open task does not call it often.
func (a *API) taskTicket(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad task id")
		return
	}
	t, err := a.Projects.Task(r.Context(), id)
	if err != nil {
		projectRespond(w, http.StatusOK, nil, nil, err)
		return
	}
	if t.Ticket == "" {
		fail(w, http.StatusNotFound, "the task has no ticket")
		return
	}
	got, err := a.lookupTicket(r.Context(), t.Ticket)
	if err != nil {
		var te ticketErr
		if errors.As(err, &te) {
			fail(w, te.code, err.Error())
			return
		}
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, got)
}

type ticketErr struct {
	code int
	msg  string
}

func (e ticketErr) Error() string { return e.msg }

// lookupTicket asks taskdock about a ticket, keeping an answer two minutes.
func (a *API) lookupTicket(ctx context.Context, key string) (Ticket, error) {
	if a.ticketLookup != nil {
		return a.ticketLookup(ctx, key)
	}
	ticketCache.Lock()
	got, fresh := ticketCache.got[key], time.Since(ticketCache.at[key]) < 2*time.Minute
	ticketCache.Unlock()
	if fresh {
		return got, nil
	}
	if a.Gateway == nil {
		return Ticket{}, ticketErr{http.StatusServiceUnavailable, "no gateway to reach " + ticketServer}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := a.Gateway.Call(ctx, ticketServer, "taskdock_get_issue", map[string]any{"key": key})
	if err != nil {
		return Ticket{}, ticketErr{http.StatusBadGateway, ticketServer + ": " + err.Error()}
	}
	var text string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if res.IsError {
		return Ticket{}, ticketErr{http.StatusBadGateway, ticketServer + ": " + text}
	}
	got = parseTicket(text)
	if !strings.EqualFold(got.Key, key) {
		return Ticket{}, ticketErr{http.StatusBadGateway, ticketServer + ": unreadable answer"}
	}
	ticketCache.Lock()
	ticketCache.got[key], ticketCache.at[key] = got, time.Now()
	ticketCache.Unlock()
	return got, nil
}

// projectRespond answers a projects call; a conflict carries what is
// there now, so the page can show it.
func projectRespond(w http.ResponseWriter, ok int, v, current any, err error) {
	switch {
	case err == nil:
		writeJSON(w, ok, v)
	case errors.Is(err, projects.ErrConflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "current": current})
	case errors.Is(err, projects.ErrNotFound):
		fail(w, http.StatusNotFound, err.Error())
	case errors.Is(err, projects.ErrInvalid):
		fail(w, http.StatusBadRequest, err.Error())
	default:
		fail(w, http.StatusInternalServerError, err.Error())
	}
}

// roomOpen says whether a room is still open.
func (a *API) roomOpen(ctx context.Context) func(string) bool {
	return func(id string) bool {
		r, err := a.Rooms.Get(ctx, id)
		return err == nil && r.Status == "open"
	}
}

// showProjectTask puts the board task a room works on in its detail.
func (a *API) showProjectTask(ctx context.Context, room *rooms.Room) {
	if a.Projects == nil {
		return
	}
	if t, err := a.Projects.OfRoom(ctx, room.ID); err == nil && t != nil {
		room.ProjectTask = &rooms.TaskRef{ID: t.ID, Project: t.Project, Title: t.Title, Status: t.Status}
	}
}

var (
	ticketHead  = regexp.MustCompile(`(?m)^#[ \t]*\[([A-Za-z][A-Za-z0-9]*-[0-9]+)\][ \t]*(.*)$`)
	ticketField = regexp.MustCompile(`(?m)^-[ \t]*\*\*(Status|Priority|Assignee|Branch):\*\*[ \t]*([^|\n]*)`)
)

// parseTicket reads taskdock's answer: JSON, or the Markdown its
// get_issue gives (a "# [KEY] title" heading and "- **Status:** x" lines).
// Only the block above the first section counts: a description may hold
// look-alike lines of its own.
func parseTicket(text string) Ticket {
	var t Ticket
	if json.Unmarshal([]byte(text), &t) == nil && t.Key != "" {
		return t
	}
	t = Ticket{}
	head := text
	if i := strings.Index(text, "\n## "); i >= 0 {
		head = text[:i]
	}
	m := ticketHead.FindStringSubmatch(head)
	if m == nil {
		return t
	}
	t.Key, t.Title = m[1], strings.TrimSpace(m[2])
	for _, f := range ticketField.FindAllStringSubmatch(head, -1) {
		v := strings.TrimSpace(f[2])
		switch f[1] {
		case "Status":
			t.Status = v
		case "Priority":
			t.Priority = v
		case "Assignee":
			t.Assignee = v
		case "Branch":
			t.Branch = v
		}
	}
	return t
}
