package rooms

import (
	"context"
)

// InboxItem is one message in an open room that waits for the manager: a
// question to them that nobody answered yet, or a message waiting for their
// approval (a plan, a tool call, a follow-up). It is the same set the rooms'
// waiting counts are made of.
type InboxItem struct {
	Room      string `json:"room"`
	RoomTitle string `json:"room_title"`
	Message   int64  `json:"message"`
	Author    string `json:"author"`
	Kind      string `json:"kind"` // question or approval
	// What is to be approved, when it is an approval: plan (a message), tool
	// (an MCP call) or follow-up (a scheduled check).
	Asks      string `json:"asks,omitempty"`
	Body      string `json:"body"`
	Thread    int64  `json:"thread,omitempty"` // the thread's first message, when it is in one
	CreatedAt string `json:"created_at"`
}

const inboxBody = 600

// Inbox lists what waits for the manager in every open room, oldest first.
func (s *Store) Inbox(ctx context.Context) ([]InboxItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.title, q.id, q.author, q.body, q.reply_to, q.created_at,
 q.state = ?,
 EXISTS(SELECT 1 FROM tool_approvals t WHERE t.room = q.room AND t.message = q.id),
 EXISTS(SELECT 1 FROM room_followups f WHERE f.room = q.room AND f.proposal = q.id)
 FROM rooms r JOIN room_messages q ON q.room = r.id
 WHERE r.kind != 'assistant' AND r.status = 'open'
 AND ((`+waitingQuestion+`) OR q.state = ?)
 ORDER BY q.created_at, q.id`, NeedsApproval, NeedsApproval)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InboxItem{}
	for rows.Next() {
		var it InboxItem
		var approval, tool, followUp bool
		if err := rows.Scan(&it.Room, &it.RoomTitle, &it.Message, &it.Author, &it.Body, &it.Thread, &it.CreatedAt, &approval, &tool, &followUp); err != nil {
			return nil, err
		}
		it.Kind = "question"
		if approval {
			it.Kind, it.Asks = "approval", "plan"
			if tool {
				it.Asks = "tool"
			} else if followUp {
				it.Asks = "follow-up"
			}
		}
		it.Body = clip(it.Body, inboxBody)
		out = append(out, it)
	}
	return out, rows.Err()
}
