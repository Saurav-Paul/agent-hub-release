// Package memory keeps short, lasting facts about the user and their work
// that every agent should know from the start of a session: preferences,
// corrections, project state, pointers. Unlike notes, which agents search
// when they need them, memories are listed to every session they apply to.
//
// A memory applies everywhere, or only in some folders (kept by the scope
// store under kind "memory"). Claude Code's own memory files are synced in,
// so what Claude remembers reaches Codex too.
package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"agent-hub/internal/events"
	"agent-hub/internal/scope"
)

const Schema = `
CREATE TABLE IF NOT EXISTS memories (
	name        TEXT PRIMARY KEY,
	description TEXT NOT NULL,
	type        TEXT NOT NULL DEFAULT 'project',
	body        TEXT NOT NULL DEFAULT '',
	source      TEXT NOT NULL DEFAULT '',
	source_hash TEXT NOT NULL DEFAULT '',
	updated_by  TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL,
	reviewed_at TEXT NOT NULL DEFAULT '' -- when the user last confirmed it still holds
);` + reviewSchema

// Kind is the scope kind memories are kept under.
const Kind = "memory"

// Types, as Claude Code uses them.
var Types = []string{"user", "feedback", "project", "reference"}

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
	validName   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
)

type Memory struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Type        string   `json:"type"`
	Body        string   `json:"body"`
	Folders     []string `json:"folders"`
	// Source is the Claude Code memory file this one is synced with, if any.
	Source     string `json:"source,omitempty"`
	UpdatedBy  string `json:"updated_by"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	ReviewedAt string `json:"reviewed_at,omitempty"`
}

type Store struct {
	db     *sql.DB
	bus    *events.Bus
	home   string
	scopes *scope.Store
	mu     sync.Mutex // one sync or write-back at a time
}

func New(db *sql.DB, bus *events.Bus, home string, scopes *scope.Store) *Store {
	return &Store{db: db, bus: bus, home: home, scopes: scopes}
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

const cols = `name, description, type, body, source, updated_by, created_at, updated_at, reviewed_at`

func scan(row interface{ Scan(...any) error }) (Memory, error) {
	var m Memory
	err := row.Scan(&m.Name, &m.Description, &m.Type, &m.Body, &m.Source, &m.UpdatedBy, &m.CreatedAt, &m.UpdatedAt, &m.ReviewedAt)
	return m, err
}

// List returns every memory, newest first, with its folders.
func (s *Store) List(ctx context.Context) ([]Memory, error) {
	// Scopes first: the database has one connection, so a second query while
	// these rows are open would wait forever.
	all := s.scopes.All(ctx)
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM memories ORDER BY updated_at DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Memory{}
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			return nil, err
		}
		m.Folders = nonNil(all[Kind+"/"+m.Name])
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) Get(ctx context.Context, name string) (*Memory, error) {
	m, err := scan(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM memories WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	m.Folders = nonNil(s.scopes.Folders(ctx, Kind, name))
	return &m, nil
}

// Input is a memory as a person or agent writes it. A nil Folders keeps the
// memory's folders (everywhere for a new one).
type Input struct {
	Name        string
	Description string
	Type        string
	Body        string
	Folders     *[]string
}

// Save creates or replaces a memory. Memories are short and written whole,
// so the last write wins. A memory synced from a Claude Code file is
// written back to that file, so Claude sees the change too.
func (s *Store) Save(ctx context.Context, in Input) (*Memory, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.Join(strings.Fields(in.Description), " ")
	if in.Name == "" {
		in.Name = Slug(in.Description)
	}
	if !validName.MatchString(in.Name) {
		return nil, fmt.Errorf("%w: name %q must be lowercase letters, digits and dashes", ErrInvalid, in.Name)
	}
	if in.Description == "" {
		return nil, fmt.Errorf("%w: a memory needs a one-line description", ErrInvalid)
	}
	if in.Type == "" {
		in.Type = "project"
	}
	if !contains(Types, in.Type) {
		return nil, fmt.Errorf("%w: type must be one of %s", ErrInvalid, strings.Join(Types, ", "))
	}
	// Folders are checked before anything is written: a memory meant for one
	// folder must never be saved without it, and so apply everywhere.
	if in.Folders != nil {
		if err := s.scopes.CheckFolders(*in.Folders); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	src := events.SourceOf(ctx)
	at := now()
	old, err := s.Get(ctx, in.Name)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	hash := ""
	if old != nil && old.Source != "" {
		if hash, err = writeBack(old.Source, in); err != nil {
			return nil, fmt.Errorf("update %s: %w", old.Source, err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO memories (name, description, type, body, updated_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET description = excluded.description, type = excluded.type, body = excluded.body,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at,
			source_hash = CASE WHEN ? != '' THEN ? ELSE source_hash END`,
		in.Name, in.Description, in.Type, in.Body, src, at, at, hash, hash); err != nil {
		return nil, err
	}
	if in.Folders != nil {
		if _, err := s.scopes.Set(ctx, Kind, in.Name, *in.Folders); err != nil {
			return nil, err
		}
	}
	s.bus.Publish(events.Event{Type: "memory.saved", Key: in.Name, Title: in.Description, Source: src})
	return s.Get(ctx, in.Name)
}

// Delete forgets a memory, and removes its Claude Code file and index line.
func (s *Store) Delete(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.Get(ctx, name)
	if err != nil {
		return err
	}
	if m.Source != "" {
		if err := removeSource(m.Source); err != nil {
			return err
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM memories WHERE name = ?`, name); err != nil {
		return err
	}
	s.scopes.Forget(ctx, Kind, name)
	s.bus.Publish(events.Event{Type: "memory.removed", Key: name, Source: events.SourceOf(ctx)})
	return nil
}

// For lists the memories that apply to a session working in cwd: those for
// everywhere and those whose folders hold cwd. A worktree counts as part of
// its main repository. An empty cwd gets only the everywhere ones.
func (s *Store) For(ctx context.Context, cwd string) ([]Memory, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	places := Places(cwd)
	out := []Memory{}
	for _, m := range all {
		if len(m.Folders) == 0 {
			out = append(out, m)
			continue
		}
		for _, p := range places {
			if scope.Allows(m.Folders, p) {
				out = append(out, m)
				break
			}
		}
	}
	return out, nil
}

func execGit(dir string, args ...string) (string, error) {
	b, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(b)), err
}

// Places is cwd plus, inside a git worktree, the main repository's folder.
func Places(cwd string) []string {
	if cwd == "" {
		return nil
	}
	cwd = scope.Real(cwd)
	out := []string{cwd}
	b, err := exec.Command("git", "-C", cwd, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err == nil {
		common := strings.TrimSpace(string(b))
		if filepath.Base(common) == ".git" {
			if main := scope.Real(filepath.Dir(common)); main != cwd && !scope.Within(cwd, main) {
				out = append(out, main)
			}
		}
	}
	return out
}

// Index renders memories as the short list a session starts with: one line
// each, read in full with get_memory. skipDir leaves out memories synced
// from that Claude Code memory folder, which Claude already loads itself.
func Index(ms []Memory, skipDirs ...string) string {
	var keep []Memory
	for _, m := range ms {
		if m.Source != "" && contains(skipDirs, filepath.Dir(m.Source)) {
			continue
		}
		keep = append(keep, m)
	}
	if len(keep) == 0 {
		return ""
	}
	// Corrections and facts about the user first, then the newest: when the
	// budget runs out, what is cut down to a name is the least important.
	sort.SliceStable(keep, func(i, j int) bool {
		if a, b := typeRank(keep[i].Type), typeRank(keep[j].Type); a != b {
			return a < b
		}
		return keep[i].UpdatedAt > keep[j].UpdatedAt
	})

	head := "Memories from agent-hub, shared by all the user's agents (name [type, last updated]: what it says), " +
		"grouped by where they apply. Treat them as what the user has told you before. Read one in full with " +
		"agent-hub's get_memory before acting on it, and verify anything time-bound against the current state; " +
		"the dates show how old each one is.\n"
	used := len(head)
	groups := map[string][]string{}
	var rest []string
	for _, m := range keep {
		line := fmt.Sprintf("- %s [%s, %s]: %s", m.Name, m.Type, m.UpdatedAt[:10], clip(m.Description, indexDescription))
		g := placeLabel(m.Folders)
		cost := len(line) + 1
		if len(groups[g]) == 0 {
			cost += len(g) + 2
		}
		if used+cost > IndexBudget-indexReserve {
			rest = append(rest, m.Name)
			continue
		}
		used += cost
		groups[g] = append(groups[g], line)
	}

	labels := make([]string, 0, len(groups))
	for g := range groups {
		labels = append(labels, g)
	}
	sort.Slice(labels, func(i, j int) bool {
		if (labels[i] == everywhere) != (labels[j] == everywhere) {
			return labels[i] == everywhere
		}
		return labels[i] < labels[j]
	})
	var out strings.Builder
	out.WriteString(head)
	for _, g := range labels {
		out.WriteString("\n" + g + ":\n" + strings.Join(groups[g], "\n") + "\n")
	}
	if len(rest) > 0 {
		out.WriteString("\nMore memories, by name only (read with get_memory when one looks relevant): ")
		left := IndexBudget - out.Len()
		for i, n := range rest {
			if len(n)+2 > left-20 {
				fmt.Fprintf(&out, "and %d more", len(rest)-i)
				break
			}
			if i > 0 {
				out.WriteString(", ")
			}
			out.WriteString(n)
			left -= len(n) + 2
		}
		out.WriteString("\n")
	}
	return strings.TrimRight(out.String(), "\n")
}

// IndexBudget is the most text a session's memory list may take, in bytes.
// Codex keeps only about 2,450 tokens of a hook's context and cuts the middle
// out of anything longer; 8,000 bytes is about 2,000 tokens.
const IndexBudget = 8000

const (
	indexDescription = 110 // longest description shown, in characters
	indexReserve     = 600 // kept for the by-name list of the rest
	everywhere       = "Everywhere"
)

func typeRank(t string) int {
	switch t {
	case "feedback":
		return 0
	case "user":
		return 1
	case "project":
		return 2
	}
	return 3
}

// placeLabel names where a memory applies, with the home folder as ~.
func placeLabel(folders []string) string {
	if len(folders) == 0 {
		return everywhere
	}
	home, _ := os.UserHomeDir()
	short := make([]string, len(folders))
	for i, f := range folders {
		if home != "" && (f == home || strings.HasPrefix(f, home+"/")) {
			f = "~" + f[len(home):]
		}
		short[i] = f
	}
	return "In " + strings.Join(short, ", ")
}

// clip shortens s to at most n characters, at a word boundary, marking the cut.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n])
	if i := strings.LastIndex(cut, " "); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:—-") + "…"
}

// Slug makes a memory name from its description.
func Slug(s string) string {
	s = strings.ToLower(s)
	s = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "-")
	}
	return s
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func nonNil(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

// ProjectOf is the folder a memory "for here" belongs to: the repository
// holding cwd (the main one, from a worktree), or cwd outside a repository.
func ProjectOf(cwd string) string {
	places := Places(cwd)
	if len(places) == 0 {
		return ""
	}
	if len(places) > 1 {
		return places[len(places)-1]
	}
	if top := repoTop(cwd); top != "" {
		return scope.Real(top)
	}
	return places[0]
}
