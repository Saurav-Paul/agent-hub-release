// Package rooms lets coding agents work together: any number of Claude
// Code and Codex sessions, each in its own Herdr pane, talking in a shared
// room with the user as their manager. Members join under a name they pick,
// write to the whole room or to named members, claim the files they change
// on a task board, and see who has read their messages. A room whose last
// member leaves is archived, and comes back when someone joins it again.
package rooms

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agent-hub/internal/events"
)

const Schema = `
CREATE TABLE IF NOT EXISTS rooms (
	id         TEXT PRIMARY KEY,
	kind       TEXT NOT NULL DEFAULT '',
	title      TEXT NOT NULL,
	title_by   TEXT NOT NULL DEFAULT '',   -- empty for an automatic title, manager or a member otherwise
	task       TEXT NOT NULL,
	folder     TEXT NOT NULL DEFAULT '',
	status     TEXT NOT NULL DEFAULT 'open', -- open, archived
	budget     INTEGER NOT NULL,             -- messages the members may still post between them
	created_by TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	lead       TEXT NOT NULL DEFAULT '',     -- the member the manager made lead; empty: the longest in the room
	manager_read INTEGER NOT NULL DEFAULT 0  -- the last message the manager has seen
);
CREATE TABLE IF NOT EXISTS room_members (
	room      TEXT NOT NULL,
	name      TEXT NOT NULL COLLATE NOCASE,  -- the name the member picked
	kind      TEXT NOT NULL,                 -- claude, codex
	terminal  TEXT NOT NULL DEFAULT '',      -- its Herdr terminal, to wake it
	last_read INTEGER NOT NULL DEFAULT 0,    -- the last message it has read
	nudged    INTEGER NOT NULL DEFAULT 0,    -- the last message it was woken for
	nudged_at TEXT NOT NULL DEFAULT '',      -- when that wake reached its pane
	joined_at TEXT NOT NULL,
	left_at   TEXT,                          -- set while it is out of the room
	role      TEXT NOT NULL DEFAULT '',      -- an agent from the library it works as, or none
	role_by   TEXT NOT NULL DEFAULT '',      -- self, or manager: a role the manager gave sticks
	mode      TEXT NOT NULL DEFAULT '',      -- headless for one agent-hub runs without a pane
	session   TEXT NOT NULL DEFAULT '',      -- a headless member's agent session, to resume
	access    TEXT NOT NULL DEFAULT '',      -- a headless member's: read or write
	model     TEXT NOT NULL DEFAULT '',      -- a headless member's model, or the agent's default
	wake      TEXT NOT NULL DEFAULT '',      -- join or rejoin: start a headless turn now
	turns     INTEGER NOT NULL DEFAULT 0,    -- headless turns run
	cost      REAL NOT NULL DEFAULT 0,       -- what its turns cost, in US dollars, as Claude reports it
	tokens    INTEGER NOT NULL DEFAULT 0,    -- tokens its turns used, in and out
	cost_cap  REAL NOT NULL DEFAULT 0,       -- a headless member takes no turn once cost reaches it; 0 for none
	token_cap INTEGER NOT NULL DEFAULT 0,    -- the same, in tokens (all Codex reports)
	review_turns INTEGER NOT NULL DEFAULT 0, -- manager approval after each write turn
	pending_review TEXT NOT NULL DEFAULT '', -- unique to the turn waiting for review
	last_error TEXT NOT NULL DEFAULT '',     -- how the last headless turn failed
	prompted INTEGER NOT NULL DEFAULT 0,    -- through this message in the last headless prompt
	marks_read INTEGER NOT NULL DEFAULT 0,   -- the last mark it has been told of
	status     TEXT NOT NULL DEFAULT '',     -- what it says it is doing, in its own words
	PRIMARY KEY (room, name)
);
CREATE TABLE IF NOT EXISTS room_turn_log (  -- what headless members did, turn by turn
	id   INTEGER PRIMARY KEY,
	room TEXT NOT NULL,
	name TEXT NOT NULL COLLATE NOCASE,
	at   TEXT NOT NULL,
	type TEXT NOT NULL,                      -- turn, text, tool, result, error, changes
	text TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS room_turn_log_member ON room_turn_log (room, name, id);
CREATE INDEX IF NOT EXISTS room_turn_log_changes ON room_turn_log (room, name, id) WHERE type IN ('turn', 'changes');
CREATE TABLE IF NOT EXISTS room_messages (
	id         INTEGER PRIMARY KEY,
	room       TEXT NOT NULL,
	author     TEXT NOT NULL,                -- a member's name, manager or agent-hub
	to_whom    TEXT NOT NULL DEFAULT 'all',  -- all, manager, or member names joined by commas
	kind       TEXT NOT NULL DEFAULT 'message',
	body       TEXT NOT NULL,
	created_at TEXT NOT NULL,
	reply_to   INTEGER NOT NULL DEFAULT 0,    -- the thread it replies in: its first message's id, or 0
	state      TEXT NOT NULL DEFAULT '',      -- where it stands: needs approval, in progress, ready… or the author's own words
	state_by   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS room_messages_room ON room_messages (room, id);
CREATE TABLE IF NOT EXISTS room_tasks (
	id         INTEGER PRIMARY KEY,
	room       TEXT NOT NULL,
	title      TEXT NOT NULL,
	owner      TEXT NOT NULL DEFAULT '',     -- a member's name
	status     TEXT NOT NULL DEFAULT 'todo', -- todo, doing, review, done
	files      TEXT NOT NULL DEFAULT '[]',   -- paths or globs it claims, relative to the room folder
	note       TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL,
	waits_on   TEXT NOT NULL DEFAULT '[]'    -- ids of tasks it waits on
);
CREATE TABLE IF NOT EXISTS room_invites (
	token    TEXT PRIMARY KEY,
	room     TEXT NOT NULL,
	kind     TEXT NOT NULL,
	terminal TEXT NOT NULL,                  -- the pane agent-hub opened for the invited agent
	role     TEXT NOT NULL DEFAULT ''        -- the role it gets when it joins
);
` + templateSchema + scheduleSchema + historySchema + digestSchema + summarySchema + marksSchema + toolApprovalsSchema + limitSchema + workSchema + notificationSchema + codeSchema

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
	// ErrArchived refuses a post to an archived room: it is reopened first.
	ErrArchived = errors.New("archived")
)

// apps is Herdr's app name for each kind of agent that can be a member.
var apps = map[string]string{"claude": "claude-code", "codex": "codex"}

var kindNames = map[string]string{"claude": "Claude Code", "codex": "Codex"}

// Kinds of message. A question is for the manager and waits for their
// answer; an answer is theirs, relayed by the member they gave it to.
// joined, left and role are agent-hub's notices.
var Kinds = []string{"message", "plan", "question", "answer", "review", "done", "joined", "left", "role"}

// TaskStatuses in the order work moves through them.
var TaskStatuses = []string{"todo", "doing", "review", "done"}

// Leash is how many messages a room's members may post between them since
// the manager last wrote; the manager's next message starts it again. It
// stops members that answer each other in a loop with nobody watching,
// and never a room the manager is working in. Messages to the manager do
// not count, so a member can always ask to go on.
const Leash = 100

var reserved = []string{"all", "manager", "agent-hub", "you", "everyone"}

var validName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_-]{0,19}$`)

type Room struct {
	Kind      string   `json:"kind,omitempty"`
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	TitleBy   string   `json:"title_by,omitempty"`
	Task      string   `json:"task"`
	Folder    string   `json:"folder"`
	Status    string   `json:"status"`
	Budget    int      `json:"budget"` // the leash: how many Used may reach
	Used      int      `json:"used"`   // members' messages to each other since the manager last wrote
	CreatedBy string   `json:"created_by"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
	Members   []Member `json:"members"` // in the room now, then those who left
	// Lead answers the manager's messages to everyone first; LeadChoice is
	// the member the manager chose, if any.
	Lead       string `json:"lead"`
	LeadChoice string `json:"lead_choice,omitempty"`
	// States says this core keeps message states and statuses, so a client
	// offers them even before any is set; older cores send none.
	States bool                     `json:"states"`
	Work   map[string][]MessageWork `json:"work,omitempty"` // manager detail, keyed by message id
	// ProjectTask is the board task the room works on, in the room detail.
	ProjectTask *TaskRef `json:"project_task,omitempty"`
	// Summary and Schedule are set only on room detail.
	Summary    *RoomSummary `json:"summary,omitempty"`
	Schedule   *RoomRun     `json:"schedule,omitempty"`
	Waiting    int          `json:"waiting"`
	WaitingIDs []int64      `json:"waiting_ids"` // unanswered questions to the manager, oldest first
	// ManagerRead is the last message the manager has seen, on any device;
	// Unread counts what agents posted after it, joins and leaves aside.
	ManagerRead int64  `json:"manager_read"`
	Unread      int    `json:"unread"`
	JoinPrompt  string `json:"join_prompt"` // what to paste into an agent to bring it in
}

type Member struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Terminal string `json:"terminal,omitempty"`
	State    string `json:"state,omitempty"` // display only, when presence is available
	// Status is what the member says it is doing, in its own words.
	Status   string `json:"status,omitempty"`
	LastRead int64  `json:"last_read"`
	JoinedAt string `json:"joined_at"`
	LeftAt   string `json:"left_at,omitempty"`
	// Role is the library agent it works as; RoleBy is self, or manager
	// for a role it may not drop or change.
	Role   string `json:"role,omitempty"`
	RoleBy string `json:"role_by,omitempty"`
	// A headless member runs without a pane: agent-hub runs its turns.
	Headless bool `json:"headless,omitempty"`
	// Checker is a one-off follow-up checker: it ran its check and is done,
	// so nothing brings it back.
	Checker bool   `json:"checker,omitempty"`
	Access  string `json:"access,omitempty"`
	Model   string `json:"model,omitempty"`
	// Session is a headless member's Claude Code or Codex session, which
	// the manager can open in a terminal; only in the manager's room
	// detail (ShowSessions), empty until its first turn.
	Session       string         `json:"session,omitempty"`
	Running       *bool          `json:"running,omitempty"` // headless members only
	Turns         *int           `json:"turns,omitempty"`   // headless members only
	LastError     string         `json:"last_error,omitempty"`
	Cost          *float64       `json:"cost,omitempty"`   // headless members only: US dollars, Claude's own count
	Tokens        *int64         `json:"tokens,omitempty"` // headless members only
	ReviewTurns   bool           `json:"review_turns,omitempty"`
	PendingReview string         `json:"pending_review,omitempty"`
	LastChanges   *ChangeSummary `json:"last_changes,omitempty"` // room detail only
	// Caps stop a headless member taking turns once its cost or tokens
	// reach them; absent when there is none.
	CostCap  float64 `json:"cost_cap,omitempty"`
	TokenCap int64   `json:"token_cap,omitempty"`
	Capped   bool    `json:"capped,omitempty"` // it has reached a cap
}

// TaskRef points a room at the project board task it works on.
type TaskRef struct {
	ID      int64  `json:"id"`
	Project string `json:"project"`
	Title   string `json:"title"`
	Status  string `json:"status"`
}

// Label is how the room shows a member: Lark, or Lark (planner).
func (m Member) Label() string {
	if m.Role == "" {
		return m.Name
	}
	return m.Name + " (" + m.Role + ")"
}

func (m Member) In() bool { return m.LeftAt == "" }

type Message struct {
	ID        int64  `json:"id"`
	Room      string `json:"room"`
	Author    string `json:"author"`
	To        string `json:"to"` // all, manager, or names joined by commas
	Kind      string `json:"kind"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	// ReplyTo is the thread it replies in: the id of the thread's first
	// message. Replies is how many a thread's first message has.
	ReplyTo int64 `json:"reply_to,omitempty"`
	Replies int   `json:"replies,omitempty"`
	// State is where the message stands (needs approval, in progress,
	// ready, blocked, done, or the author's own words), and who set it.
	State   string `json:"state,omitempty"`
	StateBy string `json:"state_by,omitempty"`
	// Marks are reactions and picks on it, oldest first.
	Marks []MessageMark `json:"marks,omitempty"`
	// WaitingForLead: the manager's message to everyone that the lead has
	// not taken up yet. Leave it to the lead; agent-hub wakes you for it
	// only if it remains unclaimed and unanswered.
	WaitingForLead bool `json:"waiting_for_lead,omitempty"`
}

// Line is a message as one line of a transcript for a model: its id, and
// its thread, so a summary can tell side conversations apart.
func (m Message) Line() string {
	thread := ""
	if m.ReplyTo != 0 {
		thread = fmt.Sprintf(", in thread #%d", m.ReplyTo)
	}
	if m.State != "" {
		thread += ", " + m.State
	}
	return fmt.Sprintf("#%d %s to %s (%s%s): %s\n", m.ID, m.Author, m.To, m.Kind, thread, m.Body)
}

// For says whether a message is addressed to a member: to the whole room,
// or naming it.
func (m Message) For(name string) bool {
	if m.To == "all" {
		return !strings.EqualFold(m.Author, name)
	}
	for _, n := range strings.Split(m.To, ",") {
		if strings.EqualFold(n, name) {
			return true
		}
	}
	return false
}

type Task struct {
	ID        int64    `json:"id"`
	Room      string   `json:"room"`
	Title     string   `json:"title"`
	Owner     string   `json:"owner"`
	Status    string   `json:"status"`
	Files     []string `json:"files"`
	Note      string   `json:"note"`
	UpdatedAt string   `json:"updated_at"`
	After     []int64  `json:"after"`   // tasks it waits on
	Blocked   bool     `json:"blocked"` // one of them is not done yet
}

// Waker types a line into an agent's terminal, to wake it for a message.
type Waker interface {
	Send(terminal, text string) error
}

// Presence tells what the agent in a terminal is doing, and whether the
// terminal is still there.
type Presence interface {
	// State is working, idle, blocked, or empty when unknown. (A headless
	// member's state can also be queued: waiting for a free turn slot.)
	State(terminal string) string
	// Gone is true only when the terminal has certainly closed.
	Gone(terminal string) bool
}

type Store struct {
	Assistant *Assistant
	db        *sql.DB
	bus       *events.Bus
	Waker     Waker
	// Panes opens a pair's partner and closes the panes opened for a room.
	Panes Panes
	// Roles are the agents members may work as.
	Roles RoleBook
	// TrustWatch is how long an invited pane is watched for a folder-trust
	// question to tell the manager about; zero does not watch.
	TrustWatch time.Duration
	// Chat is the command that shows a room's chat in a pane, for the
	// manager, beside agents opened for it.
	Chat func(room string) []string
	// NudgeDelay batches messages posted close together into one nudge.
	NudgeDelay time.Duration
	// RewakeAfter is how long a wake may go unread before a newer message
	// wakes the member again.
	RewakeAfter time.Duration
	// LeadWait overrides how long the manager's messages to everyone wait
	// for the lead; zero is LeadWait.
	LeadWait time.Duration
	// PaneCwds maps live Herdr panes to their working folders, to suggest
	// a folder a member works in for the Code tab; nil suggests none.
	PaneCwds func(context.Context) map[string]string
	// Leash overrides the package Leash, for tests.
	Leash  int
	runner *Runner    // runs headless members, when the service does
	mu     sync.Mutex // one wake-up at a time
	// writes serialises every change that checks the room before writing
	// (a free name or pane, a file claim, the budget, a role), so two
	// agents at the same instant cannot both pass the check. It is held
	// only for database work, never while panes open or close.
	writes sync.Mutex
	// pairs makes pair_start one at a time, so two calls never both open a room or a partner.
	pairs      sync.Mutex
	activeWork sync.Map // room/member -> workTurn
	states     sync.Map // terminal -> *paneState, for polling clients only
	// released are "room/id" manager messages whose lead read them and
	// stopped; busyLeads are lead panes last seen working, by terminal.
	released, busyLeads sync.Map
	// OnArchived is told when a room ends, after it is stored: the board
	// moves the task the room worked on to review.
	OnArchived func(room string)
	// alert tells the manager something went wrong with a headless
	// member: set by NotifyManager while it runs.
	alert atomic.Value // RoomNotifyFunc
}

func New(db *sql.DB, bus *events.Bus) *Store {
	return &Store{db: db, bus: bus, NudgeDelay: 2 * time.Second, RewakeAfter: 2 * time.Minute}
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func isKind(k string) bool { _, ok := apps[k]; return ok }

// Migrate moves rooms from the first model, where a room had exactly one
// Claude and one Codex, to named members.
func Migrate(db *sql.DB) error {
	// SQLite checks triggers during table renames. The earliest rooms
	// predate message states, so install the reset trigger after those
	// columns exist, even if Schema was run on an old database first.
	if _, err := db.Exec("DROP TRIGGER IF EXISTS room_limit_reset"); err != nil {
		return err
	}
	if err := migrateMembers(db); err != nil {
		return err
	}
	var kind bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('rooms') WHERE name='kind')").Scan(&kind); err != nil {
		return err
	}
	if !kind {
		if _, err := db.Exec("ALTER TABLE rooms ADD COLUMN kind TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if err := migrateManagerRead(db); err != nil {
		return err
	}
	if _, err := db.Exec(limitSchema + notificationSchema); err != nil {
		return err
	}
	var hasMessage bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('notifications') WHERE name='message')").Scan(&hasMessage); err != nil {
		return err
	}
	if !hasMessage {
		_, err := db.Exec("ALTER TABLE notifications ADD COLUMN message INTEGER NOT NULL DEFAULT 0")
		return err
	}
	return nil
}

// migrateManagerRead adds the manager's read mark. Rooms that had it missing
// start read up to now, so the first count shows only what is new after it.
func migrateManagerRead(db *sql.DB) error {
	var has bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('rooms') WHERE name='manager_read')").Scan(&has); err != nil || has {
		return err
	}
	if _, err := db.Exec("ALTER TABLE rooms ADD COLUMN manager_read INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	_, err := db.Exec("UPDATE rooms SET manager_read = coalesce((SELECT max(id) FROM room_messages WHERE room = rooms.id), 0)")
	return err
}

func migrateMembers(db *sql.DB) error {
	var old int
	db.QueryRow(`SELECT count(*) FROM pragma_table_info('room_members') WHERE name = 'agent'`).Scan(&old)
	if old == 0 {
		return addRoles(db)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	name := func(col string) string {
		return `CASE ` + col + ` WHEN 'claude' THEN 'Claude' WHEN 'codex' THEN 'Codex' ELSE ` + col + ` END`
	}
	for _, q := range []string{
		// SQLite would point this trigger at the renamed table; Schema
		// makes it again.
		`DROP TRIGGER IF EXISTS room_schedule_history_close`,
		`ALTER TABLE room_members RENAME TO room_members_v1`,
		Schema,
		`DROP TRIGGER IF EXISTS room_limit_reset`,
		`INSERT INTO room_members (room, name, kind, terminal, last_read, nudged, joined_at, left_at)
		 SELECT m.room, ` + name("m.agent") + `, m.agent, m.terminal, m.last_read, m.nudged, r.created_at,
		        CASE WHEN r.status = 'open' THEN NULL ELSE r.updated_at END
		 FROM room_members_v1 m JOIN rooms r ON r.id = m.room WHERE m.agent IN ('claude', 'codex')`,
		`DROP TABLE room_members_v1`,
		`UPDATE room_messages SET author = ` + name("author") + `, to_whom = ` + name("to_whom"),
		`UPDATE room_tasks SET owner = ` + name("owner"),
		`UPDATE rooms SET created_by = ` + name("created_by") + `, status = CASE status WHEN 'closed' THEN 'archived' ELSE status END`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("moving rooms to named members: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return addLaterColumns(db)
}

// addRoles adds the columns members gained after the first model: roles,
// then headless members.
func addRoles(db *sql.DB) error {
	for _, column := range []string{"role", "role_by", "mode", "session", "access", "model", "wake", "turns", "last_error", "cost", "tokens", "cost_cap", "token_cap", "review_turns", "pending_review", "nudged_at"} {
		var has int
		if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('room_members') WHERE name = ?`, column).Scan(&has); err != nil {
			return err
		}
		if has > 0 {
			continue
		}
		def := `TEXT NOT NULL DEFAULT ''`
		switch column {
		case "turns", "tokens", "token_cap", "review_turns":
			def = `INTEGER NOT NULL DEFAULT 0`
		case "cost", "cost_cap":
			def = `REAL NOT NULL DEFAULT 0`
		}
		if _, err := db.Exec(`ALTER TABLE room_members ADD COLUMN ` + column + ` ` + def); err != nil {
			return fmt.Errorf("adding %s to room members: %w", column, err)
		}
	}
	return addLaterColumns(db)
}

// Create opens a room. Its creator joins it with Join.
func (s *Store) Create(ctx context.Context, by, title, task, folder string) (*Room, error) {
	return s.create(ctx, by, title, task, folder, "")
}

func (s *Store) create(ctx context.Context, by, title, task, folder, titleBy string) (*Room, error) {
	task = strings.TrimSpace(task)
	if task == "" {
		return nil, fmt.Errorf("%w: say what the room is for", ErrInvalid)
	}
	if titleBy == "manager" {
		var err error
		if title, err = roomTitle(title); err != nil {
			return nil, err
		}
	}
	if title = strings.TrimSpace(title); title == "" {
		title = strings.SplitN(task, "\n", 2)[0]
	}
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80]) + "…"
	}
	id, at := "room-"+random(3), now()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO rooms (id, title, title_by, task, folder, budget, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, title, titleBy, task, folder, Leash, by, at, at); err != nil {
		return nil, err
	}
	s.publish("room.created", id, title, by)
	return s.Get(ctx, id)
}

// Join adds a member to a room under the name it picked, in the terminal
// it is in. A name in use by a member in the room is refused; a member who
// left may come back under its old name and picks up where it stopped. An
// archived room opens again.
func (s *Store) Join(ctx context.Context, room, name, kind, terminal string) (*Room, error) {
	return s.join(ctx, room, name, kind, terminal, false)
}

// join adds or brings back a member. Only the manager's headless path may
// bring back a headless member: anyone else joining under its name would
// become one member run both from a pane and by agent-hub.
func (s *Store) join(ctx context.Context, room, name, kind, terminal string, headless bool) (*Room, error) {
	if room == AssistantID {
		return nil, ErrNotFound
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	name = strings.TrimSpace(name)
	if !validName.MatchString(name) || containsFold(reserved, name) {
		return nil, fmt.Errorf("%w: pick a name of 1 to 20 letters, digits, - or _, not %q", ErrInvalid, name)
	}
	if !isKind(kind) {
		return nil, fmt.Errorf("%w: only Claude Code and Codex can join rooms", ErrInvalid)
	}
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	var back bool
	for _, m := range r.Members {
		if !strings.EqualFold(m.Name, name) {
			continue
		}
		if m.In() {
			return nil, fmt.Errorf("%w: %s is already taken in this room; pick another name", ErrInvalid, m.Name)
		}
		if m.Kind != kind {
			return nil, fmt.Errorf("%w: %s was a %s member of this room; pick another name", ErrInvalid, m.Name, kindNames[m.Kind])
		}
		if m.Headless != headless {
			if m.Headless {
				return nil, fmt.Errorf("%w: %s is a headless member that agent-hub runs; the manager rejoins it from the Rooms page. Pick another name", ErrInvalid, m.Name)
			}
			return nil, fmt.Errorf("%w: %s was a member with a pane; pick another name", ErrInvalid, m.Name)
		}
		back, name = true, m.Name
	}
	for _, m := range r.Members {
		if m.In() && terminal != "" && m.Terminal == terminal {
			return nil, fmt.Errorf("%w: your pane is already in this room as %s; use that name", ErrInvalid, m.Name)
		}
	}
	at := now()
	if back {
		_, err = s.db.ExecContext(ctx, `UPDATE room_members SET left_at = NULL, terminal = ?, joined_at = ? WHERE room = ? AND name = ?`, terminal, at, room, name)
	} else {
		// A new member starts at the latest page on joining.
		_, err = s.db.ExecContext(ctx, `INSERT INTO room_members (room, name, kind, terminal, joined_at) VALUES (?, ?, ?, ?, ?)`, room, name, kind, terminal, at)
		if err == nil && len(r.Members) >= 2 {
		}
	}
	if err != nil {
		return nil, err
	}
	if r.Status == "archived" {
		s.db.ExecContext(ctx, `UPDATE rooms SET status = 'open' WHERE id = ?`, room)
	}
	verb := "joined"
	if back {
		verb = "is back"
	}
	where := ""
	if terminal != "" {
		where = ", in pane " + terminal
	}
	s.notice(ctx, room, "joined", fmt.Sprintf("%s (%s) %s%s.", name, kindNames[kind], verb, where))
	if r.Status == "archived" {
		// Its history ends with the room being ended; say that is over.
		s.notice(ctx, room, "joined", fmt.Sprintf("The room is open again: %s's joining reopened it. Earlier messages saying it ended or telling you to stop no longer apply. Carry on with its purpose.", name))
	}
	return s.Get(ctx, room)
}

// Leave takes a member out of the room. When the last one leaves, the room
// is archived.
func (s *Store) Leave(ctx context.Context, room, name, why string) error {
	m, err := s.member(ctx, room, name)
	if err != nil {
		return err
	}
	return s.leave(ctx, room, *m, why)
}

// An empty owner releases all unfinished claims when the manager ends a room.
func releaseClaims(ctx context.Context, tx *sql.Tx, room, owner string) error {
	_, err := tx.ExecContext(ctx, `UPDATE room_tasks SET owner = '', note = trim(note || ' (' || owner || ' left)'), updated_at = ?
		WHERE room = ? AND owner != '' AND status != 'done' AND (? = '' OR owner = ?)`, now(), room, owner, owner)
	if err != nil {
		return err
	}
	// Its status goes with it; and its unfinished picks, so someone else can
	// take them; done ones stay.
	if _, err := tx.ExecContext(ctx, `UPDATE room_members SET status = '' WHERE room = ? AND (? = '' OR name = ?)`, room, owner, owner); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM room_marks WHERE room = ?1 AND mark = 'pick' AND (?2 = '' OR member = ?2 COLLATE NOCASE)
		AND NOT EXISTS (SELECT 1 FROM room_marks d WHERE d.room = ?1 AND d.message = room_marks.message AND d.member = room_marks.member AND d.mark = 'done')`, room, owner)
	if err == nil {
		_, err = tx.ExecContext(ctx, `DELETE FROM room_holds WHERE room = ? AND (? = '' OR name = ?)`, room, owner, owner)
	}
	return err
}

func (s *Store) leave(ctx context.Context, room string, m Member, why string) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A slow Gone check can finish after this name has rejoined.
	res, err := tx.ExecContext(ctx, `UPDATE room_members SET left_at = ?
		WHERE room = ? AND name = ? AND left_at IS NULL AND terminal = ? AND joined_at = ?`,
		now(), room, m.Name, m.Terminal, m.JoinedAt)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := releaseClaims(ctx, tx, room, m.Name); err != nil {
		return err
	}
	res, err = tx.ExecContext(ctx, `UPDATE rooms SET status = 'archived', updated_at = ? WHERE id = ?
		AND NOT EXISTS (SELECT 1 FROM room_members WHERE room = ? AND left_at IS NULL)`, now(), room, room)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.activeWork.Delete(key(room, m.Name))
	text := m.Name + " left."
	if why = strings.TrimSpace(why); why != "" {
		text = m.Name + " left: " + why
	}
	s.notice(ctx, room, "left", text)
	if n, _ := res.RowsAffected(); n > 0 {
		s.publish("room.updated", room, "", "agent-hub")
		s.archived(room)
	}
	return nil
}

func (s *Store) archived(room string) {
	if s.OnArchived != nil {
		go s.OnArchived(room)
	}
}

// LastWord is what a room's members last reported: the latest done
// message, or else the latest message from a member; empty if none.
func (s *Store) LastWord(ctx context.Context, room string) string {
	var body string
	s.db.QueryRowContext(ctx, `SELECT body FROM room_messages WHERE room = ? AND author NOT IN ('manager','agent-hub')
		ORDER BY kind = 'done' DESC, id DESC LIMIT 1`, room).Scan(&body)
	return body
}

// Archive is the manager ending a room: everyone leaves, and the panes
// agent-hub opened for it close.
func (s *Store) Archive(ctx context.Context, room string) error {
	_, err := s.archiveIf(ctx, room, nil)
	return err
}

// archiveIf is Archive, done only if ok, asked under the write lock so
// no post or turn start slips in between, says yes.
func (s *Store) archiveIf(ctx context.Context, room string, ok func() bool) (bool, error) {
	r, err := s.Get(ctx, room)
	if err != nil {
		return false, err
	}
	if done, err := s.archive(ctx, room, ok); err != nil || !done {
		return false, err
	}
	for _, m := range r.Members {
		s.activeWork.Delete(key(room, m.Name))
	}
	s.runner.StopRoom(room)
	s.publish("room.updated", r.ID, "", "manager")
	if s.Panes != nil && s.hadPanes(ctx, room) {
		return true, s.closePanes(room) // outside the lock: it waits on Herdr
	}
	return true, nil
}

// hadPanes says whether any member, or an invitation still pending, of the
// room has a terminal: a room without one has no panes to close, and needs
// no Herdr to end.
func (s *Store) hadPanes(ctx context.Context, room string) bool {
	var yes bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM room_members WHERE room = ? AND COALESCE(terminal, '') != '')
		OR EXISTS (SELECT 1 FROM room_invites WHERE room = ? AND COALESCE(terminal, '') != '')`, room, room).Scan(&yes)
	return err != nil || yes // unsure: look
}

// Delete removes an archived room and all it holds: members, messages, the
// board, turn logs and invitations. An open room has to be ended first, so
// nobody is working in it.
func (s *Store) Delete(ctx context.Context, room string) error {
	if err := s.delete(ctx, room); err != nil {
		return err
	}
	s.publish("room.deleted", room, "", "manager")
	return nil
}

func (s *Store) delete(ctx context.Context, room string) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM rooms WHERE id = ?`, room).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: no room %s", ErrNotFound, room)
	}
	if err != nil {
		return err
	}
	if status == "open" {
		return fmt.Errorf("%w: end the room before deleting it", ErrInvalid)
	}
	if s.runner.busy(room) {
		return fmt.Errorf("%w: a headless turn in this room is still ending; try again in a few seconds", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := deleteRoomRows(ctx, tx, room); err != nil {
		return err
	}
	return tx.Commit()
}

func deleteRoomRows(ctx context.Context, tx *sql.Tx, room string) error {
	for _, q := range []string{
		`DELETE FROM tool_approvals WHERE room = ?`,
		`DELETE FROM room_limits WHERE room = ?`,
		`DELETE FROM room_messages WHERE room = ?`,
		`DELETE FROM room_tasks WHERE room = ?`,
		`DELETE FROM room_marks WHERE room = ?`,
		`DELETE FROM room_message_wakes WHERE room = ?`,
		`DELETE FROM room_holds WHERE room = ?`,
		`DELETE FROM room_server_use WHERE room = ?`,
		`DELETE FROM room_followups WHERE (room = ?1 AND approved=0) OR run_room=?1`,
		`DELETE FROM room_turn_log WHERE room = ?`,
		`DELETE FROM room_folders WHERE room = ?`,
		`DELETE FROM room_invites WHERE room = ?`,
		`DELETE FROM room_members WHERE room = ?`,
		`DELETE FROM rooms WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, room); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) archive(ctx context.Context, room string, ok func() bool) (bool, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	if ok != nil && !ok() {
		return false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	at := now()
	if _, err := tx.ExecContext(ctx, `UPDATE room_members SET left_at = ? WHERE room = ? AND left_at IS NULL`, at, room); err != nil {
		return false, err
	}
	if err := releaseClaims(ctx, tx, room, ""); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE rooms SET status = 'archived', updated_at = ? WHERE id = ?`, at, room); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.notice(ctx, room, "left", "The manager ended this room. Stop working on it and report anything unfinished to the manager in your pane.")
	s.finishScheduled(ctx, room, "")
	s.archived(room)
	return true, nil
}

// closePanes closes the panes agent-hub opened for a room: an invited
// partner and the chat. Panes members started themselves are left alone.
func (s *Store) closePanes(room string) error {
	opened, err := s.Panes.Opened(room)
	if err != nil {
		return fmt.Errorf("the room is archived, but its panes could not be found: %w", err)
	}
	var errs []error
	for _, t := range opened {
		if err := s.Panes.Close(t); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ShowSessions adds each headless member's session id, for the manager to
// open it in a terminal. Only the manager's room detail carries them.
func (s *Store) ShowSessions(ctx context.Context, r *Room) error {
	for i := range r.Members {
		m := &r.Members[i]
		if !m.Headless {
			continue
		}
		if err := s.db.QueryRowContext(ctx, `SELECT session FROM room_members WHERE room = ? AND name = ?`,
			r.ID, m.Name).Scan(&m.Session); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}

func (s *Store) Get(ctx context.Context, id string) (*Room, error) {
	var r Room
	err := s.db.QueryRowContext(ctx, `SELECT id, title, title_by, task, folder, status, budget, created_by, created_at, updated_at, lead, kind, manager_read FROM rooms WHERE id = ?`, id).
		Scan(&r.ID, &r.Title, &r.TitleBy, &r.Task, &r.Folder, &r.Status, &r.Budget, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt, &r.LeadChoice, &r.Kind, &r.ManagerRead)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: no room %s", ErrNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	if err := s.fill(ctx, &r); err != nil {
		return nil, err
	}
	r.Lead = r.lead()
	return &r, nil
}

func (s *Store) fill(ctx context.Context, r *Room) error {
	r.JoinPrompt = JoinPrompt(r)
	r.States = true
	rows, err := s.db.QueryContext(ctx, `SELECT name, kind, terminal, last_read, joined_at, coalesce(left_at, ''), role, role_by,
			mode = 'headless', access, model, turns, last_error, cost, tokens, cost_cap, token_cap, review_turns, pending_review, status,
			EXISTS (SELECT 1 FROM room_followups f WHERE f.run_room = room_members.room AND f.checker = room_members.name) FROM room_members
		WHERE room = ? ORDER BY left_at IS NOT NULL, joined_at`, r.ID)
	if err != nil {
		return err
	}
	r.Members = []Member{}
	for rows.Next() {
		var m Member
		var turns int
		var cost float64
		var tokens int64
		if err := rows.Scan(&m.Name, &m.Kind, &m.Terminal, &m.LastRead, &m.JoinedAt, &m.LeftAt, &m.Role, &m.RoleBy,
			&m.Headless, &m.Access, &m.Model, &turns, &m.LastError, &cost, &tokens, &m.CostCap, &m.TokenCap, &m.ReviewTurns, &m.PendingReview, &m.Status, &m.Checker); err != nil {
			rows.Close()
			return err
		}
		if m.Headless {
			// A member that has left can still be finishing the turn Exit
			// cancelled: it shows as stopping until that is over.
			running := s.runner.Running(r.ID, m.Name)
			if !m.In() && running {
				m.State = "stopping"
			}
			if running {
				m.PendingReview = ""
			}
			m.Running, m.Turns, m.Cost, m.Tokens = &running, &turns, &cost, &tokens
			m.Capped = overCap(cost, tokens, m.CostCap, m.TokenCap)
			if m.In() {
				m.State = "idle"
				if running {
					m.State = "working"
				} else if s.runner.Queued(r.ID, m.Name) {
					m.State = "queued"
				}
			}
		}
		r.Members = append(r.Members, m)
	}
	rows.Close()
	// The rooms.budget column is no longer read: the leash replaced it.
	r.Budget = s.leash()
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM room_messages WHERE room = ?1 AND author NOT IN ('manager', 'agent-hub') AND to_whom != 'manager'
		AND id > coalesce((SELECT max(id) FROM room_messages WHERE room = ?1 AND author = 'manager'), 0)`, r.ID).Scan(&r.Used); err != nil {
		return err
	}
	// Recipients are canonical names. Match whole names in a list: a
	// reply to Jaybird must not clear Jay's questions. An answer clears
	// questions where it was given: in the main line those there, in a
	// thread those in that thread (or the thread's first message).
	rows, err = s.db.QueryContext(ctx, `
		SELECT q.id FROM room_messages q
		WHERE q.room = ? AND `+waitingQuestion+`
		ORDER BY q.id`, r.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	r.WaitingIDs = []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		r.WaitingIDs = append(r.WaitingIDs, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	// Messages waiting for the manager's approval wait for the manager too.
	ask, err := s.db.QueryContext(ctx, `SELECT id FROM room_messages WHERE room = ? AND state = ? ORDER BY id`, r.ID, NeedsApproval)
	if err != nil {
		return err
	}
	defer ask.Close()
	for ask.Next() {
		var id int64
		if err := ask.Scan(&id); err != nil {
			return err
		}
		r.WaitingIDs = append(r.WaitingIDs, id)
	}
	slices.Sort(r.WaitingIDs)
	r.WaitingIDs = slices.Compact(r.WaitingIDs) // a message counts once, however it waits
	r.Waiting = len(r.WaitingIDs)
	if err := ask.Err(); err != nil {
		return err
	}
	return s.db.QueryRowContext(ctx, `SELECT count(*) FROM room_messages WHERE room = ? AND id > ?
		AND author NOT IN ('manager', 'agent-hub') AND kind NOT IN ('joined', 'left', 'role', 'limit')`, r.ID, r.ManagerRead).Scan(&r.Unread)
}

// Seen moves the manager's read mark up to through; it never moves back,
// and it leaves updated_at alone so reading does not reorder the rooms.
func (s *Store) Seen(ctx context.Context, room string, through int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE rooms SET manager_read = ? WHERE id = ? AND manager_read < ?`, through, room, through)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		// The manager's other devices refresh their counts on any room event.
		s.publish("room.read", room, "", "manager")
		return nil
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rooms WHERE id = ?)`, room).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%w: no room %s", ErrNotFound, room)
	}
	return nil
}

// List returns rooms, open ones first, newest first.
func (s *Store) List(ctx context.Context) ([]Room, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM rooms WHERE kind!='assistant' ORDER BY status = 'open' DESC, updated_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	out := []Room{}
	for _, id := range ids {
		r, err := s.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, nil
}

// member finds a member in the room now.
func (s *Store) member(ctx context.Context, room, name string) (*Member, error) {
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	for _, m := range r.Members {
		if strings.EqualFold(m.Name, name) && m.In() {
			return &m, nil
		}
	}
	var in []string
	for _, m := range r.Members {
		if m.In() {
			in = append(in, m.Name)
		}
	}
	return nil, fmt.Errorf("%w: %q is not in %s (in it now: %s); join it first, or pass your own name as `as`", ErrInvalid, name, room, strings.Join(in, ", "))
}

// Member checks that the caller is the member it says it is: in the room,
// and the same kind of agent.
func (s *Store) Member(ctx context.Context, room, name, kind string) (*Member, error) {
	if room == AssistantID {
		return nil, ErrNotFound
	}
	m, err := s.member(ctx, room, name)
	if err != nil {
		return nil, err
	}
	if kind != "" && m.Kind != kind {
		return nil, fmt.Errorf("%w: %s is a %s member; you are %s, so pass your own name as `as`", ErrInvalid, m.Name, kindNames[m.Kind], kindNames[kind])
	}
	return m, nil
}

// Post adds a message to a room and wakes whoever it is for. to is all,
// manager, or one or more member names.
func (s *Store) Post(ctx context.Context, room, author string, to []string, kind, body string) (*Message, error) {
	return s.post(ctx, room, author, to, kind, body, 0)
}

// Reply posts in the thread of a message: a reply to a reply joins the
// same thread. Without to it is for the people already in the thread
// (who wrote its first message and its replies, and whom that was for),
// so it wakes them and not the whole room.
func (s *Store) Reply(ctx context.Context, room, author string, message int64, to []string, kind, body string) (*Message, error) {
	return s.post(ctx, room, author, to, kind, body, message)
}

func (s *Store) post(ctx context.Context, room, author string, to []string, kind, body string, replyTo int64) (*Message, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, fmt.Errorf("%w: empty message", ErrInvalid)
	}
	if kind == "" {
		kind = "message"
	}
	if !contains(Kinds, kind) || kind == "joined" || kind == "left" || kind == "role" {
		return nil, fmt.Errorf("%w: kind must be one of message, plan, question, answer, review, done", ErrInvalid)
	}
	s.writes.Lock() // the budget check and the insert are one step
	defer s.writes.Unlock()
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	if r.Status != "open" {
		return nil, fmt.Errorf("%w: %w: the room is archived; reopen it to bring its agents back", ErrInvalid, ErrArchived)
	}
	if replyTo != 0 {
		if replyTo, err = s.threadOf(ctx, room, replyTo); err != nil {
			return nil, err
		}
		switch {
		case len(to) > 0:
		case kind == "question":
			to = []string{"manager"} // as in the main line: a question is the manager's
		default:
			if to, err = s.inThread(ctx, r, author, replyTo); err != nil {
				return nil, err
			}
		}
	}
	target, err := s.target(r, author, to, kind)
	if err != nil {
		return nil, err
	}
	if author != "manager" && target != "manager" && r.Used >= r.Budget {
		return nil, s.limitReached(ctx, r, author)
	}
	// A headless answer can be obsolete before it is sent. Check under
	// the same lock as insertion so a new manager message cannot slip in.
	if s.runner != nil && s.runner.Running(room, author) {
		var newer int64
		if err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(x.id),0) FROM room_messages x JOIN room_members m ON m.room=x.room
 WHERE x.room=? AND m.name=? COLLATE NOCASE AND m.mode='headless' AND x.id>max(m.last_read,m.prompted)
 AND x.author!=m.name COLLATE NOCASE`, room, author).Scan(&newer); err != nil {
			return nil, err
		}
		if newer > 0 {
			return nil, fmt.Errorf("%w: newer room messages through #%d. Call room_read, then correct or drop any stale reply before posting", ErrInvalid, newer)
		}
	}
	return s.postWithinLimit(ctx, r, author, target, kind, body, replyTo)
}

// target resolves who a message is for into its stored form.
func (s *Store) target(r *Room, author string, to []string, kind string) (string, error) {
	var names []string
	for _, t := range to {
		for _, n := range strings.Split(t, ",") {
			if n = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(n), "@")); n != "" {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		if kind == "question" {
			return "manager", nil
		}
		return "all", nil
	}
	if len(names) == 1 && (strings.EqualFold(names[0], "all") || strings.EqualFold(names[0], "manager")) {
		return strings.ToLower(names[0]), nil
	}
	var out []string
	for _, n := range names {
		found := ""
		for _, m := range r.Members {
			if strings.EqualFold(m.Name, n) && m.In() {
				found = m.Name
			}
		}
		if found == "" {
			return "", fmt.Errorf("%w: no member %q in the room; write to all, manager, or members in it now", ErrInvalid, n)
		}
		if strings.EqualFold(found, author) {
			return "", fmt.Errorf("%w: %s is you", ErrInvalid, found)
		}
		if !contains(out, found) {
			out = append(out, found)
		}
	}
	return strings.Join(out, ","), nil
}

func (s *Store) insert(ctx context.Context, room, author, to, kind, body string) (*Message, error) {
	return s.insertIn(ctx, room, author, to, kind, body, 0)
}

// insertIn adds a message, in a thread when replyTo is set.
func (s *Store) insertIn(ctx context.Context, room, author, to, kind, body string, replyTo int64) (*Message, error) {
	m, err := writeMessage(ctx, s.db, room, author, to, kind, body, replyTo)
	if err != nil {
		return nil, err
	}
	s.announce(ctx, m)
	return m, nil
}

// execer is the database or a transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// writeMessage stores a message without telling anyone, so a transaction can hold
// it with other changes; announce it once they are committed.
func writeMessage(ctx context.Context, db execer, room, author, to, kind, body string, replyTo int64) (*Message, error) {
	at := now()
	res, err := db.ExecContext(ctx, `INSERT INTO room_messages (room, author, to_whom, kind, body, created_at, reply_to) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		room, author, to, kind, body, at, replyTo)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE rooms SET updated_at = ? WHERE id = ?`, at, room); err != nil {
		return nil, err
	}
	return &Message{ID: id, Room: room, Author: author, To: to, Kind: kind, Body: body, CreatedAt: at, ReplyTo: replyTo}, nil
}

// announce tells the room of a stored message and wakes those it is for.
func (s *Store) announce(ctx context.Context, m *Message) {
	room := m.Room
	if (m.Kind == "done" || m.Kind == "answer") && m.Author != "manager" && (m.To == "manager" || m.To == "all") {
		s.finishScheduled(ctx, room, "")
	}
	s.publish("room.message", room, clip(m.Body, 120), m.Author)
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM room_members WHERE room = ? AND left_at IS NULL AND terminal != ''`, room)
	if err == nil {
		var wake []string
		for rows.Next() {
			var n string
			rows.Scan(&n)
			if m.For(n) {
				wake = append(wake, n)
			}
		}
		rows.Close()
		for _, n := range wake {
			go s.nudge(room, n)
		}
	}
}

// notice is agent-hub telling the room something: it wakes no one, but
// members see it on their next read.
func (s *Store) notice(ctx context.Context, room, kind, body string) {
	at := now()
	s.db.ExecContext(ctx, `INSERT INTO room_messages (room, author, to_whom, kind, body, created_at) VALUES (?, 'agent-hub', 'all', ?, ?, ?)`, room, kind, body, at)
	s.db.ExecContext(ctx, `UPDATE rooms SET updated_at = ? WHERE id = ?`, at, room)
	s.publish("room.message", room, body, "agent-hub")
}

// nudge wakes a member for a message just posted, after a moment, so
// messages posted together wake it once.
func (s *Store) nudge(room, name string) {
	time.Sleep(s.NudgeDelay)
	s.wake(room, name)
}

// wake types a notice into a member's pane if it has messages for it that
// it has not read and was not already woken for, and it is idle. A member
// woken but not yet read is woken again for a newer message once that wake
// is RewakeAfter old: catching up some other way, such as room_history,
// must not leave it deaf, yet a pane just starting to read gets one line.
func (s *Store) wake(room, name string) {
	if s.Waker == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	var m Member
	var nudged int64
	var nudgedAt string
	if err := s.db.QueryRowContext(ctx, `SELECT name, terminal, last_read, nudged, nudged_at FROM room_members WHERE room = ? AND name = ? AND left_at IS NULL`, room, name).
		Scan(&m.Name, &m.Terminal, &m.LastRead, &nudged, &nudgedAt); err != nil || m.Terminal == "" {
		return // gone, or not wakeable
	}
	// Only what came after its last wake, and only who sent that.
	latest, from, err := s.forMember(ctx, room, m.Name, max(m.LastRead, nudged))
	if err != nil || latest == 0 {
		return // nothing unread, or already woken for all of it
	}
	if nudged > m.LastRead {
		if t, err := time.Parse(time.RFC3339Nano, nudgedAt); err == nil && time.Since(t) < s.RewakeAfter {
			return // woken a moment ago and not read yet: let it start
		}
	}
	for i, f := range from {
		if f == "manager" {
			from[i] = "the manager"
		}
	}
	text := fmt.Sprintf("[agent-hub %s] %s: new message from %s. Read it with room_read(room: %q, as: %q).",
		room, m.Name, strings.Join(from, " and "), room, m.Name)
	if err := s.Waker.Send(m.Terminal, text); err == nil {
		s.db.ExecContext(ctx, `UPDATE room_members SET nudged = ?, nudged_at = ? WHERE room = ? AND name = ?`, latest, now(), room, m.Name)
		s.startWork(ctx, room, m.Name, latest)
		s.publish("room.updated", room, "", m.Name)
	}
}

// forMember finds the unread messages a member should be woken for, however
// many there are: the newest one's id, and who wrote them (oldest first).
// They are the ones For says are its, from members or the manager, and
// roles the manager gave it.
func (s *Store) forMember(ctx context.Context, room, name string, after int64) (int64, []string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, author, to_whom, created_at FROM room_messages
		WHERE room = ?1 AND id > ?2
 AND NOT EXISTS (SELECT 1 FROM room_limits l WHERE l.room=?1 AND l.decision!='' AND l.wrap_notice!=room_messages.id)
 AND (author != 'agent-hub' OR (kind IN ('role', 'message') AND to_whom != 'all'))
		  AND ((to_whom = 'all' AND author != ?3 COLLATE NOCASE)
		    OR instr(',' || lower(to_whom) || ',', ',' || lower(?3) || ',') > 0)
		ORDER BY id`, room, after, name)
	if err != nil {
		return 0, nil, err
	}
	type row struct {
		id                  int64
		author, to, created string
	}
	var all []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.id, &x.author, &x.to, &x.created); err != nil {
			rows.Close()
			return 0, nil, err
		}
		all = append(all, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	lead := ""
	if len(all) > 0 {
		if r, err := s.Get(ctx, room); err == nil {
			lead = r.Lead
		}
	}
	var latest int64
	var from []string
	for _, x := range all {
		if x.author == "manager" && x.to == "all" && s.covered(ctx, room, name, x.id) {
			continue
		}
		// The manager's message to everyone waits for the lead to take it up.
		if s.held(ctx, room, lead, name, x.id, x.author, x.to, x.created) {
			continue
		}
		if !contains(from, x.author) {
			from = append(from, x.author)
		}
		latest = max(latest, x.id)
	}
	return latest, from, nil
}

// Watch wakes members that have unread messages once they are idle, and
// takes out of the room members whose pane has closed.
func (s *Store) Watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for tick := 0; ; tick++ {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.releaseHolds(ctx)
		// Wakeable: read up to its last wake, or a message came after it.
		rows, err := s.db.QueryContext(ctx, `SELECT m.room, m.name, m.terminal, m.joined_at,
				m.nudged <= m.last_read OR EXISTS (SELECT 1 FROM room_messages x WHERE x.room = m.room AND x.id > m.nudged)
			FROM room_members m JOIN rooms r ON r.id = m.room
			WHERE r.status = 'open' AND m.left_at IS NULL AND m.terminal != ''`)
		if err != nil {
			continue
		}
		type due struct {
			room     string
			member   Member
			wakeable bool
		}
		var all []due
		for rows.Next() {
			var d due
			if err := rows.Scan(&d.room, &d.member.Name, &d.member.Terminal, &d.member.JoinedAt, &d.wakeable); err == nil {
				all = append(all, d)
			}
		}
		rows.Close()
		pr, _ := s.Waker.(Presence)
		var panes []Member
		var rooms []string
		for _, d := range all {
			if pr != nil && tick%10 == 0 && pr.Gone(d.member.Terminal) {
				s.leave(ctx, d.room, d.member, "its pane closed")
				continue
			}
			if d.wakeable {
				s.wake(d.room, d.member.Name)
			}
			if _, ok := s.activeWork.Load(key(d.room, d.member.Name)); ok {
				panes = append(panes, d.member)
				rooms = append(rooms, d.room)
			}
		}
		// Check only active panes, sharing the presence cache and timeout
		// across them. Update the room even while no chat is open.
		if len(panes) > 0 {
			s.ShowPresence(ctx, &Room{Status: "open", Members: panes})
			for i, m := range panes {
				s.observeWork(rooms[i], m)
			}
		}
	}
}

// Messages returns a room's messages after the given id, oldest first.
func (s *Store) Messages(ctx context.Context, room string, after int64, limit int) ([]Message, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	ms, err := scanMessages(s.db.QueryContext(ctx, `SELECT id, room, author, to_whom, kind, body, created_at, reply_to, state, state_by FROM room_messages WHERE room = ? AND id > ? ORDER BY id LIMIT ?`,
		room, after, limit))
	if err == nil {
		err = s.withMarks(ctx, room, ms)
	}
	return ms, err
}

func scanMessages(rows *sql.Rows, err error) ([]Message, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.Room, &m.Author, &m.To, &m.Kind, &m.Body, &m.CreatedAt, &m.ReplyTo, &m.State, &m.StateBy); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Inbox is what a member gets from room_read.
type Inbox struct {
	Room *Room `json:"room"`
	// Messages are oldest first, including conversations between others.
	Messages  []Message `json:"messages"`
	Earlier   int       `json:"earlier,omitempty" jsonschema:"older messages available via room_history before the first message ID"`
	Remaining int       `json:"remaining,omitempty" jsonschema:"unread messages left; call room_read again until caught up"`
	Tasks     []Task    `json:"tasks"`
	// Others are the other members in the room now: what each is doing, and
	// which of your messages to it it has not read yet.
	Others []Other `json:"others"`
	// Role is the role you hold, with the instructions to work by when it
	// is new to you: just given to you, or you are back in the room.
	Role *RoleBrief `json:"your_role,omitempty"`
	// Marks are reactions and picks others made since you last read, on any
	// message: an approval of yours, or a pick on one you have read.
	Marks     []Mark `json:"new_marks,omitempty"`
	MoreMarks bool   `json:"more_new_marks,omitempty" jsonschema:"more new marks than one read returns; call room_read again"`
}

type Other struct {
	Name   string  `json:"name"`
	Kind   string  `json:"kind"`
	Role   string  `json:"role,omitempty"`
	Pane   string  `json:"pane,omitempty"`
	Unread []int64 `json:"your_messages_it_has_not_read,omitempty"`
	// Status is what it says it is doing, set with room_state.
	Status string `json:"status,omitempty"`
	// State is the member's pane: working, idle, blocked (waiting on the
	// manager in its pane), or empty when unknown.
	State string `json:"state,omitempty"`
}

// Read returns the next page of unread messages and marks just that page read.
func (s *Store) Read(ctx context.Context, room, name string) (*Inbox, error) {
	return s.read(ctx, room, name, false)
}

// ReadOnJoin starts a new member with recent context. Returning members
// resume at their last receipt so unread instructions are never skipped.
func (s *Store) ReadOnJoin(ctx context.Context, room, name string) (*Inbox, error) {
	return s.read(ctx, room, name, true)
}

func (s *Store) read(ctx context.Context, room, name string, joining bool) (*Inbox, error) {
	me, err := s.member(ctx, room, name)
	if err != nil {
		return nil, err
	}
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	in := &Inbox{Room: r, Others: []Other{}}
	var last int64
	if joining && me.LastRead == 0 {
		page, err := s.History(ctx, room, 0, inboxSize)
		if err != nil {
			return nil, err
		}
		in.Messages, in.Earlier = page.Messages, page.Earlier
		if n := len(in.Messages); n > 0 {
			last = in.Messages[n-1].ID
		}
	} else {
		in.Messages, last, in.Remaining, err = s.unreadPage(ctx, room, me)
		if err != nil {
			return nil, err
		}
	}
	if err := s.withMarks(ctx, room, in.Messages); err != nil {
		return nil, err
	}
	marks, seen, more, err := s.newMarks(ctx, room, me)
	if err != nil {
		return nil, err
	}
	in.Marks, in.MoreMarks = marks, more
	if err := s.flagHeld(ctx, r, me, in.Messages); err != nil {
		return nil, err
	}
	s.db.ExecContext(ctx, `UPDATE room_members SET marks_read = max(marks_read, ?) WHERE room = ? AND name = ?`, seen, room, me.Name)
	brief := joining
	for _, m := range in.Messages {
		// A role the manager gave it, or its return to the room with one.
		if m.Author == "agent-hub" && ((m.Kind == "role" && strings.EqualFold(m.To, me.Name)) ||
			(m.Kind == "joined" && strings.HasPrefix(m.Body, me.Name+" "))) {
			brief = true
		}
	}
	if me.Role != "" {
		in.Role = &RoleBrief{Name: me.Role, By: me.RoleBy}
		if brief {
			in.Role.Instructions = s.instructions(ctx, me.Name, me.Role, me.RoleBy)
		}
	}
	if in.Tasks, err = s.Tasks(ctx, room); err != nil {
		return nil, err
	}
	mine, err := s.db.QueryContext(ctx, `SELECT id, author, to_whom FROM room_messages WHERE room = ? AND author = ? ORDER BY id`, room, me.Name)
	if err != nil {
		return nil, err
	}
	var sent []Message
	for mine.Next() {
		var m Message
		mine.Scan(&m.ID, &m.Author, &m.To)
		sent = append(sent, m)
	}
	mine.Close()
	pr, _ := s.Waker.(Presence)
	for _, o := range r.Members {
		if !o.In() || o.Name == me.Name {
			continue
		}
		x := Other{Name: o.Name, Kind: o.Kind, Role: o.Role, Pane: o.Terminal, Status: o.Status}
		for _, m := range sent {
			if m.ID > o.LastRead && m.For(o.Name) {
				x.Unread = append(x.Unread, m.ID)
			}
		}
		if pr != nil && o.Terminal != "" {
			x.State = pr.State(o.Terminal)
		}
		in.Others = append(in.Others, x)
	}
	if last > me.LastRead {
		if _, err := s.db.ExecContext(ctx, `UPDATE room_members SET last_read = max(last_read, ?) WHERE room = ? AND name = ?`, last, room, me.Name); err != nil {
			return nil, err
		}
		s.publish("room.read", room, "", me.Name)
	}
	return in, nil
}

func (s *Store) leash() int {
	if s.Leash > 0 {
		return s.Leash
	}
	return Leash
}

// Tasks lists a room's board.
func (s *Store) Tasks(ctx context.Context, room string) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, room, title, owner, status, files, note, updated_at, waits_on FROM room_tasks WHERE room = ? ORDER BY id`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		var t Task
		var files, after string
		if err := rows.Scan(&t.ID, &t.Room, &t.Title, &t.Owner, &t.Status, &files, &t.Note, &t.UpdatedAt, &after); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(files), &t.Files)
		if t.Files == nil {
			t.Files = []string{}
		}
		json.Unmarshal([]byte(after), &t.After)
		if t.After == nil {
			t.After = []int64{}
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	markBlocked(out)
	return out, nil
}

// TaskInput changes a task; nil fields keep their value. ID 0 adds one.
type TaskInput struct {
	ID     int64
	Title  *string
	Owner  *string
	Status *string
	Files  *[]string
	Note   *string
	After  *[]int64 // tasks it waits on; its owner is woken when the last is done
}

// SaveTask adds or changes a task. Files a task claims must not overlap
// files an unfinished task of another member claims.
func (s *Store) SaveTask(ctx context.Context, room, by string, in TaskInput) (*Task, error) {
	t, ready, err := s.saveTask(ctx, room, by, in)
	if err != nil {
		return nil, err
	}
	s.tellReady(ctx, room, t, ready)
	return t, nil
}

func (s *Store) saveTask(ctx context.Context, room, by string, in TaskInput) (*Task, []Task, error) {
	s.writes.Lock() // the claim check and the write are one step
	defer s.writes.Unlock()
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, nil, err
	}
	tasks, err := s.Tasks(ctx, room)
	if err != nil {
		return nil, nil, err
	}
	var t Task
	wasDone := false
	if in.ID == 0 {
		t = Task{Room: room, Status: "todo", Files: []string{}}
	} else {
		found := false
		for _, x := range tasks {
			if x.ID == in.ID {
				t, found = x, true
				wasDone = x.Status == "done"
			}
		}
		if !found {
			return nil, nil, fmt.Errorf("%w: no task %d in %s", ErrNotFound, in.ID, room)
		}
	}
	if in.Title != nil {
		t.Title = strings.TrimSpace(*in.Title)
	}
	if in.Owner != nil {
		t.Owner = ""
		if o := strings.TrimSpace(*in.Owner); o != "" {
			for _, m := range r.Members {
				if strings.EqualFold(m.Name, o) && m.In() {
					t.Owner = m.Name
				}
			}
			if t.Owner == "" {
				return nil, nil, fmt.Errorf("%w: owner must be a member in the room, not %q", ErrInvalid, o)
			}
		}
	}
	if in.Status != nil {
		t.Status = *in.Status
	}
	if in.Files != nil {
		t.Files = cleanFiles(*in.Files)
	}
	if in.Note != nil {
		t.Note = strings.TrimSpace(*in.Note)
	}
	if in.After != nil {
		if t.After, err = checkAfter(tasks, t.ID, *in.After); err != nil {
			return nil, nil, err
		}
	}
	if t.Title == "" {
		return nil, nil, fmt.Errorf("%w: a task needs a title", ErrInvalid)
	}
	if !contains(TaskStatuses, t.Status) {
		return nil, nil, fmt.Errorf("%w: status must be one of %s", ErrInvalid, strings.Join(TaskStatuses, ", "))
	}
	if t.Status != "done" {
		for _, x := range tasks {
			if x.ID == t.ID || x.Status == "done" || x.Owner == "" || x.Owner == t.Owner {
				continue
			}
			if f := overlap(t.Files, x.Files); f != "" {
				return nil, nil, fmt.Errorf("%w: %s is claimed by task %d (%s, owned by %s). Agree on it with %s in the room first", ErrInvalid, f, x.ID, x.Title, x.Owner, x.Owner)
			}
		}
	}
	files, _ := json.Marshal(t.Files)
	if t.After == nil {
		t.After = []int64{}
	}
	after, _ := json.Marshal(t.After)
	t.UpdatedAt = now()
	if t.ID == 0 {
		res, err := s.db.ExecContext(ctx, `INSERT INTO room_tasks (room, title, owner, status, files, note, updated_at, waits_on) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			room, t.Title, t.Owner, t.Status, string(files), t.Note, t.UpdatedAt, string(after))
		if err != nil {
			return nil, nil, err
		}
		t.ID, _ = res.LastInsertId()
	} else if _, err := s.db.ExecContext(ctx, `UPDATE room_tasks SET title = ?, owner = ?, status = ?, files = ?, note = ?, updated_at = ?, waits_on = ? WHERE id = ?`,
		t.Title, t.Owner, t.Status, string(files), t.Note, t.UpdatedAt, string(after), t.ID); err != nil {
		return nil, nil, err
	}
	s.publish("room.task", room, t.Title, by)
	var ready []Task
	if t.Status == "done" && !wasDone {
		ready = unblocked(tasks, t)
	}
	t.Blocked = blocked(tasks, t)
	return &t, ready, nil
}

func cleanFiles(fs []string) []string {
	out := []string{}
	for _, f := range fs {
		if f = strings.TrimSpace(strings.TrimPrefix(f, "./")); f != "" {
			out = append(out, filepath.Clean(f))
		}
	}
	return out
}

// overlap returns a path two claims share: the same path, one inside the
// other's folder, or a match of one's glob.
func overlap(a, b []string) string {
	for _, x := range a {
		for _, y := range b {
			switch {
			case x == y, strings.HasPrefix(x, y+"/"):
				return x
			case strings.HasPrefix(y, x+"/"):
				return y
			}
			if ok, _ := filepath.Match(y, x); ok {
				return x
			}
			if ok, _ := filepath.Match(x, y); ok {
				return y
			}
		}
	}
	return ""
}

func (s *Store) publish(typ, room, title, source string) {
	if room == AssistantID {
		typ, title = "assistant.updated", ""
	}
	if s.bus != nil {
		s.bus.Publish(events.Event{Type: typ, Key: room, Title: title, Source: source})
	}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func containsFold(xs []string, x string) bool {
	for _, v := range xs {
		if strings.EqualFold(v, x) {
			return true
		}
	}
	return false
}
