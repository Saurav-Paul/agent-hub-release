// Package kb is the knowledge base: Markdown notes stored in SQLite with a
// full-text index kept in step by triggers.
package kb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"agent-hub/internal/events"
)

var (
	ErrNotFound = errors.New("note not found")
	// ErrConflict means the caller edited an older version of the note.
	ErrConflict = errors.New("note was changed since that version")
	// ErrInvalid means the note itself is malformed (bad slug, no title).
	ErrInvalid = errors.New("invalid note")
)

var validSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

type Note struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Tags      []string  `json:"tags"`
	Area      string    `json:"area"`
	Version   int       `json:"version"`
	UpdatedBy string    `json:"updated_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Summary is a note without its body, for lists.
type Summary struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	Tags      []string  `json:"tags"`
	Area      string    `json:"area"`
	Excerpt   string    `json:"excerpt"`
	UpdatedBy string    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// Hit is a search result. Snippet marks each match with MatchStart and
// MatchEnd, which never occur in note text, so callers choose how to show them.
type Hit struct {
	Slug    string   `json:"slug"`
	Title   string   `json:"title"`
	Tags    []string `json:"tags"`
	Area    string   `json:"area"`
	Snippet string   `json:"snippet"`
}

const (
	MatchStart = "\x02"
	MatchEnd   = "\x03"
)

type Store struct {
	db  *sql.DB
	bus *events.Bus
}

// Schema is applied by storage.Open.
const Schema = `
CREATE TABLE IF NOT EXISTS notes (
	id         INTEGER PRIMARY KEY,
	slug       TEXT NOT NULL UNIQUE,
	title      TEXT NOT NULL,
	body       TEXT NOT NULL,
	tags       TEXT NOT NULL DEFAULT '',
	version    INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS notes_fts USING fts5(
	title, body, tags, content='notes', content_rowid='id', tokenize='porter unicode61'
);
CREATE TRIGGER IF NOT EXISTS notes_ai AFTER INSERT ON notes BEGIN
	INSERT INTO notes_fts(rowid, title, body, tags) VALUES (new.id, new.title, new.body, new.tags);
END;
CREATE TRIGGER IF NOT EXISTS notes_ad AFTER DELETE ON notes BEGIN
	INSERT INTO notes_fts(notes_fts, rowid, title, body, tags) VALUES ('delete', old.id, old.title, old.body, old.tags);
END;
CREATE TRIGGER IF NOT EXISTS notes_au AFTER UPDATE ON notes BEGIN
	INSERT INTO notes_fts(notes_fts, rowid, title, body, tags) VALUES ('delete', old.id, old.title, old.body, old.tags);
	INSERT INTO notes_fts(rowid, title, body, tags) VALUES (new.id, new.title, new.body, new.tags);
END;
` + linkSchema

// New wraps a database that already has Schema applied. bus may be nil.
func New(db *sql.DB, bus *events.Bus) *Store { return &Store{db: db, bus: bus} }

// Migrate applies column additions to databases created by older versions.
func Migrate(db *sql.DB) error {
	if _, err := db.Exec(builtinSchema); err != nil {
		return err
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('notes') WHERE name = 'updated_by'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := db.Exec(`ALTER TABLE notes ADD COLUMN updated_by TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('notes') WHERE name = 'area'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		_, err := db.Exec(`ALTER TABLE notes ADD COLUMN area TEXT NOT NULL DEFAULT ''`)
		return err
	}
	return nil
}

func (s *Store) Get(ctx context.Context, slug string) (*Note, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT slug, title, body, tags, area, version, updated_by, created_at, updated_at FROM notes WHERE slug = ?`, slug)
	var n Note
	var tags, created, updated string
	if err := row.Scan(&n.Slug, &n.Title, &n.Body, &tags, &n.Area, &n.Version, &n.UpdatedBy, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	n.Tags = splitTags(tags)
	n.CreatedAt, _ = time.Parse(time.RFC3339, created)
	n.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
	return &n, nil
}

// Save creates the note when baseVersion is 0, otherwise updates it only if
// the stored version still equals baseVersion. A nil area keeps the note's
// area (none for a new note); an empty one takes it out of its area.
func (s *Store) Save(ctx context.Context, slug, title, body string, tags []string, area *string, baseVersion int) (*Note, error) {
	if !validSlug.MatchString(slug) {
		return nil, fmt.Errorf("%w: slug %q must be lowercase letters, digits and dashes", ErrInvalid, slug)
	}
	if strings.TrimSpace(title) == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	joined := strings.Join(cleanTags(tags), ",")
	var tg any = joined // NULL keeps the stored tags: an update that leaves them out must not drop them
	if tags == nil {
		tg = nil
	}
	src := events.SourceOf(ctx)
	var ar any // NULL keeps the stored area
	if area != nil {
		a, err := s.resolveArea(ctx, *area)
		if err != nil {
			return nil, err
		}
		ar = a
	}
	if baseVersion == 0 {
		_, err := s.db.ExecContext(ctx,
			`INSERT INTO notes (slug, title, body, tags, area, updated_by, created_at, updated_at) VALUES (?, ?, ?, ?, coalesce(?, ''), ?, ?, ?)`,
			slug, title, body, joined, ar, src, now, now)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return nil, fmt.Errorf("%w: %q already exists, pass its version to update it", ErrConflict, slug)
			}
			return nil, err
		}
		return s.saved(ctx, slug)
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE notes SET title = ?, body = ?, tags = coalesce(?, tags), area = coalesce(?, area), updated_by = ?, version = version + 1, updated_at = ?
		 WHERE slug = ? AND version = ?`,
		title, body, tg, ar, src, now, slug, baseVersion)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Get(ctx, slug); errors.Is(err, ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, ErrConflict
	}
	return s.saved(ctx, slug)
}

func (s *Store) saved(ctx context.Context, slug string) (*Note, error) {
	n, err := s.Get(ctx, slug)
	if err == nil {
		err = s.setLinks(ctx, n.Slug, n.Body)
	}
	if err == nil {
		s.bus.Publish(events.Event{Type: "note.saved", Key: n.Slug, Title: n.Title, Source: n.UpdatedBy})
	}
	return n, err
}

// Delete removes a note, but only at the version the caller last saw.
func (s *Store) Delete(ctx context.Context, slug string, version int) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM notes WHERE slug = ? AND version = ?`, slug, version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Get(ctx, slug); err != nil {
			return err
		}
		return ErrConflict
	}
	s.bus.Publish(events.Event{Type: "note.deleted", Key: slug, Source: events.SourceOf(ctx)})
	return nil
}

// List returns notes newest first, optionally only those with tag and in
// area. NoArea lists the notes in no area.
func (s *Store) List(ctx context.Context, tag, area string, limit int) ([]Summary, error) {
	q := `SELECT slug, title, tags, area, substr(body, 1, 400), updated_by, updated_at FROM notes WHERE 1 = 1`
	var args []any
	if tag != "" {
		q += ` AND ',' || tags || ',' LIKE ?`
		args = append(args, "%,"+tag+",%")
	}
	if area == NoArea {
		q += ` AND area = ''`
	} else if area != "" {
		q += ` AND area = ? COLLATE NOCASE`
		args = append(args, area)
	}
	q += ` ORDER BY updated_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		var sm Summary
		var tags, body, updated string
		if err := rows.Scan(&sm.Slug, &sm.Title, &tags, &sm.Area, &body, &sm.UpdatedBy, &updated); err != nil {
			return nil, err
		}
		sm.Tags = splitTags(tags)
		sm.Excerpt = excerpt(body)
		sm.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
		out = append(out, sm)
	}
	return out, rows.Err()
}

// Tags counts notes per tag, most used first.
func (s *Store) Tags(ctx context.Context) ([]TagCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tags FROM notes WHERE tags != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var tags string
		if err := rows.Scan(&tags); err != nil {
			return nil, err
		}
		for _, t := range splitTags(tags) {
			counts[t]++
		}
	}
	out := make([]TagCount, 0, len(counts))
	for t, c := range counts {
		out = append(out, TagCount{t, c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Tag < out[j].Tag
	})
	return out, rows.Err()
}

// Search runs a full-text query, within area when one is given. Every word
// must match; if nothing does, it retries with any word matching so a long
// question still finds something.
func (s *Store) Search(ctx context.Context, query, area string, limit int) ([]Hit, error) {
	terms := ftsTerms(query)
	if len(terms) == 0 {
		return nil, nil
	}
	hits, err := s.search(ctx, strings.Join(terms, " AND "), area, limit)
	if err != nil || len(hits) > 0 || len(terms) == 1 {
		return hits, err
	}
	return s.search(ctx, strings.Join(terms, " OR "), area, limit)
}

func (s *Store) search(ctx context.Context, match, area string, limit int) ([]Hit, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT n.slug, n.title, n.tags, n.area, snippet(notes_fts, 1, char(2), char(3), '…', 24)
		FROM notes_fts JOIN notes n ON n.id = notes_fts.rowid
		WHERE notes_fts MATCH ? AND (? = '' OR n.area = ? COLLATE NOCASE)
		ORDER BY bm25(notes_fts, 10.0, 1.0, 5.0)
		LIMIT ?`, match, area, area, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var h Hit
		var tags string
		if err := rows.Scan(&h.Slug, &h.Title, &tags, &h.Area, &h.Snippet); err != nil {
			return nil, err
		}
		h.Tags = splitTags(tags)
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

func (s *Store) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM notes`).Scan(&n)
	return n, err
}

// ftsTerms turns free text into quoted FTS5 terms, so punctuation in the
// query can never be read as FTS5 syntax.
func ftsTerms(q string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(q, func(r rune) bool {
		return !(r == '_' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127)
	}) {
		out = append(out, `"`+strings.ReplaceAll(w, `"`, ``)+`"`)
	}
	return out
}

func splitTags(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// cleanTags trims, lowercases and de-duplicates tags; commas would break the
// stored list, so they are dropped.
func cleanTags(tags []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tags {
		t = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(t, ",", "")))
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// excerpt turns the start of a Markdown body into one line of plain text.
// excerptLink matches [[slug|label]], [[slug]] and [text](url), so an
// excerpt shows only the words a reader sees.
var excerptLink = regexp.MustCompile(`\[\[([^\]|]+)\|([^\]]+)\]\]|\[\[([^\]]+)\]\]|\[([^\]]+)\]\([^)]*\)`)

func excerpt(body string) string {
	var parts []string
	inFence := false
	for _, line := range strings.Split(body, "\n") {
		l := strings.TrimSpace(line)
		if strings.HasPrefix(l, "```") {
			inFence = !inFence
			continue
		}
		if inFence || l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		l = strings.TrimLeft(l, "-*>0123456789. ")
		l = strings.NewReplacer("**", "", "`", "", "__", "").Replace(l)
		l = excerptLink.ReplaceAllString(l, "$2$3$4")
		parts = append(parts, l)
	}
	out := strings.Join(parts, " ")
	if r := []rune(out); len(r) > 180 {
		out = strings.TrimSpace(string(r[:180])) + "…"
	}
	return out
}
