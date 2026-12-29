package rooms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// An allowlist at both the MCP server and agent CLIs. No room_post, project_task,
// file access, server edits, session control or manager decision tools.
var AssistantTools = []string{
	"get_docs", "search_knowledge", "get_note", "get_image", "get_memory",
	"room_list", "find_messages", "list_schedules", "digest", "project_list", "project_board",
	"list_servers", "describe_server", "call_tool", "navigate", "propose_action",
}

// Positive route list. No schemes, network paths, escapes, dot segments,
// arbitrary query strings, API paths or routes that launch tools.
var assistantRoute = regexp.MustCompile(`^/(docs(/[a-z0-9-]+(#[a-z0-9-]+)?)?|digest|system|hooks|settings(/(general|access|storage|alerts|mac|about))?|servers|activity|memory|agents|schedules|suggestions|graph|vault|rooms(/(room|pair)-[a-zA-Z0-9_-]+(#m-[0-9]+)?)?|projects(/[a-zA-Z0-9_-]+(\?task=[0-9]+)?)?|(notes|skills|subagents)(/[\pL\pN_-]+)?)$`)

func (a *Assistant) Navigate(ctx context.Context, path string) (*Message, error) {
	if !assistantRoute.MatchString(path) {
		return nil, fmt.Errorf("%w: choose an in-app page path", ErrInvalid)
	}
	return a.card(ctx, "navigate", path)
}

// These are data, never an arbitrary URL or a request supplied by the agent.
// Each proposal records exactly the values the manager can approve once.
type AssistantAction struct {
	Action  string `json:"action" jsonschema:"create_room, add_task, one_off or post_message"`
	Title   string `json:"title,omitempty" jsonschema:"title of a new room or board task"`
	Body    string `json:"body" jsonschema:"room purpose, task details, one-off instructions or exact message"`
	Folder  string `json:"folder,omitempty" jsonschema:"existing absolute folder for create_room or one_off"`
	Project string `json:"project,omitempty" jsonschema:"project slug for add_task"`
	Room    string `json:"room,omitempty" jsonschema:"target id for post_message"`
	ReplyTo int64  `json:"reply_to,omitempty" jsonschema:"message id for an optional thread reply"`
	Kind    string `json:"kind,omitempty" jsonschema:"assigned by Ask"`
	Model   string `json:"model,omitempty" jsonschema:"assigned by Ask"`
	At      string `json:"at,omitempty" jsonschema:"future RFC3339 timestamp with offset for one_off"`
}

func (a *Assistant) Propose(ctx context.Context, in AssistantAction) (*Message, error) {
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len(in.Body) > 24000 {
		return nil, fmt.Errorf("%w: provide the full body up to 24000 bytes", ErrInvalid)
	}
	valid := false
	p := AssistantAction{Action: in.Action, Body: in.Body}
	switch in.Action {
	case "create_room":
		p.Title, p.Folder = strings.TrimSpace(in.Title), in.Folder
		valid = p.Title != "" && filepath.IsAbs(p.Folder) && usableFolder(p.Folder) == nil
	case "one_off":
		// Bind the proposal to the actual turn, even if the manager changes
		// the defaults before confirming it. Ignore any model-supplied choice.
		if err := a.s.db.QueryRowContext(ctx, "SELECT kind,model FROM room_members WHERE room=? AND name=?", AssistantID, AssistantName).Scan(&p.Kind, &p.Model); err != nil {
			return nil, err
		}
		p.Folder, p.At = in.Folder, in.At
		t, err := time.Parse(time.RFC3339, p.At)
		valid = err == nil && t.After(a.clock()) && filepath.IsAbs(p.Folder) && usableFolder(p.Folder) == nil
	case "add_task":
		p.Title, p.Project = strings.TrimSpace(in.Title), strings.TrimSpace(in.Project)
		valid = p.Title != "" && p.Project != ""
	case "post_message":
		p.Room, p.ReplyTo = in.Room, in.ReplyTo
		r, err := a.s.Get(ctx, p.Room)
		valid = err == nil && p.Room != AssistantID && r.Status == "open" && p.ReplyTo >= 0
	}
	if !valid {
		return nil, fmt.Errorf("%w: check action, title, target, folder and time", ErrInvalid)
	}
	data, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return a.card(ctx, "proposal", string(data))
}

func (a *Assistant) card(ctx context.Context, kind, body string) (*Message, error) {
	a.s.writes.Lock()
	defer a.s.writes.Unlock()
	var trigger int64
	if err := a.s.db.QueryRowContext(ctx, `SELECT max(id) FROM room_messages WHERE room=? AND author='manager'
 AND id<=(SELECT prompted FROM room_members WHERE room=? AND name=?)`, AssistantID, AssistantID, AssistantName).Scan(&trigger); err != nil {
		return nil, err
	}
	return a.s.insertIn(ctx, AssistantID, "agent-hub", "manager", kind, body, trigger)
}

// Server approvals retain the room policy, exact-argument binding and
// single-use semantics. A stale card cannot override an earlier decision.
func (a *Assistant) DecideTool(ctx context.Context, id int64, approve bool) error {
	s := a.s
	s.writes.Lock()
	defer s.writes.Unlock()
	m := Message{Room: AssistantID, ID: id, Author: AssistantName, StateBy: AssistantName, State: NeedsApproval}
	var exists bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tool_approvals WHERE room=? AND message=? AND used=0)", AssistantID, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrInvalid
	}
	state := ChangesRequested
	if approve {
		state = Approved
	}
	ok, err := s.decide(ctx, AssistantID, &m, state, "")
	if err == nil && !ok {
		return ErrInvalid
	}
	return err
}

// Reserve before invoking an existing manager operation. A second tab or
// network retry cannot repeat it, even if the response never reaches the UI.
func (a *Assistant) Decide(ctx context.Context, id int64, confirm bool, run func(context.Context, AssistantAction) (string, error)) error {
	state := "cancelled"
	if confirm {
		state = "executing"
	}
	var raw string
	err := a.s.db.QueryRowContext(ctx, `UPDATE room_messages SET state=?,state_by='manager'
 WHERE room=? AND id=? AND kind='proposal' AND author='agent-hub' AND state='' RETURNING body`, state, AssistantID, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: proposal is missing or already handled", ErrInvalid)
	}
	if err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	note := "Cancelled"
	if confirm {
		var action AssistantAction
		err = json.Unmarshal([]byte(raw), &action)
		if err == nil && action.Action == "one_off" && (!isKind(action.Kind) || !a.installed(action.Kind)) {
			err = fmt.Errorf("%w: ask for a new proposal with an installed agent", ErrInvalid)
		}
		if err == nil {
			note, err = run(ctx, action)
		}
		state = "confirmed"
		if err != nil {
			state = "failed"
			note = "Action failed. " + err.Error()
		}
		if _, e := a.s.db.ExecContext(ctx, "UPDATE room_messages SET state=? WHERE room=? AND id=?", state, AssistantID, id); e != nil {
			return e
		}
	}
	_, e := a.s.insertIn(ctx, AssistantID, "agent-hub", "manager", "action_result", note, id)
	return errors.Join(err, e)
}
