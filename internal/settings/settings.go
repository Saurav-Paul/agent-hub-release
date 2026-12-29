// Package settings shares hooks and command permissions between Claude Code
// and Codex. agent-hub keeps the master list and writes each entry into the
// agents it is switched on for, touching only the entries it wrote itself:
// everything else in the agents' settings files stays as it was.
package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"agent-hub/internal/events"
)

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
)

const Schema = `
CREATE TABLE IF NOT EXISTS hooks (
	id          INTEGER PRIMARY KEY,
	event       TEXT NOT NULL,
	matcher     TEXT NOT NULL DEFAULT '',
	command     TEXT NOT NULL,
	timeout     INTEGER NOT NULL DEFAULT 0,
	description TEXT NOT NULL DEFAULT '',
	claude      INTEGER NOT NULL DEFAULT 1,
	codex       INTEGER NOT NULL DEFAULT 1,
	updated_at  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS permission_rules (
	id         INTEGER PRIMARY KEY,
	pattern    TEXT NOT NULL,
	decision   TEXT NOT NULL,
	claude     INTEGER NOT NULL DEFAULT 1,
	codex      INTEGER NOT NULL DEFAULT 1,
	updated_at TEXT NOT NULL
);
-- What agent-hub last wrote into each agent's files, so the next write
-- replaces exactly that and nothing the user added.
CREATE TABLE IF NOT EXISTS settings_written (
	target TEXT NOT NULL,
	part   TEXT NOT NULL,
	data   TEXT NOT NULL,
	PRIMARY KEY (target, part)
);
`

// Events both agents run hooks for.
var Events = []string{"SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop", "SubagentStop", "PreCompact"}

type Hook struct {
	ID          int64  `json:"id"`
	Event       string `json:"event"`
	Matcher     string `json:"matcher"`
	Command     string `json:"command"`
	Timeout     int    `json:"timeout"`
	Description string `json:"description"`
	Claude      bool   `json:"claude"`
	Codex       bool   `json:"codex"`
}

// Rule lets, asks about or forbids shell commands starting with Pattern.
type Rule struct {
	ID       int64  `json:"id"`
	Pattern  string `json:"pattern"`
	Decision string `json:"decision"` // allow, ask, deny
	Claude   bool   `json:"claude"`
	Codex    bool   `json:"codex"`
}

// FileStatus reports the last write to one agent's settings.
type FileStatus struct {
	Target string   `json:"target"`
	Files  []string `json:"files"`
	Error  string   `json:"error,omitempty"`
}

type Store struct {
	db   *sql.DB
	bus  *events.Bus
	home string
	mu   sync.Mutex
	last map[string]string // target -> last sync error
}

func New(db *sql.DB, bus *events.Bus, home string) *Store {
	return &Store{db: db, bus: bus, home: home, last: map[string]string{}}
}

func (s *Store) claudeSettings() string { return filepath.Join(s.home, ".claude", "settings.json") }
func (s *Store) codexHooks() string     { return filepath.Join(s.home, ".codex", "hooks.json") }
func (s *Store) codexRules() string {
	return filepath.Join(s.home, ".codex", "rules", "agent-hub.rules")
}
func (s *Store) codexApprovals() string {
	return filepath.Join(s.home, ".codex", "rules", "default.rules")
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// ---- reading ----

func (s *Store) Hooks(ctx context.Context) ([]Hook, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, event, matcher, command, timeout, description, claude, codex FROM hooks ORDER BY event, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Hook{}
	for rows.Next() {
		var h Hook
		if err := rows.Scan(&h.ID, &h.Event, &h.Matcher, &h.Command, &h.Timeout, &h.Description, &h.Claude, &h.Codex); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) Rules(ctx context.Context) ([]Rule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, pattern, decision, claude, codex FROM permission_rules ORDER BY pattern`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var r Rule
		if err := rows.Scan(&r.ID, &r.Pattern, &r.Decision, &r.Claude, &r.Codex); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Status() []FileStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return []FileStatus{
		{Target: "claude", Files: []string{s.claudeSettings()}, Error: s.last["claude"]},
		{Target: "codex", Files: []string{s.codexHooks(), s.codexRules()}, Error: s.last["codex"]},
	}
}

// ---- writing ----

func validHook(h Hook) error {
	ok := false
	for _, e := range Events {
		ok = ok || e == h.Event
	}
	switch {
	case !ok:
		return fmt.Errorf("%w event %q", ErrInvalid, h.Event)
	case strings.TrimSpace(h.Command) == "":
		return fmt.Errorf("%w: a hook needs a command", ErrInvalid)
	case h.Timeout < 0 || h.Timeout > 3600:
		return fmt.Errorf("%w timeout", ErrInvalid)
	}
	return nil
}

// PutHook creates (ID 0) or replaces a hook, then writes both agents.
func (s *Store) PutHook(ctx context.Context, h Hook) (Hook, error) {
	if err := validHook(h); err != nil {
		return h, err
	}
	if h.ID == 0 {
		res, err := s.db.ExecContext(ctx, `INSERT INTO hooks (event, matcher, command, timeout, description, claude, codex, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			h.Event, h.Matcher, h.Command, h.Timeout, h.Description, h.Claude, h.Codex, now())
		if err != nil {
			return h, err
		}
		h.ID, _ = res.LastInsertId()
	} else if err := s.exec(ctx, `UPDATE hooks SET event = ?, matcher = ?, command = ?, timeout = ?, description = ?, claude = ?, codex = ?, updated_at = ? WHERE id = ?`,
		h.Event, h.Matcher, h.Command, h.Timeout, h.Description, h.Claude, h.Codex, now(), h.ID); err != nil {
		return h, err
	}
	return h, s.changed(ctx)
}

func (s *Store) DeleteHook(ctx context.Context, id int64) error {
	if err := s.exec(ctx, `DELETE FROM hooks WHERE id = ?`, id); err != nil {
		return err
	}
	return s.changed(ctx)
}

func validRule(r Rule) (Rule, error) {
	r.Pattern = strings.Join(Words(r.Pattern), " ")
	switch {
	case r.Pattern == "":
		return r, fmt.Errorf("%w: a rule needs the start of a command", ErrInvalid)
	case r.Decision != "allow" && r.Decision != "ask" && r.Decision != "deny":
		return r, fmt.Errorf("%w decision %q: want allow, ask or deny", ErrInvalid, r.Decision)
	case strings.ContainsAny(r.Pattern, "()"):
		return r, fmt.Errorf("%w: parentheses can't be written into Claude's rule format", ErrInvalid)
	}
	return r, nil
}

func (s *Store) PutRule(ctx context.Context, r Rule) (Rule, error) {
	r, err := validRule(r)
	if err != nil {
		return r, err
	}
	if r.ID == 0 {
		var existing int64
		s.db.QueryRowContext(ctx, `SELECT id FROM permission_rules WHERE pattern = ?`, r.Pattern).Scan(&existing)
		r.ID = existing
	}
	if r.ID == 0 {
		res, err := s.db.ExecContext(ctx, `INSERT INTO permission_rules (pattern, decision, claude, codex, updated_at) VALUES (?, ?, ?, ?, ?)`,
			r.Pattern, r.Decision, r.Claude, r.Codex, now())
		if err != nil {
			return r, err
		}
		r.ID, _ = res.LastInsertId()
	} else if err := s.exec(ctx, `UPDATE permission_rules SET pattern = ?, decision = ?, claude = ?, codex = ?, updated_at = ? WHERE id = ?`,
		r.Pattern, r.Decision, r.Claude, r.Codex, now(), r.ID); err != nil {
		return r, err
	}
	return r, s.changed(ctx)
}

func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	if err := s.exec(ctx, `DELETE FROM permission_rules WHERE id = ?`, id); err != nil {
		return err
	}
	return s.changed(ctx)
}

func (s *Store) exec(ctx context.Context, q string, args ...any) error {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// changed writes the agents' files and tells listeners. A file that could
// not be written is reported in Status rather than failing the change.
func (s *Store) changed(ctx context.Context) error {
	s.Sync(ctx)
	s.bus.Publish(events.Event{Type: "settings.saved", Source: events.SourceOf(ctx)})
	return nil
}

// ---- syncing into the agents ----

// hookEntry is one hook as both agents' JSON settings write it.
type hookEntry struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []hookCommand `json:"hooks"`
}

type hookCommand struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

// claudeEntry keeps an empty matcher, as Claude Code writes its own hooks.
type claudeEntry struct {
	Matcher string        `json:"matcher"`
	Hooks   []hookCommand `json:"hooks"`
}

func entryFor(h Hook, target string) any {
	cmd := []hookCommand{{"command", h.Command, h.Timeout}}
	if target == "claude" {
		return claudeEntry{Matcher: h.Matcher, Hooks: cmd}
	}
	m := h.Matcher
	if m == "*" {
		m = "" // Codex runs a hook without a matcher for everything
	}
	return hookEntry{Matcher: m, Hooks: cmd}
}

// Sync writes the current hooks and rules into both agents.
func (s *Store) Sync(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hooks, err1 := s.Hooks(ctx)
	rules, err2 := s.Rules(ctx)
	if err := errors.Join(err1, err2); err != nil {
		s.last["claude"], s.last["codex"] = err.Error(), err.Error()
		return
	}
	s.last["claude"] = errText(s.syncClaude(ctx, hooks, rules))
	s.last["codex"] = errText(s.syncCodex(ctx, hooks, rules))
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func hooksFor(hooks []Hook, target string) map[string][]json.RawMessage {
	out := map[string][]json.RawMessage{}
	for _, h := range hooks {
		if (target == "claude" && !h.Claude) || (target == "codex" && !h.Codex) {
			continue
		}
		out[h.Event] = append(out[h.Event], mustJSON(entryFor(h, target)))
	}
	return out
}

func (s *Store) syncClaude(ctx context.Context, hooks []Hook, rules []Rule) error {
	perms := map[string][]string{}
	for _, r := range rules {
		if r.Claude {
			perms[r.Decision] = append(perms[r.Decision], "Bash("+r.Pattern+":*)")
		}
	}
	return s.editJSON(ctx, "claude", s.claudeSettings(), func(doc *object) error {
		if err := s.mergeHooks(ctx, doc, "claude", hooksFor(hooks, "claude")); err != nil {
			return err
		}
		return s.mergePermissions(ctx, doc, perms)
	})
}

func (s *Store) syncCodex(ctx context.Context, hooks []Hook, rules []Rule) error {
	want := hooksFor(hooks, "codex")
	_, statErr := os.Stat(s.codexHooks())
	var err error
	if len(want) > 0 || statErr == nil || s.wrote(ctx, "codex", "hooks") {
		err = s.editJSON(ctx, "codex", s.codexHooks(), func(doc *object) error {
			return s.mergeHooks(ctx, doc, "codex", want)
		})
	}
	// Codex reads every file in rules/; this one is agent-hub's alone.
	var b strings.Builder
	for _, r := range rules {
		if !r.Codex {
			continue
		}
		words, _ := json.Marshal(Words(r.Pattern))
		dec := map[string]string{"allow": "allow", "ask": "prompt", "deny": "forbidden"}[r.Decision]
		fmt.Fprintf(&b, "prefix_rule(pattern=%s, decision=%q)\n", strings.ReplaceAll(string(words), `","`, `", "`), dec)
	}
	if b.Len() == 0 {
		if rmErr := os.Remove(s.codexRules()); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			err = errors.Join(err, rmErr)
		}
		return err
	}
	header := "# Written by agent-hub from its permission rules; edit them there.\n"
	return errors.Join(err, writeAtomic(s.codexRules(), []byte(header+b.String())))
}

func (s *Store) wrote(ctx context.Context, target, part string) bool {
	var n int
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM settings_written WHERE target = ? AND part = ?`, target, part).Scan(&n)
	return n > 0
}

// mergeHooks removes the hook entries agent-hub wrote last time and adds the
// current ones, leaving the user's own entries in place and in order.
func (s *Store) mergeHooks(ctx context.Context, doc *object, target string, want map[string][]json.RawMessage) error {
	prev := map[string][]json.RawMessage{}
	s.load(ctx, target, "hooks", &prev)
	hooksObj := &object{}
	if raw, ok := doc.get("hooks"); ok {
		if err := hooksObj.parse(raw); err != nil {
			return fmt.Errorf("hooks: %w", err)
		}
	}
	events := append([]string{}, hooksObj.keys()...)
	for e := range want {
		if !contains(events, e) {
			events = append(events, e)
		}
	}
	for _, e := range events {
		var entries []json.RawMessage
		if raw, ok := hooksObj.get(e); ok {
			if err := json.Unmarshal(raw, &entries); err != nil {
				return fmt.Errorf("hooks.%s: %w", e, err)
			}
		}
		var kept []json.RawMessage
		for _, x := range entries {
			if !containsJSON(prev[e], x) {
				kept = append(kept, x)
			}
		}
		kept = append(kept, want[e]...)
		if len(kept) == 0 {
			hooksObj.del(e)
		} else {
			hooksObj.set(e, mustJSON(kept))
		}
	}
	if len(hooksObj.kvs) == 0 {
		doc.del("hooks")
	} else {
		doc.set("hooks", hooksObj.bytes())
	}
	return s.save(ctx, target, "hooks", want)
}

func (s *Store) mergePermissions(ctx context.Context, doc *object, want map[string][]string) error {
	prev := map[string][]string{}
	s.load(ctx, "claude", "permissions", &prev)
	perms := &object{}
	if raw, ok := doc.get("permissions"); ok {
		if err := perms.parse(raw); err != nil {
			return fmt.Errorf("permissions: %w", err)
		}
	}
	for _, key := range []string{"allow", "ask", "deny"} {
		var list []string
		if raw, ok := perms.get(key); ok {
			if err := json.Unmarshal(raw, &list); err != nil {
				return fmt.Errorf("permissions.%s: %w", key, err)
			}
		}
		var kept []string
		for _, x := range list {
			if !contains(prev[key], x) && !contains(want[key], x) {
				kept = append(kept, x)
			}
		}
		kept = append(kept, want[key]...)
		if len(kept) == 0 {
			perms.del(key)
		} else {
			perms.set(key, mustJSON(kept))
		}
	}
	if len(perms.kvs) == 0 {
		doc.del("permissions")
	} else {
		doc.set("permissions", perms.bytes())
	}
	return s.save(ctx, "claude", "permissions", want)
}

func (s *Store) load(ctx context.Context, target, part string, v any) {
	var data string
	if s.db.QueryRowContext(ctx, `SELECT data FROM settings_written WHERE target = ? AND part = ?`, target, part).Scan(&data) == nil {
		json.Unmarshal([]byte(data), v)
	}
}

// Preferences share the settings JSON store under a separate target.
// They never trigger edits to Claude or Codex configuration files.
func (s *Store) LoadPreference(ctx context.Context, key string, dst any) error {
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT data FROM settings_written WHERE target = 'agent-hub' AND part = ?", key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(data), dst)
}

func (s *Store) SavePreference(ctx context.Context, key string, v any) error {
	if err := s.save(ctx, "agent-hub", key, v); err != nil {
		return err
	}
	s.bus.Publish(events.Event{Type: "settings.saved", Source: events.SourceOf(ctx)})
	return nil
}

func (s *Store) save(ctx context.Context, target, part string, v any) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings_written (target, part, data) VALUES (?, ?, ?)
		ON CONFLICT (target, part) DO UPDATE SET data = excluded.data`, target, part, string(mustJSON(v)))
	return err
}

// editJSON reads a JSON settings file, lets edit change it, and writes it
// back only if something changed. The first time, the original is kept
// beside it as <file>.agent-hub-backup.
func (s *Store) editJSON(ctx context.Context, target, path string, edit func(*object) error) error {
	orig, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	doc := &object{}
	if len(strings.TrimSpace(string(orig))) > 0 {
		if err := doc.parse(orig); err != nil {
			return fmt.Errorf("%s is not valid JSON, so agent-hub left it alone: %w", path, err)
		}
	}
	if err := edit(doc); err != nil {
		return err
	}
	out := doc.indent()
	// Same content in other formatting is left as the agent wrote it.
	if len(orig) > 0 && jsonEqual(orig, out) {
		return nil
	}
	if len(orig) > 0 {
		backup := path + ".agent-hub-backup"
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(backup, orig, 0o600); err != nil {
				return err
			}
		}
	}
	return writeAtomic(path, out)
}

func writeAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".agent-hub-*")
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
	os.Chmod(tmp.Name(), mode)
	return os.Rename(tmp.Name(), path)
}

// ---- import ----

type ImportResult struct {
	Hooks int `json:"hooks"`
}

// Import takes over the hooks already set in Claude Code and Codex. A hook
// with the same event, matcher and command in both becomes one, on for both.
// Their entries are recorded as written by agent-hub, so the next write
// replaces them instead of adding copies.
func (s *Store) Import(ctx context.Context) (*ImportResult, error) {
	s.mu.Lock()
	type found struct {
		h       Hook
		targets map[string]bool
	}
	var list []*found
	written := map[string]map[string][]json.RawMessage{"claude": {}, "codex": {}}
	for target, path := range map[string]string{"claude": s.claudeSettings(), "codex": s.codexHooks()} {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		doc := &object{}
		if doc.parse(b) != nil {
			continue
		}
		raw, ok := doc.get("hooks")
		if !ok {
			continue
		}
		var byEvent map[string][]hookEntry
		if json.Unmarshal(raw, &byEvent) != nil {
			continue
		}
		var rawByEvent map[string][]json.RawMessage
		json.Unmarshal(raw, &rawByEvent)
		for e, entries := range byEvent {
			if !contains(Events, e) {
				continue // an event agent-hub does not manage stays the user's
			}
			for i, en := range entries {
				if len(en.Hooks) != 1 || en.Hooks[0].Type != "command" {
					continue
				}
				h := Hook{Event: e, Matcher: en.Matcher, Command: en.Hooks[0].Command, Timeout: en.Hooks[0].Timeout}
				var match *found
				for _, f := range list {
					if f.h.Event == h.Event && f.h.Command == h.Command && f.h.Timeout == h.Timeout && anyMatcher(f.h.Matcher) == anyMatcher(h.Matcher) {
						match = f
					}
				}
				if match == nil {
					match = &found{h: h, targets: map[string]bool{}}
					list = append(list, match)
				}
				match.targets[target] = true
				written[target][e] = append(written[target][e], rawByEvent[e][i])
			}
		}
	}
	existing, _ := s.Hooks(ctx)
	n := 0
	for _, f := range list {
		dup := false
		for _, x := range existing {
			dup = dup || (x.Event == f.h.Event && x.Command == f.h.Command)
		}
		if dup {
			continue
		}
		f.h.Claude, f.h.Codex = f.targets["claude"], f.targets["codex"]
		if _, err := s.db.ExecContext(ctx, `INSERT INTO hooks (event, matcher, command, timeout, description, claude, codex, updated_at) VALUES (?, ?, ?, ?, '', ?, ?, ?)`,
			f.h.Event, f.h.Matcher, f.h.Command, f.h.Timeout, f.h.Claude, f.h.Codex, now()); err != nil {
			s.mu.Unlock()
			return nil, err
		}
		n++
	}
	for target, w := range written {
		prev := map[string][]json.RawMessage{}
		s.load(ctx, target, "hooks", &prev)
		for e, xs := range w {
			prev[e] = append(prev[e], xs...)
		}
		s.save(ctx, target, "hooks", prev)
	}
	s.mu.Unlock()
	if n > 0 {
		s.changed(ctx)
	}
	return &ImportResult{Hooks: n}, nil
}

func anyMatcher(m string) string {
	if m == "*" {
		return ""
	}
	return m
}

// Approvals are the command prefixes Codex saved as you approved them, not
// yet shared through agent-hub: one-off commands are left out.
func (s *Store) Approvals(ctx context.Context) []string {
	b, err := os.ReadFile(s.codexApprovals())
	if err != nil {
		return []string{}
	}
	rules, _ := s.Rules(ctx)
	have := map[string]bool{}
	for _, r := range rules {
		have[r.Pattern] = true
	}
	re := regexp.MustCompile(`prefix_rule\(pattern=(\[.*?\]), decision="allow"\)`)
	seen := map[string]bool{}
	out := []string{}
	for _, m := range re.FindAllStringSubmatch(string(b), -1) {
		var words []string
		if json.Unmarshal([]byte(m[1]), &words) != nil || len(words) == 0 || len(words) > 3 {
			continue
		}
		generic := true
		for _, w := range words {
			// Numbers, URLs and ticket ids mark a command approved for one run.
			generic = generic && len(w) <= 40 && !strings.ContainsAny(w, " \"'0123456789") && !strings.HasPrefix(w, "/") && !strings.Contains(w, "://")
		}
		p := strings.Join(words, " ")
		if generic && !have[p] && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// Words splits a command prefix into words, honouring quotes.
func Words(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	has := false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote, has = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if has || cur.Len() > 0 {
				out = append(out, cur.String())
			}
			cur.Reset()
			has = false
		default:
			cur.WriteRune(r)
		}
	}
	if has || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func containsJSON(xs []json.RawMessage, x json.RawMessage) bool {
	for _, y := range xs {
		if jsonEqual(x, y) {
			return true
		}
	}
	return false
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return string(mustJSON(x)) == string(mustJSON(y))
}
