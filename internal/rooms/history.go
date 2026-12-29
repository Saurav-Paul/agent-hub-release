package rooms

import (
	"context"
	"fmt"
	"slices"
)

const inboxSize = 40

type History struct {
	Messages []Message `json:"messages"`
	Earlier  int       `json:"earlier"`
}

// History pages backwards from an exclusive message ID. It includes a
// member's own posts and never advances anyone's read receipt.
func (s *Store) History(ctx context.Context, room string, before int64, limit int) (*History, error) {
	if before < 0 || limit < 0 {
		return nil, fmt.Errorf("%w: before and limit cannot be negative", ErrInvalid)
	}
	if limit == 0 {
		limit = inboxSize
	}
	limit = min(limit, 100)
	ms, err := scanMessages(s.db.QueryContext(ctx, `
		SELECT id, room, author, to_whom, kind, body, created_at, reply_to, state, state_by FROM room_messages
		WHERE room = ? AND (? = 0 OR id < ?) ORDER BY id DESC LIMIT ?`, room, before, before, limit))
	if err != nil {
		return nil, err
	}
	slices.Reverse(ms)
	if err := s.withMarks(ctx, room, ms); err != nil {
		return nil, err
	}
	page := &History{Messages: ms}
	if len(ms) == limit {
		err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM room_messages WHERE room = ? AND id < ?`, room, ms[0].ID).Scan(&page.Earlier)
	}
	return page, err
}

// unreadPage snapshots the upper bound before fetching bodies. New posts
// must not be marked read if they arrive between the two queries. A
// member's own posts advance its cursor but don't use up its page.
func (s *Store) unreadPage(ctx context.Context, room string, me *Member) ([]Message, int64, int, error) {
	var last int64
	var count int
	err := s.db.QueryRowContext(ctx, `
		SELECT coalesce(max(id), 0), count(*) FILTER (WHERE author != ?)
		FROM room_messages WHERE room = ? AND id > ?`, me.Name, room, me.LastRead).Scan(&last, &count)
	if err != nil || count == 0 {
		return []Message{}, last, 0, err
	}
	ms, err := scanMessages(s.db.QueryContext(ctx, `
		SELECT id, room, author, to_whom, kind, body, created_at, reply_to, state, state_by FROM room_messages
		WHERE room = ? AND id > ? AND id <= ? AND author != ? ORDER BY id LIMIT ?`,
		room, me.LastRead, last, me.Name, inboxSize))
	if err != nil {
		return nil, 0, 0, err
	}
	if len(ms) < count {
		last = ms[len(ms)-1].ID
	}
	return ms, last, count - len(ms), nil
}
