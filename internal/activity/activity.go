// Package activity is agent-hub's log: every MCP tool call an agent makes
// (who, which tool, its input and output), every session an agent opens,
// and every change made outside MCP, from the web app or agent-hub itself.
package activity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"agent-hub/internal/events"
)

var ErrNotFound = errors.New("no such log entry")

// Migrate adds columns newer than an existing activity table, and fills them.
func Migrate(db *sql.DB) error {
	var hasFolder int
	db.QueryRow(`SELECT count(*) FROM pragma_table_info('activity') WHERE name = 'folder'`).Scan(&hasFolder)
	if hasFolder == 0 {
		if _, err := db.Exec(`ALTER TABLE activity ADD COLUMN folder TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('activity') WHERE name = 'summary'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	if _, err := db.Exec(`ALTER TABLE activity ADD COLUMN summary TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	rows, err := db.Query(`SELECT id, input FROM activity`)
	if err != nil {
		return err
	}
	fill := map[int64]string{}
	for rows.Next() {
		var id int64
		var input string
		if rows.Scan(&id, &input) == nil {
			fill[id] = summarize(input)
		}
	}
	rows.Close()
	for id, s := range fill {
		db.Exec(`UPDATE activity SET summary = ? WHERE id = ?`, s, id)
	}
	return nil
}

const Schema = `
CREATE TABLE IF NOT EXISTS activity (
	id          INTEGER PRIMARY KEY,
	at          TEXT NOT NULL,
	kind        TEXT NOT NULL,             -- call, session, change
	actor       TEXT NOT NULL DEFAULT '', -- claude-code, codex, web, agent-hub
	session     TEXT NOT NULL DEFAULT '',
	tool        TEXT NOT NULL DEFAULT '', -- agent-hub's tool, or for a change its event type
	server      TEXT NOT NULL DEFAULT '', -- the downstream server, for call_tool and describe_server
	target      TEXT NOT NULL DEFAULT '', -- the downstream tool, a note slug, a server name...
	input       TEXT NOT NULL DEFAULT '', -- JSON, secrets redacted
	output      TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	summary     TEXT NOT NULL DEFAULT '', -- one line of the input, for lists
	folder      TEXT NOT NULL DEFAULT ''  -- the folder the agent worked in
);
CREATE INDEX IF NOT EXISTS activity_at ON activity (at);
CREATE INDEX IF NOT EXISTS activity_tool ON activity (tool, at);
CREATE INDEX IF NOT EXISTS activity_actor ON activity (actor, at);
`

const (
	maxInput  = 16 << 10
	maxOutput = 16 << 10
	// Keep is how long entries stay. The log shows what agents did lately;
	// its inputs and outputs are most of the database, so it is kept short.
	// What agents read is kept longer, as usage (see BeforePrune).
	Keep = 3 * 24 * time.Hour
)

// Entry is one logged thing. Input and Output are left out of lists.
type Entry struct {
	ID         int64     `json:"id"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`
	Actor      string    `json:"actor"`
	Session    string    `json:"session,omitempty"`
	Folder     string    `json:"folder,omitempty"`
	Tool       string    `json:"tool"`
	Server     string    `json:"server,omitempty"`
	Target     string    `json:"target,omitempty"`
	Input      string    `json:"input,omitempty"`
	Output     string    `json:"output,omitempty"`
	Error      string    `json:"error,omitempty"`
	DurationMS int64     `json:"duration_ms"`
	Summary    string    `json:"summary,omitempty"` // a short line of the input, for lists
	OutputSize int       `json:"output_size"`
}

type Log struct {
	db  *sql.DB
	bus *events.Bus
	// BeforePrune, if set, runs in Prune's transaction before entries
	// older than before are deleted, to keep what is still needed of them.
	BeforePrune func(ctx context.Context, tx *sql.Tx, before string) error
}

func New(db *sql.DB, bus *events.Bus) *Log { return &Log{db: db, bus: bus} }

// Add records e. Logging never fails the thing being logged, so errors are dropped.
func (l *Log) Add(e Entry) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	e.Input = redactJSON(e.Input)
	e.Summary = summarize(e.Input) // before clipping, which can break the JSON
	e.Input = clip(e.Input, maxInput)
	e.Output = clip(e.Output, maxOutput)
	res, err := l.db.Exec(`INSERT INTO activity (at, kind, actor, session, tool, server, target, input, output, error, duration_ms, summary, folder)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.At.UTC().Format(time.RFC3339Nano), e.Kind, e.Actor, e.Session, e.Tool, e.Server, e.Target,
		e.Input, e.Output, clip(e.Error, 4<<10), e.DurationMS, e.Summary, e.Folder)
	if err != nil || l.bus == nil {
		return
	}
	id, _ := res.LastInsertId()
	// Live pages only need to know there is something new.
	l.bus.Publish(events.Event{Type: "activity.added", Key: e.Tool, Source: e.Actor, Title: itoa(id)})
}

// Filter narrows List. Empty fields match everything.
type Filter struct {
	Kind, Actor, Tool, Server, Session, Query string
	Errors                                    bool
	Before                                    int64 // entries older than this id, for paging
	Limit                                     int
}

func (f Filter) where() (string, []any) {
	var conds []string
	var args []any
	add := func(cond string, v ...any) { conds = append(conds, cond); args = append(args, v...) }
	if f.Kind != "" {
		add("kind = ?", f.Kind)
	}
	if f.Actor != "" {
		add("actor = ?", f.Actor)
	}
	if f.Tool != "" {
		add("tool = ?", f.Tool)
	}
	if f.Server != "" {
		add("server = ?", f.Server)
	}
	if f.Session != "" {
		add("session = ?", f.Session)
	}
	if f.Errors {
		add("error != ''")
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
		add(`(input LIKE ? ESCAPE '\' OR output LIKE ? ESCAPE '\' OR target LIKE ? ESCAPE '\' OR error LIKE ? ESCAPE '\')`, like, like, like, like)
	}
	if f.Before > 0 {
		add("id < ?", f.Before)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func (l *Log) List(ctx context.Context, f Filter) ([]Entry, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	where, args := f.where()
	rows, err := l.db.QueryContext(ctx, `SELECT id, at, kind, actor, session, tool, server, target, folder,
		summary, error, duration_ms, length(output) FROM activity`+where+` ORDER BY id DESC LIMIT ?`,
		append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var at string
		if err := rows.Scan(&e.ID, &at, &e.Kind, &e.Actor, &e.Session, &e.Tool, &e.Server, &e.Target, &e.Folder,
			&e.Summary, &e.Error, &e.DurationMS, &e.OutputSize); err != nil {
			return nil, err
		}
		e.At, _ = time.Parse(time.RFC3339Nano, at)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (l *Log) Get(ctx context.Context, id int64) (*Entry, error) {
	var e Entry
	var at string
	err := l.db.QueryRowContext(ctx, `SELECT id, at, kind, actor, session, tool, server, target, folder, input, output, error, duration_ms
		FROM activity WHERE id = ?`, id).Scan(&e.ID, &at, &e.Kind, &e.Actor, &e.Session, &e.Tool, &e.Server, &e.Target, &e.Folder,
		&e.Input, &e.Output, &e.Error, &e.DurationMS)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	e.At, _ = time.Parse(time.RFC3339Nano, at)
	e.OutputSize = len(e.Output)
	return &e, nil
}

// Facet is one filter value and how many entries have it.
type Facet struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type Facets struct {
	Kinds   []Facet `json:"kinds"`
	Actors  []Facet `json:"actors"`
	Tools   []Facet `json:"tools"`
	Servers []Facet `json:"servers"`
	Errors  int     `json:"errors"`
	Total   int     `json:"total"`
}

// Facets counts what the filter options would show.
func (l *Log) Facets(ctx context.Context) (*Facets, error) {
	f := &Facets{}
	for col, dst := range map[string]*[]Facet{"kind": &f.Kinds, "actor": &f.Actors, "tool": &f.Tools, "server": &f.Servers} {
		rows, err := l.db.QueryContext(ctx, `SELECT `+col+`, count(*) FROM activity WHERE `+col+` != '' GROUP BY 1 ORDER BY 2 DESC, 1`)
		if err != nil {
			return nil, err
		}
		*dst = []Facet{}
		for rows.Next() {
			var x Facet
			if err := rows.Scan(&x.Value, &x.Count); err != nil {
				rows.Close()
				return nil, err
			}
			*dst = append(*dst, x)
		}
		rows.Close()
	}
	err := l.db.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE error != '') FROM activity`).Scan(&f.Total, &f.Errors)
	return f, err
}

// Folders lists the folders agents have worked in, most recent first.
func (l *Log) Folders(ctx context.Context) ([]string, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT folder FROM activity WHERE folder != '' GROUP BY folder ORDER BY max(id) DESC LIMIT 30`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var f string
		if rows.Scan(&f) == nil {
			out = append(out, f)
		}
	}
	return out, rows.Err()
}

// Prune drops entries older than Keep.
func (l *Log) Prune(ctx context.Context) (int64, error) {
	return l.PruneBefore(ctx, time.Now().Add(-Keep))
}

// PruneBefore drops entries older than t, after BeforePrune has kept what
// it needs of them; both happen or neither.
func (l *Log) PruneBefore(ctx context.Context, t time.Time) (int64, error) {
	before := Cutoff(t)
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if l.BeforePrune != nil {
		if err := l.BeforePrune(ctx, tx, before); err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM activity WHERE at < ?`, before)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// Cutoff formats t for comparing with stored times as strings. Stored
// times are RFC3339Nano, which drops trailing zeros; padding the cutoff to
// nine digits makes a stored time equal to t compare as not earlier, so a
// cutoff only ever keeps a boundary entry, never deletes a later one.
func Cutoff(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z") }

// Clear deletes every entry.
func (l *Log) Clear(ctx context.Context) error {
	_, err := l.db.ExecContext(ctx, `DELETE FROM activity`)
	if err == nil && l.bus != nil {
		l.bus.Publish(events.Event{Type: "activity.cleared", Source: events.SourceOf(ctx)})
	}
	return err
}

// Changes logs what the bus reports was changed outside MCP (the web app,
// agent-hub's own sync); agents' changes are already logged as their calls.
func (l *Log) Changes(ctx context.Context) {
	ch, stop := l.bus.Subscribe()
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-ch:
			if !ok {
				return
			}
			if strings.HasPrefix(e.Type, "activity.") || e.Type == "server.status" {
				continue
			}
			actor := e.Source
			switch actor {
			case "web":
			case "":
				actor = "agent-hub"
			default:
				continue // an MCP client: logged as its tool call
			}
			var input string
			if e.Title != "" {
				b, _ := json.Marshal(map[string]string{"title": e.Title})
				input = string(b)
			}
			l.Add(Entry{At: e.At, Kind: "change", Actor: actor, Tool: e.Type, Target: e.Key, Input: input})
		}
	}
}

// secretKey matches input fields whose values are never logged.
var secretKey = regexp.MustCompile(`(?i)(^value$|password|passwd|secret|token|api_?key|authorization|credential|private_?key)`)

// redactJSON hides secret-looking fields of a JSON object, at any depth.
func redactJSON(s string) string {
	if s == "" {
		return s
	}
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return s
	}
	b, err := json.Marshal(redact(v))
	if err != nil {
		return s
	}
	return string(b)
}

func redact(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if _, isStr := val.(string); isStr && secretKey.MatchString(k) {
				x[k] = "[redacted]"
			} else {
				x[k] = redact(val)
			}
		}
	case []any:
		for i := range x {
			x[i] = redact(x[i])
		}
	}
	return v
}

// summarize makes one line of a JSON input: its string values, briefly.
func summarize(input string) string {
	var m map[string]any
	if json.Unmarshal([]byte(input), &m) != nil {
		return clip(strings.Join(strings.Fields(input), " "), 160)
	}
	var parts []string
	// A gateway call: the row already names server and tool, so show its arguments.
	if args, ok := m["arguments"].(map[string]any); ok {
		m = args
	}
	for _, k := range []string{"query", "sql", "slug", "title", "name", "tool", "server", "q"} {
		if s, ok := m[k].(string); ok && s != "" {
			parts = append(parts, s)
			delete(m, k)
		}
	}
	if len(parts) == 0 {
		for _, v := range m {
			if s, ok := v.(string); ok && s != "" {
				parts = append(parts, s)
			}
		}
	}
	return clip(strings.Join(strings.Fields(strings.Join(parts, " · ")), " "), 160)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "\n… (cut: " + itoa(int64(len(s))) + " bytes in all)"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
