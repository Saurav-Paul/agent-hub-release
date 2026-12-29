package rooms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Threads keep a side conversation about one message out of the room's
// main line: a disagreement, a question about a plan, the back and forth
// of a review. A reply wakes the people in the thread, not the room.

// threadOf is the thread a message starts or belongs to: its first
// message's id.
func (s *Store) threadOf(ctx context.Context, room string, id int64) (int64, error) {
	var root int64
	var author, kind string
	err := s.db.QueryRowContext(ctx, `SELECT reply_to, author, kind FROM room_messages WHERE room = ? AND id = ?`, room, id).Scan(&root, &author, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: no message #%d in the room", ErrNotFound, id)
	}
	if err != nil {
		return 0, err
	}
	if root != 0 {
		return root, nil
	}
	if author == "agent-hub" && (kind == "joined" || kind == "left" || kind == "role") {
		return 0, fmt.Errorf("%w: #%d is agent-hub's notice; reply to a member's or the manager's message", ErrInvalid, id)
	}
	return id, nil
}

// inThread is who a reply is for by default: everyone in the thread but
// its author, who are still in the room. The manager sees every thread,
// so it is named only when nobody else is in it.
func (s *Store) inThread(ctx context.Context, r *Room, author string, root int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT author, to_whom FROM room_messages WHERE room = ?1 AND (id = ?2 OR reply_to = ?2) ORDER BY id`, r.ID, root)
	if err != nil {
		return nil, err
	}
	var seen []string
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n == "" || n == "all" || n == "agent-hub" || strings.EqualFold(n, author) {
			return
		}
		for _, x := range seen {
			if strings.EqualFold(x, n) {
				return
			}
		}
		seen = append(seen, n)
	}
	first := true
	for rows.Next() {
		var a, to string
		if err := rows.Scan(&a, &to); err != nil {
			rows.Close()
			return nil, err
		}
		add(a)
		if first {
			for _, n := range strings.Split(to, ",") {
				add(n) // whom the first message was for are in the thread too
			}
			first = false
		}
	}
	rows.Close()
	var out []string
	manager := false
	for _, n := range seen {
		if n == "manager" {
			manager = true
			continue
		}
		for _, m := range r.Members {
			if m.In() && strings.EqualFold(m.Name, n) {
				out = append(out, m.Name)
			}
		}
	}
	if len(out) == 0 && manager {
		return []string{"manager"}, nil
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: nobody else in this thread is in the room; say who the reply is for in to", ErrInvalid)
	}
	return out, nil
}

// Thread is a thread's first message and its replies, oldest first.
func (s *Store) Thread(ctx context.Context, room string, id int64) ([]Message, error) {
	root, err := s.threadOf(ctx, room, id)
	if err != nil {
		return nil, err
	}
	ms, err := scanMessages(s.db.QueryContext(ctx, `SELECT id, room, author, to_whom, kind, body, created_at, reply_to, state, state_by FROM room_messages
		WHERE room = ?1 AND (id = ?2 OR reply_to = ?2) ORDER BY id`, room, root))
	if err == nil {
		err = s.withMarks(ctx, room, ms)
	}
	return ms, err
}

// withReplies fills in how many replies each thread's first message has.
func (s *Store) withReplies(ctx context.Context, room string, ms []Message, lo, hi int64) error {
	rows, err := s.db.QueryContext(ctx, `SELECT reply_to, count(*) FROM room_messages WHERE room = ? AND reply_to BETWEEN ? AND ? GROUP BY reply_to`, room, lo, hi)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := map[int64]int{}
	for rows.Next() {
		var id int64
		var c int
		if err := rows.Scan(&id, &c); err != nil {
			return err
		}
		n[id] = c
	}
	for i := range ms {
		ms[i].Replies = n[ms[i].ID]
	}
	return rows.Err()
}
