package rooms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// A manager message always starts a new allowance, including messages
// sent by other manager actions. Retire the prompt in the same statement.
const limitSchema = `
CREATE TABLE IF NOT EXISTS room_limits (
 room TEXT PRIMARY KEY REFERENCES rooms(id) ON DELETE CASCADE,
 message INTEGER NOT NULL,
 waiters TEXT NOT NULL DEFAULT '',
 decision TEXT NOT NULL DEFAULT '',
 wrap_notice INTEGER NOT NULL DEFAULT 0
);
CREATE TRIGGER IF NOT EXISTS room_limit_reset AFTER INSERT ON room_messages
WHEN NEW.author='manager' AND EXISTS (SELECT 1 FROM room_limits WHERE room=NEW.room)
BEGIN
 UPDATE room_messages SET state='continued',state_by='manager'
 WHERE room=NEW.room AND id=(SELECT message FROM room_limits WHERE room=NEW.room) AND state='needs approval';
 DELETE FROM room_limits WHERE room=NEW.room;
END;
`

// A single outstanding prompt serves posts and reactions with reasons.
// Call with the write lock held, passing the author of a refused message.
func (s *Store) limitReached(ctx context.Context, r *Room, author string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	var decision, waiters string
	var prompt *Message
	err = tx.QueryRowContext(ctx, "SELECT message,decision,waiters FROM room_limits WHERE room=?", r.ID).Scan(&id, &decision, &waiters)
	if errors.Is(err, sql.ErrNoRows) {
		var topic string
		if err = tx.QueryRowContext(ctx, `SELECT body FROM room_messages WHERE room=? AND author NOT IN ('agent-hub','manager') AND to_whom!='manager' ORDER BY id DESC LIMIT 1`, r.ID).Scan(&topic); err != nil {
			return err
		}
		names := []string{}
		for _, m := range r.Members {
			if m.In() {
				names = append(names, m.Name)
			}
		}
		participants := "Members"
		if len(names) >= 2 {
			participants = strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
		}
		body := fmt.Sprintf("%s have exchanged %d messages since you last wrote. Continue?\n\nLast topic · %s", participants, r.Used, clip(oneLine(topic), 160))
		prompt, err = writeMessage(ctx, tx, r.ID, "agent-hub", "manager", "limit", body, 0)
		if err != nil {
			return err
		}
		id = prompt.ID
		if _, err = tx.ExecContext(ctx, "UPDATE room_messages SET state=?,state_by='agent-hub' WHERE id=?", NeedsApproval, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO room_limits(room,message) VALUES(?,?)", r.ID, id); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	switch decision {
	case "paused":
		return fmt.Errorf("%w: the manager paused this room at #%d. Stop until the manager writes", ErrInvalid, id)
	case "wrap up":
		return fmt.Errorf("%w: the manager chose wrap up at #%d. Leave one summary for the manager and stop", ErrInvalid, id)
	}
	if author != "" && !containsFold(strings.Split(waiters, ","), author) {
		waiters = strings.Trim(waiters+","+author, ",")
		if _, err = tx.ExecContext(ctx, "UPDATE room_limits SET waiters=? WHERE room=?", waiters, r.ID); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if prompt != nil {
		s.announce(ctx, prompt)
		s.alertManager(Urgent, r.ID, "Continue the room?", fmt.Sprintf("The members exchanged %d messages since you last wrote.", r.Used))
	}
	if author == "" {
		return nil
	}
	return fmt.Errorf("%w: waiting for the manager's decision on #%d. Stop here. You will be woken when work resumes", ErrInvalid, id)
}

// settleLimit is reached only from a manager mark. Continue is a real
// manager message. Wrap up wakes the blocked members for one last summary.
// Pause leaves wake cursors untouched until the manager writes again.
func (s *Store) settleLimit(ctx context.Context, r *Room, m Message, mark string) (*Message, error) {
	state := map[string]string{"approve": "continued", "disagree": "wrap up", "pause": "paused"}[mark]
	if state == "" || m.State != NeedsApproval {
		return nil, fmt.Errorf("%w: choose Continue, Wrap up or Pause on a pending message limit", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var names string
	if err = tx.QueryRowContext(ctx, "SELECT waiters FROM room_limits WHERE room=? AND message=? AND decision=''", r.ID, m.ID).Scan(&names); err != nil {
		return nil, err
	}
	var recipients []string
	for _, n := range strings.Split(names, ",") {
		for _, member := range r.Members {
			if member.In() && strings.EqualFold(member.Name, n) {
				recipients = append(recipients, member.Name)
			}
		}
	}
	if len(recipients) == 0 && r.Lead != "" {
		recipients = append(recipients, r.Lead)
	}
	to := strings.Join(recipients, ",")
	if to == "" {
		to = "all"
	}
	if _, err = tx.ExecContext(ctx, "UPDATE room_messages SET state=?,state_by='manager' WHERE room=? AND id=?", state, r.ID, m.ID); err != nil {
		return nil, err
	}
	var notice *Message
	var wake int64
	switch state {
	case "continued":
		notice, err = writeMessage(ctx, tx, r.ID, "manager", to, "message", fmt.Sprintf("Continue after #%d. Check for updates and retry any message that was refused.", m.ID), 0)
	case "wrap up":
		notice, err = writeMessage(ctx, tx, r.ID, "agent-hub", to, "message", fmt.Sprintf("The manager chose Wrap up on #%d. %s, summarize the work and anything left for the manager. Everyone stop after that summary.", m.ID, strings.Split(to, ",")[0]), 0)
		if err == nil {
			wake = notice.ID
		}
	}
	if err != nil {
		return nil, err
	}
	if state != "continued" {
		if _, err = tx.ExecContext(ctx, "UPDATE room_limits SET decision=?,wrap_notice=? WHERE room=?", state, wake, r.ID); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	m.State, m.StateBy = state, "manager"
	s.publish("room.marked", r.ID, "", "manager")
	if notice != nil {
		s.announce(ctx, notice)
	}
	return &m, nil
}

// Both a normal post and a reaction's explanation can use the last slot.
// The original post succeeded even if the notification fails. A refused
// retry also creates the prompt, so the room can still recover.
func (s *Store) postWithinLimit(ctx context.Context, r *Room, author, to, kind, body string, thread int64) (*Message, error) {
	m, err := s.insertIn(ctx, r.ID, author, to, kind, body, thread)
	if err == nil && author != "manager" && to != "manager" && r.Used+1 == r.Budget {
		r.Used++
		_ = s.limitReached(ctx, r, "")
	}
	return m, err
}
