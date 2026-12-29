package rooms

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"agent-hub/internal/events"
)

// Ordinary scheduled runs each create a fresh room. Follow-ups can share one
// and have their own result IDs. Keep pointers, not copies of agent messages.
const scheduleResultSchema = `
CREATE TABLE IF NOT EXISTS room_schedule_results (
 room TEXT PRIMARY KEY REFERENCES rooms(id) ON DELETE CASCADE,
 message INTEGER NOT NULL,
 problem TEXT NOT NULL,
 at TEXT NOT NULL
);
`

// A done broadcast or a direct answer is a result. Exclude a checker running
// a separate approved follow-up inside the same room.
const scheduledAnswer = `
 m.author NOT IN ('agent-hub','manager')
 AND ((m.kind='done' AND m.to_whom IN ('manager','all')) OR (m.kind='answer' AND m.to_whom='manager'))
 AND NOT EXISTS(SELECT 1 FROM room_followups f WHERE f.run_room=m.room AND f.checker=m.author)`

// finishScheduled returns true for a scheduled room, including a result already
// claimed. A failed turn or a room closing without an answer gets a problem card.
// Called after registration too, since a fast agent can post before runSchedule returns.
func (s *Store) finishScheduled(ctx context.Context, room, problem string) bool {
	ctx = context.WithoutCancel(ctx)
	var title string
	var claimed, closed bool
	err := s.db.QueryRowContext(ctx, `SELECT r.title, r.status!='open',
 EXISTS(SELECT 1 FROM room_schedule_results WHERE room=r.id)
 FROM room_schedule_runs x JOIN rooms r ON r.id=x.room WHERE x.room=?`, room).Scan(&title, &closed, &claimed)
	if err != nil {
		return false
	}
	if claimed {
		return true
	}
	var id int64
	var body, at string
	err = s.db.QueryRowContext(ctx, `SELECT m.id,m.body,m.created_at FROM room_messages m WHERE m.room=? AND `+scheduledAnswer+` ORDER BY m.id LIMIT 1`, room).Scan(&id, &body, &at)
	// Some agents send the final report as ordinary prose. Don't treat progress
	// as completion while the room is still running.
	if errors.Is(err, sql.ErrNoRows) && closed && problem == "" {
		err = s.db.QueryRowContext(ctx, `SELECT id,body,created_at FROM room_messages WHERE room=? AND author NOT IN ('manager','agent-hub') AND kind='message' AND to_whom='manager' ORDER BY id DESC LIMIT 1`, room).Scan(&id, &body, &at)
	}
	switch {
	case err == nil:
		problem = ""
	case !errors.Is(err, sql.ErrNoRows):
		return false
	case !closed && problem == "":
		return true
	default:
		if problem == "" {
			problem = "Finished without a result."
		}
		body, at = problem, now()
	}
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO room_schedule_results(room,message,problem,at) VALUES (?,?,?,?)`, room, id, problem, at)
	if err != nil {
		return false
	}
	if n, err := res.RowsAffected(); err == nil && n == 1 {
		what, level := "Scheduled result", Info
		if id == 0 {
			what, level = "Finished without a result", Urgent
		}
		s.notifyResult(level, room, title, what, body, id)
	}
	return true
}

func (s *Store) notifyResult(level Level, room, title, what, body string, message int64) {
	s.bus.Publish(events.Event{Type: "room.result", Key: room, Title: title, Subtitle: what, Source: "agent-hub", ID: strconv.FormatInt(message, 10)})
	if f, _ := s.alert.Load().(RoomNotifyFunc); f != nil {
		f(level, room, title, what, clip(strings.Join(strings.Fields(body), " "), 180), message)
	}
}

// This includes runs completed before result tracking was introduced. Reading
// old messages in Digest never replays their notifications.
const digestResults = `
 SELECT m.room,m.id,f.task,f.verdict,m.body,m.created_at FROM room_followups f JOIN room_messages m ON m.room=f.run_room AND m.id=f.result WHERE rtrim(m.created_at,'Z')>=?1
 UNION ALL
 SELECT r.id,x.message,r.title,CASE WHEN x.message=0 THEN 'problem' ELSE 'done' END,
 coalesce(m.body,x.problem),x.at FROM room_schedule_results x JOIN rooms r ON r.id=x.room
 LEFT JOIN room_messages m ON m.room=x.room AND m.id=x.message WHERE rtrim(x.at,'Z')>=?1
 UNION ALL
 SELECT r.id,m.id,r.title,'done',m.body,m.created_at FROM room_schedule_runs x JOIN rooms r ON r.id=x.room
 JOIN room_messages m ON m.room=x.room
 WHERE NOT EXISTS(SELECT 1 FROM room_schedule_results WHERE room=x.room)
 AND rtrim(m.created_at,'Z')>=?1 AND m.id=(SELECT min(m.id) FROM room_messages m WHERE m.room=x.room AND ` + scheduledAnswer + `)
 ORDER BY 6 DESC,2 DESC`
