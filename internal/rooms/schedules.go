package rooms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Schedules run a saved room template on a timetable: at a time of day, on
// chosen weekdays, in a folder. Each scheduled slot runs at most once, and
// after downtime only the latest missed slot runs. A scheduled room can end
// itself once its work is done, and have its note drafted.

const scheduleSchema = `
CREATE TABLE IF NOT EXISTS room_schedules (
	id          TEXT PRIMARY KEY,
	template_id TEXT NOT NULL,
	folder      TEXT NOT NULL,
	at          TEXT NOT NULL,              -- HH:MM, local time
	days        TEXT NOT NULL DEFAULT '',   -- weekdays 0 (Sunday) to 6, comma separated; '' for every day
	enabled     INTEGER NOT NULL DEFAULT 1,
	auto_end    INTEGER NOT NULL DEFAULT 0, -- end the room and draft its note once every agent is done
	idle_hours  INTEGER NOT NULL DEFAULT 0, -- or once nothing was said for this long; 0 for never
	last_slot   TEXT NOT NULL DEFAULT '',   -- the latest slot run or passed over, UTC
	last_run    TEXT NOT NULL DEFAULT '',
	last_result TEXT NOT NULL DEFAULT '',
	last_room   TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS room_schedule_once (
 schedule TEXT PRIMARY KEY REFERENCES room_schedules(id) ON DELETE CASCADE,
 task TEXT NOT NULL,
 agent TEXT NOT NULL
);
CREATE TRIGGER IF NOT EXISTS room_schedule_once_drop AFTER DELETE ON room_schedules
BEGIN DELETE FROM room_schedule_once WHERE schedule=OLD.id; END;
CREATE TABLE IF NOT EXISTS room_schedule_runs ( -- rooms a schedule started, until they end
	room       TEXT PRIMARY KEY,
	schedule   TEXT NOT NULL,
	auto_end   INTEGER NOT NULL,
	idle_hours INTEGER NOT NULL,
	ended      INTEGER NOT NULL DEFAULT 0
);
-- A room ended or deleted by any path is no longer its schedule's to end,
-- even if it is opened again before the scheduler next looks.
CREATE TRIGGER IF NOT EXISTS room_schedule_runs_end AFTER UPDATE OF status ON rooms WHEN NEW.status != 'open'
BEGIN UPDATE room_schedule_runs SET ended = 1 WHERE room = NEW.id; END;
CREATE TRIGGER IF NOT EXISTS room_schedule_runs_drop AFTER DELETE ON rooms
BEGIN DELETE FROM room_schedule_runs WHERE room = OLD.id; END;
` + followUpSchema + scheduleResultSchema

// slotFormat stores slots in UTC at a fixed width, so they compare as text.
const slotFormat = "2006-01-02T15:04:05Z"

// Schedule is a template run on a timetable.
type Schedule struct {
	ID            string       `json:"id,omitempty"`
	Task          string       `json:"task,omitempty"`
	Agent         *PresetAgent `json:"agent,omitempty"`
	TemplateID    string       `json:"template_id"`
	TemplateTitle string       `json:"template_title,omitempty"`
	Folder        string       `json:"folder"`
	At            string       `json:"at"`                    // local HH:MM, or a single RFC3339 instant
	TargetRoom    string       `json:"target_room,omitempty"` // an approved follow-up
	Days          []int        `json:"days"`                  // 0 (Sunday) to 6; empty for every day
	Enabled       bool         `json:"enabled"`
	AutoEnd       bool         `json:"auto_end"`
	IdleHours     int          `json:"idle_hours"`
	LastRun       string       `json:"last_run,omitempty"`
	LastResult    string       `json:"last_result,omitempty"`
	LastRoom      string       `json:"last_room,omitempty"`
	NextRun       string       `json:"next_run,omitempty"` // when it runs next, if enabled
}

var atPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func parseDays(s string) []int {
	days := []int{}
	for _, f := range strings.Split(s, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(f)); err == nil {
			days = append(days, n)
		}
	}
	return days
}

func formatDays(days []int) string {
	parts := make([]string, len(days))
	for i, d := range days {
		parts[i] = strconv.Itoa(d)
	}
	return strings.Join(parts, ",")
}

// latestSlot is the latest time at or before now when the schedule is due,
// or the zero time if there is none in the past week.
func latestSlot(now time.Time, at string, days []int) time.Time {
	h, _ := strconv.Atoi(at[:2])
	m, _ := strconv.Atoi(at[3:])
	for d := 0; d <= 7; d++ {
		day := now.AddDate(0, 0, -d)
		t := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, now.Location())
		if !t.After(now) && (len(days) == 0 || slices.Contains(days, int(t.Weekday()))) {
			return t
		}
	}
	return time.Time{}
}

// nextSlot is the first time after now when the schedule is due.
func nextSlot(now time.Time, at string, days []int) time.Time {
	h, _ := strconv.Atoi(at[:2])
	m, _ := strconv.Atoi(at[3:])
	for d := 0; d <= 7; d++ {
		day := now.AddDate(0, 0, d)
		t := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, now.Location())
		if t.After(now) && (len(days) == 0 || slices.Contains(days, int(t.Weekday()))) {
			return t
		}
	}
	return time.Time{}
}

func slotText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(slotFormat)
}

// Schedules lists every schedule, with its template's title and next run.
func (s *Store) Schedules(ctx context.Context) ([]Schedule, error) {
	return s.schedules(ctx, "", time.Now())
}

func (s *Store) schedules(ctx context.Context, id string, now time.Time) ([]Schedule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.template_id, coalesce(t.title, ''), c.folder, c.at, c.days, c.enabled, c.auto_end, c.idle_hours,
			c.last_run, c.last_result, c.last_room, coalesce(f.room,''), coalesce(f.task,o.task,''),coalesce(o.agent,''),coalesce(f.verdict,'')
		FROM room_schedules c LEFT JOIN room_templates t ON t.id = c.template_id LEFT JOIN room_followups f ON f.schedule=c.id LEFT JOIN room_schedule_once o ON o.schedule=c.id
		WHERE ? = '' OR c.id = ?
		ORDER BY c.at, c.id`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Schedule{}
	for rows.Next() {
		var c Schedule
		var days, agent, verdict string
		if err := rows.Scan(&c.ID, &c.TemplateID, &c.TemplateTitle, &c.Folder, &c.At, &days, &c.Enabled, &c.AutoEnd, &c.IdleHours,
			&c.LastRun, &c.LastResult, &c.LastRoom, &c.TargetRoom, &c.Task, &agent, &verdict); err != nil {
			return nil, err
		}
		c.Days = parseDays(days)
		if c.TargetRoom != "" {
			c.TemplateTitle = "Follow-up · " + clip(c.Task, 100)
			if verdict != "" {
				c.LastResult = verdict
			}
		} else if agent != "" {
			if err := json.Unmarshal([]byte(agent), &c.Agent); err != nil {
				return nil, err
			}
			c.TemplateTitle = clip(oneLine(c.Task), 100)
		}
		if c.Enabled && c.TemplateTitle != "" {
			if once, err := time.Parse(time.RFC3339, c.At); err == nil {
				c.NextRun = slotText(once)
			} else if n := nextSlot(now, c.At, c.Days); !n.IsZero() {
				c.NextRun = n.Format(time.RFC3339)
			}
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// ScheduleConversion keeps the original timetable alongside an editable, unsaved one-off.
type ScheduleConversion struct {
	Source Schedule `json:"source"`
	Once   Schedule `json:"once"`
}

// OneOffDraft uses the scheduler's local time zone even if the manager is elsewhere.
func (s *Store) OneOffDraft(ctx context.Context, id string) (*ScheduleConversion, error) {
	now := time.Now()
	rows, err := s.schedules(ctx, id, now)
	if err != nil {
		return nil, err
	}
	if id == "" || len(rows) == 0 {
		return nil, ErrNotFound
	}
	src := rows[0]
	if !atPattern.MatchString(src.At) || src.TemplateID == "" || src.TargetRoom != "" {
		return nil, fmt.Errorf("%w: choose a repeating schedule", ErrInvalid)
	}
	tpl, err := s.template(ctx, src.TemplateID)
	if err != nil {
		return nil, err
	}
	if tpl.HasPanes() {
		return nil, errPaneSchedule
	}
	draft := Schedule{
		Task: tpl.Task, Folder: src.Folder, Enabled: true,
		At: slotText(nextSlot(now, src.At, src.Days)), AutoEnd: src.AutoEnd, IdleHours: src.IdleHours,
	}
	if draft.Task == "" {
		draft.Task = tpl.Purpose
	}
	if len(tpl.Agents) > 0 {
		draft.Agent = &tpl.Agents[0]
	}
	return &ScheduleConversion{Source: src, Once: draft}, nil
}

// ConvertSchedule saves a new one-off and pauses only the timetable the manager previewed.
func (s *Store) ConvertSchedule(ctx context.Context, id string, d ScheduleConversion) (*Schedule, error) {
	if id == "" || d.Source.ID != id || d.Source.TemplateID == "" || !atPattern.MatchString(d.Source.At) || d.Once.ID != "" || d.Once.Agent == nil || d.Once.TargetRoom != "" {
		return nil, fmt.Errorf("%w: choose a repeating schedule and a new one-off", ErrInvalid)
	}
	return s.saveSchedule(ctx, d.Once, &d.Source)
}

// SaveSchedule creates a schedule, or updates the one with c.ID. Whatever
// the change, only slots after now run: saving never starts a room for a
// time already passed.
func (s *Store) SaveSchedule(ctx context.Context, c Schedule) (*Schedule, error) {
	return s.saveSchedule(ctx, c, nil)
}

func (s *Store) saveSchedule(ctx context.Context, c Schedule, source *Schedule) (*Schedule, error) {
	if err := s.validSchedule(ctx, &c); err != nil {
		return nil, err
	}
	now := time.Now()
	last := ""
	if atPattern.MatchString(c.At) {
		last = slotText(latestSlot(now, c.At, c.Days))
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if source != nil {
		// A concurrent edit, run or earlier conversion must not be silently overwritten.
		res, err := tx.ExecContext(ctx, `UPDATE room_schedules SET enabled=0
   WHERE id=? AND template_id=? AND folder=? AND at=? AND days=? AND enabled=?
   AND auto_end=? AND idle_hours=? AND last_run=?
   AND EXISTS(SELECT 1 FROM room_templates WHERE id=room_schedules.template_id)
   AND NOT EXISTS(SELECT 1 FROM room_followups WHERE schedule=room_schedules.id)`,
			source.ID, source.TemplateID, source.Folder, source.At, formatDays(source.Days), source.Enabled,
			source.AutoEnd, source.IdleHours, source.LastRun)
		if err != nil {
			return nil, err
		}
		if n, err := res.RowsAffected(); err != nil {
			return nil, err
		} else if n != 1 {
			return nil, fmt.Errorf("%w: the repeating schedule changed, reopen it to try again", ErrInvalid)
		}
	}
	if c.ID == "" {
		c.ID = "schedule-" + random(8)
		_, err = tx.ExecContext(ctx, `INSERT INTO room_schedules
			(id, template_id, folder, at, days, enabled, auto_end, idle_hours, last_slot, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.ID, c.TemplateID, c.Folder, c.At, formatDays(c.Days), c.Enabled, c.AutoEnd, c.IdleHours, last, now.UTC().Format(slotFormat))
	} else {
		err = templateResult(tx.ExecContext(ctx, `UPDATE room_schedules
			SET template_id = ?, folder = ?, at = ?, days = ?, enabled = ?, auto_end = ?, idle_hours = ?, last_slot = CASE WHEN at=? THEN max(last_slot, ?) ELSE ? END
			WHERE id = ? AND NOT EXISTS(SELECT 1 FROM room_followups WHERE schedule=room_schedules.id)`,
			c.TemplateID, c.Folder, c.At, formatDays(c.Days), c.Enabled, c.AutoEnd, c.IdleHours, c.At, last, last, c.ID))
		if errors.Is(err, ErrNotFound) {
			err = fmt.Errorf("%w: no such schedule", ErrNotFound)
		}
	}
	if err != nil {
		return nil, err
	}
	if c.Agent != nil {
		data, err := json.Marshal(c.Agent)
		if err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO room_schedule_once(schedule,task,agent) VALUES(?,?,?)", c.ID, c.Task, string(data)); err != nil {
			return nil, err
		}
	} else if _, err = tx.ExecContext(ctx, "DELETE FROM room_schedule_once WHERE schedule=?", c.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	list, err := s.schedules(ctx, c.ID, now)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

func (s *Store) validSchedule(ctx context.Context, c *Schedule) error {
	c.At, c.Folder = strings.TrimSpace(c.At), strings.TrimSpace(c.Folder)
	if once, err := time.Parse(time.RFC3339, c.At); err == nil {
		if c.Enabled && !once.Truncate(time.Second).After(time.Now()) {
			return fmt.Errorf("%w: choose a future date and time", ErrInvalid)
		}
		c.At = slotText(once)
		c.Days = nil
		c.Task = strings.TrimSpace(c.Task)
		if c.TemplateID != "" || c.Task == "" || c.Agent == nil || c.Agent.Pane {
			return fmt.Errorf("%w: a one-off needs a task and one headless agent without a template", ErrInvalid)
		}
		specs, err := s.teamSpecs(ctx, nil, []PresetAgent{*c.Agent})
		if err != nil {
			return err
		}
		c.Agent.Model, c.Agent.Access, c.Agent.Role = specs[0].Model, specs[0].Access, specs[0].Role
	} else if !atPattern.MatchString(c.At) {
		return fmt.Errorf("%w: use HH:MM for repeating schedules or RFC3339 for a one-off", ErrInvalid)
	}
	if atPattern.MatchString(c.At) && (c.Agent != nil || c.Task != "") {
		return fmt.Errorf("%w: repeating schedules use a template", ErrInvalid)
	}
	days := []int{}
	for _, d := range c.Days {
		if d < 0 || d > 6 {
			return fmt.Errorf("%w: days are 0 (Sunday) to 6", ErrInvalid)
		}
		if !slices.Contains(days, d) {
			days = append(days, d)
		}
	}
	slices.Sort(days)
	if len(days) == 7 {
		days = []int{}
	}
	c.Days = days
	if c.IdleHours < 0 || c.IdleHours > 168 {
		return fmt.Errorf("%w: idle hours are 0 to 168", ErrInvalid)
	}
	if !c.Enabled && c.ID != "" {
		return nil // pausing always works, even once its folder or template is gone
	}
	if err := usableFolder(c.Folder); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	if c.Agent != nil {
		return nil
	}
	t, err := s.template(ctx, c.TemplateID)
	if err != nil {
		return err
	}
	if t.HasPanes() {
		return errPaneSchedule
	}
	return nil
}

// errPaneSchedule keeps Herdr panes from opening when no one is there.
var errPaneSchedule = fmt.Errorf("%w: this template opens agents in Herdr panes, which need someone at the screen; schedule a template with only headless agents", ErrInvalid)

// template is one saved template.
func (s *Store) template(ctx context.Context, id string) (*RoomTemplate, error) {
	list, err := s.Templates(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range list {
		if t.ID == id {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("%w: no saved template %q; schedules run saved templates", ErrInvalid, id)
}

// DeleteSchedule removes a schedule. Rooms it started stay.
func (s *Store) DeleteSchedule(ctx context.Context, id string) error {
	err := templateResult(s.db.ExecContext(ctx, `DELETE FROM room_schedules WHERE id = ?`, id))
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: no such schedule", ErrNotFound)
	}
	return err
}

// RunSchedule starts a schedule's room now, whatever its timetable, and
// returns it. It does not change which slots run.
func (s *Store) RunSchedule(ctx context.Context, id string) (*Room, error) {
	list, err := s.schedules(ctx, id, time.Now())
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: no such schedule", ErrNotFound)
	}
	if list[0].TargetRoom != "" {
		return nil, fmt.Errorf("%w: follow-ups run only at the approved time", ErrInvalid)
	}
	if list[0].Agent != nil {
		if !s.claimOnce(ctx, list[0]) {
			return nil, fmt.Errorf("%w: the one-off is paused, changed or finished", ErrInvalid)
		}
	}
	return s.runSchedule(ctx, list[0], time.Now())
}

// Match the exact task and agent on the sheet, including access and caps.
// A concurrent edit must not run the previous instructions.
func (s *Store) claimOnce(ctx context.Context, c Schedule) bool {
	data, err := json.Marshal(c.Agent)
	if err != nil {
		return false
	}
	res, err := s.db.ExecContext(ctx, `UPDATE room_schedules SET enabled=0,last_slot=at WHERE id=? AND at=? AND folder=? AND enabled=1 AND auto_end=? AND idle_hours=? AND EXISTS (SELECT 1 FROM room_schedule_once WHERE schedule=room_schedules.id AND task=? AND agent=?)`, c.ID, c.At, c.Folder, c.AutoEnd, c.IdleHours, c.Task, string(data))
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// runSchedule creates the schedule's room from its template as it is now,
// records the result and tells the manager.
func (s *Store) runSchedule(ctx context.Context, c Schedule, when time.Time) (*Room, error) {
	room, err := func() (*Room, error) {
		if err := usableFolder(c.Folder); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrInvalid, err)
		}
		if c.Agent != nil {
			return s.CreateWithTeam(ctx, RoomTemplate{Title: clip(oneLine(c.Task), 70), Purpose: c.Task, Task: c.Task, Agents: []PresetAgent{*c.Agent}}, c.Folder)
		}
		t, err := s.template(ctx, c.TemplateID)
		if err != nil {
			return nil, err
		}
		if t.HasPanes() {
			return nil, errPaneSchedule
		}
		t.Title = clip(t.Title, 66) + ", " + when.Format("2006-01-02")
		return s.CreateWithTeam(ctx, *t, c.Folder)
	}()
	// The room exists now: a dropped request must not lose its tracking.
	ctx = context.WithoutCancel(ctx)
	result := ""
	if err != nil {
		result = "failed: " + err.Error()
	} else {
		result = "started " + room.ID
		if _, ierr := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO room_schedule_runs (room, schedule, auto_end, idle_hours) VALUES (?, ?, ?, ?)`,
			room.ID, c.ID, c.AutoEnd, c.IdleHours); ierr != nil {
			result += " (it will not end itself: " + ierr.Error() + ")"
		}
	}
	lastRoom := ""
	if room != nil {
		lastRoom = room.ID
	}
	s.db.ExecContext(ctx, `UPDATE room_schedules SET last_run = ?, last_result = ?,
		last_room = CASE WHEN ? != '' THEN ? ELSE last_room END WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339), clip(result, 300), lastRoom, lastRoom, c.ID)
	name := c.TemplateTitle
	if name == "" {
		name = c.TemplateID
	}
	if f, _ := s.alert.Load().(RoomNotifyFunc); f != nil {
		if err != nil {
			f(Urgent, "", name, "Scheduled room failed to start", clip(err.Error(), 180), 0)
		} else {
			f(Info, room.ID, room.Title, "Scheduled room started", fmt.Sprintf("%d agents in %s", len(room.Members), c.Folder), 0)
		}
	}
	if room != nil {
		s.finishScheduled(ctx, room.ID, "")
	} else {
		s.publish("room.result", "", name, "agent-hub")
	}
	return room, err
}

// Scheduler starts scheduled rooms when they are due and ends the ones
// that have finished.
type Scheduler struct {
	Store *Store
	// OnEnd runs after a scheduled room ended itself: main.go queues its
	// note draft.
	OnEnd func(room string)
	now   func() time.Time
}

// Run checks every interval until ctx ends.
func (sc *Scheduler) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		sc.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (sc *Scheduler) clock() time.Time {
	if sc.now != nil {
		return sc.now()
	}
	return time.Now()
}

func (sc *Scheduler) tick(ctx context.Context) {
	s, now := sc.Store, sc.clock()

	list, err := s.schedules(ctx, "", now)
	if err != nil {
		return
	}
	for _, c := range list {
		if !c.Enabled {
			continue
		}
		slot, err := time.Parse(time.RFC3339, c.At)
		once := err == nil
		if !once {
			slot = latestSlot(now, c.At, c.Days)
		}
		if slot.IsZero() || slot.After(now) {
			continue
		}
		if c.Agent != nil {
			if s.claimOnce(ctx, c) {
				s.runSchedule(ctx, c, slot)
			}
			continue
		}
		if c.TargetRoom != "" {
			if err := s.startFollowUp(ctx, c, slot); err != nil && ctx.Err() == nil {
				s.alertManager(Urgent, c.TargetRoom, "Follow-up could not start", err.Error())
			}
			continue
		}
		// Claim the slot first: whatever happens next, it never runs twice,
		// and a slot passed over while agent-hub was down is not run again.
		// It also matches the timetable read, so an edit in between is
		// never run on the old one.
		res, err := s.db.ExecContext(ctx, `UPDATE room_schedules SET last_slot = ?, enabled = ?
			WHERE id = ? AND enabled = 1 AND last_slot < ? AND at = ? AND days = ? AND template_id = ? AND folder = ?`,
			slotText(slot), !once, c.ID, slotText(slot), c.At, formatDays(c.Days), c.TemplateID, c.Folder)
		if err != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n == 1 {
			s.runSchedule(ctx, c, slot)
		}
	}
	sc.endFinished(ctx, now)
}

// endFinished ends scheduled rooms whose agents are all done, or that have
// been idle as long as their schedule allows.
func (sc *Scheduler) endFinished(ctx context.Context, now time.Time) {
	s := sc.Store
	rows, err := s.db.QueryContext(ctx, `
		SELECT x.room, x.auto_end, x.idle_hours, r.status FROM room_schedule_runs x JOIN rooms r ON r.id = x.room
		WHERE x.ended = 0`)
	if err != nil {
		return
	}
	type run struct {
		room, status string
		autoEnd      bool
		idleHours    int
	}
	var runs []run
	for rows.Next() {
		var x run
		if rows.Scan(&x.room, &x.autoEnd, &x.idleHours, &x.status) == nil {
			runs = append(runs, x)
		}
	}
	rows.Close()
	for _, x := range runs {
		if x.status != "open" {
			// Ended by hand: no longer this schedule's to end, even if the
			// manager opens it again.
			s.db.ExecContext(ctx, `UPDATE room_schedule_runs SET ended = 1 WHERE room = ?`, x.room)
			continue
		}
		var mark int64
		s.db.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM room_messages WHERE room = ?`, x.room).Scan(&mark)
		why := ""
		switch {
		case x.autoEnd && sc.allDone(ctx, x.room):
			why = "every agent has posted done"
		case x.idleHours > 0 && sc.idleSince(ctx, x.room, now.Add(-time.Duration(x.idleHours)*time.Hour)):
			why = fmt.Sprintf("nothing happened for %d hours", x.idleHours)
		}
		if why == "" {
			continue
		}
		// Under the write lock, so no post or turn start slips in: only if
		// nothing was said since it looked and nothing is running.
		done, err := s.archiveIf(ctx, x.room, func() bool {
			if sc.busy(ctx, x.room) {
				return false
			}
			res, err := s.db.ExecContext(ctx, `UPDATE room_schedule_runs SET ended = 1 WHERE room = ? AND ended = 0
				AND (SELECT status FROM rooms WHERE id = ?) = 'open'
				AND (SELECT coalesce(max(id), 0) FROM room_messages WHERE room = ?) = ?`, x.room, x.room, x.room, mark)
			if err != nil {
				return false
			}
			n, _ := res.RowsAffected()
			return n == 1
		})
		if !done {
			continue // a pane cleanup error still means the room ended
		}
		_ = err
		s.notice(ctx, x.room, "message", "This scheduled room ended itself, since "+why+".")
		if sc.OnEnd != nil {
			sc.OnEnd(x.room)
		}
	}
}

// allDone says whether a room's headless members have all finished: each
// has posted done since its last message from anyone else, and none has a
// turn running, queued or waiting to start.
func (sc *Scheduler) allDone(ctx context.Context, room string) bool {
	s := sc.Store
	rows, err := s.db.QueryContext(ctx, `SELECT name, wake FROM room_members WHERE room = ? AND left_at IS NULL AND mode = 'headless'`, room)
	if err != nil {
		return false
	}
	type member struct{ name, wake string }
	var members []member
	for rows.Next() {
		var m member
		if rows.Scan(&m.name, &m.wake) == nil {
			members = append(members, m)
		}
	}
	rows.Close()
	if len(members) == 0 {
		return false
	}
	for _, m := range members {
		if m.wake != "" || (s.runner != nil && (s.runner.Running(room, m.name) || s.runner.Queued(room, m.name))) {
			return false
		}
		var done, pending sql.NullInt64
		s.db.QueryRowContext(ctx, `SELECT max(id) FROM room_messages WHERE room = ? AND lower(author) = lower(?) AND kind = 'done'`,
			room, m.name).Scan(&done)
		s.db.QueryRowContext(ctx, `SELECT max(id) FROM room_messages WHERE room = ? AND lower(author) != lower(?)
			AND author != 'agent-hub' AND kind NOT IN ('joined', 'left', 'done')
			AND (to_whom = 'all' OR instr(',' || lower(to_whom) || ',', ',' || lower(?) || ',') > 0)`,
			room, m.name, m.name).Scan(&pending)
		if !done.Valid || (pending.Valid && pending.Int64 > done.Int64) {
			return false
		}
	}
	return true
}

// idleSince says whether nothing was said in a room after a time, and no
// turn is running there.
func (sc *Scheduler) idleSince(ctx context.Context, room string, since time.Time) bool {
	s := sc.Store
	var last string
	s.db.QueryRowContext(ctx, `SELECT coalesce((SELECT max(created_at) FROM room_messages WHERE room = ?), created_at) FROM rooms WHERE id = ?`,
		room, room).Scan(&last)
	t, err := time.Parse(time.RFC3339Nano, last)
	if err != nil || t.After(since) {
		return false
	}
	return !sc.busy(ctx, room)
}

// busy says whether any member of a room has a turn running, queued or
// about to start.
func (sc *Scheduler) busy(ctx context.Context, room string) bool {
	s := sc.Store
	rows, err := s.db.QueryContext(ctx, `SELECT name, wake, pending_review FROM room_members WHERE room = ? AND left_at IS NULL`, room)
	if err != nil {
		return true
	}
	defer rows.Close()
	for rows.Next() {
		var name, wake, pending string
		if rows.Scan(&name, &wake, &pending) != nil {
			return true
		}
		if pending != "" || wake != "" || (s.runner != nil && (s.runner.Running(room, name) || s.runner.Queued(room, name))) {
			return true
		}
	}
	return false
}

// RoomRun is how a schedule started a room, for its header.
type RoomRun struct {
	ScheduleID string `json:"id"`
	Template   string `json:"template"`
	AutoEnd    bool   `json:"auto_end"`
	IdleHours  int    `json:"idle_hours"`
	// Ending is set while the schedule will still end the room itself.
	Ending bool `json:"ending"`
}

// ShowSchedule decorates a room's detail with the schedule that started it.
func (s *Store) ShowSchedule(ctx context.Context, r *Room) {
	var x RoomRun
	var ended bool
	err := s.db.QueryRowContext(ctx, `
		SELECT x.schedule, coalesce(t.title, ''), x.auto_end, x.idle_hours, x.ended
		FROM room_schedule_runs x
		LEFT JOIN room_schedules c ON c.id = x.schedule LEFT JOIN room_templates t ON t.id = c.template_id
		WHERE x.room = ?`, r.ID).Scan(&x.ScheduleID, &x.Template, &x.AutoEnd, &x.IdleHours, &ended)
	if err != nil {
		return
	}
	x.Ending = !ended && r.Status == "open" && (x.AutoEnd || x.IdleHours > 0)
	r.Schedule = &x
}

// KeepOpen stops a schedule ending the room it started: the manager wants
// to carry on in it.
func (s *Store) KeepOpen(ctx context.Context, room string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE room_schedule_runs SET ended = 1 WHERE room = ? AND ended = 0`, room)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: no schedule is going to end this room", ErrInvalid)
	}
	s.notice(ctx, room, "message", "The manager keeps this room open: its schedule no longer ends it.")
	s.publish("room.updated", room, "", "manager")
	return nil
}
