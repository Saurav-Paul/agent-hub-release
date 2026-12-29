package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"agent-hub/internal/events"
)

// Agents improve skills and agents as they work by suggesting changes; the
// user accepts or dismisses each one. Nothing an agent suggests is installed
// until it is accepted.

const proposalSchema = `
CREATE TABLE IF NOT EXISTS library_proposals (
	id           INTEGER PRIMARY KEY,
	kind         TEXT NOT NULL,
	name         TEXT NOT NULL,
	reason       TEXT NOT NULL,
	edits        TEXT NOT NULL DEFAULT '[]', -- JSON []Edit
	description  TEXT,                       -- a new description, or NULL to keep it
	body         TEXT NOT NULL DEFAULT '',   -- the whole body, for a new item
	base_version INTEGER NOT NULL DEFAULT 0, -- 0: proposes a new item
	source       TEXT NOT NULL DEFAULT '',
	status       TEXT NOT NULL DEFAULT 'open', -- open, accepted, dismissed
	created_at   TEXT NOT NULL,
	decided_at   TEXT
);
CREATE INDEX IF NOT EXISTS library_proposals_open ON library_proposals(status, kind, name);
`

// Edit replaces old text with new in the body (File empty or SKILL.md) or in
// one of a skill's files. An empty Old with a File that does not exist yet
// creates that file.
type Edit struct {
	File string `json:"file,omitempty"`
	Old  string `json:"old_text"`
	New  string `json:"new_text"`
}

type Proposal struct {
	ID          int64      `json:"id"`
	Kind        Kind       `json:"kind"`
	Name        string     `json:"name"`
	Reason      string     `json:"reason"`
	Edits       []Edit     `json:"edits"`
	Description *string    `json:"description,omitempty"`
	New         bool       `json:"new"`
	BaseVersion int        `json:"base_version"`
	Source      string     `json:"source"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	DecidedAt   *time.Time `json:"decided_at,omitempty"`
	// Before and After show the change against the item as it is now. Error
	// says why it no longer applies, if it does not.
	Before *Change `json:"before,omitempty"`
	After  *Change `json:"after,omitempty"`
	Error  string  `json:"error,omitempty"`
	body   string
}

// Change is the part of an item a proposal touches.
type Change struct {
	Description string            `json:"description"`
	Body        string            `json:"body"`
	Files       map[string]string `json:"files,omitempty"` // only files the proposal edits
}

// Suggest records a proposed change. For an item that does not exist yet,
// description and body make a new one. Edits are checked against the
// current item now, so the agent learns at once if its old_text is wrong.
func (s *Store) Suggest(ctx context.Context, kind Kind, name, reason string, edits []Edit, description *string, body string) (*Proposal, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	if strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("%w: say why, so the user can judge the change", ErrInvalid)
	}
	p := &Proposal{Kind: kind, Name: name, Reason: reason, Edits: edits, Description: description, body: body}
	it, files, err := s.load(ctx, kind, name)
	switch {
	case errors.Is(err, ErrNotFound):
		if description == nil || strings.TrimSpace(*description) == "" || strings.TrimSpace(body) == "" {
			return nil, fmt.Errorf("%w: %s %s does not exist; to propose a new one give description and body", ErrInvalid, kind, name)
		}
		if len(edits) > 0 {
			return nil, fmt.Errorf("%w: %s %s does not exist, so there is nothing to edit", ErrInvalid, kind, name)
		}
		p.New = true
	case err != nil:
		return nil, err
	default:
		if len(edits) == 0 && description == nil {
			return nil, fmt.Errorf("%w: no change given; pass edits or a description", ErrInvalid)
		}
		if _, _, err := applyEdits(it, files, p); err != nil {
			return nil, err
		}
		p.BaseVersion = it.Version
	}
	ej, _ := json.Marshal(nonNilEdits(edits))
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO library_proposals (kind, name, reason, edits, description, body, base_version, source, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		kind, name, reason, string(ej), description, body, p.BaseVersion, events.SourceOf(ctx), now())
	if err != nil {
		return nil, err
	}
	p.ID, _ = res.LastInsertId()
	s.bus.Publish(events.Event{Type: "proposal.created", Key: string(kind) + "/" + name, Title: reason, Source: events.SourceOf(ctx)})
	return s.Proposal(ctx, p.ID)
}

func nonNilEdits(e []Edit) []Edit {
	if e == nil {
		return []Edit{}
	}
	return e
}

// applyEdits returns the item's fields and files with the proposal applied.
func applyEdits(it *Item, files []File, p *Proposal) (Fields, []File, error) {
	f := Fields{it.Description, it.Extra, it.Body}
	if p.Description != nil {
		f.Description = *p.Description
	}
	out := make([]File, len(files))
	copy(out, files)
	for i, e := range p.Edits {
		where := strings.TrimSpace(e.File)
		if where == "" || strings.EqualFold(where, "SKILL.md") || (it.Kind == Agent && where == it.Name+".md") {
			body, err := replaceOnce(f.Body, e.Old, e.New)
			if err != nil {
				return Fields{}, nil, fmt.Errorf("%w: edit %d: %v", ErrInvalid, i+1, err)
			}
			f.Body = body
			continue
		}
		if it.Kind != Skill {
			return Fields{}, nil, fmt.Errorf("%w: edit %d: agents have no files besides their instructions", ErrInvalid, i+1)
		}
		p2, err := checkPath(where)
		if err != nil {
			return Fields{}, nil, err
		}
		j := -1
		for k := range out {
			if out[k].Path == p2 {
				j = k
			}
		}
		if j < 0 {
			if e.Old != "" {
				return Fields{}, nil, fmt.Errorf("%w: edit %d: %s has no file %s; leave old_text empty to create it", ErrInvalid, i+1, it.Name, p2)
			}
			exec := strings.HasSuffix(p2, ".sh") || strings.HasSuffix(p2, ".py")
			out = append(out, File{FileInfo: FileInfo{Path: p2, Exec: exec, Text: true}, Content: []byte(e.New)})
			continue
		}
		if !out[j].Text {
			return Fields{}, nil, fmt.Errorf("%w: edit %d: %s is a binary file", ErrInvalid, i+1, p2)
		}
		c, err := replaceOnce(string(out[j].Content), e.Old, e.New)
		if err != nil {
			return Fields{}, nil, fmt.Errorf("%w: edit %d in %s: %v", ErrInvalid, i+1, p2, err)
		}
		nf := out[j]
		nf.Content = []byte(c)
		out[j] = nf
	}
	return f, out, nil
}

func replaceOnce(s, old, new string) (string, error) {
	if old == "" {
		// Appending is the one edit that needs no anchor.
		if !strings.HasSuffix(s, "\n") && s != "" {
			s += "\n"
		}
		return s + new, nil
	}
	switch n := strings.Count(s, old); n {
	case 1:
		return strings.Replace(s, old, new, 1), nil
	case 0:
		return "", errors.New("old_text not found; copy it exactly from get_skill")
	default:
		return "", fmt.Errorf("old_text occurs %d times; include more surrounding text", n)
	}
}

func (s *Store) Proposals(ctx context.Context, status string) ([]Proposal, error) {
	q := `SELECT id FROM library_proposals`
	args := []any{}
	if status != "" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY id DESC LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	out := []Proposal{}
	for _, id := range ids {
		p, err := s.Proposal(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, nil
}

// Proposal reads one suggestion, with its change worked out against the
// item as it is now.
func (s *Store) Proposal(ctx context.Context, id int64) (*Proposal, error) {
	p := &Proposal{ID: id}
	var edits, created string
	var desc, decided sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT kind, name, reason, edits, description, body, base_version, source, status, created_at, decided_at
		FROM library_proposals WHERE id = ?`, id).
		Scan(&p.Kind, &p.Name, &p.Reason, &edits, &desc, &p.body, &p.BaseVersion, &p.Source, &p.Status, &created, &decided)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("suggestion %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(edits), &p.Edits)
	if desc.Valid {
		p.Description = &desc.String
	}
	p.New = p.BaseVersion == 0
	p.CreatedAt = parseTime(created)
	if decided.Valid {
		t := parseTime(decided.String)
		p.DecidedAt = &t
	}
	if p.Status != "open" {
		return p, nil
	}

	it, files, err := s.load(ctx, p.Kind, p.Name)
	if p.New {
		if err == nil {
			p.Error = fmt.Sprintf("a %s named %s exists now", p.Kind, p.Name)
			return p, nil
		}
		p.Before = &Change{}
		p.After = &Change{Description: deref(p.Description), Body: p.body}
		return p, nil
	}
	if err != nil {
		p.Error = "it was deleted"
		return p, nil
	}
	f, after, err := applyEdits(it, files, p)
	if err != nil {
		p.Error = "it changed since, and this no longer applies: " + err.Error()
		return p, nil
	}
	p.Before = &Change{Description: it.Description, Body: it.Body, Files: map[string]string{}}
	p.After = &Change{Description: f.Description, Body: f.Body, Files: map[string]string{}}
	for _, e := range p.Edits {
		path := strings.TrimSpace(e.File)
		if path == "" || strings.EqualFold(path, "SKILL.md") || path == it.Name+".md" {
			continue
		}
		p.Before.Files[path] = fileText(files, path)
		p.After.Files[path] = fileText(after, path)
	}
	return p, nil
}

func fileText(files []File, path string) string {
	for _, f := range files {
		if f.Path == path {
			return string(f.Content)
		}
	}
	return ""
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Accept applies a suggestion as a new version, credited to the agent that
// made it, and installs it wherever the item is switched on. A new item is
// installed into the targets given.
func (s *Store) Accept(ctx context.Context, id int64, targets []string) (*Item, error) {
	decideMu.Lock()
	defer decideMu.Unlock()
	p, err := s.Proposal(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.Status != "open" {
		return nil, fmt.Errorf("%w: suggestion %d is already %s", ErrConflict, id, p.Status)
	}
	if p.Error != "" {
		return nil, fmt.Errorf("%w: %s", ErrConflict, p.Error)
	}
	ctx = events.WithSource(ctx, p.Source)
	var it *Item
	if p.New {
		it, err = s.Save(ctx, p.Kind, p.Name, Fields{Description: p.After.Description, Body: p.After.Body}, 0)
		if err == nil {
			for _, t := range targets {
				if it2, err := s.SetTarget(ctx, p.Kind, p.Name, t, true, false); err == nil {
					it = it2
				}
			}
		}
	} else {
		cur, files, lerr := s.load(ctx, p.Kind, p.Name)
		if lerr != nil {
			return nil, lerr
		}
		f, all, aerr := applyEdits(cur, files, p)
		if aerr != nil {
			return nil, aerr
		}
		it, err = s.replace(ctx, p.Kind, p.Name, f, all, cur.Version, p.Reason)
	}
	if err != nil {
		return nil, err
	}
	s.decide(ctx, id, "accepted")
	return it, nil
}

func (s *Store) Dismiss(ctx context.Context, id int64) error {
	decideMu.Lock()
	defer decideMu.Unlock()
	p, err := s.Proposal(ctx, id)
	if err != nil {
		return err
	}
	if p.Status != "open" {
		return fmt.Errorf("%w: suggestion %d is already %s", ErrConflict, id, p.Status)
	}
	s.decide(ctx, id, "dismissed")
	return nil
}

// decideMu makes deciding a suggestion one step, so it is applied at most
// once. It is not s.mu, which Save takes inside Accept.
var decideMu sync.Mutex

func (s *Store) decide(ctx context.Context, id int64, status string) {
	s.db.ExecContext(ctx, `UPDATE library_proposals SET status = ?, decided_at = ? WHERE id = ?`, status, now(), id)
	var kind, name string
	s.db.QueryRowContext(ctx, `SELECT kind, name FROM library_proposals WHERE id = ?`, id).Scan(&kind, &name)
	s.bus.Publish(events.Event{Type: "proposal." + status, Key: kind + "/" + name})
}

// OpenCounts is how many open suggestions each item has, keyed kind/name.
func (s *Store) OpenCounts(ctx context.Context) map[string]int {
	out := map[string]int{}
	rows, err := s.db.QueryContext(ctx, `SELECT kind, name, count(*) FROM library_proposals WHERE status = 'open' GROUP BY kind, name`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, n string
		var c int
		if rows.Scan(&k, &n, &c) == nil {
			out[k+"/"+n] = c
		}
	}
	return out
}
