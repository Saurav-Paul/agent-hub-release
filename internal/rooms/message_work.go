package rooms

import (
	"context"
	"strconv"
	"time"
)

// The nudged cursor moves on the next turn. Keep just the association
// needed to tell an earlier silent stop from a message nobody took.
const workSchema = `
CREATE TABLE IF NOT EXISTS room_message_wakes (
 room TEXT NOT NULL,
 member TEXT NOT NULL COLLATE NOCASE,
 message INTEGER NOT NULL,
 PRIMARY KEY (room,member,message)
);`

type MessageWork struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type workTurn struct {
	message int64
	started time.Time
}

// A successful pane wake or a registered process, never a read receipt.
func (s *Store) startWork(ctx context.Context, room, name string, message int64) {
	if message == 0 {
		return
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO room_message_wakes(room,member,message)
 SELECT room,?,id FROM room_messages WHERE room=? AND id=?`, name, room, message)
	if err == nil {
		s.activeWork.Store(key(room, name), workTurn{message, time.Now()})
	}
}

func (s *Store) endWork(room, name string, message int64) {
	k := key(room, name)
	if item, ok := s.activeWork.Load(k); ok && item.(workTurn).message == message {
		s.activeWork.CompareAndDelete(k, item)
	}
}

// Allow for the two-second cache while a pane transitions out of idle.
// Discard the turn when it stops so unrelated activity cannot revive it.
func (s *Store) observeWork(room string, m Member) int64 {
	k := key(room, m.Name)
	item, ok := s.activeWork.Load(k)
	if !ok {
		return 0
	}
	turn := item.(workTurn)
	elapsed := time.Since(turn.started)
	if (m.State == "idle" && elapsed >= 3*time.Second) || (m.State == "" && elapsed >= TurnTimeout) {
		if s.activeWork.CompareAndDelete(k, turn) {
			s.publish("room.updated", room, "", m.Name)
		}
		return 0
	}
	return turn.message
}

// ShowWork is for the manager's room detail, after ShowPresence. Live
// activity is process-local, so a restart never leaves a spinner behind.
func (s *Store) ShowWork(ctx context.Context, r *Room) error {
	active := make(map[string]int64)
	for _, m := range r.Members {
		if m.In() && r.Status == "open" {
			k := key(r.ID, m.Name)
			active[k] = s.observeWork(r.ID, m)
		}
	}
	// Replies to a reply are stored against the thread root. An agent's
	// earlier post in that thread must not answer a later wake.
	rows, err := s.db.QueryContext(ctx, `
 WITH replies AS (
   SELECT reply_to AS root,author AS member,max(id) AS last
   FROM room_messages WHERE room=?1 AND reply_to>0 AND author NOT IN ('manager','agent-hub')
   GROUP BY reply_to,author
 ), finished AS (
   SELECT reply_to AS root,author AS member,max(id) AS last
   FROM room_messages WHERE room=?1 AND reply_to>0 AND kind='done' AND author NOT IN ('manager','agent-hub')
   GROUP BY reply_to,author
 ), candidates AS (
   SELECT message,member,'wake' AS source FROM room_message_wakes WHERE room=?1
   UNION ALL SELECT message,member,mark FROM room_marks WHERE room=?1 AND mark IN ('pick','done') AND member!='manager'
   UNION ALL SELECT root,member,'reply' FROM replies
 )
 SELECT c.message,c.member,max(c.source='done' OR coalesce(f.last>m.id,0)),coalesce(p.last>m.id,0)
 FROM candidates c JOIN room_messages m ON m.room=?1 AND m.id=c.message
 LEFT JOIN replies p ON p.root=CASE WHEN m.reply_to>0 THEN m.reply_to ELSE m.id END AND p.member=c.member
 LEFT JOIN finished f ON f.root=CASE WHEN m.reply_to>0 THEN m.reply_to ELSE m.id END AND f.member=c.member
 LEFT JOIN room_marks picker ON picker.room=?1 AND picker.message=c.message AND picker.mark='pick'
 WHERE m.author!=c.member AND (m.author!='manager' OR m.to_whom!='all' OR picker.member IS NULL OR picker.member=c.member)
 GROUP BY c.message,c.member ORDER BY c.message,c.member`, r.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	r.Work = make(map[string][]MessageWork)
	for rows.Next() {
		var id int64
		var w MessageWork
		var done, replied bool
		if err := rows.Scan(&id, &w.Name, &done, &replied); err != nil {
			return err
		}
		k := key(r.ID, w.Name)
		switch {
		case done:
			w.State = "done"
		case replied:
			w.State = "replied"
		case active[k] == id:
			w.State = "working"
		default:
			w.State = "stopped"
		}
		message := strconv.FormatInt(id, 10)
		r.Work[message] = append(r.Work[message], w)
	}
	return rows.Err()
}
