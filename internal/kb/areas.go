package kb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agent-hub/internal/events"
)

// NoArea filters List to the notes in no area.
const NoArea = "-"

// AreaCount is one area and how many notes it holds.
type AreaCount struct {
	Area  string `json:"area"`
	Count int    `json:"count"`
}

// Areas lists the areas in use, largest first. Notes in no area are not counted.
func (s *Store) Areas(ctx context.Context) ([]AreaCount, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT area, count(*) FROM notes WHERE area != '' GROUP BY area COLLATE NOCASE ORDER BY count(*) DESC, area COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AreaCount{}
	for rows.Next() {
		var a AreaCount
		if err := rows.Scan(&a.Area, &a.Count); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// resolveArea tidies a name and reuses an existing area's spelling, so
// "terminal" files a note under "Terminal" rather than starting a second area.
func (s *Store) resolveArea(ctx context.Context, name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", nil
	}
	if name == NoArea || utf8.RuneCountInString(name) > 40 {
		return "", fmt.Errorf("%w: area %q must be 1-40 characters", ErrInvalid, name)
	}
	var existing string
	err := s.db.QueryRowContext(ctx, `SELECT area FROM notes WHERE area = ? COLLATE NOCASE LIMIT 1`, name).Scan(&existing)
	if err == nil {
		return existing, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return name, nil
	}
	return "", err
}

// RenameArea moves every note in area from into area to. When to is an area
// already in use, the two merge. Each moved note gets a new version, so an
// open editor sees the change instead of writing the old area back.
func (s *Store) RenameArea(ctx context.Context, from, to string) (int, error) {
	to = strings.Join(strings.Fields(to), " ")
	if to == "" || to == NoArea || utf8.RuneCountInString(to) > 40 {
		return 0, fmt.Errorf("%w: area %q must be 1-40 characters", ErrInvalid, to)
	}
	if !strings.EqualFold(from, to) {
		resolved, err := s.resolveArea(ctx, to)
		if err != nil {
			return 0, err
		}
		to = resolved
	}
	rows, err := s.db.QueryContext(ctx, `SELECT slug, title FROM notes WHERE area = ? COLLATE NOCASE`, from)
	if err != nil {
		return 0, err
	}
	type moved struct{ slug, title string }
	var notes []moved
	for rows.Next() {
		var m moved
		if err := rows.Scan(&m.slug, &m.title); err != nil {
			rows.Close()
			return 0, err
		}
		notes = append(notes, m)
	}
	rows.Close()
	if len(notes) == 0 {
		return 0, ErrNotFound
	}
	src := events.SourceOf(ctx)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx,
		`UPDATE notes SET area = ?, updated_by = ?, version = version + 1, updated_at = ? WHERE area = ? COLLATE NOCASE`,
		to, src, now, from); err != nil {
		return 0, err
	}
	for _, m := range notes {
		s.bus.Publish(events.Event{Type: "note.saved", Key: m.slug, Title: m.title, Source: src})
	}
	return len(notes), nil
}
