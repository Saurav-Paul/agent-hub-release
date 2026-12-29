package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/projects"
)

type projectBoardIn struct {
	Project string `json:"project,omitempty" jsonschema:"the project's slug (project_list names them); omit for the project of your folder"`
	Status  string `json:"status,omitempty" jsonschema:"only these statuses, comma separated: suggested, todo, doing, review, done, dismissed; default the open ones"`
}

type projectTaskIn struct {
	Project  string  `json:"project,omitempty" jsonschema:"the project's slug; omit for the project of your folder"`
	ID       int64   `json:"id,omitempty" jsonschema:"a task to change; omit to suggest a new one"`
	Title    string  `json:"title,omitempty" jsonschema:"what is to be done, as a short imperative line; needed for a new task"`
	Details  string  `json:"details,omitempty" jsonschema:"Markdown: the context someone needs to pick it up later: why, where, links, who asked"`
	Due      string  `json:"due,omitempty" jsonschema:"a deadline the user gave, as YYYY-MM-DD; leave out when there is none, never invent one"`
	Priority string  `json:"priority,omitempty" jsonschema:"high or low; leave out for normal"`
	Status   string  `json:"status,omitempty" jsonschema:"for a new task: leave out to suggest it, todo when the user asked you to add it, doing when you have started on it. For your existing work, use doing to start, todo to put it back and done to finish from doing or review. Use review only when a check is needed. The manager accepts or dismisses suggestions."`
	Note     string  `json:"note,omitempty" jsonschema:"where it stands, in a line: what is done, what is left"`
	WaitsOn  []int64 `json:"waits_on,omitempty" jsonschema:"ids of tasks in the same project this one waits for; it shows as blocked until they are done"`
	Ticket   string  `json:"ticket,omitempty" jsonschema:"the tracker ticket the task is about, such as PRO-1234 from taskdock, when there is one"`
	As       string  `json:"as,omitempty" jsonschema:"your name, in a room; otherwise leave out"`
	Room     string  `json:"room,omitempty" jsonschema:"the room it came up in, if any"`
}

type projectSummaryIn struct {
	Project   string `json:"project,omitempty" jsonschema:"the project's slug; omit for the project of your folder"`
	Summary   string `json:"summary,omitempty" jsonschema:"Markdown: the new summary, in full; omit to read it"`
	UpdatedAt string `json:"updated_at,omitempty" jsonschema:"the updated_at you read it at; a summary changed since is refused, so read it again"`
}

type projectTaskOut struct {
	Task      *projects.Task `json:"task"`
	Duplicate bool           `json:"duplicate,omitempty" jsonschema:"it was on the board already: nothing new was added"`
}

func addProjectTools(s *mcp.Server, pairing *Pairing, here *place) {
	ps := pairing.Projects
	if ps == nil {
		return
	}
	// which is the project a call means: the one named, or the folder's.
	which := func(ctx context.Context, req *mcp.CallToolRequest, slug string) (string, error) {
		if slug != "" {
			if _, err := ps.Project(ctx, slug); err != nil {
				return "", err
			}
			return slug, nil
		}
		var ss *mcp.ServerSession
		if req != nil {
			ss = req.Session
		}
		all, err := ps.AllFor(ctx, here.folder(ctx, ss))
		if err != nil {
			return "", err
		}
		if len(all) > 1 {
			return "", fmt.Errorf("your folder holds several projects (%s); give project, the one the work is about", strings.Join(all, ", "))
		}
		got := ""
		if len(all) == 1 {
			got = all[0]
		}
		if got == "" {
			list, _ := ps.Projects(ctx)
			names := []string{}
			for _, p := range list {
				names = append(names, p.Slug)
			}
			return "", fmt.Errorf("your folder is in no project; give project, one of: %s", strings.Join(names, ", "))
		}
		return got, nil
	}

	mcp.AddTool(s, &mcp.Tool{
		Name:        "project_list",
		Annotations: readOnly,
		Description: "The user's projects (shop, blog, agent-hub…): each one's folders, summary and how many tasks its board has by status. Your folder's project is the one you work on unless the user says otherwise; when several projects share your folder, pick the one the work is about from their summaries.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, map[string]any, error) {
		list, err := ps.Projects(ctx)
		if err != nil {
			return nil, nil, err
		}
		var ss *mcp.ServerSession
		if req != nil {
			ss = req.Session
		}
		mine, _ := ps.AllFor(ctx, here.folder(ctx, ss))
		return nil, map[string]any{"projects": list, "your_projects": mine}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "project_board",
		Annotations: readOnly,
		Description: "A project's work board: its tasks, in order (suggested, todo, doing, review), with due dates and notes. Read it before suggesting a task, and when the user asks what is open.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in projectBoardIn) (*mcp.CallToolResult, map[string]any, error) {
		slug, err := which(ctx, req, in.Project)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		statuses := []string{projects.Suggested, projects.Todo, projects.Doing, projects.Review}
		if in.Status != "" {
			statuses = strings.Split(in.Status, ",")
			for i := range statuses {
				statuses[i] = strings.TrimSpace(statuses[i])
			}
		}
		list, err := ps.Tasks(ctx, slug, statuses...)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, map[string]any{"project": slug, "tasks": list}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "project_task",
		Description: "Put a task on a project's board, or move one you work on. Without id it adds a new task, with details enough to pick it up cold " +
			"and due only if the user gave a date. When the user asks you to add a task, add it with status todo; when you start working on " +
			"something that is not on the board, add it with status doing and keep it current. When work only came up in discussion and nobody " +
			"did it (a follow-up, an open case, a deadline), add it with status todo; leave status out to suggest it only when you doubt the " +
			"user wants it, and the user accepts or dismisses it. Tell the user in one line; do not ask first. A task already on the board is not added twice, nor is a dismissed one suggested again. With id, " +
			"move your task to doing when you start it, including a suggestion. Set done with a note when finished. Use review only if someone still needs to check the work.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in projectTaskIn) (*mcp.CallToolResult, *projectTaskOut, error) {
		by := strings.TrimSpace(in.As)
		if by == "" {
			by = clientName(req)
		}
		if strings.EqualFold(by, "manager") {
			return errorResult("you are not the manager; pass your own name in as"), nil, nil
		}
		opt := func(v string) *string {
			if v == "" {
				return nil
			}
			return &v
		}
		task := projects.TaskInput{Title: opt(in.Title), Details: opt(in.Details), Due: opt(in.Due), Priority: opt(in.Priority), Status: opt(in.Status), Note: opt(in.Note), Ticket: opt(in.Ticket)}
		if in.WaitsOn != nil {
			task.WaitsOn = &in.WaitsOn
		}
		if in.ID != 0 {
			if pairing.Headless {
				if err := ownTask(ctx, pairing, req, in); err != nil {
					return errorResult(err.Error()), nil, nil
				}
			}
			t, err := ps.UpdateTask(ctx, in.ID, task, by)
			if err != nil {
				return errorResult(err.Error()), nil, nil
			}
			return nil, &projectTaskOut{Task: t}, nil
		}
		if pairing.Headless && in.Status == projects.Doing {
			return errorResult("a headless room member adds tasks as todo, or leaves status out to suggest one it is unsure of"), nil, nil
		}
		slug, err := which(ctx, req, in.Project)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		t, dup, err := ps.AddTask(ctx, slug, task, by, in.Room)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, &projectTaskOut{Task: t, Duplicate: dup}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "project_summary",
		Description: "Read a project's summary, or replace it: what the project is, where it stands, what matters now. Keep it short and current; " +
			"update it when something about the project as a whole changes, not for each task.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in projectSummaryIn) (*mcp.CallToolResult, *projects.Project, error) {
		slug, err := which(ctx, req, in.Project)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		if in.Summary == "" {
			p, err := ps.Project(ctx, slug)
			if err != nil {
				return errorResult(err.Error()), nil, nil
			}
			return nil, p, nil
		}
		p, err := ps.SetSummary(ctx, slug, in.Summary, in.UpdatedAt, clientName(req))
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, p, nil
	})
}

// ownTask lets a headless member change a task only when it is a member
// of the room named and that room was started on the task.
func ownTask(ctx context.Context, pairing *Pairing, req *mcp.CallToolRequest, in projectTaskIn) error {
	if in.Room == "" || in.As == "" {
		return fmt.Errorf("give room and as: you change only the task your room was started on")
	}
	if (pairing.Room != "" && pairing.Room != in.Room) || (pairing.Member != "" && !strings.EqualFold(in.As, pairing.Member)) {
		return fmt.Errorf("use your own room and member name")
	}
	if pairing.Rooms == nil {
		return fmt.Errorf("rooms are off")
	}
	if _, err := pairing.Rooms.Member(ctx, in.Room, in.As, memberKind(req)); err != nil {
		return err
	}
	t, err := pairing.Projects.Task(ctx, in.ID)
	if err != nil {
		return err
	}
	if t.Room != in.Room {
		return fmt.Errorf("task #%d is not the one room %s was started on; suggest a new task instead", in.ID, in.Room)
	}
	return nil
}
