package library

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// A served skill is not installed as files: agent-hub lists it to every
// agent that connects over MCP, and the agent reads it with get_skill. Its
// scripts are written to a cache folder agent-hub owns, so agents run the
// real files instead of retyping them.
const servedSchema = `
CREATE TABLE IF NOT EXISTS library_served (
	kind TEXT NOT NULL,
	name TEXT NOT NULL,
	PRIMARY KEY (kind, name),
	FOREIGN KEY (kind, name) REFERENCES library(kind, name) ON DELETE CASCADE
);
`

func (s *Store) cacheRoot() string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(s.home, "Library", "Caches", "agent-hub", "skills")
	}
	return filepath.Join(s.home, ".cache", "agent-hub", "skills")
}

func (s *Store) served(ctx context.Context, kind Kind, name string) bool {
	var n int
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM library_served WHERE kind = ? AND name = ?`, kind, name).Scan(&n)
	return n > 0
}

// SetServed switches serving a skill over MCP on or off.
func (s *Store) SetServed(ctx context.Context, kind Kind, name string, on bool) (*Item, error) {
	if kind != Skill {
		return nil, fmt.Errorf("%w: only skills can be served; agents are read from their folders", ErrInvalid)
	}
	s.mu.Lock()
	it, files, err := s.load(ctx, kind, name)
	if err == nil {
		if on {
			_, err = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO library_served (kind, name) VALUES (?, ?)`, kind, name)
		} else {
			_, err = s.db.ExecContext(ctx, `DELETE FROM library_served WHERE kind = ? AND name = ?`, kind, name)
			os.RemoveAll(filepath.Join(s.cacheRoot(), name))
		}
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	it.Served = on
	it.Targets = s.statuses(ctx, it, files)
	s.mu.Unlock()
	s.publish("library.saved", kind, name, "")
	return it, nil
}

// ServedSkills lists the skills served over MCP.
func (s *Store) ServedSkills(ctx context.Context) ([]Summary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT l.name, l.description FROM library l
		JOIN library_served v ON v.kind = l.kind AND v.name = l.name
		WHERE l.kind = ? ORDER BY l.name`, Skill)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		x := Summary{Kind: Skill, Served: true}
		if err := rows.Scan(&x.Name, &x.Description); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

const cacheStamp = ".agent-hub-version"

// SkillDir writes a skill with files to the cache, unless the cached copy is
// already this version, and returns its folder. A skill without files has no
// folder and returns "".
func (s *Store) SkillDir(ctx context.Context, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, files, err := s.load(ctx, Skill, name)
	if err != nil || len(files) == 0 {
		return "", err
	}
	dir := filepath.Join(s.cacheRoot(), name)
	stamp := strconv.Itoa(it.Version)
	if b, err := os.ReadFile(filepath.Join(dir, cacheStamp)); err == nil && strings.TrimSpace(string(b)) == stamp {
		return dir, nil
	}
	out, err := render(it, files, "claude")
	if err != nil {
		return "", err
	}
	execs := map[string]bool{}
	for _, f := range files {
		execs[f.Path] = f.Exec
	}
	out[cacheStamp] = []byte(stamp + "\n")
	if err := os.MkdirAll(s.cacheRoot(), 0o755); err != nil {
		return "", err
	}
	return dir, writeDir(dir, out, execs)
}
