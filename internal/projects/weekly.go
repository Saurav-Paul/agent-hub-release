package projects

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Keep the last move into each milestone. Editing a task's note, deadline
// or title must not be mistaken for moving it into review again.
const weeklySchema = `
CREATE TABLE IF NOT EXISTS project_moves (
 task INTEGER NOT NULL REFERENCES project_tasks(id) ON DELETE CASCADE,
 status TEXT NOT NULL, moved TEXT NOT NULL, PRIMARY KEY(task, status)
);
CREATE TRIGGER IF NOT EXISTS project_move_insert AFTER INSERT ON project_tasks
WHEN NEW.status IN ('review','done') BEGIN
 INSERT INTO project_moves VALUES(NEW.id, NEW.status, NEW.updated_at);
END;
CREATE TRIGGER IF NOT EXISTS project_move_update AFTER UPDATE OF status ON project_tasks
WHEN NEW.status != OLD.status AND NEW.status IN ('review','done') BEGIN
 INSERT OR REPLACE INTO project_moves VALUES(NEW.id, NEW.status, NEW.updated_at);
END;
INSERT OR IGNORE INTO project_moves
 SELECT id,status,coalesce(nullif(done_at,''),updated_at) FROM project_tasks WHERE status IN ('review','done');
CREATE TABLE IF NOT EXISTS project_weeks (
 project TEXT PRIMARY KEY REFERENCES projects(slug) ON UPDATE CASCADE ON DELETE CASCADE,
 week TEXT NOT NULL, snapshot TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS note_check (
 id INTEGER PRIMARY KEY CHECK(id=1), month TEXT NOT NULL, findings TEXT NOT NULL
);
`

type WeekTask struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Due   string `json:"due,omitempty"`
}

type Week struct {
	Project string     `json:"project"`
	Start   string     `json:"start"`
	AsOf    time.Time  `json:"as_of"`
	Review  []WeekTask `json:"review"`
	Done    []WeekTask `json:"done"`
	Stale   []WeekTask `json:"stale"`
	Due     []WeekTask `json:"due"`
}

// RefreshWeeks pins one snapshot per board per local week. Catch up on
// startup if the hub was asleep on Monday. Never replace the editable summary.
func (s *Store) RefreshWeeks(ctx context.Context, monday, at time.Time) error {
	start := monday.Format(time.DateOnly)
	rows, err := s.db.QueryContext(ctx, `SELECT slug FROM projects WHERE NOT EXISTS
 (SELECT 1 FROM project_weeks WHERE project=slug AND week>=?)`, start)
	if err != nil {
		return err
	}
	var slugs []string
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			rows.Close()
			return err
		}
		slugs = append(slugs, slug)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, slug := range slugs {
		prev, err := s.Weeks(ctx, slug)
		if err != nil {
			return err
		}
		since := monday.AddDate(0, 0, -7)
		if len(prev) > 0 && prev[0].AsOf.After(since) {
			since = prev[0].AsOf
		}
		w := Week{Project: slug, Start: start, AsOf: at, Review: []WeekTask{}, Done: []WeekTask{}, Stale: []WeekTask{}, Due: []WeekTask{}}
		if err := s.fillWeek(ctx, &w, since, monday.AddDate(0, 0, 7)); err != nil {
			return err
		}
		payload, err := json.Marshal(w)
		if err != nil {
			return err
		}
		if _, err = s.db.ExecContext(ctx, `INSERT INTO project_weeks VALUES(?,?,?) ON CONFLICT(project) DO UPDATE SET
   week=excluded.week,snapshot=excluded.snapshot WHERE week<excluded.week`, slug, start, string(payload)); err != nil {
			return err
		}
		s.publish(slug, "Weekly summary", "agent-hub")
	}
	return nil
}

func (s *Store) fillWeek(ctx context.Context, w *Week, since, end time.Time) error {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id,t.title,t.due,m.status FROM project_tasks t
 JOIN project_moves m ON m.task=t.id WHERE t.project=? AND rtrim(m.moved,'Z')>rtrim(?,'Z') AND rtrim(m.moved,'Z')<=rtrim(?,'Z')
 UNION ALL SELECT id,title,due,'stale' FROM project_tasks WHERE project=? AND status IN ('todo','doing') AND rtrim(updated_at,'Z')<=rtrim(?,'Z')
 UNION ALL SELECT id,title,due,'due' FROM project_tasks WHERE project=? AND status IN ('todo','doing','review') AND due>=? AND due<?
 ORDER BY 3,1`, w.Project, since.UTC().Format(time.RFC3339Nano), w.AsOf.UTC().Format(time.RFC3339Nano),
		w.Project, w.AsOf.AddDate(0, 0, -3).UTC().Format(time.RFC3339Nano), w.Project, w.Start, end.Format(time.DateOnly))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t WeekTask
		var group string
		if err := rows.Scan(&t.ID, &t.Title, &t.Due, &group); err != nil {
			return err
		}
		switch group {
		case Review:
			w.Review = append(w.Review, t)
		case Done:
			w.Done = append(w.Done, t)
		case "stale":
			w.Stale = append(w.Stale, t)
		case "due":
			w.Due = append(w.Due, t)
		}
	}
	return rows.Err()
}

// Weeks returns the latest pinned summaries, optionally for just one board.
func (s *Store) Weeks(ctx context.Context, slug string) ([]Week, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT snapshot FROM project_weeks WHERE ?='' OR project=? ORDER BY project`, slug, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Week{}
	for rows.Next() {
		var raw string
		var w Week
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &w); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Focus prioritizes overdue, today, then the next two days. Within
// each band prefer higher priority, nearer deadlines, then stale work.
func (s *Store) Focus(ctx context.Context) ([]Task, error) {
	now := s.Today()
	rows, err := s.db.QueryContext(ctx, `SELECT * FROM (SELECT `+taskCols+` AS blocked FROM project_tasks
 WHERE status IN ('todo','doing')) WHERE NOT blocked ORDER BY
 CASE WHEN due='' THEN 3 WHEN due<? THEN 0 WHEN due=? THEN 1 WHEN due<=? THEN 2 ELSE 3 END,
 priority='high' DESC,priority='low',due='',due,updated_at,id LIMIT 3`,
		now.Format(time.DateOnly), now.Format(time.DateOnly), now.AddDate(0, 0, 2).Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	return scanTasks(rows)
}

type NoteFinding struct {
	Slug    string   `json:"slug"`
	Title   string   `json:"title"`
	Version int      `json:"version"`
	Missing []string `json:"missing"`
}

func (s *Store) CheckedMonth(ctx context.Context) (string, error) {
	var month string
	err := s.db.QueryRowContext(ctx, `SELECT month FROM note_check`).Scan(&month)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return month, err
}

func (s *Store) SaveFindings(ctx context.Context, month string, items []NoteFinding) error {
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO note_check VALUES(1,?,?)`, month, string(raw))
	if err == nil {
		s.publish("", "Monthly note check", "agent-hub")
	}
	return err
}

func (s *Store) Findings(ctx context.Context) ([]NoteFinding, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT findings FROM note_check`).Scan(&raw)
	items := []NoteFinding{}
	if errors.Is(err, sql.ErrNoRows) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(raw), &items)
	return items, err
}
