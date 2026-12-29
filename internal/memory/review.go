package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"

	"agent-hub/internal/events"
	"agent-hub/internal/llm"
)

// Memories go stale: a project moves on and a fact stops holding, yet it
// still loads into every session. The review list surfaces the few that
// most need a look: two that disagree, one marked outdated, one nobody has
// used or confirmed for months.

const reviewSchema = `
CREATE TABLE IF NOT EXISTS memory_conflicts (
	id       INTEGER PRIMARY KEY,
	a        TEXT NOT NULL,
	b        TEXT NOT NULL,
	reason   TEXT NOT NULL,
	found_at TEXT NOT NULL,
	status   TEXT NOT NULL DEFAULT 'open', -- open, resolved
	UNIQUE (a, b)
);
CREATE TABLE IF NOT EXISTS memory_state (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);`

// Migrate adds columns newer than an existing memories table.
func Migrate(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('memories') WHERE name = 'reviewed_at'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := db.Exec(`ALTER TABLE memories ADD COLUMN reviewed_at TEXT NOT NULL DEFAULT ''`)
	return err
}

// StaleAfter is how long a memory may go unused and unconfirmed.
const StaleAfter = 90 * 24 * time.Hour

// outdatedMark is a memory saying it no longer holds. Only such self-labels
// count: "superseded" in running text usually describes something else.
var outdatedMark = regexp.MustCompile(`\b(OUTDATED|SUPERSEDED|OBSOLETE)\b|(?i:\bno longer (true|valid|accurate)\b)`)

// ReviewItem is a memory that needs a look, and why.
type ReviewItem struct {
	Memory
	Reason      string `json:"reason"` // conflict, outdated, stale
	Detail      string `json:"detail"`
	Other       string `json:"other,omitempty"` // the memory it conflicts with
	ConflictID  int64  `json:"conflict_id,omitempty"`
	LastTouched string `json:"last_touched"` // the latest of edited, confirmed and used
}

// Review lists the memories needing a look, most pressing first: conflicts,
// then those marked outdated, then the longest untouched. lastUsed is when
// each memory was last read by an agent.
func (s *Store) Review(ctx context.Context, lastUsed map[string]string) ([]ReviewItem, error) {
	ms, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]Memory{}
	for _, m := range ms {
		byName[m.Name] = m
	}
	touched := func(m Memory) string {
		t := m.UpdatedAt
		for _, x := range []string{m.ReviewedAt, lastUsed[m.Name]} {
			if x > t {
				t = x
			}
		}
		return t
	}
	var out []ReviewItem
	flagged := map[string]bool{}

	type conflict struct {
		id           int64
		a, b, reason string
		found        string
	}
	var cs []conflict
	rows, err := s.db.QueryContext(ctx, `SELECT id, a, b, reason, found_at FROM memory_conflicts WHERE status = 'open' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c conflict
		if err := rows.Scan(&c.id, &c.a, &c.b, &c.reason, &c.found); err != nil {
			rows.Close()
			return nil, err
		}
		cs = append(cs, c)
	}
	rows.Close()
	for _, c := range cs {
		a, okA := byName[c.a]
		b, okB := byName[c.b]
		// Gone, or edited since it was found: the conflict may be settled.
		if !okA || !okB || a.UpdatedAt > c.found || b.UpdatedAt > c.found {
			continue
		}
		out = append(out, ReviewItem{Memory: a, Reason: "conflict", Detail: c.reason, Other: c.b, ConflictID: c.id, LastTouched: touched(a)})
		flagged[c.a], flagged[c.b] = true, true
	}

	var rest []ReviewItem
	cutoff := time.Now().Add(-StaleAfter).UTC().Format(time.RFC3339)
	for _, m := range ms {
		if flagged[m.Name] {
			continue
		}
		t := touched(m)
		switch {
		case m.ReviewedAt < m.UpdatedAt && outdatedMark.MatchString(m.Description+"\n"+m.Body):
			rest = append(rest, ReviewItem{Memory: m, Reason: "outdated", Detail: "It says it no longer holds, yet it still loads into every session.", LastTouched: t})
		case t < cutoff:
			rest = append(rest, ReviewItem{Memory: m, Reason: "stale", Detail: "Not used, edited or confirmed in over 90 days.", LastTouched: t})
		}
	}
	sort.SliceStable(rest, func(i, j int) bool {
		if (rest[i].Reason == "outdated") != (rest[j].Reason == "outdated") {
			return rest[i].Reason == "outdated"
		}
		return rest[i].LastTouched < rest[j].LastTouched
	})
	return append(out, rest...), nil
}

// Confirm records that the user checked a memory and it still holds.
func (s *Store) Confirm(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE memories SET reviewed_at = ? WHERE name = ?`, now(), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.bus.Publish(events.Event{Type: "memory.saved", Key: name, Source: events.SourceOf(ctx)})
	return nil
}

// ResolveConflict marks a conflict as settled without changing either memory.
func (s *Store) ResolveConflict(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE memory_conflicts SET status = 'resolved' WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.bus.Publish(events.Event{Type: "memory.saved", Key: fmt.Sprint(id), Source: events.SourceOf(ctx)})
	return nil
}

const conflictSchema = `{
  "type": "object",
  "properties": {
    "pairs": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "a": {"type": "string"},
          "b": {"type": "string"},
          "reason": {"type": "string"}
        },
        "required": ["a", "b", "reason"]
      }
    }
  },
  "required": ["pairs"]
}`

const conflictPrompt = `These are memories an AI coding agent is given at the start of every session in one place: short facts about the user and their work. Find pairs that cannot both be right: they contradict each other, or the newer one makes the older one outdated (each has its last-updated date). Also report two that say the same thing, as reason "duplicate: …".

Report only clear cases; most pairs are fine, and an empty list is a normal answer. a and b are memory names exactly as given. reason is one sentence the user can act on: what disagrees, and which one looks current.

<memories>
%s
</memories>`

// CheckConflicts asks the model which memories that apply together
// disagree, and records new pairs. It returns how many it found.
func (s *Store) CheckConflicts(ctx context.Context, run llm.Runner) (int, error) {
	ms, err := s.List(ctx)
	if err != nil {
		return 0, err
	}
	// Everywhere ones apply with each folder's, so each folder is checked
	// with them; with no folders at all, the everywhere ones alone.
	var global []Memory
	folders := map[string][]Memory{}
	for _, m := range ms {
		if len(m.Folders) == 0 {
			global = append(global, m)
		}
		for _, f := range m.Folders {
			folders[f] = append(folders[f], m)
		}
	}
	groups := [][]Memory{}
	for _, fm := range folders {
		groups = append(groups, append(append([]Memory{}, global...), fm...))
	}
	if len(folders) == 0 && len(global) > 1 {
		groups = append(groups, global)
	}
	found := 0
	at := now()
	for _, g := range groups {
		if len(g) < 2 {
			continue
		}
		known := map[string]bool{}
		var lines []string
		for _, m := range g {
			known[m.Name] = true
			body := m.Body
			if r := []rune(body); len(r) > 500 {
				body = string(r[:500]) + "…"
			}
			lines = append(lines, fmt.Sprintf("- %s [%s, updated %s]: %s\n  %s", m.Name, m.Type, m.UpdatedAt[:10], m.Description, strings.ReplaceAll(body, "\n", " ")))
		}
		raw, err := run(ctx, fmt.Sprintf(conflictPrompt, strings.Join(lines, "\n")), conflictSchema)
		if err != nil {
			return found, err
		}
		var out struct {
			Pairs []struct{ A, B, Reason string } `json:"pairs"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return found, err
		}
		for _, p := range out.Pairs {
			if !known[p.A] || !known[p.B] || p.A == p.B || strings.TrimSpace(p.Reason) == "" {
				continue
			}
			a, b := p.A, p.B
			if b < a {
				a, b = b, a
			}
			// A pair once resolved stays resolved.
			res, err := s.db.ExecContext(ctx, `INSERT INTO memory_conflicts (a, b, reason, found_at) VALUES (?, ?, ?, ?) ON CONFLICT (a, b) DO NOTHING`, a, b, p.Reason, at)
			if err != nil {
				return found, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				found++
			}
		}
	}
	s.setState(ctx, "conflicts_checked_at", at)
	if found > 0 {
		s.bus.Publish(events.Event{Type: "memory.saved", Key: "conflicts", Source: "agent-hub"})
	}
	return found, nil
}

// ConflictsCheckedAt is when the last conflict check finished.
func (s *Store) ConflictsCheckedAt(ctx context.Context) string {
	return s.state(ctx, "conflicts_checked_at")
}

// WatchConflicts checks for conflicts about once a month.
func (s *Store) WatchConflicts(ctx context.Context, run llm.Runner, every time.Duration) {
	for {
		last, _ := time.Parse(time.RFC3339, s.state(ctx, "conflicts_checked_at"))
		if time.Since(last) > every {
			if n, err := s.CheckConflicts(ctx, run); err != nil {
				log.Printf("memory: conflict check: %v", err)
			} else {
				log.Printf("memory: conflict check found %d new", n)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Hour):
		}
	}
}

func (s *Store) state(ctx context.Context, key string) string {
	var v string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM memory_state WHERE key = ?`, key).Scan(&v); err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("memory: state %s: %v", key, err)
	}
	return v
}

func (s *Store) setState(ctx context.Context, key, value string) {
	s.db.ExecContext(ctx, `INSERT INTO memory_state (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
}
