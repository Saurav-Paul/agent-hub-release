package rooms

import (
	"context"
	"database/sql"
	"strings"
)

// Each run of a schedule is kept, with how its room ended, so the manager
// can see what a schedule has done over time. Triggers record it, so every
// path that runs a schedule or ends a room is covered.
const historySchema = `
CREATE TABLE IF NOT EXISTS room_schedule_history (
	id       INTEGER PRIMARY KEY,
	schedule TEXT NOT NULL,
	at       TEXT NOT NULL,             -- when it ran
	room     TEXT NOT NULL DEFAULT '',  -- the room it started; '' if it failed
	title    TEXT NOT NULL DEFAULT '',
	result   TEXT NOT NULL DEFAULT '',
	ended    TEXT NOT NULL DEFAULT '',  -- closed, once its room has closed
	ended_at TEXT NOT NULL DEFAULT '',
	tokens   INTEGER NOT NULL DEFAULT 0, -- what its agents used, as it ended
	cost     REAL NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS room_schedule_history_by ON room_schedule_history(schedule, id);
CREATE TRIGGER IF NOT EXISTS room_schedule_history_run AFTER UPDATE OF last_run ON room_schedules
BEGIN
	INSERT INTO room_schedule_history (schedule, at, room, title, result)
	SELECT NEW.id, NEW.last_run, coalesce(r.id, ''), coalesce(r.title, ''), NEW.last_result
	FROM (SELECT 1) LEFT JOIN rooms r ON r.id = NEW.last_room AND NEW.last_result LIKE 'started %';
END;
-- Each time a room it started closes, by any path; whether it ended itself
-- is read from the scheduler's notice.
CREATE TRIGGER IF NOT EXISTS room_schedule_history_close AFTER UPDATE OF status ON rooms
WHEN OLD.status = 'open' AND NEW.status != 'open'
BEGIN
	UPDATE room_schedule_history SET
		ended = 'closed',
		ended_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now'),
		tokens = (SELECT coalesce(sum(tokens), 0) FROM room_members WHERE room = NEW.id),
		cost = (SELECT coalesce(sum(cost), 0) FROM room_members WHERE room = NEW.id)
	WHERE room = NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS room_schedule_history_drop AFTER DELETE ON room_schedules
BEGIN DELETE FROM room_schedule_history WHERE schedule = OLD.id; END;
`

// ScheduleRun is one run of a schedule.
type ScheduleRun struct {
	At      string  `json:"at"`
	Room    string  `json:"room,omitempty"` // empty when it failed to start
	Title   string  `json:"title,omitempty"`
	Result  string  `json:"result"`
	State   string  `json:"state"` // failed, open, done, idle, by hand, deleted
	EndedAt string  `json:"ended_at,omitempty"`
	Why     string  `json:"why,omitempty"` // why it ended itself
	Tokens  int64   `json:"tokens"`
	Cost    float64 `json:"cost"`
}

// ScheduleHistory lists a schedule's runs, newest first.
func (s *Store) ScheduleHistory(ctx context.Context, id string, limit int) ([]ScheduleRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM room_schedules WHERE id = ?`, id).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT h.at, h.room, h.title, h.result, h.ended, h.ended_at, h.tokens, h.cost,
		       r.status, coalesce(r.updated_at, ''),
		       (SELECT coalesce(sum(m.tokens), 0) FROM room_members m WHERE m.room = h.room),
		       (SELECT coalesce(sum(m.cost), 0) FROM room_members m WHERE m.room = h.room),
		       coalesce((SELECT body FROM room_messages x WHERE x.room = h.room AND x.author = 'agent-hub'
		                 AND x.body LIKE 'This scheduled room ended itself, since %' ORDER BY x.id DESC LIMIT 1), '')
		FROM room_schedule_history h LEFT JOIN rooms r ON r.id = h.room AND h.room != ''
		WHERE h.schedule = ? ORDER BY h.id DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScheduleRun{}
	for rows.Next() {
		var x ScheduleRun
		var ended, why string
		var status sql.NullString
		var updated string
		var liveTokens int64
		var liveCost float64
		if err := rows.Scan(&x.At, &x.Room, &x.Title, &x.Result, &ended, &x.EndedAt, &x.Tokens, &x.Cost,
			&status, &updated, &liveTokens, &liveCost, &why); err != nil {
			return nil, err
		}
		switch {
		case x.Room == "":
			x.State = "failed"
		case !status.Valid:
			x.State = "deleted"
		case status.String == "open":
			x.State, x.EndedAt = "open", "" // opened again, if it had closed
		case why != "":
			x.State = "done"
			if strings.Contains(why, "nothing happened") {
				x.State = "idle"
			}
			x.Why = strings.TrimSuffix(strings.TrimPrefix(why, "This scheduled room ended itself, since "), ".")
		default:
			x.State = "by hand"
		}
		if x.EndedAt == "" && x.State != "open" && x.State != "failed" && ended != "" {
			x.EndedAt = updated
		}
		// While the room exists its agents' totals are current.
		if status.Valid {
			x.Tokens, x.Cost = liveTokens, liveCost
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
