package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Workspace is how a task of a project gets a checkout of its own: a
// command run, without a shell, in Dir (relative to the project's first
// folder) when the manager asks for it. Its words may hold {branch},
// {ticket}, {id} and {slug}; {branch} comes from the task's ticket.
type Workspace struct {
	Dir     string `json:"dir"`
	Command string `json:"command"`
}

// placeholderRe finds {name} in a word of the command.
var placeholderRe = regexp.MustCompile(`\{([a-z]+)\}`)

// safeValue is what a placeholder may become: no spaces, quotes, shell
// characters or leading dash, so a value can never turn into an option.
var safeValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

func (w Workspace) check() error {
	if utf8.RuneCountInString(w.Command) > 500 || strings.TrimSpace(w.Command) == "" {
		return fmt.Errorf("%w: a workspace needs a command of at most 500 characters", ErrInvalid)
	}
	if filepath.IsAbs(w.Dir) || strings.Contains(filepath.ToSlash(filepath.Clean("/"+w.Dir)), "..") || strings.HasPrefix(filepath.Clean(w.Dir), "..") {
		return fmt.Errorf("%w: dir is a folder inside the project's first folder", ErrInvalid)
	}
	for _, m := range placeholderRe.FindAllStringSubmatch(w.Command, -1) {
		switch m[1] {
		case "branch", "ticket", "id", "slug":
		default:
			return fmt.Errorf("%w: unknown placeholder {%s}; use {branch}, {ticket}, {id} or {slug}", ErrInvalid, m[1])
		}
	}
	return nil
}

// Needs says which placeholders the command uses.
func (w Workspace) Needs(name string) bool { return strings.Contains(w.Command, "{"+name+"}") }

// Args are the command's words with the placeholders filled in.
func (w Workspace) Args(values map[string]string) ([]string, error) {
	words := strings.Fields(w.Command)
	for i, word := range words {
		var bad error
		words[i] = placeholderRe.ReplaceAllStringFunc(word, func(m string) string {
			name := m[1 : len(m)-1]
			v := values[name]
			if !safeValue.MatchString(v) || strings.Contains(v, "..") {
				bad = fmt.Errorf("%w: {%s} would be %q, which is not a safe value", ErrInvalid, name, v)
			}
			return v
		})
		if bad != nil {
			return nil, bad
		}
	}
	return words, nil
}

// SetWorkspace sets or, with nil, clears a project's workspace command.
// Only the manager sets it: it is run on their click.
func (s *Store) SetWorkspace(ctx context.Context, slug string, w *Workspace) (*Project, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	value := ""
	if w != nil {
		w.Dir, w.Command = strings.TrimSpace(w.Dir), strings.TrimSpace(w.Command)
		if err := w.check(); err != nil {
			return nil, err
		}
		b, _ := json.Marshal(w)
		value = string(b)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET workspace = ?, updated_at = ? WHERE slug = ?`, value, now(), slug)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("%w: no project %s", ErrNotFound, slug)
	}
	s.publish(slug, slug, "manager")
	return s.Project(ctx, slug)
}
