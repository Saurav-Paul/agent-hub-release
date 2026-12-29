package rooms

import (
	"context"
	"database/sql"
	"errors"
)

// Count new conversation messages from installation onwards. No backfill
// of old rooms, no model requests from opening a page or posting notices.
const summarySchema = `
CREATE TABLE IF NOT EXISTS room_summaries (
 room TEXT PRIMARY KEY,
 body TEXT NOT NULL DEFAULT '',
 through INTEGER NOT NULL DEFAULT 0,
 at TEXT NOT NULL DEFAULT '',
 failed INTEGER NOT NULL DEFAULT 0,
 unseen INTEGER NOT NULL DEFAULT 0
);
CREATE TRIGGER IF NOT EXISTS room_summary_message AFTER INSERT ON room_messages
 WHEN NEW.author != 'agent-hub'
 BEGIN
 INSERT INTO room_summaries (room, unseen) VALUES (NEW.room, 1)
 ON CONFLICT(room) DO UPDATE SET unseen = unseen + 1;
 END;
CREATE TRIGGER IF NOT EXISTS room_summary_drop AFTER DELETE ON rooms
 BEGIN DELETE FROM room_summaries WHERE room = OLD.id; END;
`

type RoomSummary struct {
	Body    string `json:"body"`
	Through int64  `json:"through"`
	At      string `json:"at"`
	Busy    bool   `json:"busy"`
	Failed  bool   `json:"failed"`
}

// DueSummaries limits each pass to the size of the worker queue.
func (s *Store) DueSummaries(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT room FROM room_summaries JOIN rooms ON rooms.id=room_summaries.room
  WHERE rooms.kind!='assistant' AND unseen >= 60 AND status='open' ORDER BY unseen DESC LIMIT 16`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) LatestSummary(ctx context.Context, id string) (RoomSummary, error) {
	var v RoomSummary
	err := s.db.QueryRowContext(ctx, `SELECT body,through,at,failed FROM room_summaries WHERE room=?`, id).Scan(&v.Body, &v.Through, &v.At, &v.Failed)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

// SaveSummary preserves messages arriving during the model call for the next
// batch. A failed call keeps the last good text and can be retried manually.
func (s *Store) SaveSummary(ctx context.Context, id string, through int64, body string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO room_summaries(room,body,through,at,failed,unseen)
  SELECT id,?2,?3,?4,?2='',(SELECT count(*) FROM room_messages WHERE room=?1 AND id>?3 AND author!='agent-hub')
  FROM rooms WHERE id=?1
  ON CONFLICT(room) DO UPDATE SET
   body=CASE WHEN excluded.failed THEN body ELSE excluded.body END,
   through=CASE WHEN excluded.failed THEN through ELSE excluded.through END,
   at=CASE WHEN excluded.failed THEN at ELSE excluded.at END,
   failed=excluded.failed, unseen=excluded.unseen`, id, body, through, now())
	return err
}
