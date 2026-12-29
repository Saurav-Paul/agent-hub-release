// Package sessions learns from finished agent sessions. When a Claude Code
// or Codex session ends, its transcript is read once: what it used (skills,
// agents, servers, memories) is counted, and for a real conversation Claude
// is asked what, if anything, is worth keeping. Those proposals wait for the
// user; nothing is saved until they accept it.
package sessions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agent-hub/internal/activity"
	"agent-hub/internal/events"
	"agent-hub/internal/kb"
	"agent-hub/internal/llm"
	"agent-hub/internal/memory"
	"agent-hub/internal/projects"
)

const Schema = `
CREATE TABLE IF NOT EXISTS session_reads (
	agent   TEXT NOT NULL,
	session TEXT NOT NULL,
	path    TEXT NOT NULL,
	lines   INTEGER NOT NULL, -- how far the transcript has been read
	reviewed INTEGER NOT NULL DEFAULT 0, -- how far it has been reviewed for things to keep
	at      TEXT NOT NULL,
	PRIMARY KEY (agent, session)
);
CREATE TABLE IF NOT EXISTS usage (
	id      INTEGER PRIMARY KEY,
	at      TEXT NOT NULL,
	agent   TEXT NOT NULL,
	session TEXT NOT NULL,
	folder  TEXT NOT NULL DEFAULT '',
	kind    TEXT NOT NULL, -- skill, agent, server, memory
	name    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS usage_kind ON usage (kind, name, at);
CREATE TABLE IF NOT EXISTS captures (
	id         INTEGER PRIMARY KEY,
	kind       TEXT NOT NULL,              -- memory, note
	agent      TEXT NOT NULL,
	session    TEXT NOT NULL,
	folder     TEXT NOT NULL DEFAULT '',
	type       TEXT NOT NULL DEFAULT '',   -- a memory's type
	title      TEXT NOT NULL,              -- a memory's description, a note's title
	area       TEXT NOT NULL DEFAULT '',
	tags       TEXT NOT NULL DEFAULT '[]',
	body       TEXT NOT NULL,
	scope      TEXT NOT NULL DEFAULT '',   -- project, everywhere
	update_of  TEXT NOT NULL DEFAULT '',   -- the memory it corrects
	why        TEXT NOT NULL DEFAULT '',
	status     TEXT NOT NULL DEFAULT 'open', -- open, accepted, dismissed
	result     TEXT NOT NULL DEFAULT '',   -- the memory or note it became
	created_at TEXT NOT NULL,
	decided_at TEXT
);
CREATE INDEX IF NOT EXISTS captures_status ON captures (status, id);
`

// Keep is how long usage is kept.
const Keep = 90 * 24 * time.Hour

// MinMessages is how many messages the person must have written before a
// session is worth reviewing; quick questions and scripted runs are not.
const MinMessages = 3

var ErrNotFound = errors.New("not found")

// Migrate adds columns newer than existing tables.
func Migrate(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('session_reads') WHERE name = 'reviewed'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	// Sessions read before reviews were tracked count as reviewed up to there.
	if _, err := db.Exec(`ALTER TABLE session_reads ADD COLUMN reviewed INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	_, err := db.Exec(`UPDATE session_reads SET reviewed = lines`)
	return err
}

type Service struct {
	Projects    *projects.Store // optional board for follow-ups from finished sessions
	db          *sql.DB
	bus         *events.Bus
	mem         *memory.Store
	notes       *kb.Store
	run         llm.Runner
	home        string
	queue       chan job
	summaries   chan roomDraft
	summarizing sync.Map // room ID while a pinned summary is queued or running
	drafts      chan roomDraft
	taskNotes   chan taskDraft
	drafting    sync.Map // room ID -> struct{} while queued or running
}

type job struct {
	agent    string
	session  string
	path     string
	cwd      string
	ended    time.Time // the review can sit in the queue past midnight
	backfill bool      // count usage only
}

func New(db *sql.DB, bus *events.Bus, mem *memory.Store, notes *kb.Store, run llm.Runner, home string) *Service {
	return &Service{db: db, bus: bus, mem: mem, notes: notes, run: run, home: home, queue: make(chan job, 64), drafts: make(chan roomDraft, 16), taskNotes: make(chan taskDraft, 16), summaries: make(chan roomDraft, 16)}
}

// Source is how an agent appears as the author of what it wrote.
func Source(agent string) string {
	if agent == "codex" {
		return "codex-mcp-client"
	}
	return "claude-code"
}

// HookInput is what a SessionEnd hook sends on stdin.
type HookInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
}

// End queues a finished session. It returns at once; the hook must not wait.
func (s *Service) End(agent string, in HookInput) error {
	if agent != "claude" && agent != "codex" {
		return fmt.Errorf("unknown agent %q", agent)
	}
	if in.SessionID == "" {
		return nil
	}
	path := in.TranscriptPath
	if path == "" && agent == "codex" {
		m, _ := filepath.Glob(filepath.Join(s.home, ".codex", "sessions", "*", "*", "*", "*"+in.SessionID+".jsonl"))
		if len(m) > 0 {
			path = m[len(m)-1]
		}
	}
	if path == "" {
		return errors.New("no transcript")
	}
	select {
	case s.queue <- job{agent: agent, session: in.SessionID, path: path, cwd: in.Cwd, ended: time.Now()}:
	default:
		log.Printf("sessions: queue full, skipped %s %s", agent, in.SessionID)
	}
	return nil
}

// Run works through finished sessions one at a time until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case d := <-s.summaries:
			s.runRoomSummary(ctx, d)
		case d := <-s.drafts:
			s.runRoomDraft(ctx, d)
		case d := <-s.taskNotes:
			s.runTaskDraft(ctx, d)
		case j := <-s.queue:
			// Let the agent finish writing the transcript.
			time.Sleep(3 * time.Second)
			if err := s.process(ctx, j); err != nil {
				log.Printf("sessions: %s %s: %v", j.agent, j.session, err)
			}
		}
	}
}

func (s *Service) process(ctx context.Context, j job) error {
	var from, reviewed int
	err := s.db.QueryRowContext(ctx, `SELECT lines, reviewed FROM session_reads WHERE agent = ? AND session = ?`, j.agent, j.session).Scan(&from, &reviewed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	read := ReadClaude
	if j.agent == "codex" {
		read = ReadCodex
	}
	t, err := read(j.path, from)
	if err != nil {
		return err
	}
	if t.Lines <= from {
		return nil
	}
	if t.Cwd == "" {
		t.Cwd = j.cwd
	}
	if j.backfill {
		reviewed = t.Lines // history is only counted, never reviewed
	}
	if err := s.record(ctx, j, t, reviewed); err != nil {
		return err
	}
	if j.backfill || s.run == nil {
		return nil
	}
	// A session resumed and closed again adds up: review everything said
	// since the last review, once it holds enough of the person's messages.
	if reviewed != from {
		if t, err = read(j.path, reviewed); err != nil {
			return err
		}
		if t.Cwd == "" {
			t.Cwd = j.cwd
		}
	}
	if t.UserMessages < MinMessages {
		return nil
	}
	if err := s.propose(ctx, j, t); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE session_reads SET reviewed = ? WHERE agent = ? AND session = ?`, t.Lines, j.agent, j.session)
	return err
}

// record counts what the session used and remembers how far it was read.
func (s *Service) record(ctx context.Context, j job, t *Transcript, reviewed int) error {
	files := map[string]string{} // Claude memory file -> memory name
	for _, u := range t.Uses {
		if u.Kind == "memory-file" {
			ms, err := s.mem.List(ctx)
			if err != nil {
				return err
			}
			for _, m := range ms {
				if m.Source != "" {
					files[m.Source] = m.Name
				}
			}
			break
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cutoff := time.Now().Add(-Keep)
	for _, u := range t.Uses {
		kind, name := u.Kind, u.Name
		if kind == "memory-file" {
			if kind, name = "memory", files[u.Name]; name == "" {
				continue
			}
		}
		if u.At.Before(cutoff) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage (at, agent, session, folder, kind, name) VALUES (?, ?, ?, ?, ?, ?)`,
			u.At.UTC().Format(time.RFC3339Nano), j.agent, j.session, t.Cwd, kind, name); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO session_reads (agent, session, path, lines, reviewed, at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (agent, session) DO UPDATE SET lines = excluded.lines, reviewed = excluded.reviewed, path = excluded.path, at = excluded.at`,
		j.agent, j.session, j.path, t.Lines, reviewed, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit()
}

// KeepActivityUsage is the activity log's BeforePrune: what agents read
// through agent-hub's tools (notes, skills, memories, servers) is copied
// from the entries about to be pruned into usage, so the usage counts keep
// their 90 days after the short-lived activity log forgets them. Entries
// already older than Keep are not worth copying.
func (s *Service) KeepActivityUsage(ctx context.Context, tx *sql.Tx, before string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO usage (at, agent, session, folder, kind, name)
		SELECT at, actor, session, folder,
			CASE tool WHEN 'get_note' THEN 'note' WHEN 'get_skill' THEN 'skill' WHEN 'get_memory' THEN 'memory' ELSE 'server' END,
			CASE WHEN tool IN ('call_tool', 'describe_server') THEN server ELSE target END
		FROM activity
		WHERE kind = 'call' AND at < ? AND at >= ?
		  AND ((tool IN ('get_note', 'get_skill', 'get_memory') AND target <> '')
		    OR (tool IN ('call_tool', 'describe_server') AND server <> ''))`,
		before, activity.Cutoff(time.Now().Add(-Keep)))
	return err
}

// Folders lists the folders agents used things in over usage's 90 days,
// most recent first: the activity log forgets folders after a few days.
func (s *Service) Folders(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT folder FROM usage WHERE folder != '' GROUP BY folder ORDER BY max(at) DESC LIMIT 30`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var f string
		if rows.Scan(&f) == nil {
			out = append(out, f)
		}
	}
	return out, rows.Err()
}

// Prune drops usage older than Keep.
func (s *Service) Prune(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM usage WHERE at < ?`, activity.Cutoff(time.Now().Add(-Keep)))
	return err
}

// Backfill counts usage in the sessions of the last 90 days that have not
// been read yet, so the usage view starts with history. It proposes nothing.
func (s *Service) Backfill(ctx context.Context) {
	cutoff := time.Now().Add(-Keep)
	var jobs []job
	claude, _ := filepath.Glob(filepath.Join(s.home, ".claude", "projects", "*", "*.jsonl"))
	for _, p := range claude {
		jobs = append(jobs, job{agent: "claude", session: strings.TrimSuffix(filepath.Base(p), ".jsonl"), path: p, backfill: true})
	}
	codex, _ := filepath.Glob(filepath.Join(s.home, ".codex", "sessions", "*", "*", "*", "rollout-*.jsonl"))
	for _, p := range codex {
		base := strings.TrimSuffix(filepath.Base(p), ".jsonl")
		id := base
		if len(base) > 36 {
			id = base[len(base)-36:] // rollout-<time>-<uuid>
		}
		jobs = append(jobs, job{agent: "codex", session: id, path: p, backfill: true})
	}
	n := 0
	for _, j := range jobs {
		if ctx.Err() != nil {
			return
		}
		if fi, err := os.Stat(j.path); err != nil || fi.ModTime().Before(cutoff) {
			continue
		}
		var seen int
		if s.db.QueryRowContext(ctx, `SELECT count(*) FROM session_reads WHERE agent = ? AND session = ?`, j.agent, j.session).Scan(&seen); seen > 0 {
			continue
		}
		if err := s.process(ctx, j); err != nil {
			log.Printf("sessions: backfill %s: %v", j.path, err)
			continue
		}
		n++
	}
	if n > 0 {
		log.Printf("sessions: counted usage in %d past sessions", n)
		s.bus.Publish(events.Event{Type: "usage.updated", Source: "agent-hub"})
	}
}

// Count is how often something was used in the last 90 days.
type Count struct {
	Uses int    `json:"uses"`
	Last string `json:"last_used,omitempty"`
}

// Counts is usage by kind and name: what sessions used (from transcripts)
// and what agents read through agent-hub's tools (from the activity log).
func (s *Service) Counts(ctx context.Context) (map[string]map[string]Count, string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT kind, name, count(*), max(at), min(at) FROM (
			SELECT kind, name, at FROM usage
			UNION ALL SELECT 'note', target, at FROM activity WHERE kind = 'call' AND tool = 'get_note' AND target <> ''
			UNION ALL SELECT 'skill', target, at FROM activity WHERE kind = 'call' AND tool = 'get_skill' AND target <> ''
			UNION ALL SELECT 'memory', target, at FROM activity WHERE kind = 'call' AND tool = 'get_memory' AND target <> ''
			UNION ALL SELECT 'server', server, at FROM activity WHERE kind = 'call' AND tool IN ('call_tool', 'describe_server') AND server <> ''
		) GROUP BY kind, name`)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := map[string]map[string]Count{}
	since := ""
	for rows.Next() {
		var kind, name, last, first string
		var c Count
		if err := rows.Scan(&kind, &name, &c.Uses, &last, &first); err != nil {
			return nil, "", err
		}
		c.Last = last
		if out[kind] == nil {
			out[kind] = map[string]Count{}
		}
		out[kind][name] = c
		if since == "" || first < since {
			since = first
		}
	}
	return out, since, rows.Err()
}
