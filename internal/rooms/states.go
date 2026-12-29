package rooms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// States say where a message stands and what a member is doing, without
// a message: they wake no one and use none of the leash.

// Message states with a meaning agent-hub acts on or shows in colour; any
// other short text is the member's own.
const (
	NeedsApproval    = "needs approval" // waits for the manager, like a question
	Approved         = "approved"       // the manager approved it
	ChangesRequested = "changes requested"
)

// KnownStates are the ones the room shows in colour.
var KnownStates = []string{NeedsApproval, Approved, ChangesRequested, "in progress", "ready", "blocked", "done"}

const (
	maxState  = 40
	maxStatus = 80
)

// SetState sets where a message stands; empty clears it. Its author, the
// member who picked it, or the manager may. needs approval puts it on the
// manager's list and tells the manager; approved and changes requested are
// the manager's to give, with a mark.
func (s *Store) SetState(ctx context.Context, room, by string, message int64, state string) (*Message, error) {
	state = strings.ToLower(strings.Join(strings.Fields(state), " "))
	if utf8.RuneCountInString(state) > maxState {
		return nil, fmt.Errorf("%w: a state is at most %d characters; say more in a message", ErrInvalid, maxState)
	}
	if by != "manager" && (state == Approved || state == ChangesRequested) {
		return nil, fmt.Errorf("%w: %s is the manager's to give", ErrInvalid, state)
	}
	s.writes.Lock()
	r, err := s.Get(ctx, room)
	if err == nil && r.Status != "open" {
		err = fmt.Errorf("%w: the room is archived", ErrInvalid)
	}
	var m Message
	if err == nil {
		err = s.db.QueryRowContext(ctx, `SELECT id, room, author, to_whom, kind, body, created_at, reply_to, state, state_by FROM room_messages WHERE room = ? AND id = ?`, room, message).
			Scan(&m.ID, &m.Room, &m.Author, &m.To, &m.Kind, &m.Body, &m.CreatedAt, &m.ReplyTo, &m.State, &m.StateBy)
		if errors.Is(err, sql.ErrNoRows) {
			err = fmt.Errorf("%w: no message #%d in the room", ErrNotFound, message)
		}
	}
	if err == nil && m.Author == "agent-hub" {
		err = fmt.Errorf("%w: #%d is agent-hub's notice", ErrInvalid, m.ID)
	}
	if err == nil && by != "manager" && !strings.EqualFold(m.Author, by) && !strings.EqualFold(s.picker(ctx, room, m.ID), by) {
		err = fmt.Errorf("%w: #%d is %s's; its author, whoever picked it, or the manager sets its state", ErrInvalid, m.ID, m.Author)
	}
	if err == nil && state == NeedsApproval && m.Author == "manager" {
		err = fmt.Errorf("%w: the manager's own message needs no approval", ErrInvalid)
	}
	if err == nil && state == NeedsApproval && m.Kind == "question" && m.To == "manager" {
		err = fmt.Errorf("%w: #%d is a question to the manager, which already waits for an answer", ErrInvalid, m.ID)
	}
	if err != nil {
		s.writes.Unlock()
		return nil, err
	}
	// The manager settling an approval decides it, the same way the buttons do.
	if by == "manager" && m.State == NeedsApproval && state != NeedsApproval {
		_, err := s.decide(ctx, room, &m, state, "")
		s.writes.Unlock()
		if err != nil {
			return nil, err
		}
		return s.marked(ctx, m)
	}
	changed := m.State != state
	if changed {
		if _, err := s.db.ExecContext(ctx, `UPDATE room_messages SET state = ?, state_by = ? WHERE room = ? AND id = ?`, state, by, room, m.ID); err != nil {
			s.writes.Unlock()
			return nil, err
		}
		m.State, m.StateBy = state, by
		s.publish("room.marked", room, "", by)
	}
	s.writes.Unlock()
	if changed && state == NeedsApproval {
		s.alertMessage(Urgent, room, by+" needs your approval", fmt.Sprintf("#%d: %s", m.ID, m.Body), m.ID)
	}
	return s.marked(ctx, m)
}

// SetStatus says what a member is doing, in a line; empty clears it.
func (s *Store) SetStatus(ctx context.Context, room, name, status string) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	if err := setStatus(ctx, s.db, room, name, status); err != nil {
		return err
	}
	s.publish("room.updated", room, "", name)
	return nil
}

func setStatus(ctx context.Context, db execer, room, name, status string) error {
	status = strings.Join(strings.Fields(status), " ")
	if utf8.RuneCountInString(status) > maxStatus {
		return fmt.Errorf("%w: a status is at most %d characters", ErrInvalid, maxStatus)
	}
	res, err := db.ExecContext(ctx, `UPDATE room_members SET status = ? WHERE room = ? AND name = ? AND left_at IS NULL`, status, room, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s is not in the room", ErrInvalid, name)
	}
	return nil
}

// decisions are the manager's marks that settle an approval.
var decisions = map[string]string{"approve": Approved, "agree": Approved, "disagree": ChangesRequested, "unclear": ChangesRequested}

// decide settles a message waiting for approval: it takes the new state and
// tells its author and whoever asked for the approval. It reports whether
// the message was still waiting. The caller holds s.writes.
func (s *Store) decide(ctx context.Context, room string, m *Message, state, note string) (bool, error) {
	// Who hears it: the author and whoever asked, if still in the room.
	r, err := s.Get(ctx, room)
	if err != nil {
		return false, err
	}
	asker := m.StateBy
	to := []string{m.Author}
	if asker != "" && asker != "manager" && !strings.EqualFold(asker, m.Author) {
		to = append(to, asker)
	}
	var in []string
	for _, n := range to {
		for _, x := range r.Members {
			if x.In() && strings.EqualFold(x.Name, n) {
				in = append(in, x.Name)
			}
		}
	}
	// An approved tool call runs when its agent repeats it: say so.
	if state == Approved && note == "" {
		var call int
		s.db.QueryRowContext(ctx, `SELECT count(*) FROM tool_approvals WHERE room = ? AND message = ?`, room, m.ID).Scan(&call)
		if call > 0 {
			note = "Call call_tool again with exactly the same server, tool and arguments: it runs once."
		}
	}
	// The decision and its notice are stored together or not at all, and
	// nobody is told before both are.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE room_messages SET state = ?, state_by = 'manager' WHERE room = ? AND id = ? AND state = ?`, state, room, m.ID, NeedsApproval)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if err := decideFollowUp(ctx, tx, m, r.Folder, state); err != nil {
		return false, err
	}
	var notice *Message
	if len(in) > 0 {
		if notice, err = writeMessage(ctx, tx, room, "agent-hub", strings.Join(in, ","), "message", decisionLine(m.ID, state, note), 0); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	m.State, m.StateBy = state, "manager"
	s.publish("room.marked", room, "", "manager")
	if notice != nil {
		s.announce(ctx, notice)
	}
	return true, nil
}

// decisionLine is the notice of the manager's decision on #id.
func decisionLine(id int64, state, note string) string {
	body := map[string]string{Approved: "The manager approved #%d.", ChangesRequested: "The manager asked for changes to #%d."}[state]
	if body == "" {
		body = "The manager set #%d to " + state + "."
		if state == "" {
			body = "The manager cleared the approval on #%d."
		}
	}
	body = fmt.Sprintf(body, id)
	if note != "" {
		body += " " + note
	}
	return body
}
