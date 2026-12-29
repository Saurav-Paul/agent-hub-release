package rooms

import (
	"context"
	"fmt"
	"strings"
)

// TurnReview changes the policy, or decides one specific turn. The token
// prevents a stale page from approving a newer turn after a double click.
type TurnReview struct {
	Action  string `json:"action"` // enable, disable, approve, reject
	Pending string `json:"pending,omitempty"`
	Note    string `json:"note,omitempty"`
}

func (s *Store) ReviewTurn(ctx context.Context, room, name string, review TurnReview) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	m, err := s.member(ctx, room, name)
	if err != nil {
		return err
	}
	if !m.Headless || m.Access != "write" {
		return fmt.Errorf("%w: only write agents can pause for review", ErrInvalid)
	}
	if s.runner.Running(room, m.Name) {
		return fmt.Errorf("%w: wait for the turn to finish", ErrInvalid)
	}
	switch review.Action {
	case "enable", "disable":
		if m.PendingReview != "" {
			return fmt.Errorf("%w: review this turn first", ErrInvalid)
		}
		_, err = s.db.ExecContext(ctx, `UPDATE room_members SET review_turns=? WHERE room=? AND name=?`, review.Action == "enable", room, m.Name)
	case "approve", "reject":
		if m.PendingReview == "" || review.Pending != m.PendingReview {
			return fmt.Errorf("%w: this turn is no longer waiting for review", ErrInvalid)
		}
		err = s.decideTurn(ctx, room, m.Name, review)
	default:
		return fmt.Errorf("%w: choose enable, disable, approve or reject", ErrInvalid)
	}
	if err != nil {
		return err
	}
	s.publish("room.updated", room, "", "manager")
	return nil
}

// Store feedback and release the hold together. Approval leaves the
// agent asleep until there is work. A rejection is itself new work.
func (s *Store) decideTurn(ctx context.Context, room, name string, review TurnReview) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE room_members SET pending_review='' WHERE room=? AND name=?`, room, name); err != nil {
		return err
	}
	var body string
	if review.Action == "reject" {
		body = "Please revise your last turn. The manager requested changes."
		if note := strings.TrimSpace(review.Note); note != "" {
			body += "\n\n" + note
		}
		at := now()
		if _, err = tx.ExecContext(ctx, `INSERT INTO room_messages (room,author,to_whom,kind,body,created_at) VALUES (?, 'manager', ?, 'message', ?, ?)`, room, name, body, at); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE rooms SET updated_at=? WHERE id=?`, at, room); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if body != "" {
		s.publish("room.message", room, clip(body, 120), "manager")
	}
	return nil
}
