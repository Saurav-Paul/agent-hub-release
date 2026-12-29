package rooms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Recovering a headless member whose last turn failed or that reached its
// cap: run it again, run it again on another model, or hand its task to
// someone else in the room.

// Recovery is what the manager asked for.
type Recovery struct {
	Action string `json:"action"` // retry, model or handoff
	Model  string `json:"model,omitempty"`
	To     string `json:"to,omitempty"` // handoff: the member who takes the task
	// Caps, when given, replace the member's before a retry, so a capped
	// member is raised and retried in one step.
	CostCap  *float64 `json:"cost_cap,omitempty"`
	TokenCap *int64   `json:"token_cap,omitempty"`
}

// Recover acts on a stuck headless member.
func (s *Store) Recover(ctx context.Context, room, name string, rc Recovery) error {
	m, err := s.headless(ctx, room, name)
	if err != nil {
		return err
	}
	r, err := s.Get(ctx, room)
	if err != nil {
		return err
	}
	if r.Status != "open" {
		return fmt.Errorf("%w: the room is closed; reopen it first", ErrInvalid)
	}
	if !m.In() {
		return fmt.Errorf("%w: %s has left the room; rejoin it instead", ErrInvalid, m.Name)
	}
	// Only a member that is stuck is recovered: its last turn failed or it
	// is at its cap, and no turn is running.
	if s.runner.Running(room, m.Name) {
		return fmt.Errorf("%w: %s has a turn running", ErrInvalid, m.Name)
	}
	if m.LastError == "" && !m.Capped {
		return fmt.Errorf("%w: %s is not stuck: its last turn did not fail and it is under its caps", ErrInvalid, m.Name)
	}
	switch rc.Action {
	case "handoff":
		return s.handOff(ctx, r, m, rc.To)
	case "retry", "model":
	default:
		return fmt.Errorf("%w: action is retry, model or handoff", ErrInvalid)
	}
	costCap, tokenCap := m.CostCap, m.TokenCap
	if rc.CostCap != nil {
		costCap = *rc.CostCap
	}
	if rc.TokenCap != nil {
		tokenCap = *rc.TokenCap
	}
	if costCap < 0 || tokenCap < 0 {
		return fmt.Errorf("%w: a cap cannot be negative", ErrInvalid)
	}
	model := m.Model
	if rc.Action == "model" {
		sp := HeadlessSpec{Kind: m.Kind, Access: m.Access, Model: rc.Model}
		if err := s.validateHeadless(ctx, &sp); err != nil {
			return err
		}
		if sp.Model == "" || sp.Model == m.Model {
			return fmt.Errorf("%w: pick a model other than the one it has", ErrInvalid)
		}
		model = sp.Model
	}
	// Caps, model and wake in one write, under the lock the runner takes to
	// start a turn: no turn can start between them on the old model, and a
	// member still over its caps is not woken.
	s.writes.Lock()
	var res sql.Result
	if s.runner.Running(room, m.Name) {
		err = fmt.Errorf("%w: %s has a turn running", ErrInvalid, m.Name)
	} else {
		res, err = s.db.ExecContext(ctx, `UPDATE room_members SET cost_cap = ?, token_cap = ?, model = ?, wake = 'retry'
			WHERE room = ? AND name = ? AND left_at IS NULL AND mode = 'headless'
				AND NOT (? > 0 AND cost >= ?) AND NOT (? > 0 AND tokens >= ?)`,
			costCap, tokenCap, model, room, m.Name, costCap, costCap, tokenCap, tokenCap)
	}
	s.writes.Unlock()
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s is at its cap; raise or clear the cap to retry", ErrInvalid, m.Name)
	}
	how := "try again"
	if model != m.Model {
		how = "try again on " + model
	}
	if costCap != m.CostCap || tokenCap != m.TokenCap {
		how = "try again with its cap raised"
		if model != m.Model {
			how = "try again on " + model + " with its cap raised"
		}
	}
	s.notice(ctx, room, "message", fmt.Sprintf("The manager asked %s to %s.", m.Name, how))
	s.publish("room.updated", room, "", "manager")
	return nil
}

// lastTask is the latest message for a member that it has not answered
// with a done.
func (s *Store) lastTask(ctx context.Context, room, name string) (author, body string, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT author, body FROM room_messages
		WHERE room = ? AND author NOT IN ('agent-hub') AND lower(author) != lower(?)
			AND kind NOT IN ('joined', 'left')
			AND (instr(',' || lower(to_whom) || ',', ',' || lower(?) || ',') > 0 OR (author = 'manager' AND to_whom = 'all'))
			AND id > coalesce((SELECT max(id) FROM room_messages WHERE room = ? AND lower(author) = lower(?) AND kind = 'done'), 0)
		ORDER BY id DESC LIMIT 1`, room, name, name, room, name).Scan(&author, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", fmt.Errorf("%w: %s has no unfinished task to hand over", ErrInvalid, name)
	}
	return author, body, err
}

func (s *Store) handOff(ctx context.Context, r *Room, from *Member, to string) error {
	to = strings.TrimSpace(to)
	var target *Member
	for i := range r.Members {
		if strings.EqualFold(r.Members[i].Name, to) && r.Members[i].In() {
			target = &r.Members[i]
		}
	}
	switch {
	case target == nil:
		return fmt.Errorf("%w: hand it to a member in the room", ErrInvalid)
	case strings.EqualFold(target.Name, from.Name):
		return fmt.Errorf("%w: hand it to someone else", ErrInvalid)
	}
	author, body, err := s.lastTask(ctx, r.ID, from.Name)
	if err != nil {
		return err
	}
	why := "could not finish it"
	switch {
	case from.Capped:
		why = "reached its cap"
	case from.LastError != "":
		why = "had its last turn fail"
	}
	if author == "manager" {
		author = "the manager"
	}
	quoted := "> " + strings.ReplaceAll(strings.TrimSpace(body), "\n", "\n> ")
	msg := fmt.Sprintf("Handing you %s's task, since it %s. It came from %s:\n\n%s", from.Name, why, author, quoted)
	_, err = s.Post(ctx, r.ID, "manager", []string{target.Name}, "", msg)
	return err
}
