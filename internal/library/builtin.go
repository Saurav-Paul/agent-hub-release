package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"agent-hub/internal/events"
)

// agent-hub ships the skills and agents its own features need: the pair
// and room skills, and the roles room members work as. They are seeded
// into the library like any other item, so they are edited, served,
// installed and improved the same way, and a new user gets them without
// adding anything.
//
//go:embed builtin
var builtinFS embed.FS

// builtinSchema remembers what each built-in was when agent-hub last wrote
// it, so a newer build updates a copy nobody changed and leaves an edited
// one alone. A row whose item is gone was deleted by the user: it is not
// brought back.
const builtinSchema = `
CREATE TABLE IF NOT EXISTS library_builtin (
	kind TEXT NOT NULL,
	name TEXT NOT NULL,
	hash TEXT NOT NULL,
	PRIMARY KEY (kind, name)
);
`

// Builtin is one item agent-hub ships.
type Builtin struct {
	Kind   Kind
	Name   string
	Fields Fields
}

// Builtins are the items in this build.
func Builtins() ([]Builtin, error) {
	var out []Builtin
	read := func(kind Kind, name, file string) error {
		b, err := builtinFS.ReadFile(file)
		if err != nil {
			return err
		}
		desc, extra, body, err := parseMarkdown(string(b))
		if err != nil {
			return fmt.Errorf("built-in %s %s: %w", kind, name, err)
		}
		out = append(out, Builtin{Kind: kind, Name: name, Fields: Fields{Description: desc, Extra: extra, Body: body}})
		return nil
	}
	skills, err := fs.ReadDir(builtinFS, "builtin/skills")
	if err != nil {
		return nil, err
	}
	for _, d := range skills {
		if err := read(Skill, d.Name(), path.Join("builtin/skills", d.Name(), "SKILL.md")); err != nil {
			return nil, err
		}
	}
	agents, err := fs.ReadDir(builtinFS, "builtin/agents")
	if err != nil {
		return nil, err
	}
	for _, d := range agents {
		if err := read(Agent, strings.TrimSuffix(d.Name(), ".md"), path.Join("builtin/agents", d.Name())); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func fieldsHash(f Fields) string {
	extra := strings.TrimSpace(f.Extra)
	if extra == "{}" {
		extra = ""
	}
	h := sha256.Sum256([]byte(f.Description + "\x00" + extra + "\x00" + f.Body))
	return hex.EncodeToString(h[:])
}

// BuiltinResult says what EnsureBuiltins did with each built-in.
type BuiltinResult struct {
	Added, Updated, Kept, Edited, Deleted []string
}

// EnsureBuiltins brings the shipped items into the library: it adds the
// ones missing (skills served to agents over MCP, so nothing has to be
// installed), updates the ones nobody changed since agent-hub last wrote
// them, and leaves edited and deleted ones as the user has them.
func (s *Store) EnsureBuiltins(ctx context.Context) (*BuiltinResult, error) {
	list, err := Builtins()
	if err != nil {
		return nil, err
	}
	ctx = events.WithSource(ctx, "agent-hub")
	res := &BuiltinResult{}
	var errs []error
	for _, b := range list {
		id := string(b.Kind) + "/" + b.Name
		want := fieldsHash(b.Fields)
		var seeded string
		err := s.db.QueryRowContext(ctx, `SELECT hash FROM library_builtin WHERE kind = ? AND name = ?`, b.Kind, b.Name).Scan(&seeded)
		known := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			errs = append(errs, err)
			continue
		}
		cur, err := s.Get(ctx, b.Kind, b.Name)
		switch {
		case errors.Is(err, ErrNotFound) && known:
			res.Deleted = append(res.Deleted, id)
			continue
		case errors.Is(err, ErrNotFound):
			if _, err := s.Save(ctx, b.Kind, b.Name, b.Fields, 0); err != nil {
				errs = append(errs, err)
				continue
			}
			if b.Kind == Skill {
				if _, err := s.SetServed(ctx, b.Kind, b.Name, true); err != nil {
					errs = append(errs, err)
				}
			}
			res.Added = append(res.Added, id)
		case err != nil:
			errs = append(errs, err)
			continue
		default:
			have := fieldsHash(Fields{Description: cur.Description, Extra: cur.Extra, Body: cur.Body})
			switch {
			case have == want:
				res.Kept = append(res.Kept, id)
			case known && have == seeded:
				if _, err := s.Save(ctx, b.Kind, b.Name, b.Fields, cur.Version); err != nil {
					errs = append(errs, err)
					continue
				}
				res.Updated = append(res.Updated, id)
			default:
				// The user's own copy, or one they edited: theirs wins, and
				// its recorded hash stays as it was.
				// A copy never seeded records nothing, so it is never
				// overwritten either.
				res.Edited = append(res.Edited, id)
				continue
			}
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO library_builtin (kind, name, hash) VALUES (?, ?, ?)
			ON CONFLICT (kind, name) DO UPDATE SET hash = excluded.hash`, b.Kind, b.Name, want); err != nil {
			errs = append(errs, err)
		}
	}
	return res, errors.Join(errs...)
}

// isBuiltin says whether this build ships an item of that name.
func isBuiltin(kind Kind, name string) bool {
	switch kind {
	case Skill:
		_, err := fs.Stat(builtinFS, path.Join("builtin/skills", name, "SKILL.md"))
		return err == nil
	case Agent:
		_, err := fs.Stat(builtinFS, path.Join("builtin/agents", name+".md"))
		return err == nil
	}
	return false
}

// SyncResult says what SyncBuiltins found for each shipped item.
type SyncResult struct {
	Changed, Same, Missing, Skipped []string
}

// SyncBuiltins writes the library's current version of each built-in into
// dir, the source folder the next build embeds (internal/library/builtin),
// so improvements made in this library ship to others. The items are the
// ones dir holds now, so one added earlier counts before it is built. add
// names more items, as kind/name, to ship from now on; every one must be
// in the library and shippable, or nothing is written. With write false
// it only reports what differs. Content is compared, not bytes: line
// endings and YAML quoting alone are not a change.
func (s *Store) SyncBuiltins(ctx context.Context, dir string, add []string, write bool) (*SyncResult, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s is not the built-in folder; run this from the agent-hub repo or pass -dir", dir)
	}
	type ref struct {
		kind Kind
		name string
	}
	var refs []ref
	has := func(k Kind, n string) bool {
		return slices.ContainsFunc(refs, func(r ref) bool { return r.kind == k && r.name == n })
	}
	skills, errS := os.ReadDir(filepath.Join(dir, "skills"))
	agents, errA := os.ReadDir(filepath.Join(dir, "agents"))
	for _, err := range []error{errS, errA} {
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("reading the built-in folder: %w", err)
		}
	}
	if errS != nil && errA != nil {
		return nil, fmt.Errorf("%s has neither skills/ nor agents/, so it is not the built-in folder; run this from the agent-hub repo or pass -dir", dir)
	}
	{
		for _, d := range skills {
			if _, err := os.Stat(filepath.Join(dir, "skills", d.Name(), "SKILL.md")); d.IsDir() && err == nil {
				refs = append(refs, ref{Skill, d.Name()})
			}
		}
	}
	{
		for _, d := range agents {
			if n, ok := strings.CutSuffix(d.Name(), ".md"); ok && !d.IsDir() {
				refs = append(refs, ref{Agent, n})
			}
		}
	}
	// Explicit requests are checked before anything is written.
	for _, a := range add {
		k, n, ok := strings.Cut(a, "/")
		kind, err := ParseKind(k)
		if !ok || err != nil || checkName(n) != nil {
			return nil, fmt.Errorf("%w: %q: give kind/name, e.g. skill/deploy", ErrInvalid, a)
		}
		it, err := s.Get(ctx, kind, n)
		if err != nil {
			return nil, fmt.Errorf("cannot ship %s: %w", a, err)
		}
		if len(it.Files) > 0 {
			return nil, fmt.Errorf("%w: cannot ship %s: it has files besides SKILL.md, which built-ins do not carry yet", ErrInvalid, a)
		}
		if !has(kind, n) {
			refs = append(refs, ref{kind, n})
		}
	}
	res := &SyncResult{}
	for _, r := range refs {
		id := string(r.kind) + "/" + r.name
		it, err := s.Get(ctx, r.kind, r.name)
		if errors.Is(err, ErrNotFound) {
			res.Missing = append(res.Missing, id) // deleted here: the shipped copy stays
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(it.Files) > 0 {
			res.Skipped = append(res.Skipped, id+" (it has files besides SKILL.md, which built-ins do not carry yet)")
			continue
		}
		file := filepath.Join(dir, "agents", r.name+".md")
		if r.kind == Skill {
			file = filepath.Join(dir, "skills", r.name, "SKILL.md")
		}
		out, err := renderMarkdown(r.name, it.Description, it.Extra, it.Body)
		if err != nil {
			return nil, err
		}
		if old, err := os.ReadFile(file); err == nil && sameContent(old, out) {
			res.Same = append(res.Same, id)
			continue
		}
		res.Changed = append(res.Changed, id)
		if !write {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(file, out, 0o644); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// sameContent says whether two item files say the same: the same
// description and body, line endings aside, and the same other
// frontmatter values, however the YAML writes them.
func sameContent(a, b []byte) bool {
	da, xa, ba, errA := parseMarkdown(string(a))
	db, xb, bb, errB := parseMarkdown(string(b))
	if errA != nil || errB != nil || da != db || strings.ReplaceAll(ba, "\r\n", "\n") != strings.ReplaceAll(bb, "\r\n", "\n") {
		return false
	}
	var va, vb any
	if yaml.Unmarshal([]byte(xa), &va) != nil || yaml.Unmarshal([]byte(xb), &vb) != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}
