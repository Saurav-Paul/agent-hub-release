package kb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"agent-hub/internal/events"
)

// agent-hub ships a few notes of its own, such as its guide, so every install
// can answer how it works and how to install, update and remove it. They are
// ordinary notes: searched, read and edited like any other. Each file in
// builtin/ is one note, named slug.md, with a title and tags in front matter.
//
//go:embed builtin
var builtinFS embed.FS

// builtinSchema remembers what each built-in note was when agent-hub last
// wrote it, so a newer build updates a note nobody changed and leaves an
// edited one alone. A row whose note is gone was deleted by the user: it is
// not brought back.
const builtinSchema = `
CREATE TABLE IF NOT EXISTS notes_builtin (
	slug TEXT PRIMARY KEY,
	hash TEXT NOT NULL
);
`

// BuiltinNote is one note this build ships.
type BuiltinNote struct {
	Slug, Title, Body string
	Tags              []string
}

// BuiltinNotes are the notes in this build.
func BuiltinNotes() ([]BuiltinNote, error) {
	files, err := fs.ReadDir(builtinFS, "builtin")
	if err != nil {
		return nil, err
	}
	var out []BuiltinNote
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".md") {
			continue
		}
		b, err := builtinFS.ReadFile(path.Join("builtin", f.Name()))
		if err != nil {
			return nil, err
		}
		n, err := parseBuiltin(strings.TrimSuffix(f.Name(), ".md"), string(b))
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func parseBuiltin(slug, text string) (BuiltinNote, error) {
	rest, ok := strings.CutPrefix(text, "---\n")
	front, body, ok2 := strings.Cut(rest, "\n---\n")
	if !ok || !ok2 {
		return BuiltinNote{}, fmt.Errorf("built-in note %s: no front matter", slug)
	}
	var meta struct {
		Title string   `yaml:"title"`
		Tags  []string `yaml:"tags"`
	}
	if err := yaml.Unmarshal([]byte(front), &meta); err != nil {
		return BuiltinNote{}, fmt.Errorf("built-in note %s: %w", slug, err)
	}
	if meta.Title == "" || !validSlug.MatchString(slug) {
		return BuiltinNote{}, fmt.Errorf("built-in note %s: needs a title and a valid slug", slug)
	}
	return BuiltinNote{Slug: slug, Title: meta.Title, Body: strings.TrimSpace(body), Tags: meta.Tags}, nil
}

func noteHash(title, body string, tags []string) string {
	t := slices.Clone(tags)
	slices.Sort(t)
	h := sha256.Sum256([]byte(title + "\x00" + strings.TrimSpace(body) + "\x00" + strings.Join(t, ",")))
	return hex.EncodeToString(h[:])
}

// BuiltinResult says what EnsureBuiltins did with each built-in note.
type BuiltinResult struct {
	Added, Updated, Kept, Edited, Deleted []string
}

// EnsureBuiltins adds the shipped notes that are missing, updates the ones
// nobody changed since agent-hub last wrote them, and leaves edited and
// deleted ones as the user has them. A note of the same slug that agent-hub
// never wrote is the user's own and is never touched.
func (s *Store) EnsureBuiltins(ctx context.Context) (*BuiltinResult, error) {
	list, err := BuiltinNotes()
	if err != nil {
		return nil, err
	}
	ctx = events.WithSource(ctx, "agent-hub")
	res := &BuiltinResult{}
	var errs []error
	for _, b := range list {
		want := noteHash(b.Title, b.Body, b.Tags)
		var seeded string
		err := s.db.QueryRowContext(ctx, `SELECT hash FROM notes_builtin WHERE slug = ?`, b.Slug).Scan(&seeded)
		known := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			errs = append(errs, err)
			continue
		}
		cur, err := s.Get(ctx, b.Slug)
		switch {
		case errors.Is(err, ErrNotFound) && known:
			res.Deleted = append(res.Deleted, b.Slug)
			continue
		case errors.Is(err, ErrNotFound):
			if _, err := s.Save(ctx, b.Slug, b.Title, b.Body, b.Tags, nil, 0); err != nil {
				errs = append(errs, err)
				continue
			}
			res.Added = append(res.Added, b.Slug)
		case err != nil:
			errs = append(errs, err)
			continue
		case !known:
			// A note agent-hub never wrote is the user's, even word for word
			// the same: recording it would let a later build overwrite it.
			res.Edited = append(res.Edited, b.Slug)
			continue
		default:
			have := noteHash(cur.Title, cur.Body, cur.Tags)
			switch {
			case have == want:
				res.Kept = append(res.Kept, b.Slug)
			case have == seeded:
				if _, err := s.Save(ctx, b.Slug, b.Title, b.Body, b.Tags, nil, cur.Version); err != nil {
					errs = append(errs, err)
					continue
				}
				res.Updated = append(res.Updated, b.Slug)
			default:
				res.Edited = append(res.Edited, b.Slug)
				continue
			}
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO notes_builtin (slug, hash) VALUES (?, ?)
			ON CONFLICT (slug) DO UPDATE SET hash = excluded.hash`, b.Slug, want); err != nil {
			errs = append(errs, err)
		}
	}
	return res, errors.Join(errs...)
}
