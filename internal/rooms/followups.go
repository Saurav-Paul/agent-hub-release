package rooms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A proposal is inert until the manager's decision creates a real one-off
// schedule. Keep the approved task outside the room so deletion before the
// due date cannot silently cancel it.
const followUpSchema = `
CREATE TABLE IF NOT EXISTS room_followups (
 schedule TEXT PRIMARY KEY,
 room TEXT NOT NULL,
 proposal INTEGER NOT NULL,
 due TEXT NOT NULL,
 task TEXT NOT NULL,
 thread INTEGER NOT NULL,
 approved INTEGER NOT NULL DEFAULT 0,
 run_room TEXT NOT NULL DEFAULT '',
 checker TEXT NOT NULL DEFAULT '' COLLATE NOCASE,
 result INTEGER NOT NULL DEFAULT 0,
 verdict TEXT NOT NULL DEFAULT '',
 UNIQUE(room,proposal)
);
CREATE INDEX IF NOT EXISTS room_followups_checker ON room_followups(run_room,checker);
CREATE TRIGGER IF NOT EXISTS room_followups_cancel AFTER DELETE ON room_schedules
BEGIN DELETE FROM room_followups WHERE schedule=OLD.id AND run_room=''; END;
`

type FollowUp struct {
	Message int64  `json:"message"`
	At      string `json:"at"`
	State   string `json:"state"`
}

func (s *Store) ProposeFollowUp(ctx context.Context, room, name, at, task string, thread int64) (*FollowUp, error) {
	when, err := time.Parse(time.RFC3339, at)
	task = strings.TrimSpace(task)
	if err != nil || !when.Truncate(time.Second).After(time.Now()) || task == "" {
		return nil, fmt.Errorf("%w: provide a check and a future RFC3339 time with an offset", ErrInvalid)
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	m, err := s.member(ctx, room, name)
	if err != nil {
		return nil, err
	}
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	if r.Status != "open" || s.runner == nil {
		return nil, fmt.Errorf("%w: follow-ups need an open room with a headless runner", ErrInvalid)
	}
	if err := usableFolder(r.Folder); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	if thread != 0 {
		thread, err = s.threadOf(ctx, room, thread)
		if err != nil {
			return nil, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	f := &FollowUp{At: slotText(when), State: NeedsApproval}
	err = tx.QueryRowContext(ctx, `SELECT f.proposal,m.state FROM room_followups f JOIN room_messages m ON m.room=f.room AND m.id=f.proposal WHERE f.room=? AND f.due=? AND f.task=? AND f.thread=? AND (f.approved=1 OR m.state=?) LIMIT 1`, room, f.At, task, thread, NeedsApproval).Scan(&f.Message, &f.State)
	if err == nil {
		return f, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	body := fmt.Sprintf("Schedule a check at %s in %s (%s)?\n\n%s\n\nA read-only Claude agent will report here and in Digest. If this room closes, the check opens a new one.", when.Local().Format("Mon 2 Jan 2006 15:04:05 MST (-07:00)"), r.Title, room, task)
	msg, err := writeMessage(ctx, tx, room, m.Name, "manager", "message", body, thread)
	if err != nil {
		return nil, err
	}
	f.Message = msg.ID
	if _, err = tx.ExecContext(ctx, "UPDATE room_messages SET state=?,state_by=? WHERE id=?", NeedsApproval, m.Name, msg.ID); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO room_followups(schedule,room,proposal,due,task,thread) VALUES(?,?,?,?,?,?)", "schedule-"+random(8), room, msg.ID, f.At, task, thread); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.announce(ctx, msg)
	s.alertMessage(Urgent, room, m.Name+" proposes a follow-up", when.Local().Format("Mon 2 Jan 15:04 MST"), msg.ID)
	return f, nil
}

// Called inside the same transaction that records the manager's decision.
func decideFollowUp(ctx context.Context, tx *sql.Tx, m *Message, folder, state string) error {
	if state != Approved {
		_, err := tx.ExecContext(ctx, "DELETE FROM room_followups WHERE room=? AND proposal=? AND approved=0", m.Room, m.ID)
		return err
	}
	var id, at string
	err := tx.QueryRowContext(ctx, "SELECT schedule,due FROM room_followups WHERE room=? AND proposal=? AND approved=0", m.Room, m.ID).Scan(&id, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if at <= slotText(time.Now()) {
		return fmt.Errorf("%w: this time has passed. Request a new time", ErrInvalid)
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO room_schedules(id,template_id,folder,at,created_at) VALUES(?,'',?,?,?)", id, folder, at, now()); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE room_followups SET approved=1 WHERE schedule=?", id)
	return err
}

// Claim the slot, attach a new isolated read-only member and enqueue its
// task atomically. Never reuse a pane's credentials, access or session.
func (s *Store) startFollowUp(ctx context.Context, c Schedule, slot time.Time) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE room_schedules SET enabled=0,last_slot=? WHERE id=? AND enabled=1 AND at=?", slotText(slot), c.ID, c.At)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	var task string
	var thread int64
	if err = tx.QueryRowContext(ctx, "SELECT task,thread FROM room_followups WHERE schedule=? AND approved=1 AND run_room=''", c.ID).Scan(&task, &thread); err != nil {
		return err
	}
	room, stamp := c.TargetRoom, now()
	var open bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM rooms WHERE id=? AND status='open')", room).Scan(&open); err != nil {
		return err
	}
	if !open {
		room, thread = "room-"+random(3), 0
		if _, err = tx.ExecContext(ctx, `INSERT INTO rooms(id,title,task,folder,budget,created_by,created_at,updated_at) VALUES(?,?,?,?,?,'agent-hub',?,?)`, room, clip(c.TemplateTitle, 80), task, c.Folder, Leash, stamp, stamp); err != nil {
			return err
		}
	}
	name := "Check-" + random(4)
	if _, err = tx.ExecContext(ctx, `INSERT INTO room_members(room,name,kind,joined_at,mode,access,model,wake) VALUES(?,?,'claude',?,'headless','read','sonnet','join')`, room, name, stamp); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE room_followups SET run_room=?,checker=?,thread=? WHERE schedule=?", room, name, thread, c.ID); err != nil {
		return err
	}
	msg, err := writeMessage(ctx, tx, room, "agent-hub", name, "message", "Approved follow-up. "+task, thread)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE room_schedules SET last_run=?, last_room=?,last_result=? WHERE id=?", stamp, room, "started "+room, c.ID); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if !open {
		s.publish("room.created", room, c.TemplateTitle, "agent-hub")
	}
	s.announce(ctx, msg)
	return nil
}

// An assigned checker can report exactly once and only to its own thread.
// A missing result or a failed process also gets a visible verdict, unless
// the agent is waiting on a tool approval that will wake it again.
func (s *Store) FollowUpResult(ctx context.Context, room, name, verdict, detail string) (*Message, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var thread int64
	if err = tx.QueryRowContext(ctx, "SELECT thread FROM room_followups WHERE run_room=? AND checker=? AND result=0", room, name).Scan(&thread); err != nil {
		return nil, err
	}
	detail = strings.TrimSpace(detail)
	if detail == "" || !contains([]string{"done", "not yet", "problem"}, verdict) {
		return nil, fmt.Errorf("%w: give a verdict (done, not yet, problem) and evidence", ErrInvalid)
	}
	msg, err := writeMessage(ctx, tx, room, name, "manager", "done", "**Follow-up · "+verdict+"**\n\n"+detail, thread)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE room_followups SET result=?,verdict=? WHERE run_room=? AND checker=?", msg.ID, verdict, room, name); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE room_members SET left_at=? WHERE room=? AND name=?", now(), room, name); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.announce(ctx, msg)
	level := Info
	if verdict == "problem" {
		level = Urgent
	}
	s.notifyResult(level, room, "Follow-up · "+verdict, "Check result", detail, msg.ID)
	return msg, nil
}

func (s *Store) finishCheck(room, name, reason string) {
	ctx := context.Background()
	if reason == "" {
		var waiting bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM room_messages WHERE room=? AND author=? AND state=?) OR EXISTS(SELECT 1 FROM room_messages m JOIN room_members a ON a.room=m.room AND m.id>a.prompted WHERE a.room=? AND a.name=? AND m.to_whom=a.name)`, room, name, NeedsApproval, room, name).Scan(&waiting); err == nil && waiting {
			return
		}
		reason = "The check ended without reporting a verdict."
	}
	s.FollowUpResult(ctx, room, name, "problem", reason)
}
