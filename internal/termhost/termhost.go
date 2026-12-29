// Package termhost runs coding agents in terminals agent-hub owns, so
// they can be watched and driven from the web app instead of Herdr.
//
// Each agent gets its own tmux session on a private server (-L agent-hub)
// with a config that binds no keys. The program is started directly, never
// through a shell. Viewers watch through a read-only tmux client in a PTY
// the service owns, and nothing a viewer sends reaches that client: input
// goes only through Input, Key, Send and Type, as tmux send-keys or a paste
// aimed at the agent's own session. Agents outlive the service, which finds them again on start.
package termhost

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"

	"agent-hub/internal/agentenv"
	"agent-hub/internal/events"
)

// Schema is the terminals agent-hub started; a row stays after its
// program ends, marked ended.
const Schema = `
CREATE TABLE IF NOT EXISTS terminals (
	id         TEXT PRIMARY KEY,
	kind       TEXT NOT NULL,
	cwd        TEXT NOT NULL,
	title      TEXT NOT NULL DEFAULT '',
	pane       TEXT NOT NULL,
	room       TEXT NOT NULL DEFAULT '',
	member     TEXT NOT NULL DEFAULT '',
	status     TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	ended_at   TEXT
);`

//go:embed tmux.conf
var tmuxConf string

var (
	ErrNotFound = errors.New("no such terminal")
	ErrInvalid  = errors.New("invalid")
	ErrEnded    = errors.New("the terminal has ended")
)

// Kinds are the programs a terminal may run.
var Kinds = map[string]bool{"claude": true, "codex": true}

// Statuses are what an agent reports through its hooks.
var Statuses = map[string]bool{"working": true, "idle": true, "blocked": true}

// Keys are the named keys a viewer may press, as tmux names them.
var Keys = map[string]string{
	"enter": "Enter", "esc": "Escape", "tab": "Tab", "backspace": "BSpace", "space": "Space",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"pageup": "PPage", "pagedown": "NPage", "ctrl-c": "C-c",
	"1": "1", "2": "2", "3": "3", "4": "4", "5": "5", "6": "6", "7": "7", "8": "8", "9": "9",
}

var (
	idPattern   = regexp.MustCompile(`^ah-[0-9a-f]{8}$`)
	panePattern = regexp.MustCompile(`^%[0-9]+$`)
)

// target is the tmux target of a terminal: its session, matched exactly,
// whose one window has one pane. Never a pane id: tmux numbers panes
// afresh when its server restarts, so a remembered %0 could be another
// agent's pane by then.
func target(id string) string { return "=" + id + ":" }

// ValidID says whether id is a terminal id this host could have made.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// RoomRef is the room a terminal's agent was opened for.
type RoomRef struct {
	ID     string `json:"id"`
	Member string `json:"member,omitempty"`
}

// Terminal is one agent's terminal.
type Terminal struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Cwd       string   `json:"cwd"`
	Title     string   `json:"title"`
	Room      *RoomRef `json:"room,omitempty"`
	State     string   `json:"state"`  // live or ended
	Status    string   `json:"status"` // working, idle, blocked, or empty when not yet known
	CreatedAt string   `json:"created_at"`
	pane      string
}

// OpenAgent is what to start. Invite, when set, is the agent's first
// prompt; Room and Member say which room it is for.
type OpenAgent struct {
	Kind, Cwd, Title, Invite, Room, Member string
}

// Host starts and drives the terminals.
type Host struct {
	db     *sql.DB
	bus    *events.Bus
	socket string
	conf   string
	home   string
	mu     sync.Mutex // serialises starting and ending terminals
	inputs sync.Map   // terminal id → *sync.Mutex: one input action at a time
	// Program is the full path of a kind's program; tests set it to a
	// stand-in. Unset, the agent's own.
	Program func(kind string) string
	// ReadSleep and AwakeArgv replace pmset and sudo in tests.
	ReadSleep func(ctx context.Context) (bool, error)
	AwakeArgv func(minutes, charging string) []string
}

// New makes a host on the private tmux server named socket. dir holds its
// config file.
func New(db *sql.DB, bus *events.Bus, socket, dir string) (*Host, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	conf := filepath.Join(dir, "tmux.conf")
	if err := os.WriteFile(conf, []byte(tmuxConf), 0o600); err != nil {
		return nil, err
	}
	return &Host{db: db, bus: bus, socket: socket, conf: conf, home: home}, nil
}

// tmux runs one tmux command on the private server; args go to tmux as
// they are, never through a shell.
func (h *Host) tmux(ctx context.Context, args ...string) ([]byte, error) {
	return h.tmuxIn(ctx, nil, args...)
}

// tmuxIn is tmux with stdin. A tmux command is limited in length, so
// anything long, such as a paste, goes through stdin rather than argv.
func (h *Host) tmuxIn(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, agentenv.Binary("tmux"), append([]string{"-L", h.socket, "-f", h.conf}, args...)...)
	cmd.Env = append(agentenv.Env(), "TERM=xterm-256color")
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("tmux %s: %s", args[0], strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("tmux %s: %w", args[0], err)
	}
	return out, nil
}

// folder checks that cwd is an existing folder in the home folder.
func (h *Host) folder(cwd string) (string, error) {
	if !filepath.IsAbs(cwd) {
		return "", fmt.Errorf("%w: the folder must be an absolute path", ErrInvalid)
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(cwd))
	if err != nil {
		return "", fmt.Errorf("%w: no folder %s", ErrInvalid, cwd)
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%w: %s is not a folder", ErrInvalid, cwd)
	}
	home, err := filepath.EvalSymlinks(h.home)
	if err != nil {
		home = h.home
	}
	if rel, err := filepath.Rel(home, real); err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%w: the folder must be in your home folder", ErrInvalid)
	}
	return real, nil
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "ah-" + hex.EncodeToString(b)
}

// Open starts an agent in a new terminal: plain claude or codex, with the
// invite as its first prompt when there is one.
func (h *Host) Open(ctx context.Context, o OpenAgent) (*Terminal, error) {
	if !Kinds[o.Kind] {
		return nil, fmt.Errorf("%w: kind must be claude or codex", ErrInvalid)
	}
	cwd, err := h.folder(o.Cwd)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(o.Title)
	if len(title) > 120 {
		title = title[:120]
	}
	if title == "" {
		title = filepath.Base(cwd)
	}
	// The program and its arguments go as separate words: tmux runs a
	// single word through the shell, more than one directly.
	program := agentenv.Binary
	if h.Program != nil {
		program = h.Program
	}
	argv := []string{"/usr/bin/env", program(o.Kind)}
	if o.Invite != "" {
		argv = append(argv, o.Invite)
	}
	return h.spawn(ctx, o.Kind, cwd, title, o.Room, o.Member, argv)
}

// spawn starts argv in a new session and records it. argv always has
// more than one word, so tmux runs it directly, never through a shell.
func (h *Host) spawn(ctx context.Context, kind, cwd, title, room, member string, argv []string) (*Terminal, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := newID()
	args := []string{"new-session", "-d", "-s", id, "-x", "120", "-y", "36", "-c", cwd,
		"-e", "AGENT_HUB_TERMINAL=" + id, "-P", "-F", "#{pane_id}", "--"}
	out, err := h.tmux(ctx, append(args, argv...)...)
	if err != nil {
		return nil, err
	}
	pane := strings.TrimSpace(string(out))
	if !panePattern.MatchString(pane) {
		_, _ = h.tmux(context.Background(), "kill-session", "-t", "="+id)
		return nil, fmt.Errorf("tmux gave no pane: %q", pane)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := h.db.ExecContext(ctx, `INSERT INTO terminals (id, kind, cwd, title, pane, room, member, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, kind, cwd, title, pane, room, member, now); err != nil {
		_, _ = h.tmux(context.Background(), "kill-session", "-t", "="+id)
		return nil, err
	}
	h.publish("terminal.opened", id, title)
	return h.Get(ctx, id)
}

func (h *Host) publish(typ, id, title string) {
	if h.bus != nil {
		h.bus.Publish(events.Event{Type: typ, Key: id, Title: title})
	}
}

// live lists the sessions the tmux server has: none when no server runs.
// Any other failure is an error, never "all gone".
func (h *Host) live(ctx context.Context) (map[string]bool, error) {
	out, err := h.tmux(ctx, "list-sessions", "-F", "#{session_name}")
	live := map[string]bool{}
	if err != nil {
		if noServer(err.Error()) {
			return live, nil
		}
		return nil, err
	}
	for _, name := range strings.Fields(string(out)) {
		live[name] = true
	}
	return live, nil
}

// noServer says whether a tmux error means no server is running: its
// socket is missing, or left behind with nobody listening. Anything else,
// such as a permission error, is not taken to mean that.
func noServer(msg string) bool {
	if strings.Contains(msg, "no server running") {
		return true
	}
	return strings.Contains(msg, "error connecting") &&
		(strings.Contains(msg, "No such file or directory") || strings.Contains(msg, "Connection refused"))
}

// Reconcile marks ended the terminals whose session is gone. It holds the
// lock Open holds and reads the rows before asking tmux, so a terminal
// being opened is never taken for one that has gone.
func (h *Host) Reconcile(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	rows, err := h.db.QueryContext(ctx, `SELECT id, title FROM terminals WHERE ended_at IS NULL`)
	if err != nil {
		return err
	}
	type open struct{ id, title string }
	var all []open
	for rows.Next() {
		var o open
		if rows.Scan(&o.id, &o.title) == nil {
			all = append(all, o)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(all) == 0 {
		return err
	}
	live, err := h.live(ctx)
	if err != nil {
		return err
	}
	for _, o := range all {
		if !live[o.id] {
			h.end(ctx, o.id, o.title)
		}
	}
	return nil
}

func (h *Host) end(ctx context.Context, id, title string) {
	res, err := h.db.ExecContext(ctx, `UPDATE terminals SET ended_at = ?, status = '' WHERE id = ? AND ended_at IS NULL`,
		time.Now().UTC().Format(time.RFC3339Nano), id)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			h.publish("terminal.ended", id, title)
		}
	}
}

// Watch reconciles now and then, so a program that exits shows as ended,
// and reads each live agent's status off its screen.
func (h *Host) Watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		_ = h.Reconcile(ctx)
		h.detectAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

const terminalCols = `id, kind, cwd, title, pane, room, member, status, created_at, ended_at`

func scan(row interface{ Scan(...any) error }) (*Terminal, error) {
	var t Terminal
	var room, member string
	var ended sql.NullString
	if err := row.Scan(&t.ID, &t.Kind, &t.Cwd, &t.Title, &t.pane, &room, &member, &t.Status, &t.CreatedAt, &ended); err != nil {
		return nil, err
	}
	t.State = "live"
	if ended.Valid {
		t.State, t.Status = "ended", ""
	}
	if room != "" {
		t.Room = &RoomRef{ID: room, Member: member}
	}
	return &t, nil
}

// Get is one terminal.
func (h *Host) Get(ctx context.Context, id string) (*Terminal, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	t, err := scan(h.db.QueryRowContext(ctx, `SELECT `+terminalCols+` FROM terminals WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

// List is the live terminals, newest first, then those ended in the last
// day.
func (h *Host) List(ctx context.Context) ([]Terminal, error) {
	_ = h.Reconcile(ctx)
	since := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339Nano)
	// Keep-awake sessions are not agents; Awake reports them.
	rows, err := h.db.QueryContext(ctx, `SELECT `+terminalCols+` FROM terminals WHERE kind != ? AND (ended_at IS NULL OR ended_at > ?)
		ORDER BY ended_at IS NOT NULL, created_at DESC`, AwakeKind, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Terminal{}
	for rows.Next() {
		t, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// liveTerminal is a terminal that is still running, with its pane.
func (h *Host) liveTerminal(ctx context.Context, id string) (*Terminal, error) {
	t, err := h.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if t.State != "live" {
		return nil, ErrEnded
	}
	return t, nil
}

// Input types text into the agent, literally: no key names, no tmux
// commands.
func (h *Host) Input(ctx context.Context, id, text string) error {
	if text == "" || len(text) > 64<<10 {
		return fmt.Errorf("%w: text must be 1 to 65536 bytes", ErrInvalid)
	}
	t, err := h.liveTerminal(ctx, id)
	if err != nil {
		return err
	}
	defer h.typing(t.ID)()
	return h.literal(ctx, t.ID, text)
}

// Key presses one of Keys.
func (h *Host) Key(ctx context.Context, id, key string) error {
	name, ok := Keys[key]
	if !ok {
		return fmt.Errorf("%w: unknown key %q", ErrInvalid, key)
	}
	t, err := h.liveTerminal(ctx, id)
	if err != nil {
		return err
	}
	defer h.typing(t.ID)()
	_, err = h.tmux(ctx, "send-keys", "-t", target(t.ID), name)
	return err
}

// typing holds the terminal's input lock, so that whole input actions
// from several viewers, the composer and the quick keys never interleave.
func (h *Host) typing(id string) func() {
	m, _ := h.inputs.LoadOrStore(id, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// namedKeys are the key sequences a viewer's terminal sends whose bytes
// depend on terminal modes. tmux puts the viewer in modes of its own (such
// as application cursor keys), so these go as tmux key names, and tmux
// encodes them for the mode the agent asked for.
var namedKeys = map[string]string{
	"\x1b[A": "Up", "\x1bOA": "Up", "\x1b[B": "Down", "\x1bOB": "Down",
	"\x1b[C": "Right", "\x1bOC": "Right", "\x1b[D": "Left", "\x1bOD": "Left",
	"\x1b[H": "Home", "\x1bOH": "Home", "\x1b[F": "End", "\x1bOF": "End",
	"\x1b[1~": "Home", "\x1b[4~": "End", "\x1b[2~": "IC", "\x1b[3~": "DC",
	"\x1b[5~": "PPage", "\x1b[6~": "NPage", "\x1b[Z": "BTab",
}

const pasteStart, pasteEnd = "\x1b[200~", "\x1b[201~"

// Type passes what a viewer typed in its terminal to the agent, as a
// terminal would. Keys whose bytes depend on modes go by name and a
// bracketed paste through a tmux buffer, so the agent gets them in the
// form it asked for; everything else goes byte for byte. A terminal's own
// automatic replies to queries are dropped (see IsReply): they were never
// typed. Only the agent's session receives it; tmux never reads it as a
// command.
func (h *Host) Type(ctx context.Context, id string, data []byte) error {
	if len(data) == 0 || len(data) > 64<<10 {
		return fmt.Errorf("%w: input must be 1 to 65536 bytes", ErrInvalid)
	}
	if IsReply(data) {
		return nil
	}
	t, err := h.liveTerminal(ctx, id)
	if err != nil {
		return err
	}
	defer h.typing(t.ID)()
	if name, ok := namedKeys[string(data)]; ok {
		_, err := h.tmux(ctx, "send-keys", "-t", target(t.ID), name)
		return err
	}
	if text, ok := strings.CutPrefix(string(data), pasteStart); ok {
		if text, ok = strings.CutSuffix(text, pasteEnd); ok && !strings.Contains(text, pasteEnd) {
			return h.paste(ctx, t.ID, text)
		}
	}
	for len(data) > 0 {
		n := min(len(data), rawChunk)
		args := make([]string, 0, n+4)
		args = append(args, "send-keys", "-t", target(t.ID), "-H")
		for _, b := range data[:n] {
			args = append(args, fmt.Sprintf("%02x", b))
		}
		if _, err := h.tmux(ctx, args...); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

// paste gives the agent text as a paste: bracketed when the agent turned
// bracketed paste on, plain otherwise. The buffer is the terminal's own and
// is deleted as it is pasted.
func (h *Host) paste(ctx context.Context, id, text string) error {
	return h.buffer(ctx, id, text, "-p")
}

// literal types text exactly as given, newlines included: through a tmux
// buffer read from stdin, never a send-keys argument, which tmux limits in
// length and whose trailing ";" it reads as a command separator.
func (h *Host) literal(ctx context.Context, id, text string) error {
	return h.buffer(ctx, id, text, "-r")
}

// buffer pastes text into the agent through the terminal's own tmux
// buffer, deleted as it is pasted, or when pasting fails.
func (h *Host) buffer(ctx context.Context, id, text, flag string) error {
	if text == "" {
		return nil
	}
	buf := "agent-hub-" + id
	if _, err := h.tmuxIn(ctx, []byte(text), "load-buffer", "-b", buf, "-"); err != nil {
		return err
	}
	if _, err := h.tmux(ctx, "paste-buffer", flag, "-d", "-b", buf, "-t", target(id)); err != nil {
		_, _ = h.tmux(context.Background(), "delete-buffer", "-b", buf)
		return err
	}
	return nil
}

// rawChunk keeps each send-keys -H command well inside tmux's length
// limit: a byte takes three characters ("1b ").
const rawChunk = 1024

// replyPatterns are the answers a terminal sends by itself to the queries
// tmux makes when a viewer attaches: device attributes, cursor and status
// reports, mode reports, window size, focus, colours and version.
var replyPatterns = []*regexp.Regexp{
	regexp.MustCompile(`^\x1b\[[?>=]?[0-9;]*[cnR]$`),               // DA1, DA2, DSR, cursor position
	regexp.MustCompile(`^\x1b\[\??[0-9;]*\$y$`),                    // mode report (DECRPM)
	regexp.MustCompile(`^\x1b\[[0-9;]*t$`),                         // window size and position
	regexp.MustCompile(`^\x1b\[[IO]$`),                             // focus in and out
	regexp.MustCompile(`^\x1b\][0-9]+;[^\x07\x1b]*(\x07|\x1b\\)$`), // OSC, such as colours
	regexp.MustCompile(`^\x1bP[^\x1b]*\x1b\\$`),                    // DCS, such as the version
}

// IsReply says whether data is exactly one terminal reply, not typing.
func IsReply(data []byte) bool {
	if len(data) < 3 || data[0] != 0x1b {
		return false
	}
	for _, p := range replyPatterns {
		if p.Match(data) {
			return true
		}
	}
	return false
}

// Send types text and presses enter, as one input action.
func (h *Host) Send(ctx context.Context, id, text string) error {
	if text == "" || len(text) > 64<<10 {
		return fmt.Errorf("%w: text must be 1 to 65536 bytes", ErrInvalid)
	}
	t, err := h.liveTerminal(ctx, id)
	if err != nil {
		return err
	}
	defer h.typing(t.ID)()
	if err := h.literal(ctx, t.ID, text); err != nil {
		return err
	}
	_, err = h.tmux(ctx, "send-keys", "-t", target(t.ID), "Enter")
	return err
}

// Interrupt stops the agent's turn, as Esc does in Claude Code and Codex.
func (h *Host) Interrupt(ctx context.Context, id string) error { return h.Key(ctx, id, "esc") }

// Screen is what the terminal shows, with up to lines of history.
func (h *Host) Screen(ctx context.Context, id string, lines int) (string, error) {
	t, err := h.liveTerminal(ctx, id)
	if err != nil {
		return "", err
	}
	out, err := h.tmux(ctx, "capture-pane", "-p", "-J", "-t", target(t.ID), "-S", fmt.Sprint(-lines))
	return strings.TrimRight(string(out), "\n"), err
}

// Close ends the terminal and its program.
func (h *Host) Close(ctx context.Context, id string) error {
	t, err := h.Get(ctx, id)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if t.State == "live" {
		if _, err := h.tmux(ctx, "kill-session", "-t", "="+id); err != nil {
			if live, lerr := h.live(ctx); lerr != nil || live[id] {
				return err
			}
		}
	}
	h.end(ctx, id, t.Title)
	return nil
}

// detectAll reads the status of every live terminal off its screen.
func (h *Host) detectAll(ctx context.Context) {
	rows, err := h.db.QueryContext(ctx, `SELECT id FROM terminals WHERE ended_at IS NULL`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		out, err := h.tmux(ctx, "capture-pane", "-p", "-J", "-t", target(id))
		if err == nil {
			_ = h.SetStatus(ctx, id, Detect(string(out)))
		}
	}
}

// Detect tells from what an agent's terminal shows whether it is mid-turn
// (working), waiting on a question or permission (blocked), or ready for
// input (idle). Claude Code and Codex both say "esc to interrupt" while a
// turn runs; only the bottom of the screen counts, not older output.
func Detect(screen string) string {
	lines := strings.Split(strings.TrimRight(screen, "\n "), "\n")
	if len(lines) > 14 {
		lines = lines[len(lines)-14:]
	}
	bottom := strings.ToLower(strings.Join(lines, "\n"))
	for _, ask := range blockedSigns {
		if strings.Contains(bottom, ask) {
			return "blocked"
		}
	}
	if strings.Contains(bottom, "esc to interrupt") {
		return "working"
	}
	return "idle"
}

// blockedSigns are what the agents show when they wait on the user to
// allow or answer something.
var blockedSigns = []string{
	"do you want to proceed", "do you want to make this edit", "do you want to create", "do you want to allow",
	"would you like to run the following command", "allow command?", "press enter to confirm or esc to cancel",
	"esc to cancel",
}

// SetStatus records an agent's status, as read off its screen or reported
// by a hook.
func (h *Host) SetStatus(ctx context.Context, id, status string) error {
	if !Statuses[status] {
		return fmt.Errorf("%w: status must be working, idle or blocked", ErrInvalid)
	}
	t, err := h.liveTerminal(ctx, id)
	if err != nil {
		return err
	}
	if t.Status == status {
		return nil
	}
	if _, err := h.db.ExecContext(ctx, `UPDATE terminals SET status = ? WHERE id = ? AND ended_at IS NULL`, status, id); err != nil {
		return err
	}
	h.publish("terminal.status", id, status)
	return nil
}

// View is one viewer's read-only window on a terminal: tmux draws the
// screen into it, and nothing written to it reaches the agent.
type View struct {
	pty  *os.File
	cmd  *exec.Cmd
	host *Host
	id   string
	once sync.Once
	err  error
}

// Read reads what tmux draws.
func (v *View) Read(p []byte) (int, error) { return v.pty.Read(p) }

// Resize sets the viewer's size, and the agent's window to it: the latest
// viewer to open or resize decides. tmux gives a read-only client no say
// in the size, so the host sets it.
func (v *View) Resize(cols, rows int) error {
	if cols < 10 || rows < 3 || cols > 500 || rows > 300 {
		return fmt.Errorf("%w: size %dx%d", ErrInvalid, cols, rows)
	}
	if err := pty.Setsize(v.pty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}); err != nil {
		return err
	}
	_, err := v.host.tmux(context.Background(), "resize-window", "-t", "="+v.id+":", "-x", fmt.Sprint(cols), "-y", fmt.Sprint(rows))
	return err
}

// Close ends the viewer, not the terminal. It is safe to call more than
// once, from any goroutine.
func (v *View) Close() error {
	v.once.Do(func() {
		_ = v.cmd.Process.Kill()
		v.err = v.pty.Close()
		_ = v.cmd.Wait()
	})
	return v.err
}

// View opens a read-only view of a live terminal, cols by rows.
func (h *Host) View(ctx context.Context, id string, cols, rows int) (*View, error) {
	if _, err := h.liveTerminal(ctx, id); err != nil {
		return nil, err
	}
	if cols < 10 || rows < 3 || cols > 500 || rows > 300 {
		return nil, fmt.Errorf("%w: size %dx%d", ErrInvalid, cols, rows)
	}
	cmd := exec.Command(agentenv.Binary("tmux"), "-L", h.socket, "-f", h.conf, "attach-session", "-r", "-t", "="+id)
	cmd.Env = append(agentenv.Env(), "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	v := &View{pty: f, cmd: cmd, host: h, id: id}
	if err := v.Resize(cols, rows); err != nil {
		v.Close()
		return nil, err
	}
	return v, nil
}
