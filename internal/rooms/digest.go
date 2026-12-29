package rooms

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// A digest says what the rooms did while the manager was away: which ran,
// what their boards finished, what their agents changed and used, and what
// waits on the manager now. It is read from what the rooms already record.

// Digest is the rooms' side of the morning digest.
type Digest struct {
	FollowUps []CheckResult  `json:"follow_ups,omitempty"`
	Since     string         `json:"since"`
	Rooms     []DigestRoom   `json:"rooms"`
	Failed    []ScheduleMiss `json:"failed"`  // scheduled rooms that did not start
	Waiting   int            `json:"waiting"` // questions to the manager, in all open rooms
	Reviews   int            `json:"reviews"` // turns waiting for the manager's approval
	Totals    DigestTotals   `json:"totals"`
}

type CheckResult struct {
	Room    string `json:"room"`
	Message int64  `json:"message"`
	Task    string `json:"task"`
	Verdict string `json:"verdict"`
	Body    string `json:"body"`
	At      string `json:"at"`
}

// DigestTotals add up the rooms in a digest.
type DigestTotals struct {
	Rooms     int     `json:"rooms"`
	Messages  int     `json:"messages"`
	TasksDone int     `json:"tasks_done"`
	Files     int     `json:"files"`
	Add       int     `json:"add"`
	Del       int     `json:"del"`
	Tokens    int64   `json:"tokens"`
	Cost      float64 `json:"cost"`
}

// DigestRoom is one room that did something since, or needs the manager.
type DigestRoom struct {
	ID        string        `json:"id"`
	Title     string        `json:"title"`
	Status    string        `json:"status"`
	Folder    string        `json:"folder"`
	CreatedAt string        `json:"created_at"`
	UpdatedAt string        `json:"updated_at"`
	New       bool          `json:"new"`             // opened since
	Scheduled bool          `json:"scheduled"`       // a schedule started it
	Ended     string        `json:"ended,omitempty"` // itself or by hand, when it ended since
	Messages  int           `json:"messages"`        // from agents and the manager, since
	TasksDone []string      `json:"tasks_done"`
	TasksOpen int           `json:"tasks_open"`
	Changes   ChangeSummary `json:"changes"` // what its write agents changed since
	Tokens    int64         `json:"tokens"`  // its agents' totals so far
	Cost      float64       `json:"cost"`
	Errors    []string      `json:"errors"`  // headless members whose last turn failed
	Waiting   int           `json:"waiting"` // questions to the manager
	Reviews   []string      `json:"reviews"` // write agents whose turn waits for approval
}

// ScheduleMiss is a scheduled room that failed to start.
type ScheduleMiss struct {
	Schedule string `json:"schedule"`
	Template string `json:"template"`
	At       string `json:"at"`
	Result   string `json:"result"`
}

// maxDigestRooms is the most rooms a digest lists.
const maxDigestRooms = 60

// Digest gathers what happened in rooms since a time.
func (s *Store) Digest(ctx context.Context, since time.Time) (*Digest, error) {
	// Removing Z keeps variable-width UTC fractions in chronological order.
	stamp := since.UTC().Format(time.RFC3339Nano)
	from := strings.TrimSuffix(stamp, "Z")
	d := &Digest{Since: stamp, Rooms: []DigestRoom{}, Failed: []ScheduleMiss{}}
	checks, err := s.db.QueryContext(ctx, digestResults, from)
	if err != nil {
		return nil, err
	}
	defer checks.Close()
	for checks.Next() {
		var c CheckResult
		if err := checks.Scan(&c.Room, &c.Message, &c.Task, &c.Verdict, &c.Body, &c.At); err != nil {
			return nil, err
		}
		c.Body = strings.TrimPrefix(c.Body, "**Follow-up · "+c.Verdict+"**\n\n")
		d.FollowUps = append(d.FollowUps, c)
	}
	if err := checks.Err(); err != nil {
		return nil, err
	}
	// Rooms active since, and open rooms waiting on the manager or stuck.
	rows, err := s.db.QueryContext(ctx, `
		SELECT id FROM rooms r WHERE r.kind!='assistant' AND (rtrim(r.updated_at,'Z') >= ?1 OR rtrim(r.created_at,'Z') >= ?1
		   OR EXISTS (SELECT 1 FROM room_tasks t WHERE t.room = r.id AND rtrim(t.updated_at,'Z') >= ?1)
		   OR EXISTS (SELECT 1 FROM room_turn_log l WHERE l.room = r.id AND l.type = 'changes' AND rtrim(l.at,'Z') >= ?1)
		   OR (r.status = 'open' AND EXISTS (SELECT 1 FROM room_members m WHERE m.room = r.id AND m.left_at IS NULL AND (m.last_error != '' OR m.pending_review != '')))
		   OR (r.status = 'open' AND EXISTS (SELECT 1 FROM room_messages q WHERE q.room = r.id AND (q.kind = 'question' OR q.state = 'needs approval'))))
		ORDER BY r.updated_at DESC`, from)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		r, err := s.Get(ctx, id)
		if err != nil {
			continue // deleted meanwhile
		}
		x, err := s.digestRoom(ctx, r, from)
		if err != nil {
			return nil, err
		}
		active := x.New || x.Ended != "" || x.Messages > 0 || len(x.TasksDone) > 0 || x.Changes.Files > 0
		if r.Status == "open" {
			d.Waiting += x.Waiting
			d.Reviews += len(x.Reviews)
		}
		if !active && !(r.Status == "open" && (x.Waiting > 0 || len(x.Errors) > 0 || len(x.Reviews) > 0)) {
			continue
		}
		if len(d.Rooms) == maxDigestRooms {
			continue // still counted in Waiting
		}
		d.Rooms = append(d.Rooms, x)
		t := &d.Totals
		t.Rooms++
		t.Messages += x.Messages
		t.TasksDone += len(x.TasksDone)
		t.Files += x.Changes.Files
		t.Add += x.Changes.Add
		t.Del += x.Changes.Del
		t.Tokens += x.Tokens
		t.Cost += x.Cost
	}
	// Rooms waiting on the manager first, then the most recent.
	sort.SliceStable(d.Rooms, func(i, j int) bool {
		a, b := d.Rooms[i], d.Rooms[j]
		if wa, wb := a.Waiting+len(a.Reviews) > 0, b.Waiting+len(b.Reviews) > 0; wa != wb {
			return wa
		}
		return a.UpdatedAt > b.UpdatedAt
	})
	fails, err := s.db.QueryContext(ctx, `
		SELECT h.schedule, coalesce(t.title,substr(o.task,1,100), ''), h.at, h.result FROM room_schedule_history h
		JOIN room_schedules c ON c.id = h.schedule LEFT JOIN room_templates t ON t.id = c.template_id
		LEFT JOIN room_schedule_once o ON o.schedule=h.schedule WHERE h.room = '' AND rtrim(h.at,'Z') >= ? ORDER BY h.id DESC LIMIT 20`, from)
	if err != nil {
		return nil, err
	}
	defer fails.Close()
	for fails.Next() {
		var m ScheduleMiss
		if err := fails.Scan(&m.Schedule, &m.Template, &m.At, &m.Result); err != nil {
			return nil, err
		}
		d.Failed = append(d.Failed, m)
	}
	return d, fails.Err()
}

func (s *Store) digestRoom(ctx context.Context, r *Room, from string) (DigestRoom, error) {
	x := DigestRoom{
		ID: r.ID, Title: r.Title, Status: r.Status, Folder: r.Folder,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, New: strings.TrimSuffix(r.CreatedAt, "Z") >= from,
		Waiting: r.Waiting, TasksDone: []string{}, Errors: []string{}, Reviews: []string{},
	}
	for _, m := range r.Members {
		if m.Tokens != nil {
			x.Tokens += *m.Tokens
		}
		if m.Cost != nil {
			x.Cost += *m.Cost
		}
		if m.Headless && m.In() && m.PendingReview != "" {
			x.Reviews = append(x.Reviews, m.Name)
		}
		if m.Headless && m.In() && m.LastError != "" {
			x.Errors = append(x.Errors, fmt.Sprintf("%s: %s", m.Name, clip(m.LastError, 160)))
		}
	}
	var scheduled, itself int
	s.db.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM room_schedule_history WHERE room = ?1),
		EXISTS (SELECT 1 FROM room_messages WHERE room = ?1 AND author = 'agent-hub' AND body LIKE 'This scheduled room ended itself, since %')`,
		r.ID).Scan(&scheduled, &itself)
	x.Scheduled = scheduled == 1
	if r.Status != "open" && strings.TrimSuffix(r.UpdatedAt, "Z") >= from {
		x.Ended = "by hand"
		if itself == 1 {
			x.Ended = "itself"
		}
	}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM room_messages WHERE room = ? AND rtrim(created_at,'Z') >= ? AND author != 'agent-hub'`, r.ID, from).Scan(&x.Messages); err != nil {
		return x, err
	}
	tasks, err := s.Tasks(ctx, r.ID)
	if err != nil {
		return x, err
	}
	for _, t := range tasks {
		switch {
		case t.Status != "done":
			x.TasksOpen++
		case strings.TrimSuffix(t.UpdatedAt, "Z") >= from:
			x.TasksDone = append(x.TasksDone, t.Title)
		}
	}
	// What write agents changed: each file once, with its line counts summed.
	rows, err := s.db.QueryContext(ctx, `SELECT text FROM room_turn_log WHERE room = ? AND type = 'changes' AND rtrim(at,'Z') >= ? ORDER BY id`, r.ID, from)
	if err != nil {
		return x, err
	}
	defer rows.Close()
	files := map[string]bool{}
	more := 0
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return x, err
		}
		var c struct {
			Files []FileChange
			More  int
		}
		if json.Unmarshal(data, &c) != nil {
			continue
		}
		for _, f := range c.Files {
			files[f.Path] = true
			x.Changes.Add += f.Add
			x.Changes.Del += f.Del
		}
		more += c.More
	}
	x.Changes.Files = len(files) + more
	return x, rows.Err()
}

const digestSchema = `
CREATE TABLE IF NOT EXISTS hub_reminders ( -- reminders agent-hub sends, and the last slot each was sent for
	name TEXT PRIMARY KEY,
	slot TEXT NOT NULL
);
`

// Remind says whether a reminder is due for a slot, such as a date, and
// records that it is sent: once per slot, across restarts.
func (s *Store) Remind(ctx context.Context, name, slot string) bool {
	res, err := s.db.ExecContext(ctx, `INSERT INTO hub_reminders (name, slot) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET slot = excluded.slot WHERE slot < excluded.slot`, name, slot)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// RoomBrief is a room in a list of rooms to tidy.
type RoomBrief struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Folder    string `json:"folder"`
	UpdatedAt string `json:"updated_at"`
}

// Untouched lists rooms of a status that nothing happened in since before,
// oldest first.
func (s *Store) Untouched(ctx context.Context, status string, before time.Time, limit int) ([]RoomBrief, error) {
	// Board changes and file changes count as activity too.
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, status, folder, updated_at FROM rooms r
		WHERE r.kind!='assistant' AND status = ?1 AND rtrim(updated_at,'Z') < ?2
		  AND NOT EXISTS (SELECT 1 FROM room_tasks t WHERE t.room = r.id AND rtrim(t.updated_at,'Z') >= ?2)
		  AND NOT EXISTS (SELECT 1 FROM room_turn_log l WHERE l.room = r.id AND rtrim(l.at,'Z') >= ?2)
		ORDER BY updated_at LIMIT ?3`, status, strings.TrimSuffix(before.UTC().Format(time.RFC3339Nano), "Z"), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoomBrief{}
	for rows.Next() {
		var b RoomBrief
		if err := rows.Scan(&b.ID, &b.Title, &b.Status, &b.Folder, &b.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
