package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Targets are the agents an item can be installed into.
var Targets = []string{"claude", "codex"}

// Status is how one item stands in one agent.
type Status struct {
	Target  string `json:"target"`
	Path    string `json:"path"`
	Enabled bool   `json:"enabled"`
	// State, when enabled: synced, behind (a newer version is not written
	// yet), modified (edited on disk since agent-hub wrote it), missing.
	// When not enabled: off, or present (something with this name is there).
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// Places lists each copy, for an item limited to folders (one per
	// folder); State above is the worst of them.
	Places []Place `json:"places,omitempty"`
}

// Skills go where each agent reads them: Codex reads ~/.agents/skills, the
// folder `npx skills` also installs to; Claude Code reads ~/.claude/skills.
// Project copies go in the same folders under the project instead of home.
func (s *Store) targetPath(kind Kind, name, key string) string {
	target, base := splitKey(key)
	if base == "" {
		base = s.home
	}
	switch {
	case kind == Skill && target == "claude":
		return filepath.Join(base, ".claude", "skills", name)
	case kind == Skill && target == "codex":
		return filepath.Join(base, ".agents", "skills", name)
	case kind == Agent && target == "claude":
		return filepath.Join(base, ".claude", "agents", name+".md")
	case kind == Agent && target == "codex":
		return filepath.Join(base, ".codex", "agents", name+".toml")
	}
	return ""
}

func validTarget(t string) error {
	for _, x := range Targets {
		if x == t {
			return nil
		}
	}
	return fmt.Errorf("%w target %q: want claude or codex", ErrInvalid, t)
}

func mainFile(kind Kind) string {
	if kind == Skill {
		return "SKILL.md"
	}
	return ""
}

// render is what an item looks like on disk in one target: file path (""
// for a single-file agent) to content.
func render(it *Item, files []File, target string) (map[string][]byte, error) {
	if it.Kind == Agent && target == "codex" {
		b, err := renderCodexAgent(it.Name, it.Description, it.Extra, it.Body)
		return map[string][]byte{"": b}, err
	}
	body := it.Body
	if it.Kind == Skill {
		if !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		body += skillFooter
	}
	md, err := renderMarkdown(it.Name, it.Description, withoutKeys(it.Extra, "codex"), body)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{mainFile(it.Kind): md}
	for _, f := range files {
		out[f.Path] = f.Content
	}
	// Codex's own switch for a skill that runs only when called by name.
	if it.Kind == Skill && target == "codex" && manualOnly(it.Extra) {
		if _, ok := out[codexPolicyFile]; !ok {
			out[codexPolicyFile] = []byte("policy:\n  allow_implicit_invocation: false\n")
		}
	}
	return out, nil
}

const codexPolicyFile = "agents/openai.yaml"

func hashFiles(files map[string][]byte) string {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s\x00%d\x00", k, len(files[k]))
		h.Write(files[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

const maxSkillBytes = 20 << 20

// readDisk reads what is installed at p: every file of a skill folder
// (following a symlinked folder), or the single agent file. ok is false when
// nothing is there.
func readDisk(kind Kind, p string) (files map[string][]byte, modes map[string]fs.FileMode, ok bool, err error) {
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		return nil, nil, false, nil
	} else if err != nil {
		return nil, nil, false, err
	}
	files, modes = map[string][]byte{}, map[string]fs.FileMode{}
	if kind == Agent {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, nil, false, err
		}
		files[""] = b
		return files, modes, true, nil
	}
	root, err := filepath.EvalSymlinks(p)
	if err != nil {
		return nil, nil, false, err
	}
	total := 0
	err = filepath.WalkDir(root, func(fp string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == ".DS_Store" || !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(root, fp)
		b, err := os.ReadFile(fp)
		if err != nil {
			return err
		}
		if total += len(b); total > maxSkillBytes {
			return fmt.Errorf("%s is over %d MB", p, maxSkillBytes>>20)
		}
		info, _ := d.Info()
		files[filepath.ToSlash(rel)] = b
		if info != nil {
			modes[filepath.ToSlash(rel)] = info.Mode()
		}
		return nil
	})
	return files, modes, err == nil, err
}

type installRow struct {
	hash    string
	version int
}

func (s *Store) installs(ctx context.Context, kind Kind, name string) map[string]installRow {
	out := map[string]installRow{}
	rows, err := s.db.QueryContext(ctx, `SELECT target, hash, version FROM library_installs WHERE kind = ? AND name = ?`, kind, name)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		var r installRow
		if rows.Scan(&t, &r.hash, &r.version) == nil {
			out[t] = r
		}
	}
	return out
}

// enabled lists the agents an item is installed for, in any place.
func (s *Store) enabled(ctx context.Context, kind Kind, name string) []string {
	var out []string
	rows := s.installs(ctx, kind, name)
	for _, t := range Targets {
		for k := range rows {
			if kt, _ := splitKey(k); kt == t {
				out = append(out, t)
				break
			}
		}
	}
	return out
}

func (s *Store) statuses(ctx context.Context, it *Item, files []File) []Status {
	rows := s.installs(ctx, it.Kind, it.Name)
	scoped := len(s.folders(ctx, it.Kind, it.Name)) > 0
	out := make([]Status, 0, len(Targets))
	for _, t := range Targets {
		st := Status{Target: t}
		keys := s.keysFor(ctx, it.Kind, it.Name, t)
		for k := range rows {
			if kt, _ := splitKey(k); kt == t {
				st.Enabled = true
				if !contains(keys, k) {
					keys = append(keys, k) // a copy left where the scope no longer reaches
				}
			}
		}
		for _, k := range keys {
			row, known := rows[k]
			_, root := splitKey(k)
			pl := Place{Folder: root, Path: s.targetPath(it.Kind, it.Name, k)}
			disk, _, ok, err := readDisk(it.Kind, pl.Path)
			switch {
			case err != nil:
				pl.State, pl.Error = "error", err.Error()
			case !st.Enabled && ok:
				pl.State = "present"
			case !st.Enabled:
				pl.State = "off"
			case !known:
				pl.State = "behind" // not written there yet
			case !ok:
				pl.State = "missing"
			case hashFiles(disk) != row.hash:
				pl.State = "modified"
			case row.version < it.Version:
				pl.State = "behind"
			default:
				pl.State = "synced"
			}
			if st.Enabled && pl.State == "behind" {
				// Say why the newer version was not written.
				if _, err := render(it, files, t); err != nil {
					pl.Error = err.Error()
				}
			}
			if st.Path == "" || rank(pl.State) > rank(st.State) {
				st.Path, st.State, st.Error = pl.Path, pl.State, pl.Error
			}
			st.Places = append(st.Places, pl)
		}
		if !scoped && len(st.Places) == 1 && st.Places[0].Folder == "" {
			st.Places = nil // the usual case: one copy in the home folder
		}
		out = append(out, st)
	}
	return out
}

// rank orders states by how much they need attention.
func rank(state string) int {
	switch state {
	case "error":
		return 6
	case "modified":
		return 5
	case "missing":
		return 4
	case "behind":
		return 3
	case "present":
		return 2
	case "synced", "off":
		return 1
	}
	return 0
}

// install writes the item into one target and records it. Unless force is
// set it refuses to replace files edited on disk since agent-hub wrote them.
func (s *Store) install(ctx context.Context, it *Item, files []File, key string, force bool) error {
	p := s.targetPath(it.Kind, it.Name, key)
	target, root := splitKey(key)
	want, err := render(it, files, target)
	if err != nil {
		return err
	}
	disk, _, exists, err := readDisk(it.Kind, p)
	if err != nil {
		return err
	}
	row, known := s.installs(ctx, it.Kind, it.Name)[key]
	if exists && !force && (!known || hashFiles(disk) != row.hash) && hashFiles(disk) != hashFiles(want) {
		return fmt.Errorf("%s: %w", p, ErrDiskChanged)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if it.Kind == Agent {
		err = writeFile(p, want[""])
	} else {
		execs := map[string]bool{}
		for _, f := range files {
			execs[f.Path] = f.Exec
		}
		err = writeDir(p, want, execs)
	}
	if err != nil {
		return err
	}
	if root != "" {
		gitExclude(p, true)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO library_installs (kind, name, target, hash, version) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (kind, name, target) DO UPDATE SET hash = excluded.hash, version = excluded.version`,
		it.Kind, it.Name, key, hashFiles(want), it.Version)
	return err
}

// uninstall removes the item's files from one target. A symlink is only
// unlinked, never followed.
func (s *Store) uninstall(ctx context.Context, it *Item, files []File, key string, force bool) error {
	p := s.targetPath(it.Kind, it.Name, key)
	if info, err := os.Lstat(p); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		if err := os.Remove(p); err != nil {
			return err
		}
	} else if err == nil {
		disk, _, _, err := readDisk(it.Kind, p)
		if err != nil {
			return err
		}
		row := s.installs(ctx, it.Kind, it.Name)[key]
		if !force && hashFiles(disk) != row.hash {
			return fmt.Errorf("%s: %w", p, ErrDiskChanged)
		}
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	if _, root := splitKey(key); root != "" {
		gitExclude(p, false)
		// Tidy the folders agent-hub made, if nothing else is in them.
		for d := filepath.Dir(p); d != root && strings.HasPrefix(d, root); d = filepath.Dir(d) {
			if os.Remove(d) != nil {
				break
			}
		}
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM library_installs WHERE kind = ? AND name = ? AND target = ?`, it.Kind, it.Name, key)
	return err
}

// SetTarget switches an item on or off for one agent. force replaces or
// deletes files that were edited on disk.
func (s *Store) SetTarget(ctx context.Context, kind Kind, name, target string, on, force bool) (*Item, error) {
	if err := validTarget(target); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	it, files, err := s.load(ctx, kind, name)
	if err != nil {
		return nil, err
	}
	if on {
		err = s.installTarget(ctx, it, files, target, force)
	} else {
		err = s.uninstallTarget(ctx, it, files, target, force)
	}
	if err != nil {
		return nil, err
	}
	it.Targets = s.statuses(ctx, it, files)
	s.publish("library.saved", kind, name, it.UpdatedBy)
	return it, nil
}

// Overwrite writes agent-hub's version over files edited on disk.
func (s *Store) Overwrite(ctx context.Context, kind Kind, name, target string) (*Item, error) {
	return s.SetTarget(ctx, kind, name, target, true, true)
}

// Adopt takes the version edited on disk in one target as the new master
// copy, and writes it to the other targets.
func (s *Store) Adopt(ctx context.Context, kind Kind, name, target string) (*Item, error) {
	if err := validTarget(target); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	it, _, err := s.load(ctx, kind, name)
	if err != nil {
		return nil, err
	}
	// The copy to take: the one edited on disk, if the item has several.
	key := target
	rows := s.installs(ctx, kind, name)
	for _, k := range s.keysOf(ctx, kind, name, target) {
		key = k
		if d, _, ok, _ := readDisk(kind, s.targetPath(kind, name, k)); ok && hashFiles(d) != rows[k].hash {
			break
		}
	}
	p := s.targetPath(kind, name, key)
	disk, modes, ok, err := readDisk(kind, p)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("nothing at %s: %w", p, ErrNotFound)
	}
	var f Fields
	var files []File
	if kind == Agent && target == "codex" {
		return nil, fmt.Errorf("%w: agent-hub cannot read Codex agent files back yet; overwrite instead, or edit here", ErrInvalid)
	}
	f, files, err = parseDisk(kind, disk, modes)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrInvalid, p, err)
	}
	if err := s.write(ctx, kind, name, it.Version, func(tx *sql.Tx, _, _ string) error {
		if _, err := tx.ExecContext(ctx, `UPDATE library SET description = ?, extra = ?, body = ? WHERE kind = ? AND name = ?`,
			f.Description, f.Extra, f.Body, kind, name); err != nil {
			return err
		}
		return replaceFiles(ctx, tx, kind, name, files)
	}); err != nil {
		return nil, err
	}
	// The disk now matches the new version: record it, then write the others.
	it, all, err := s.load(ctx, kind, name)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE library_installs SET hash = ?, version = ? WHERE kind = ? AND name = ? AND target = ?`,
		hashFiles(disk), it.Version, kind, name, key); err != nil {
		return nil, err
	}
	for k := range s.installs(ctx, kind, name) {
		if k == key {
			continue
		}
		// A Claude skill symlinked to the Codex one changed with it.
		if d, _, ok, _ := readDisk(kind, s.targetPath(kind, name, k)); ok && hashFiles(d) == hashFiles(disk) {
			s.db.ExecContext(ctx, `UPDATE library_installs SET hash = ?, version = ? WHERE kind = ? AND name = ? AND target = ?`,
				hashFiles(disk), it.Version, kind, name, k)
			continue
		}
		s.install(ctx, it, all, k, false)
	}
	s.snapshot(ctx, it, all, "taken from "+target+"'s copy on disk")
	it.Targets = s.statuses(ctx, it, all)
	s.publish("library.saved", kind, name, it.UpdatedBy)
	return it, nil
}

func parseDisk(kind Kind, disk map[string][]byte, modes map[string]fs.FileMode) (Fields, []File, error) {
	main := disk[mainFile(kind)]
	if main == nil {
		return Fields{}, nil, errors.New("no " + map[Kind]string{Skill: "SKILL.md", Agent: "file"}[kind])
	}
	desc, extra, body, err := parseMarkdown(string(main))
	if err != nil {
		return Fields{}, nil, err
	}
	body = stripFooter(body)
	var files []File
	for p, b := range disk {
		if p == mainFile(kind) || (p == codexPolicyFile && string(b) == "policy:\n  allow_implicit_invocation: false\n") {
			continue
		}
		files = append(files, File{FileInfo: FileInfo{Path: p, Exec: modes[p]&0o111 != 0}, Content: b})
	}
	return Fields{desc, extra, body}, files, nil
}

func replaceFiles(ctx context.Context, tx *sql.Tx, kind Kind, name string, files []File) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM library_files WHERE kind = ? AND name = ?`, kind, name); err != nil {
		return err
	}
	for _, f := range files {
		if _, err := tx.ExecContext(ctx, `INSERT INTO library_files (kind, name, path, content, exec) VALUES (?, ?, ?, ?, ?)`,
			kind, name, f.Path, f.Content, boolInt(f.Exec)); err != nil {
			return err
		}
	}
	return nil
}

// ImportResult lists what Import found.
type ImportResult struct {
	Imported []string `json:"imported"` // kind/name
	Skipped  []string `json:"skipped"`  // already in agent-hub
	Failed   []string `json:"failed"`   // with the reason
}

// Import adds every skill and agent installed in Claude Code or Codex that
// agent-hub does not have yet. Files stay where they are; each item starts
// out switched on for the agents it was found in.
func (s *Store) Import(ctx context.Context) (*ImportResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := &ImportResult{Imported: []string{}, Skipped: []string{}, Failed: []string{}}
	found := map[Kind]map[string][]string{Skill: {}, Agent: {}} // name -> targets
	scan := func(kind Kind, target, dir, suffix string) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			n := e.Name()
			if strings.HasPrefix(n, ".") || !strings.HasSuffix(n, suffix) {
				continue
			}
			n = strings.TrimSuffix(n, suffix)
			p := s.targetPath(kind, n, target)
			if kind == Skill {
				if _, err := os.Stat(filepath.Join(p, "SKILL.md")); err != nil {
					continue
				}
			}
			found[kind][n] = append(found[kind][n], target)
		}
	}
	scan(Skill, "codex", filepath.Join(s.home, ".agents", "skills"), "")
	scan(Skill, "claude", filepath.Join(s.home, ".claude", "skills"), "")
	scan(Agent, "claude", filepath.Join(s.home, ".claude", "agents"), ".md")

	for _, kind := range []Kind{Skill, Agent} {
		names := make([]string, 0, len(found[kind]))
		for n := range found[kind] {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, name := range names {
			key := string(kind) + "/" + name
			if err := s.importOne(ctx, kind, name, found[kind][name]); errors.Is(err, ErrConflict) {
				res.Skipped = append(res.Skipped, key)
			} else if err != nil {
				res.Failed = append(res.Failed, key+": "+err.Error())
			} else {
				res.Imported = append(res.Imported, key)
				if it, files, err := s.load(ctx, kind, name); err == nil {
					s.snapshot(ctx, it, files, "imported")
				}
			}
		}
	}
	if len(res.Imported) > 0 {
		s.bus.Publish(eventImported(len(res.Imported)))
	}
	return res, nil
}

func (s *Store) importOne(ctx context.Context, kind Kind, name string, targets []string) error {
	if err := checkName(name); err != nil {
		return err
	}
	var exists int
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM library WHERE kind = ? AND name = ?`, kind, name).Scan(&exists)
	if exists > 0 {
		return ErrConflict
	}
	// Read from the first target found; a Claude skill folder is often a
	// symlink to the Codex one.
	disk, modes, _, err := readDisk(kind, s.targetPath(kind, name, targets[0]))
	if err != nil {
		return err
	}
	f, files, err := parseDisk(kind, disk, modes)
	if err != nil {
		return err
	}
	return s.insertImported(ctx, kind, name, f, files, targets)
}

// insertImported stores a newly imported item. targets are the agents it is
// already installed in, recorded as synced; none for a project's copy.
func (s *Store) insertImported(ctx context.Context, kind Kind, name string, f Fields, files []File, targets []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := now()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO library (kind, name, description, extra, body, updated_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'imported', ?, ?)`, kind, name, f.Description, f.Extra, f.Body, at, at); err != nil {
		return err
	}
	if err := replaceFiles(ctx, tx, kind, name, files); err != nil {
		return err
	}
	// Record what is on disk as written by agent-hub, so it reads as synced
	// rather than modified, even where formatting differs from a re-render.
	for _, t := range targets {
		d, _, _, err := readDisk(kind, s.targetPath(kind, name, t))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO library_installs (kind, name, target, hash, version) VALUES (?, ?, ?, ?, 1)`,
			kind, name, t, hashFiles(d)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// writeFile replaces p atomically; a symlink at p is replaced, not followed.
func writeFile(p string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".agent-hub-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	os.Chmod(tmp.Name(), 0o644)
	return os.Rename(tmp.Name(), p)
}

// writeDir builds the skill in a temporary folder beside p and swaps it in,
// so an agent never reads a half-written skill.
func writeDir(p string, files map[string][]byte, execs map[string]bool) error {
	parent := filepath.Dir(p)
	tmp, err := os.MkdirTemp(parent, "."+filepath.Base(p)+".agent-hub-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for rel, b := range files {
		fp := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if execs[rel] {
			mode = 0o755
		}
		if err := os.WriteFile(fp, b, mode); err != nil {
			return err
		}
	}
	os.Chmod(tmp, 0o755)
	if info, err := os.Lstat(p); err == nil {
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			if err := os.Remove(p); err != nil {
				return err
			}
		} else {
			old := tmp + ".old"
			if err := os.Rename(p, old); err != nil {
				return err
			}
			defer os.RemoveAll(old)
		}
	}
	return os.Rename(tmp, p)
}

// Refresh rewrites installed copies that are out of date because agent-hub
// renders items differently now (a new footer, say), as long as nobody
// edited them on disk. It runs at startup.
func (s *Store) Refresh(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT kind, name, target, hash FROM library_installs`)
	if err != nil {
		return
	}
	type row struct{ kind, name, target, hash string }
	var all []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.kind, &r.name, &r.target, &r.hash) == nil {
			all = append(all, r)
		}
	}
	rows.Close()
	for _, r := range all {
		it, files, err := s.load(ctx, Kind(r.kind), r.name)
		if err != nil {
			continue
		}
		want, err := render(it, files, r.target)
		if err != nil || hashFiles(want) == r.hash {
			continue
		}
		disk, _, ok, err := readDisk(it.Kind, s.targetPath(it.Kind, it.Name, r.target))
		if err != nil || !ok || hashFiles(disk) != r.hash {
			continue // missing or edited on disk: left for the user
		}
		s.install(ctx, it, files, r.target, false)
	}
}

// ImportFrom copies a project's own skills, commands and agents into the
// library without installing them anywhere: dir/.claude/skills, then
// dir/.agents/skills for names Claude does not have, dir/.claude/commands
// as skills, and dir/.claude/agents. Names already in the library are
// skipped. The project's files are left as they are.
func (s *Store) ImportFrom(ctx context.Context, dir string) (*ImportResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := &ImportResult{Imported: []string{}, Skipped: []string{}, Failed: []string{}}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a folder", ErrInvalid, dir)
	}
	seen := map[string]bool{}
	add := func(kind Kind, name string, disk map[string][]byte, modes map[string]fs.FileMode) {
		key := string(kind) + "/" + name
		if seen[key] {
			return
		}
		seen[key] = true
		err := checkName(name)
		var f Fields
		var files []File
		if err == nil {
			f, files, err = parseDisk(kind, disk, modes)
		}
		if err == nil {
			var exists int
			s.db.QueryRowContext(ctx, `SELECT count(*) FROM library WHERE kind = ? AND name = ?`, kind, name).Scan(&exists)
			if exists > 0 {
				res.Skipped = append(res.Skipped, key)
				return
			}
			err = s.insertImported(ctx, kind, name, f, files, nil)
		}
		if err != nil {
			res.Failed = append(res.Failed, key+": "+err.Error())
			return
		}
		res.Imported = append(res.Imported, key)
		if it, files, err := s.load(ctx, kind, name); err == nil {
			s.snapshot(ctx, it, files, "imported from "+dir)
		}
	}
	entries := func(sub string) []os.DirEntry {
		e, _ := os.ReadDir(filepath.Join(dir, sub))
		return e
	}
	for _, sub := range []string{".claude/skills", ".agents/skills"} {
		for _, e := range entries(sub) {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			disk, modes, ok, err := readDisk(Skill, filepath.Join(dir, sub, e.Name()))
			if ok && err == nil && disk[mainFile(Skill)] != nil {
				add(Skill, e.Name(), disk, modes)
			}
		}
	}
	for _, e := range entries(".claude/commands") {
		name, ok := strings.CutSuffix(e.Name(), ".md")
		if !ok || e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, ".claude/commands", e.Name()))
		if err != nil {
			res.Failed = append(res.Failed, "skill/"+name+": "+err.Error())
			continue
		}
		add(Skill, name, map[string][]byte{mainFile(Skill): commandAsSkill(b)}, nil)
	}
	for _, e := range entries(".claude/agents") {
		name, ok := strings.CutSuffix(e.Name(), ".md")
		if !ok || e.IsDir() {
			continue
		}
		disk, modes, ok, err := readDisk(Agent, filepath.Join(dir, ".claude/agents", e.Name()))
		if ok && err == nil {
			add(Agent, name, disk, modes)
		}
	}
	if len(res.Imported) > 0 {
		s.bus.Publish(eventImported(len(res.Imported)))
	}
	return res, nil
}

// commandAsSkill gives a slash command without a description one from its
// first line of text, since a skill is chosen by its description.
func commandAsSkill(b []byte) []byte {
	src := strings.ReplaceAll(string(b), "\r\n", "\n")
	if desc, _, body, err := parseMarkdown(src); err == nil && desc != "" {
		return []byte(src)
	} else if err == nil {
		src = body
	}
	first := ""
	for _, l := range strings.Split(src, "\n") {
		if l = strings.TrimSpace(strings.TrimLeft(l, "# ")); l != "" {
			first = l
			break
		}
	}
	return []byte("---\ndescription: " + strconv.Quote(first) + "\n---\n" + src)
}
