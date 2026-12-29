package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"agent-hub/internal/events"
)

var ErrUnknownServer = errors.New("unknown server")

// Schema is applied by storage.Open.
const Schema = `
CREATE TABLE IF NOT EXISTS mcp_servers (
	name        TEXT PRIMARY KEY,
	description TEXT NOT NULL DEFAULT '',
	transport   TEXT NOT NULL CHECK (transport IN ('stdio', 'http')),
	command     TEXT NOT NULL DEFAULT '',
	args        TEXT NOT NULL DEFAULT '[]',
	env         TEXT NOT NULL DEFAULT '{}',
	url         TEXT NOT NULL DEFAULT '',
	headers     TEXT NOT NULL DEFAULT '{}',
	enabled     INTEGER NOT NULL DEFAULT 1,
	updated_at  TEXT NOT NULL,
	headless    TEXT NOT NULL DEFAULT 'ask'
);
CREATE TABLE IF NOT EXISTS mcp_defaults (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// What headless room agents may do with a server: nothing, call it once
// the manager approves each call, or call it freely.
const (
	HeadlessOff   = "off"
	HeadlessAsk   = "ask"
	HeadlessAllow = "allow"
)

// Migrate adds columns newer than an existing mcp_servers table.
func Migrate(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('mcp_servers') WHERE name = 'headless'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := db.Exec(`ALTER TABLE mcp_servers ADD COLUMN headless TEXT NOT NULL DEFAULT 'ask'`)
	return err
}

// DefaultHeadless is the headless setting a newly added server starts with.
func (r *Registry) DefaultHeadless(ctx context.Context) string {
	v := HeadlessAsk
	r.db.QueryRowContext(ctx, `SELECT value FROM mcp_defaults WHERE key = 'headless'`).Scan(&v)
	return v
}

// SetDefaultHeadless sets it; servers already added keep their own.
func (r *Registry) SetDefaultHeadless(ctx context.Context, level string) error {
	if level != HeadlessOff && level != HeadlessAsk && level != HeadlessAllow {
		return fmt.Errorf("headless %q: use off, ask or allow", level)
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO mcp_defaults (key, value) VALUES ('headless', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, level)
	return err
}

// SetHeadless sets what headless room agents may do with a server.
func (r *Registry) SetHeadless(ctx context.Context, name, level string) error {
	if level != HeadlessOff && level != HeadlessAsk && level != HeadlessAllow {
		return fmt.Errorf("headless %q: use off, ask or allow", level)
	}
	// A new revision: approvals given under the old setting lapse.
	res, err := r.db.ExecContext(ctx, `UPDATE mcp_servers SET headless = ?, updated_at = ? WHERE name = ?`,
		level, time.Now().UTC().Format(time.RFC3339Nano), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	r.bus.Publish(events.Event{Type: "server.saved", Key: name})
	return nil
}

// Server is one downstream MCP server agent-hub can reach. Env and Headers
// may hold credentials, so they are never returned to agents.
type Server struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Transport   string            `json:"transport"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"-"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"-"`
	Enabled     bool              `json:"enabled"`
	// Headless is off, ask or allow; Put leaves it as it is.
	Headless  string `json:"headless"`
	UpdatedAt string `json:"-"`
}

var validName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)

type Registry struct {
	db  *sql.DB
	bus *events.Bus
}

// NewRegistry wraps a database that already has Schema applied. bus may be nil.
func NewRegistry(db *sql.DB, bus *events.Bus) *Registry { return &Registry{db: db, bus: bus} }

// Put creates or replaces a server.
func (r *Registry) Put(ctx context.Context, s Server) error {
	if !validName.MatchString(s.Name) {
		return fmt.Errorf("name %q: use lowercase letters, digits, - and _", s.Name)
	}
	switch s.Transport {
	case "stdio":
		if s.Command == "" {
			return errors.New("stdio server needs a command")
		}
	case "http":
		if s.URL == "" {
			return errors.New("http server needs a url")
		}
	default:
		return fmt.Errorf("transport %q: use stdio or http", s.Transport)
	}
	for _, a := range append([]string{s.Command}, s.Args...) {
		if len(vaultNames(a)) > 0 {
			return errors.New("vault references can't go in the command or its arguments, which any program can read with ps: put the secret in an env variable, e.g. PGPASSWORD={{vault:NAME}}")
		}
	}
	args, _ := json.Marshal(nonNilSlice(s.Args))
	env, _ := json.Marshal(nonNilMap(s.Env))
	headers, _ := json.Marshal(nonNilMap(s.Headers))
	// updated_at has nanoseconds so the gateway sees every change and
	// reconnects with the new settings.
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO mcp_servers (name, description, transport, command, args, env, url, headers, enabled, updated_at, headless)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, coalesce((SELECT value FROM mcp_defaults WHERE key = 'headless'), 'ask'))
		ON CONFLICT(name) DO UPDATE SET description = excluded.description, transport = excluded.transport,
			command = excluded.command, args = excluded.args, env = excluded.env, url = excluded.url,
			headers = excluded.headers, enabled = excluded.enabled, updated_at = excluded.updated_at`,
		s.Name, s.Description, s.Transport, s.Command, string(args), string(env), s.URL, string(headers),
		s.Enabled, time.Now().UTC().Format(time.RFC3339Nano))
	if err == nil {
		r.bus.Publish(events.Event{Type: "server.saved", Key: s.Name})
	}
	return err
}

func (r *Registry) Remove(ctx context.Context, name string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM mcp_servers WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	r.bus.Publish(events.Event{Type: "server.removed", Key: name})
	return nil
}

func (r *Registry) Get(ctx context.Context, name string) (*Server, error) {
	rows, err := r.query(ctx, `WHERE name = ?`, name)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnknownServer, name)
	}
	return &rows[0], nil
}

func (r *Registry) List(ctx context.Context) ([]Server, error) {
	return r.query(ctx, `ORDER BY name`)
}

func (r *Registry) query(ctx context.Context, where string, args ...any) ([]Server, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT name, description, transport, command, args, env, url, headers, enabled, updated_at, headless
		FROM mcp_servers `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Server
	for rows.Next() {
		var s Server
		var a, e, h string
		if err := rows.Scan(&s.Name, &s.Description, &s.Transport, &s.Command, &a, &e, &s.URL, &h, &s.Enabled, &s.UpdatedAt, &s.Headless); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(a), &s.Args), json.Unmarshal([]byte(e), &s.Env),
			json.Unmarshal([]byte(h), &s.Headers)); err != nil {
			return nil, fmt.Errorf("server %s: %w", s.Name, err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func nonNilSlice(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

var vaultRef = regexp.MustCompile(`\{\{\s*vault:([A-Za-z0-9_]+)\s*\}\}`)

// vaultNames lists the vault entries text refers to.
func vaultNames(text string) []string {
	var out []string
	for _, m := range vaultRef.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

// VaultNames lists the vault entries a server's settings refer to.
func (s *Server) VaultNames() []string {
	all := vaultNames(s.URL)
	for _, m := range []map[string]string{s.Env, s.Headers} {
		for _, v := range m {
			all = append(all, vaultNames(v)...)
		}
	}
	return all
}

// UsedBy maps each vault entry to the servers whose settings refer to it.
func (r *Registry) UsedBy(ctx context.Context) (map[string][]string, error) {
	servers, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, s := range servers {
		seen := map[string]bool{}
		for _, n := range s.VaultNames() {
			if !seen[n] {
				seen[n] = true
				out[n] = append(out[n], s.Name)
			}
		}
	}
	return out, nil
}
