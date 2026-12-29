// Package scope keeps where each skill, agent and MCP server may be used:
// everywhere (no folders, the default) or only in given folders and below.
package scope

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agent-hub/internal/events"
)

var ErrInvalid = errors.New("invalid")

const Schema = `
CREATE TABLE IF NOT EXISTS scopes (
	kind       TEXT NOT NULL, -- skill, agent, server
	name       TEXT NOT NULL,
	folders    TEXT NOT NULL DEFAULT '[]',
	updated_by TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL,
	PRIMARY KEY (kind, name)
);
`

var Kinds = []string{"skill", "agent", "server", "memory"}

type Store struct {
	db   *sql.DB
	bus  *events.Bus
	home string
	// Check says whether the item exists. Apply brings installed copies in
	// line with a new scope; an error puts the old scope back.
	Check func(ctx context.Context, kind, name string) error
	Apply func(ctx context.Context, kind, name string) error
}

func New(db *sql.DB, bus *events.Bus, home string) *Store {
	return &Store{db: db, bus: bus, home: home}
}

// Folders is where the item may be used; nil means everywhere.
func (s *Store) Folders(ctx context.Context, kind, name string) []string {
	var raw string
	if s == nil || s.db.QueryRowContext(ctx, `SELECT folders FROM scopes WHERE kind = ? AND name = ?`, kind, name).Scan(&raw) != nil {
		return nil
	}
	var out []string
	json.Unmarshal([]byte(raw), &out)
	return out
}

// All maps "kind/name" to folders, for items limited to some.
func (s *Store) All(ctx context.Context) map[string][]string {
	out := map[string][]string{}
	if s == nil {
		return out
	}
	rows, err := s.db.QueryContext(ctx, `SELECT kind, name, folders FROM scopes`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, n, raw string
		if rows.Scan(&k, &n, &raw) == nil {
			var f []string
			if json.Unmarshal([]byte(raw), &f) == nil && len(f) > 0 {
				out[k+"/"+n] = f
			}
		}
	}
	return out
}

// Set limits an item to folders, or with none makes it available everywhere.
func (s *Store) Set(ctx context.Context, kind, name string, folders []string) ([]string, error) {
	if !valid(kind) {
		return nil, fmt.Errorf("%w kind %q: want skill, agent or server", ErrInvalid, kind)
	}
	clean, err := s.normalize(folders)
	if err != nil {
		return nil, err
	}
	if s.Check != nil {
		if err := s.Check(ctx, kind, name); err != nil {
			return nil, err
		}
	}
	old := s.Folders(ctx, kind, name)
	if err := s.save(ctx, kind, name, clean); err != nil {
		return nil, err
	}
	if s.Apply != nil {
		if err := s.Apply(ctx, kind, name); err != nil {
			s.save(ctx, kind, name, old)
			s.Apply(ctx, kind, name)
			return nil, err
		}
	}
	if s.bus != nil {
		s.bus.Publish(events.Event{Type: "scope.saved", Key: kind + "/" + name, Title: strings.Join(clean, ", "), Source: events.SourceOf(ctx)})
	}
	return clean, nil
}

// Forget drops an item's scope, when the item itself is deleted.
func (s *Store) Forget(ctx context.Context, kind, name string) {
	if s != nil {
		s.db.ExecContext(ctx, `DELETE FROM scopes WHERE kind = ? AND name = ?`, kind, name)
	}
}

func (s *Store) save(ctx context.Context, kind, name string, folders []string) error {
	if len(folders) == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM scopes WHERE kind = ? AND name = ?`, kind, name)
		return err
	}
	b, _ := json.Marshal(folders)
	_, err := s.db.ExecContext(ctx, `INSERT INTO scopes (kind, name, folders, updated_by, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (kind, name) DO UPDATE SET folders = excluded.folders, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		kind, name, string(b), events.SourceOf(ctx), time.Now().UTC().Format(time.RFC3339))
	return err
}

// CheckFolders says whether Set would take these folders, without saving anything.
func (s *Store) CheckFolders(folders []string) error {
	_, err := s.normalize(folders)
	return err
}

// normalize makes folders absolute, real and distinct, and drops any inside
// another (that one already covers it).
func (s *Store) normalize(folders []string) ([]string, error) {
	var out []string
	for _, f := range folders {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if f == "~" || strings.HasPrefix(f, "~/") {
			f = filepath.Join(s.home, f[1:])
		}
		if !filepath.IsAbs(f) {
			return nil, fmt.Errorf("%w folder %q: give a full path, like ~/Developments/project", ErrInvalid, f)
		}
		real := Real(f)
		info, err := os.Stat(real)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("%w folder %q: no such folder", ErrInvalid, f)
		}
		if real == "/" || real == Real(s.home) {
			return nil, fmt.Errorf("%w folder %q: that is everywhere; leave the folders empty instead", ErrInvalid, f)
		}
		out = append(out, real)
	}
	sort.Strings(out)
	var kept []string
	for _, f := range out {
		if len(kept) > 0 && Within(f, kept[len(kept)-1]) {
			continue // same folder, or inside one already kept
		}
		kept = append(kept, f)
	}
	return kept, nil
}

// Real resolves symlinks (on macOS /tmp is /private/tmp) where it can.
func Real(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// Within says whether path is folder or inside it.
func Within(path, folder string) bool {
	return path == folder || strings.HasPrefix(path, strings.TrimSuffix(folder, "/")+"/")
}

// Allows says whether an item limited to folders may be used from cwd. An
// unknown cwd is allowed only for items available everywhere.
func Allows(folders []string, cwd string) bool {
	if len(folders) == 0 {
		return true
	}
	if cwd == "" {
		return false
	}
	cwd = Real(cwd)
	for _, f := range folders {
		if Within(cwd, f) {
			return true
		}
	}
	return false
}

func valid(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}
	return false
}
