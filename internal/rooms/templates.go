package rooms

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

const templateSchema = `
CREATE TABLE IF NOT EXISTS room_templates (
 id TEXT PRIMARY KEY,
 title TEXT NOT NULL,
 purpose TEXT NOT NULL,
 agents TEXT NOT NULL,
 task TEXT NOT NULL
);
`

// RoomTemplate deliberately excludes the project folder, identities and sessions.
// The manager reviews the team and chooses the folder each time it is used.
type RoomTemplate struct {
	ID          string        `json:"id,omitempty"`
	Title       string        `json:"title"`
	ManualTitle bool          `json:"manual_title,omitempty"` // creation only, never persisted on a reusable template
	Purpose     string        `json:"purpose"`
	Agents      []PresetAgent `json:"agents"`
	Task        string        `json:"task,omitempty"`
}

func (s *Store) Templates(ctx context.Context) ([]RoomTemplate, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,title,purpose,agents,task FROM room_templates ORDER BY title COLLATE NOCASE,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []RoomTemplate{}
	for rows.Next() {
		var t RoomTemplate
		var agents string
		if err := rows.Scan(&t.ID, &t.Title, &t.Purpose, &agents, &t.Task); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(agents), &t.Agents); err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

func (s *Store) SaveTemplate(ctx context.Context, t RoomTemplate) (*RoomTemplate, error) {
	t.Title, t.Purpose, t.Task = strings.TrimSpace(t.Title), strings.TrimSpace(t.Purpose), strings.TrimSpace(t.Task)
	if t.Title == "" || t.Purpose == "" {
		return nil, fmt.Errorf("%w: give the template a title and purpose", ErrInvalid)
	}
	panes, headless := split(t.Agents)
	specs, err := s.teamSpecs(ctx, nil, headless)
	if err != nil {
		return nil, err
	}
	// Pane agents first, as they open: the first is the pair's starter.
	t.Agents = make([]PresetAgent, 0, len(panes)+len(specs))
	for _, a := range panes {
		a, err := s.checkPane(ctx, a)
		if err != nil {
			return nil, err
		}
		t.Agents = append(t.Agents, a)
	}
	for _, a := range specs {
		t.Agents = append(t.Agents, PresetAgent{Kind: a.Kind, Role: a.Role, Access: a.Access, Model: a.Model, CostCap: a.CostCap, TokenCap: a.TokenCap})
	}
	data, err := json.Marshal(t.Agents)
	if err != nil {
		return nil, err
	}
	if t.ID == "" {
		t.ID = "template-" + random(8)
		_, err = s.db.ExecContext(ctx, "INSERT INTO room_templates (title,purpose,agents,task,id) VALUES (?,?,?,?,?)", t.Title, t.Purpose, string(data), t.Task, t.ID)
	} else {
		err = templateResult(s.db.ExecContext(ctx, "UPDATE room_templates SET title=?,purpose=?,agents=?,task=? WHERE id=?", t.Title, t.Purpose, string(data), t.Task, t.ID))
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) DeleteTemplate(ctx context.Context, id string) error {
	return templateResult(s.db.ExecContext(ctx, "DELETE FROM room_templates WHERE id=?", id))
}

func templateResult(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return fmt.Errorf("%w: no such room template", ErrNotFound)
	}
	return err
}

// CreateWithTeam takes the reviewed values, so changes to a saved template
// cannot silently grant write access between preview and creation.
func (s *Store) CreateWithTeam(ctx context.Context, t RoomTemplate, folder string) (*Room, error) {
	titleBy := ""
	if t.ManualTitle {
		titleBy = "manager"
	}
	if len(t.Agents) == 0 && strings.TrimSpace(t.Task) == "" {
		return s.create(ctx, "manager", t.Title, t.Purpose, folder, titleBy)
	}
	if err := usableFolder(folder); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	panes, headless := split(t.Agents)
	for i, a := range panes {
		a, err := s.checkPane(ctx, a)
		if err != nil {
			return nil, err
		}
		panes[i] = a
	}
	if len(panes) > 0 && s.Panes == nil {
		return nil, fmt.Errorf("%w: pane agents need the Herdr desktop app; make them headless or start the room from an agent with pair_start", ErrInvalid)
	}
	specs, err := s.teamSpecs(ctx, nil, headless)
	if err != nil {
		return nil, err
	}
	// Create inserts the room and then reads it back. Keep the ID for
	// cleanup even if the request is cancelled between those two steps.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bg := context.WithoutCancel(ctx)
	r, err := s.create(bg, "manager", t.Title, t.Purpose, folder, titleBy)
	if err != nil {
		return nil, err
	}
	// addPrepared activates the whole team as its last transaction. Before
	// that point no agent can run. Undo the new room even on cancellation.
	undo := func(err error) (*Room, error) { return nil, s.undoRoom(bg, r.ID, err) }
	// Pane agents open first, so that if one fails no headless agent has
	// started; undoing the room closes the panes that did open.
	task := t.Task
	if len(panes) > 0 {
		// With pane agents the task goes to the whole room, once, before
		// anyone can join, so a pane agent that joins quickly has it.
		if task = strings.TrimSpace(task); task != "" {
			if _, err := s.Post(bg, r.ID, "manager", nil, "", task); err != nil {
				return undo(err)
			}
		}
		task = ""
		if err := s.openPanes(bg, r, panes, s.Chat); err != nil {
			return undo(err)
		}
	}
	if len(specs) > 0 || len(panes) == 0 {
		if err := s.addPrepared(ctx, r.ID, specs, task); err != nil {
			return undo(err)
		}
	}
	return s.Get(bg, r.ID)
}
