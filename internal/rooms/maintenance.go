package rooms

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"agent-hub/internal/storage"
)

// Keep the same recipient and thread matching as the room's waiting count.
const waitingQuestion = `q.to_whom = 'manager' AND q.kind = 'question'
		  AND NOT EXISTS (
		    SELECT 1 FROM room_messages a
		    WHERE a.room = q.room AND a.id > q.id AND (a.author = 'manager' OR a.kind = 'answer')
		      AND (a.to_whom = 'all' OR instr(',' || a.to_whom || ',', ',' || q.author || ',') > 0)
		      AND (a.reply_to = q.reply_to OR (q.reply_to = 0 AND a.reply_to = q.id))
		  )`

type Overdue struct{ ID, Title, Kind string }

// Overdue returns at most one alert per room and kind. Message text and
// tool arguments never leave the room in a system notification.
func (s *Store) Overdue(ctx context.Context, before time.Time) ([]Overdue, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT r.id,r.title,
 CASE WHEN q.state='needs approval' THEN 'approval' ELSE 'question' END
 FROM rooms r JOIN room_messages q ON q.room=r.id
 WHERE r.kind!='assistant' AND r.status='open' AND julianday(q.created_at)<julianday(?)
 AND ((`+waitingQuestion+`) OR (q.state='needs approval' AND EXISTS (
 SELECT 1 FROM tool_approvals t WHERE t.room=q.room AND t.message=q.id AND t.used=0)))`, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Overdue
	for rows.Next() {
		var v Overdue
		if err := rows.Scan(&v.ID, &v.Title, &v.Kind); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

const CleanupAge = 60 * 24 * time.Hour

type CleanupRoom struct {
	RoomBrief
	Messages int     `json:"messages"`
	Cost     float64 `json:"cost"`
}

type CleanupChoice struct {
	ID        string `json:"id"`
	UpdatedAt string `json:"updated_at"`
	Status    string `json:"status"`
}

type cleanupReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) CleanupRooms(ctx context.Context) ([]CleanupRoom, error) {
	return s.cleanupRooms(ctx, s.db, time.Now())
}

func (s *Store) cleanupRooms(ctx context.Context, db cleanupReader, now time.Time) ([]CleanupRoom, error) {
	// A rooms-only installation has neither project boards nor hosted terminals.
	var projects, terminals, settings bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='project_tasks'),
 EXISTS(SELECT 1 FROM sqlite_schema WHERE name='terminals'),
 EXISTS(SELECT 1 FROM sqlite_schema WHERE name='settings_written')`).Scan(&projects, &terminals, &settings); err != nil {
		return nil, err
	}
	filters := ""
	if settings {
		// The rooms the manager keeps (app-defaults keep_rooms), read in the
		// same transaction: a second connection would wait on this one. A
		// malformed setting fails the list rather than offering kept rooms.
		filters += ` AND r.id NOT IN (SELECT value FROM json_each(coalesce((SELECT json_extract(data,'$.keep_rooms')
 FROM settings_written WHERE target='agent-hub' AND part='app-defaults'),'[]')))`
	}
	if projects {
		filters += " AND NOT EXISTS (SELECT 1 FROM project_tasks p WHERE p.room=r.id OR p.source_ref=r.id)"
	}
	if terminals {
		filters += " AND NOT EXISTS (SELECT 1 FROM terminals t WHERE t.room=r.id AND t.ended_at IS NULL)"
	}
	rows, err := db.QueryContext(ctx, `WITH eligible AS (
 SELECT r.id,r.title,r.status,r.folder,
 max(r.updated_at,r.created_at,
 coalesce((SELECT max(created_at) FROM room_messages WHERE room=r.id),''),
 coalesce((SELECT max(updated_at) FROM room_tasks WHERE room=r.id),''),
 coalesce((SELECT max(at) FROM room_turn_log WHERE room=r.id),''),
 coalesce((SELECT max(created_at) FROM room_marks WHERE room=r.id),''),
 coalesce((SELECT max(coalesce(left_at,joined_at)) FROM room_members WHERE room=r.id),'')) AS last_at
 FROM rooms r WHERE r.kind!='assistant' AND r.status IN ('open','archived')
 AND julianday(r.updated_at)<julianday(?1)
 AND NOT EXISTS (SELECT 1 FROM room_followups f WHERE f.room=r.id OR f.run_room=r.id)
 AND NOT EXISTS (SELECT 1 FROM room_schedules s WHERE s.last_room=r.id)
 AND NOT EXISTS (SELECT 1 FROM room_schedule_runs s WHERE s.room=r.id)
 AND NOT EXISTS (SELECT 1 FROM room_schedule_history s WHERE s.room=r.id)
 AND NOT EXISTS (SELECT 1 FROM room_schedule_once s WHERE instr(s.task,r.id)>0)
 AND NOT EXISTS (SELECT 1 FROM room_schedules s JOIN room_templates t ON s.template_id=t.id WHERE instr(t.task,r.id)>0 OR instr(t.purpose,r.id)>0)
 AND NOT EXISTS (SELECT 1 FROM rooms other WHERE other.id<>r.id AND instr(other.task,r.id)>0)
 AND NOT EXISTS (SELECT 1 FROM room_members m WHERE m.room=r.id AND m.left_at IS NULL
 AND (m.wake!='' OR m.pending_review!='' OR (r.status='open' AND m.terminal!='')))
 AND NOT EXISTS (SELECT 1 FROM room_invites i WHERE i.room=r.id AND i.terminal!='' AND r.status='open')
 `+filters+`)
 SELECT id,title,status,folder,last_at,(SELECT count(*) FROM room_messages WHERE room=e.id),
 (SELECT coalesce(sum(cost),0) FROM room_members WHERE room=e.id)
 FROM eligible e WHERE julianday(last_at)<julianday(?1) ORDER BY last_at,id`, now.Add(-CleanupAge).UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []CleanupRoom{}
	for rows.Next() {
		var r CleanupRoom
		if err := rows.Scan(&r.ID, &r.Title, &r.Status, &r.Folder, &r.UpdatedAt, &r.Messages, &r.Cost); err != nil {
			return nil, err
		}
		if !s.runner.busy(r.ID) {
			list = append(list, r)
		}
	}
	return list, rows.Err()
}

// CleanRooms rechecks eligibility under the room write lock. The backup
// uses the very same SQLite read snapshot. If a separate connection changes
// it before the deletion, SQLite rejects the write and the batch rolls back.
func (s *Store) CleanRooms(ctx context.Context, path string, choices []CleanupChoice) (string, error) {
	if len(choices) == 0 {
		return "", fmt.Errorf("%w: select rooms first", ErrInvalid)
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	c, err := s.db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer c.Close()
	tx, err := c.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	list, err := s.cleanupRooms(ctx, tx, time.Now())
	if err != nil {
		return "", err
	}
	eligible := make(map[string]CleanupRoom)
	for _, r := range list {
		eligible[r.ID] = r
	}
	for _, choice := range choices {
		r, ok := eligible[choice.ID]
		if !ok || r.Status != choice.Status || r.UpdatedAt != choice.UpdatedAt {
			return "", fmt.Errorf("%w: a selected room changed or cannot be deleted. Refresh the list", ErrInvalid)
		}
		delete(eligible, choice.ID)
	}
	backup, err := storage.Backup(ctx, c, path)
	if err != nil {
		return "", err
	}
	for _, choice := range choices {
		if err = deleteRoomRows(ctx, tx, choice.ID); err != nil {
			return "", err
		}
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	for _, choice := range choices {
		s.publish("room.deleted", choice.ID, "", "manager")
	}
	return backup, nil
}
