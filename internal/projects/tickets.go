package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// TicketFeed says which open taskdock tickets come to a board as
// suggestions: those assigned to Assignee, in taskdock project Project
// when set, that carry one of Labels or name Repo in their description.
// With neither, the board takes the assignee's tickets no other board
// claims.
type TicketFeed struct {
	Assignee string `json:"assignee"`
	Project  string `json:"project,omitempty"` // a taskdock project key, such as PRO

	Labels []string `json:"labels,omitempty"`
	Repo   string   `json:"repo,omitempty"`
}

func (f *TicketFeed) check() error {
	f.Assignee, f.Repo, f.Project = strings.TrimSpace(f.Assignee), strings.TrimSpace(f.Repo), strings.ToUpper(strings.TrimSpace(f.Project))
	if len(f.Project) > 20 {
		return fmt.Errorf("%w: a taskdock project key is at most 20 characters", ErrInvalid)
	}
	if f.Assignee == "" || len(f.Assignee) > 100 {
		return fmt.Errorf("%w: a ticket feed needs the assignee whose tickets it takes", ErrInvalid)
	}
	var labels []string
	for _, l := range f.Labels {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" && !slices.Contains(labels, l) {
			labels = append(labels, l)
		}
	}
	if len(labels) > 20 || len(f.Repo) > 200 {
		return fmt.Errorf("%w: at most 20 labels and a repo name of 200 characters", ErrInvalid)
	}
	f.Labels = labels
	return nil
}

// Match says how well a ticket fits the feed: 2 when it names the repo, 1
// for a label (on the ticket, or as a word of its title), 0 for a
// catch-all feed, -1 when it does not fit.
func (f TicketFeed) Match(project, assignee, title string, labels []string, description string) int {
	if !strings.EqualFold(f.Assignee, assignee) || f.Project != "" && !strings.EqualFold(f.Project, project) {
		return -1
	}
	if f.Repo == "" && len(f.Labels) == 0 {
		return 0
	}
	if f.Repo != "" && repoLine(f.Repo).MatchString(description) {
		return 2
	}
	for _, l := range labels {
		if slices.Contains(f.Labels, strings.ToLower(l)) {
			return 1
		}
	}
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		if slices.Contains(f.Labels, w) {
			return 1
		}
	}
	return -1
}

// repoLine finds a "Repo: owner/name" line naming exactly this repo, with
// or without backticks, and not a longer name such as owner/name-tools.
func repoLine(repo string) *regexp.Regexp {
	return regexp.MustCompile("(?im)^[ \t]*repo:[ \t]*`?" + regexp.QuoteMeta(repo) + "`?(?:[^A-Za-z0-9._/-]|$)")
}

// SetTicketFeed sets or, with nil, clears which tickets come to a board.
// Only the manager sets it.
func (s *Store) SetTicketFeed(ctx context.Context, slug string, f *TicketFeed) (*Project, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	value := ""
	if f != nil {
		if err := f.check(); err != nil {
			return nil, err
		}
		b, _ := json.Marshal(f)
		value = string(b)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET tickets = ?, updated_at = ? WHERE slug = ?`, value, now(), slug)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("%w: no project %s", ErrNotFound, slug)
	}
	s.publish(slug, slug, "manager")
	return s.Project(ctx, slug)
}

// TicketKnown says whether any board has a task for the ticket, in any
// status: an imported ticket is never suggested twice, nor one dismissed.
func (s *Store) TicketKnown(ctx context.Context, key string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM project_tasks WHERE ticket = ? COLLATE NOCASE`, key).Scan(&n)
	return n > 0, err
}

// SetCheckout records the folder a workspace run made for a task. Only
// that run sets it, never a task edit, so Start work can trust it.
func (s *Store) SetCheckout(ctx context.Context, id int64, folder string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE project_tasks SET checkout = ? WHERE id = ?`, folder, id)
	return err
}

// Checkout is the folder a workspace run made for a task, or empty.
func (s *Store) Checkout(ctx context.Context, id int64) (string, error) {
	var folder string
	err := s.db.QueryRowContext(ctx, `SELECT checkout FROM project_tasks WHERE id = ?`, id).Scan(&folder)
	return folder, err
}

// MoveTask puts a task on another board, for work filed on the wrong one.
// The manager's only. Its waits go: they name tasks of the old board.
// With updatedAt, a task changed since is refused with ErrConflict.
func (s *Store) MoveTask(ctx context.Context, id int64, slug, updatedAt string) (*Task, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	t, err := s.Task(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.Project(ctx, slug); err != nil {
		return nil, err
	}
	if s.startingID == id {
		return t, fmt.Errorf("%w: a room is starting on #%d; try again in a moment", ErrConflict, id)
	}
	if updatedAt != "" && updatedAt != t.UpdatedAt {
		return t, fmt.Errorf("%w: #%d changed since", ErrConflict, id)
	}
	if t.Project == slug {
		return t, nil
	}
	var waiting int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM project_tasks o, json_each(o.waits_on) w WHERE w.value = ?`, id).Scan(&waiting); err != nil {
		return nil, err
	}
	if waiting > 0 {
		return nil, fmt.Errorf("%w: other tasks on %s wait on #%d; take that off them first", ErrInvalid, t.Project, id)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE project_tasks SET project = ?, waits_on = '[]', checkout = '', updated_at = ? WHERE id = ?`, slug, now(), id); err != nil {
		return nil, err
	}
	s.publish(t.Project, t.Title, "manager")
	s.publish(slug, t.Title, "manager")
	return s.Task(ctx, id)
}
