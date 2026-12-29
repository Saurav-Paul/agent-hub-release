// Package library holds the user's skills and agents. The database keeps
// the master copy; each item is installed as files into the coding agents
// the user switches on for it (see install.go).
package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agent-hub/internal/events"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("changed since that version")
	ErrInvalid  = errors.New("invalid")
	// ErrDiskChanged means the installed files were edited outside agent-hub
	// since it last wrote them; it will not overwrite or delete them unasked.
	ErrDiskChanged = errors.New("changed on disk since agent-hub last wrote it")
)

type Kind string

const (
	Skill Kind = "skill"
	Agent Kind = "agent"
)

func ParseKind(s string) (Kind, error) {
	switch Kind(s) {
	case Skill, Agent:
		return Kind(s), nil
	}
	return "", fmt.Errorf("%w kind %q: want skill or agent", ErrInvalid, s)
}

// Same rule Claude Code applies to skill names.
var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

type Item struct {
	Kind        Kind       `json:"kind"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Extra       string     `json:"extra"` // other frontmatter, as YAML
	Body        string     `json:"body"`
	Files       []FileInfo `json:"files"` // skills only; SKILL.md itself is Body
	Version     int        `json:"version"`
	UpdatedBy   string     `json:"updated_by"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Targets     []Status   `json:"targets"`
	Served      bool       `json:"served"`  // listed to agents over MCP instead of installed
	Folders     []string   `json:"folders"` // where it may be used; empty is everywhere
	Builtin     bool       `json:"builtin"` // shipped with agent-hub
}

type FileInfo struct {
	Path string `json:"path"`
	Size int    `json:"size"`
	Text bool   `json:"text"`
	Exec bool   `json:"exec"`
}

type File struct {
	FileInfo
	Content []byte `json:"-"`
}

type Summary struct {
	Kind        Kind      `json:"kind"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Files       int       `json:"files"`
	Version     int       `json:"version"`
	UpdatedBy   string    `json:"updated_by"`
	UpdatedAt   time.Time `json:"updated_at"`
	Targets     []Status  `json:"targets"`
	Suggestions int       `json:"suggestions"` // open suggestions from agents
	Served      bool      `json:"served"`
	Folders     []string  `json:"folders"`
	Builtin     bool      `json:"builtin"` // shipped with agent-hub
}

// Schema is applied by storage.Open.
const Schema = baseSchema + historySchema + proposalSchema + searchSchema + servedSchema + builtinSchema

const baseSchema = `
CREATE TABLE IF NOT EXISTS library (
	kind        TEXT NOT NULL,
	name        TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	extra       TEXT NOT NULL DEFAULT '',
	body        TEXT NOT NULL DEFAULT '',
	version     INTEGER NOT NULL DEFAULT 1,
	updated_by  TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL,
	PRIMARY KEY (kind, name)
);
CREATE TABLE IF NOT EXISTS library_files (
	kind    TEXT NOT NULL,
	name    TEXT NOT NULL,
	path    TEXT NOT NULL,
	content BLOB NOT NULL,
	exec    INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (kind, name, path),
	FOREIGN KEY (kind, name) REFERENCES library(kind, name) ON DELETE CASCADE
);
-- One row per agent an item is installed into. hash is what agent-hub last
-- wrote (or found, on import), so edits made on disk since can be told apart.
CREATE TABLE IF NOT EXISTS library_installs (
	kind    TEXT NOT NULL,
	name    TEXT NOT NULL,
	target  TEXT NOT NULL,
	hash    TEXT NOT NULL DEFAULT '',
	version INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (kind, name, target),
	FOREIGN KEY (kind, name) REFERENCES library(kind, name) ON DELETE CASCADE
);
`

type Store struct {
	db   *sql.DB
	bus  *events.Bus
	home string     // where the agents' folders live; the user's home
	mu   sync.Mutex // one change at a time, database and files together
	// Scopes limits items to folders; nil leaves every item global.
	Scopes Folders
}

// New wraps a database with Schema applied. home is the directory holding
// .claude, .agents and .codex. bus may be nil.
func New(db *sql.DB, bus *events.Bus, home string) *Store {
	return &Store{db: db, bus: bus, home: home}
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func checkName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%w name %q: use lowercase letters, digits and dashes", ErrInvalid, name)
	}
	return nil
}

// checkPath validates a skill file path: relative, inside the skill, and not
// SKILL.md, which is the item's body.
func checkPath(p string) (string, error) {
	clean := path.Clean(strings.TrimPrefix(p, "/"))
	if p == "" || clean == "." || strings.HasPrefix(clean, "../") || clean == ".." || strings.Contains(p, "\\") {
		return "", fmt.Errorf("%w file path %q", ErrInvalid, p)
	}
	if strings.EqualFold(clean, "SKILL.md") {
		return "", fmt.Errorf("%w file path: SKILL.md is the skill's body", ErrInvalid)
	}
	return clean, nil
}

func isText(b []byte) bool {
	return utf8.Valid(b) && !strings.ContainsRune(string(b), 0)
}

// ---- reading ----

func (s *Store) List(ctx context.Context, kind Kind) ([]Summary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT l.kind, l.name, l.description, l.version, l.updated_by, l.updated_at,
			(SELECT count(*) FROM library_files f WHERE f.kind = l.kind AND f.name = l.name)
		FROM library l WHERE l.kind = ? ORDER BY l.name`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		var x Summary
		var at string
		if err := rows.Scan(&x.Kind, &x.Name, &x.Description, &x.Version, &x.UpdatedBy, &at, &x.Files); err != nil {
			return nil, err
		}
		x.UpdatedAt = parseTime(at)
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	open := s.OpenCounts(ctx)
	for i := range out {
		out[i].Suggestions = open[string(kind)+"/"+out[i].Name]
		it, files, err := s.load(ctx, out[i].Kind, out[i].Name)
		if err != nil {
			return nil, err
		}
		out[i].Targets = s.statuses(ctx, it, files)
		out[i].Served = s.served(ctx, out[i].Kind, out[i].Name)
		out[i].Folders = it.Folders
		out[i].Builtin = it.Builtin
	}
	return out, nil
}

// Get returns an item with its file list and install status.
func (s *Store) Get(ctx context.Context, kind Kind, name string) (*Item, error) {
	it, files, err := s.load(ctx, kind, name)
	if err != nil {
		return nil, err
	}
	it.Targets = s.statuses(ctx, it, files)
	return it, nil
}

// Rendered is the item as one target's agent sees it: SKILL.md, the Claude
// agent file, or the Codex agent role.
func (s *Store) Rendered(ctx context.Context, kind Kind, name, target string) ([]byte, error) {
	it, files, err := s.load(ctx, kind, name)
	if err != nil {
		return nil, err
	}
	out, err := render(it, files, target)
	if err != nil {
		return nil, err
	}
	return out[mainFile(kind)], nil
}

func (s *Store) File(ctx context.Context, kind Kind, name, p string) (*File, error) {
	var f File
	var exec int
	err := s.db.QueryRowContext(ctx, `SELECT path, content, exec FROM library_files WHERE kind = ? AND name = ? AND path = ?`,
		kind, name, p).Scan(&f.Path, &f.Content, &exec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("file %s in %s %s: %w", p, kind, name, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	f.Size, f.Text, f.Exec = len(f.Content), isText(f.Content), exec == 1
	return &f, nil
}

func (s *Store) load(ctx context.Context, kind Kind, name string) (*Item, []File, error) {
	it := &Item{Kind: kind, Name: name}
	var created, updated string
	err := s.db.QueryRowContext(ctx, `
		SELECT description, extra, body, version, updated_by, created_at, updated_at
		FROM library WHERE kind = ? AND name = ?`, kind, name).
		Scan(&it.Description, &it.Extra, &it.Body, &it.Version, &it.UpdatedBy, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, fmt.Errorf("%s %s: %w", kind, name, ErrNotFound)
	}
	if err != nil {
		return nil, nil, err
	}
	it.Served = s.served(ctx, kind, name)
	it.Folders = nonNil(s.folders(ctx, kind, name))
	it.Builtin = isBuiltin(kind, name)
	it.CreatedAt, it.UpdatedAt = parseTime(created), parseTime(updated)

	rows, err := s.db.QueryContext(ctx, `SELECT path, content, exec FROM library_files WHERE kind = ? AND name = ? ORDER BY path`, kind, name)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var files []File
	it.Files = []FileInfo{}
	for rows.Next() {
		var f File
		var exec int
		if err := rows.Scan(&f.Path, &f.Content, &exec); err != nil {
			return nil, nil, err
		}
		f.Size, f.Text, f.Exec = len(f.Content), isText(f.Content), exec == 1
		files = append(files, f)
		it.Files = append(it.Files, f.FileInfo)
	}
	return it, files, rows.Err()
}

// ---- writing ----

// Fields are the parts of an item a save replaces.
type Fields struct {
	Description string
	Extra       string
	Body        string
}

// Save creates an item (baseVersion 0) or updates the version the caller
// read, then installs it into the agents it is switched on for.
func (s *Store) Save(ctx context.Context, kind Kind, name string, f Fields, baseVersion int) (*Item, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	if err := checkExtra(f.Extra); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.write(ctx, kind, name, baseVersion, func(tx *sql.Tx, src, at string) error {
		if baseVersion == 0 {
			_, err := tx.ExecContext(ctx, `
				INSERT INTO library (kind, name, description, extra, body, updated_by, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, kind, name, f.Description, f.Extra, f.Body, src, at, at)
			if err != nil && strings.Contains(err.Error(), "UNIQUE") {
				return fmt.Errorf("%s %s already exists: %w", kind, name, ErrConflict)
			}
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE library SET description = ?, extra = ?, body = ? WHERE kind = ? AND name = ?`,
			f.Description, f.Extra, f.Body, kind, name)
		return err
	}); err != nil {
		return nil, err
	}
	return s.afterWrite(ctx, kind, name)
}

// PutFile adds or replaces one of a skill's files.
func (s *Store) PutFile(ctx context.Context, kind Kind, name, p string, content []byte, exec bool, baseVersion int) (*Item, error) {
	if kind != Skill {
		return nil, fmt.Errorf("%w: only skills have files", ErrInvalid)
	}
	p, err := checkPath(p)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.write(ctx, kind, name, baseVersion, func(tx *sql.Tx, _, _ string) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO library_files (kind, name, path, content, exec) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (kind, name, path) DO UPDATE SET content = excluded.content, exec = excluded.exec`,
			kind, name, p, content, boolInt(exec))
		return err
	}); err != nil {
		return nil, err
	}
	return s.afterWrite(ctx, kind, name)
}

func (s *Store) DeleteFile(ctx context.Context, kind Kind, name, p string, baseVersion int) (*Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.write(ctx, kind, name, baseVersion, func(tx *sql.Tx, _, _ string) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM library_files WHERE kind = ? AND name = ? AND path = ?`, kind, name, p)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("file %s: %w", p, ErrNotFound)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return s.afterWrite(ctx, kind, name)
}

// write runs change in a transaction and bumps the item's version, checking
// that the caller edited the current one. baseVersion 0 means create.
func (s *Store) write(ctx context.Context, kind Kind, name string, baseVersion int, change func(tx *sql.Tx, src, at string) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	src, at := events.SourceOf(ctx), now()
	if baseVersion > 0 {
		res, err := tx.ExecContext(ctx, `
			UPDATE library SET version = version + 1, updated_by = ?, updated_at = ?
			WHERE kind = ? AND name = ? AND version = ?`, src, at, kind, name, baseVersion)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var exists int
			tx.QueryRowContext(ctx, `SELECT count(*) FROM library WHERE kind = ? AND name = ?`, kind, name).Scan(&exists)
			if exists == 0 {
				return fmt.Errorf("%s %s: %w", kind, name, ErrNotFound)
			}
			return fmt.Errorf("%s %s %w; read it again", kind, name, ErrConflict)
		}
	} else if baseVersion < 0 {
		return fmt.Errorf("%w version", ErrInvalid)
	}
	if err := change(tx, src, at); err != nil {
		return err
	}
	return tx.Commit()
}

// afterWrite installs the new version where it is switched on and tells
// listeners. Install problems do not fail the save: they show in the status.
func (s *Store) afterWrite(ctx context.Context, kind Kind, name string) (*Item, error) {
	return s.afterWriteNote(ctx, kind, name, "")
}

func (s *Store) afterWriteNote(ctx context.Context, kind Kind, name, note string) (*Item, error) {
	it, files, err := s.load(ctx, kind, name)
	if err != nil {
		return nil, err
	}
	s.snapshot(ctx, it, files, note)
	for _, t := range s.enabled(ctx, kind, name) {
		s.installTarget(ctx, it, files, t, false)
	}
	it.Targets = s.statuses(ctx, it, files)
	s.publish("library.saved", it.Kind, it.Name, it.UpdatedBy)
	return it, nil
}

// Delete removes an item and its installed files. Files edited on disk are
// left alone unless force is set.
func (s *Store) Delete(ctx context.Context, kind Kind, name string, force bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, files, err := s.load(ctx, kind, name)
	if err != nil {
		return err
	}
	for _, t := range s.enabled(ctx, kind, name) {
		if err := s.uninstallTarget(ctx, it, files, t, force); err != nil {
			return err
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM library WHERE kind = ? AND name = ?`, kind, name); err != nil {
		return err
	}
	if kind == Skill {
		os.RemoveAll(filepath.Join(s.cacheRoot(), name)) // the script cache is agent-hub's own
	}
	s.publish("library.removed", kind, name, events.SourceOf(ctx))
	return nil
}

func (s *Store) publish(typ string, kind Kind, name, source string) {
	s.bus.Publish(events.Event{Type: typ, Key: string(kind) + "/" + name, Title: name, Source: source})
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func eventImported(n int) events.Event {
	return events.Event{Type: "library.saved", Key: "import", Title: fmt.Sprintf("%d imported", n), Source: "imported"}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
