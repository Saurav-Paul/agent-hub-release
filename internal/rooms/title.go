package rooms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

func roomTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" || utf8.RuneCountInString(title) > 80 {
		return "", fmt.Errorf("%w: a room title must be 1 to 80 characters", ErrInvalid)
	}
	return title, nil
}

// SetTitle gives the manager the final say, including when they confirm the
// existing title without changing its text.
func (s *Store) SetTitle(ctx context.Context, room, by, title string) error {
	_, err := s.SetTitleAndStatus(ctx, room, by, title, nil)
	return err
}

// SetTitleAndStatus applies a room_state rename and optional status together.
// A rejected rename or status must not leave the other change behind.
func (s *Store) SetTitleAndStatus(ctx context.Context, room, by, title string, status *string) (string, error) {
	title, err := roomTitle(title)
	if err != nil {
		return "", err
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var old, owner string
	err = tx.QueryRowContext(ctx, `SELECT title,title_by FROM rooms WHERE id=? AND kind!='assistant'`, room).Scan(&old, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	who := "The manager"
	if by != "manager" {
		if owner == "manager" {
			return "", fmt.Errorf("%w: the manager named this room; ask them to rename it", ErrInvalid)
		}
		// Membership may have ended since the caller checked the agent kind.
		err = tx.QueryRowContext(ctx, `SELECT name FROM room_members WHERE room=? AND name=? COLLATE NOCASE AND left_at IS NULL`, room, by).Scan(&who)
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: %s is not in the room", ErrInvalid, by)
		}
		if err != nil {
			return "", err
		}
		by = who
	}
	if status != nil {
		if err := setStatus(ctx, tx, room, by, *status); err != nil {
			return "", err
		}
	}
	if old != title || by == "manager" {
		if _, err := tx.ExecContext(ctx, `UPDATE rooms SET title=?, title_by=? WHERE id=?`, title, by, room); err != nil {
			return "", err
		}
	}
	var notice string
	if old != title {
		notice = fmt.Sprintf("%s renamed the room to %q.", who, title)
		if _, err := writeMessage(ctx, tx, room, "agent-hub", "all", "message", notice, 0); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	if notice != "" {
		// Like notice(), refresh the room without announcing a new turn.
		s.publish("room.message", room, notice, "agent-hub")
	} else if status != nil || owner != by && by == "manager" {
		s.publish("room.updated", room, "", by)
	}
	return title, nil
}
