package rooms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Marks say something about a message without a new one: a reaction, or a
// pick. They wake no one and use none of the room's budget, so a room
// agrees, approves and divides work in fewer messages.
const marksSchema = `
CREATE TABLE IF NOT EXISTS room_marks (
	id         INTEGER PRIMARY KEY AUTOINCREMENT, -- never reused: marks_read counts on it
	room       TEXT NOT NULL,
	message    INTEGER NOT NULL,
	member     TEXT NOT NULL COLLATE NOCASE, -- a member's name, or manager
	mark       TEXT NOT NULL,                -- a reaction, pick or done
	created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS room_marks_once ON room_marks (room, message, member, mark);
CREATE INDEX IF NOT EXISTS room_marks_room ON room_marks (room, id);
-- Manager's messages a member read while they waited for the lead: it is
-- woken for them once they no longer do.
CREATE TABLE IF NOT EXISTS room_holds (
	room    TEXT NOT NULL,
	name    TEXT NOT NULL COLLATE NOCASE,
	message INTEGER NOT NULL,
	PRIMARY KEY (room, name, message)
);
`

// Reactions, a fixed set so every agent reads them the same way.
// disagree and unclear need a note: the author has to know what to change.
var Reactions = []string{"approve", "agree", "looking", "disagree", "unclear"}

// Pick takes a message on: one member at a time, and the others wait for
// it. Done says the picked message is handled.
const (
	Pick = "pick"
	Done = "done"
)

// LeadWait is how long a manager's message to the whole room waits for the
// lead before the rest of the room is woken for it too.
const LeadWait = time.Minute

// MessageMark is one mark on a message, as messages carry them.
type MessageMark struct {
	By   string `json:"by"`
	Mark string `json:"mark"`
}

// Mark is a mark made on a message, as room_read reports new ones.
type Mark struct {
	ID      int64  `json:"-"`
	Message int64  `json:"message"`
	By      string `json:"by"`
	Mark    string `json:"mark"`
}

// MarkInput is a change of mark. Remove takes a reaction back; for pick,
// it releases the message. For, from the manager only, picks it for a
// member. Note goes to the author with disagree and unclear.
type MarkInput struct {
	Message int64
	Mark    string
	Remove  bool
	For     string
	Note    string
}

// SetMark adds or takes back a mark by a member, or by the manager (by
// "manager"). It returns the message with its marks.
func (s *Store) SetMark(ctx context.Context, room, by string, in MarkInput) (*Message, error) {
	in.Note = strings.TrimSpace(in.Note)
	if !contains(Reactions, in.Mark) && in.Mark != Pick && in.Mark != Done && !(by == "manager" && in.Mark == "pause") {
		return nil, fmt.Errorf("%w: mark must be one of %s, pick or done", ErrInvalid, strings.Join(Reactions, ", "))
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	if r.Status != "open" {
		return nil, fmt.Errorf("%w: the room is archived", ErrInvalid)
	}
	var m Message
	err = s.db.QueryRowContext(ctx, `SELECT id, room, author, to_whom, kind, body, created_at, reply_to, state, state_by FROM room_messages WHERE room = ? AND id = ?`, room, in.Message).
		Scan(&m.ID, &m.Room, &m.Author, &m.To, &m.Kind, &m.Body, &m.CreatedAt, &m.ReplyTo, &m.State, &m.StateBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: no message #%d in the room", ErrNotFound, in.Message)
	}
	if err != nil {
		return nil, err
	}
	if m.Author == "agent-hub" && m.Kind == "limit" && by == "manager" && !in.Remove && in.For == "" {
		return s.settleLimit(ctx, r, m, in.Mark)
	}
	if in.Mark == "pause" {
		return nil, fmt.Errorf("%w: pause is only for a message limit", ErrInvalid)
	}
	if m.Author == "agent-hub" {
		return nil, fmt.Errorf("%w: #%d is agent-hub's notice; mark members' and the manager's messages", ErrInvalid, m.ID)
	}
	who := by
	if in.For != "" {
		if by != "manager" || in.Mark != Pick {
			return nil, fmt.Errorf("%w: only the manager picks a message for someone else", ErrInvalid)
		}
		who = ""
		for _, x := range r.Members {
			if x.In() && strings.EqualFold(x.Name, in.For) {
				who = x.Name
			}
		}
		if who == "" {
			return nil, fmt.Errorf("%w: no member %q in the room", ErrInvalid, in.For)
		}
	}
	if contains(Reactions, in.Mark) && strings.EqualFold(m.Author, who) && !in.Remove {
		return nil, fmt.Errorf("%w: #%d is your own message", ErrInvalid, m.ID)
	}
	picker := s.picker(ctx, room, m.ID)
	switch {
	case in.Remove:
		if in.Mark == Pick && picker != "" && !strings.EqualFold(picker, who) && by != "manager" {
			return nil, fmt.Errorf("%w: %s picked #%d; only they or the manager can release it", ErrInvalid, picker, m.ID)
		}
		marks := []string{in.Mark}
		if in.Mark == Pick {
			marks, who = []string{Pick, Done}, picker // releasing ends the pick, whoever has it
		}
		for _, k := range marks {
			s.db.ExecContext(ctx, `DELETE FROM room_marks WHERE room = ? AND message = ? AND member = ? AND mark = ?`, room, m.ID, who, k)
		}
		if in.Mark == Pick {
			s.endWork(room, who, m.ID)
		}
		s.publish("room.marked", room, "", by)
		return s.marked(ctx, m)
	case in.Mark == Pick && picker != "" && !strings.EqualFold(picker, who):
		return nil, fmt.Errorf("%w: %s has picked #%d. React looking if you are also on it, or wait for them", ErrInvalid, picker, m.ID)
	case in.Mark == Done && !strings.EqualFold(picker, who) && !(by == "manager" && picker != ""):
		return nil, fmt.Errorf("%w: done closes a pick, and #%d is not picked by you", ErrInvalid, m.ID)
	case (in.Mark == "disagree" || in.Mark == "unclear") && by != "manager" && in.Note == "":
		return nil, fmt.Errorf("%w: say why in note: it goes to %s, who has to know what to change", ErrInvalid, m.Author)
	}
	if in.Mark == Done {
		who = picker
	}
	// A member's reason is a message like any other, so it needs the room's
	// budget, unless it goes to the manager.
	reason := in.Note != "" && (in.Mark == "disagree" || in.Mark == "unclear") && by != "manager"
	if reason && m.Author != "manager" && r.Used >= r.Budget {
		return nil, s.limitReached(ctx, r, by)
	}
	// The manager's mark on a message waiting for approval decides it, even
	// when the same mark was already there from an earlier request.
	decided := false
	if state := decisions[in.Mark]; by == "manager" && m.State == NeedsApproval && state != "" {
		if decided, err = s.decide(ctx, room, &m, state, in.Note); err != nil {
			return nil, err
		}
	}
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO room_marks (room, message, member, mark, created_at) VALUES (?, ?, ?, ?, ?)`,
		room, m.ID, who, in.Mark, now())
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return s.marked(ctx, m) // already there: say nothing twice
	}
	// A member can take up a different message during a turn. A
	// manager assigning it is not evidence that the agent has started.
	if in.Mark == Pick && by != "manager" {
		s.activeWork.Store(key(room, who), workTurn{m.ID, time.Now()})
	} else if in.Mark == Done {
		s.endWork(room, who, m.ID)
	}
	s.publish("room.marked", room, "", by)
	about := fmt.Sprintf("#%d", m.ID)
	switch {
	case reason:
		// The reason, to the author, as an ordinary message.
		// In the message's thread, where the author can answer it.
		verb := map[string]string{"disagree": "disagrees with", "unclear": "finds unclear"}[in.Mark]
		root := m.ReplyTo
		if root == 0 {
			root = m.ID
		}
		if _, err := s.postWithinLimit(ctx, r, by, m.Author, "review", fmt.Sprintf("%s %s %s: %s", by, verb, about, in.Note), root); err != nil {
			return nil, err
		}
	case by == "manager" && in.For != "":
		s.insert(ctx, room, "agent-hub", who, "message", fmt.Sprintf("The manager asked %s to take %s on: %s", who, about, clip(oneLine(m.Body), 160)))
	case by == "manager" && m.Author != "manager" && in.Mark != Pick && in.Mark != Done && !decided:
		// The manager's word on a member's message wakes its author.
		line := map[string]string{"approve": "approved", "agree": "agrees with", "looking": "is looking at",
			"disagree": "disagrees with", "unclear": "finds unclear"}[in.Mark]
		body := fmt.Sprintf("The manager %s %s.", line, about)
		if in.Note != "" {
			body += " " + in.Note
		}
		if _, err := s.insert(ctx, room, "agent-hub", m.Author, "message", body); err != nil {
			return nil, err
		}
	}
	return s.marked(ctx, m)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func (s *Store) marked(ctx context.Context, m Message) (*Message, error) {
	ms := []Message{m}
	if err := s.withMarks(ctx, m.Room, ms); err != nil {
		return nil, err
	}
	return &ms[0], nil
}

// picker is who has picked a message, or "".
func (s *Store) picker(ctx context.Context, room string, message int64) string {
	var who string
	s.db.QueryRowContext(ctx, `SELECT member FROM room_marks WHERE room = ? AND message = ? AND mark = 'pick' ORDER BY id LIMIT 1`, room, message).Scan(&who)
	return who
}

// withMarks fills in the marks on messages of one room.
func (s *Store) withMarks(ctx context.Context, room string, ms []Message) error {
	if len(ms) == 0 {
		return nil
	}
	at := map[int64]int{}
	lo, hi := ms[0].ID, ms[0].ID
	for i, m := range ms {
		ms[i].Marks = nil // filled afresh, so a second call adds none twice
		at[m.ID] = i
		lo, hi = min(lo, m.ID), max(hi, m.ID)
	}
	if err := s.withReplies(ctx, room, ms, lo, hi); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT message, member, mark FROM room_marks WHERE room = ? AND message BETWEEN ? AND ? ORDER BY id`, room, lo, hi)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var mk MessageMark
		if err := rows.Scan(&id, &mk.By, &mk.Mark); err != nil {
			return err
		}
		if i, ok := at[id]; ok {
			ms[i].Marks = append(ms[i].Marks, mk)
		}
	}
	return rows.Err()
}

// newMarks are the marks others made since a member last read them, on
// any message, so it learns of a pick or an approval on something it read
// earlier. It returns them and the newest mark id.
func (s *Store) newMarks(ctx context.Context, room string, me *Member) ([]Mark, int64, bool, error) {
	var seen, newest int64
	s.db.QueryRowContext(ctx, `SELECT marks_read FROM room_members WHERE room = ? AND name = ?`, room, me.Name).Scan(&seen)
	s.db.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM room_marks WHERE room = ?`, room).Scan(&newest)
	rows, err := s.db.QueryContext(ctx, `SELECT id, message, member, mark FROM room_marks WHERE room = ? AND id > ? AND member != ? COLLATE NOCASE ORDER BY id LIMIT ?`,
		room, seen, me.Name, marksPage+1)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	out := []Mark{}
	for rows.Next() {
		var mk Mark
		if err := rows.Scan(&mk.ID, &mk.Message, &mk.By, &mk.Mark); err != nil {
			return nil, 0, false, err
		}
		out = append(out, mk)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	if len(out) > marksPage {
		// Read up to the last one returned; the rest come with the next read.
		out = out[:marksPage]
		return out, out[marksPage-1].ID, true, nil
	}
	return out, max(seen, newest), false, nil
}

// marksPage is the most new marks one read returns.
const marksPage = 200

// The manager’s choice takes precedence, then the planner, then seniority.
func (r *Room) lead() string {
	for _, m := range r.Members {
		if m.In() && strings.EqualFold(m.Name, r.LeadChoice) {
			return m.Name
		}
	}
	for _, m := range r.Members {
		if m.In() && strings.EqualFold(m.Role, "planner") {
			return m.Name
		}
	}
	for _, m := range r.Members {
		if m.In() {
			return m.Name // members come in the order they joined
		}
	}
	return ""
}

// SetLead makes a member the room's lead; an empty name goes back to the
// default, the planner or otherwise the longest-standing member.
func (s *Store) SetLead(ctx context.Context, room, name string) error {
	s.writes.Lock()
	defer s.writes.Unlock()
	r, err := s.Get(ctx, room)
	if err != nil {
		return err
	}
	if name != "" {
		found := ""
		for _, m := range r.Members {
			if m.In() && strings.EqualFold(m.Name, name) {
				found = m.Name
			}
		}
		if found == "" {
			return fmt.Errorf("%w: no member %q in the room", ErrInvalid, name)
		}
		name = found
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE rooms SET lead = ? WHERE id = ?`, name, room); err != nil {
		return err
	}
	if name != "" {
		s.notice(ctx, room, "message", fmt.Sprintf("The manager made %s the lead: it answers the manager's messages to everyone first.", name))
	}
	s.publish("room.updated", room, "", "manager")
	return nil
}

// covered is separate from the temporary lead hold. A claimed broadcast
// must not wake bystanders when the hold expires or its owner replies.
// Count only answers in the same thread, never unrelated traffic or a relay.
func (s *Store) covered(ctx context.Context, room, name string, id int64) bool {
	if picker := s.picker(ctx, room, id); picker != "" {
		return !strings.EqualFold(picker, name)
	}
	var answered bool
	s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM room_messages reply JOIN room_messages ask ON ask.id=?1 AND ask.room=?2
 WHERE reply.room=?2 AND reply.id>ask.id AND reply.reply_to=CASE WHEN ask.reply_to=0 THEN ask.id ELSE ask.reply_to END
 AND reply.author NOT IN ('manager','agent-hub') AND reply.to_whom IN ('manager','all'))`, id, room).Scan(&answered)
	return answered
}

// held reserves an unanswered broadcast for the lead for a short time.
func (s *Store) held(ctx context.Context, room, lead, name string, id int64, author, to, created string) bool {
	if author != "manager" || to != "all" || lead == "" || strings.EqualFold(lead, name) || strings.EqualFold(s.picker(ctx, room, id), name) {
		return false
	}
	if t, err := time.Parse(time.RFC3339Nano, created); err != nil || time.Since(t) >= s.leadWait() {
		return false
	}
	if _, ok := s.released.Load(fmt.Sprint(room, "/", id)); ok {
		return false
	}
	var body string
	s.db.QueryRowContext(ctx, "SELECT body FROM room_messages WHERE room=? AND id=?", room, id).Scan(&body)
	// A message to everyone that names the member is for it: no waiting.
	var present []string
	if rows, err := s.db.QueryContext(ctx, `SELECT name FROM room_members WHERE room = ? AND left_at IS NULL`, room); err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				present = append(present, n)
			}
		}
		rows.Close()
	}
	for _, n := range named(body, present) {
		if strings.EqualFold(n, name) {
			return false
		}
	}
	// The lead read it and stopped without taking it up: it leaves it to the
	// others now, not when the wait runs out. Remembered, so it is asked once.
	var leadRead int64
	var headless bool
	var terminal string
	if err := s.db.QueryRowContext(ctx, `SELECT last_read, mode = 'headless', terminal FROM room_members
		WHERE room = ? AND name = ? COLLATE NOCASE AND left_at IS NULL`, room, lead).Scan(&leadRead, &headless, &terminal); err != nil || leadRead < id {
		return true
	}
	stopped := false
	if headless {
		stopped = !s.runner.Running(room, lead)
	} else if terminal != "" {
		stopped = s.paneIdle(terminal)
	}
	if stopped {
		// Kept as long as a hold could matter, then dropped with the rest.
		s.released.Range(func(k, v any) bool {
			if time.Since(v.(time.Time)) > s.leadWait() {
				s.released.Delete(k)
			}
			return true
		})
		s.released.Store(fmt.Sprint(room, "/", id), time.Now())
	}
	return !stopped
}

// paneIdle asks whether the agent in a pane is idle, for the lead hold.
// Unknown, slow or working all count as not idle, which keeps the hold; a
// working answer is reused for a few seconds, so a sweep over many members
// and messages asks once. An idle answer is never reused: the caller
// remembers the release instead.
func (s *Store) paneIdle(terminal string) bool {
	pr, ok := s.Waker.(Presence)
	if !ok {
		return false
	}
	if at, ok := s.busyLeads.Load(terminal); ok {
		if time.Since(at.(time.Time)) < 3*time.Second {
			return false
		}
		s.busyLeads.Delete(terminal)
	}
	got := make(chan string, 1)
	go func() { got <- pr.State(terminal) }()
	select {
	case st := <-got:
		if st == "idle" {
			return true
		}
	case <-time.After(2 * time.Second):
	}
	s.busyLeads.Store(terminal, time.Now())
	return false
}

// named are the members a message names: each word matched against
// everyone in the room (exactly, ignoring case and an @), and a word that
// matches nobody exactly may stand for one longer name with one letter
// wrong (Kestral), only when exactly one name fits.
func named(body string, members []string) []string {
	var out []string
	add := func(n string) {
		for _, x := range out {
			if x == n {
				return
			}
		}
		out = append(out, n)
	}
	for _, w := range strings.FieldsFunc(strings.ToLower(body), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
	}) {
		exact := false
		for _, m := range members {
			if strings.ToLower(m) == w {
				add(m)
				exact = true
			}
		}
		if exact {
			continue
		}
		var near []string
		for _, m := range members {
			l := []rune(strings.ToLower(m))
			if len(l) >= 6 && []rune(w)[0] == l[0] && oneEdit(w, string(l)) {
				near = append(near, m)
			}
		}
		if len(near) == 1 {
			add(near[0])
		}
	}
	return out
}

// oneEdit says whether a and b differ by at most one letter changed,
// added or dropped.
func oneEdit(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(y)-len(x) > 1 {
		return false
	}
	i, j, diff := 0, 0, 0
	for i < len(x) && j < len(y) {
		if x[i] == y[j] {
			i++
			j++
			continue
		}
		if diff++; diff > 1 {
			return false
		}
		if len(x) == len(y) {
			i++
		}
		j++
	}
	return diff+(len(y)-j)+(len(x)-i) <= 1
}

func (s *Store) leadWait() time.Duration {
	if s.LeadWait > 0 {
		return s.LeadWait
	}
	return LeadWait
}

// addLead adds the columns the lead and marks need to rooms made before
// them, and brings the first room_marks up to date: ids that are never
// reused, unique per room, and no marks of deleted rooms.
func addLead(db *sql.DB) error {
	var old string
	db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'room_marks'`).Scan(&old)
	if old != "" && !strings.Contains(old, "AUTOINCREMENT") {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, q := range []string{
			`ALTER TABLE room_marks RENAME TO room_marks_old`,
			// Schema already put the indexes on the old table: they go with it.
			`DROP INDEX IF EXISTS room_marks_one`,
			`DROP INDEX IF EXISTS room_marks_once`,
			`DROP INDEX IF EXISTS room_marks_room`,
			marksSchema,
			// Ids kept, so what members have read stays read.
			`INSERT OR IGNORE INTO room_marks (id, room, message, member, mark, created_at) SELECT id, room, message, member, mark, created_at FROM room_marks_old ORDER BY id`,
			`DROP TABLE room_marks_old`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return fmt.Errorf("updating room marks: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if old != "" {
		if _, err := db.Exec(marksSchema + `DELETE FROM room_marks WHERE room NOT IN (SELECT id FROM rooms);
			DELETE FROM room_holds WHERE room NOT IN (SELECT id FROM rooms)`); err != nil {
			return err
		}
	}
	for _, c := range []struct{ table, column, def string }{
		{"rooms", "lead", `TEXT NOT NULL DEFAULT ''`},
		{"rooms", "title_by", `TEXT NOT NULL DEFAULT ''`},
		{"room_members", "prompted", `INTEGER NOT NULL DEFAULT 0`},
		{"room_members", "marks_read", `INTEGER NOT NULL DEFAULT 0`},
		{"room_messages", "reply_to", `INTEGER NOT NULL DEFAULT 0`},
		{"room_messages", "state", `TEXT NOT NULL DEFAULT ''`},
		{"room_messages", "state_by", `TEXT NOT NULL DEFAULT ''`},
		{"room_members", "status", `TEXT NOT NULL DEFAULT ''`},
		{"notifications", "level", `TEXT NOT NULL DEFAULT 'info'`},
	} {
		var table, has int
		if err := db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE name = ?) FROM pragma_table_info(?)`, c.column, c.table).Scan(&table, &has); err != nil {
			return err
		}
		if table == 0 || has > 0 {
			continue // made later from Schema, with the column; or has it already
		}
		if _, err := db.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.column + ` ` + c.def); err != nil {
			return fmt.Errorf("adding %s to %s: %w", c.column, c.table, err)
		}
	}
	var msgs int
	db.QueryRow(`SELECT count(*) FROM pragma_table_info('room_messages') WHERE name = 'reply_to'`).Scan(&msgs)
	if msgs > 0 {
		// Here, not in Schema: an older table gains reply_to only above.
		if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS room_messages_thread ON room_messages (room, reply_to) WHERE reply_to != 0`); err != nil {
			return err
		}
	}
	if old == "" {
		return nil
	}
	// New ids start past every mark a member has read, even one taken back
	// before the table was rebuilt: else the next mark hides behind it.
	_, err := db.Exec(`INSERT INTO sqlite_sequence (name, seq) SELECT 'room_marks', 0
			WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'room_marks');
		UPDATE sqlite_sequence SET seq = max(seq,
			coalesce((SELECT max(id) FROM room_marks), 0),
			coalesce((SELECT max(marks_read) FROM room_members), 0))
		WHERE name = 'room_marks'`)
	return err
}

// flagHeld marks the messages of a read that still wait for the lead, and
// remembers each, so the member is woken for them once the wait ends:
// reading them early, for another message, must not cost it that wake.
func (s *Store) flagHeld(ctx context.Context, r *Room, me *Member, ms []Message) error {
	for i, m := range ms {
		if m.Author == "manager" && m.To == "all" && s.covered(ctx, r.ID, me.Name, m.ID) {
			continue
		}
		if !s.held(ctx, r.ID, r.Lead, me.Name, m.ID, m.Author, m.To, m.CreatedAt) {
			continue
		}
		ms[i].WaitingForLead = true
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO room_holds (room, name, message) VALUES (?, ?, ?)`, r.ID, me.Name, m.ID); err != nil {
			return err
		}
	}
	return nil
}

// releaseHolds tells members who read a manager's message while it waited
// for the lead that it no longer does: one notice for all of a member's
// messages that are ready, which wakes it, pane or headless, as any
// message for it does. A hold whose notice fails stays, for the next tick.
func (s *Store) releaseHolds(ctx context.Context) {
	rows, err := s.db.QueryContext(ctx, `SELECT h.room, h.name, h.message, coalesce(x.author, ''), coalesce(x.to_whom, ''), coalesce(x.created_at, '')
		FROM room_holds h JOIN rooms r ON r.id = h.room
		JOIN room_members m ON m.room = h.room AND m.name = h.name AND m.left_at IS NULL
		LEFT JOIN room_messages x ON x.room = h.room AND x.id = h.message
		WHERE r.status = 'open' ORDER BY h.room, h.name, h.message`)
	if err != nil {
		return
	}
	type hold struct {
		room, name, author, to, created string
		id                              int64
	}
	var hs []hold
	for rows.Next() {
		var h hold
		if rows.Scan(&h.room, &h.name, &h.id, &h.author, &h.to, &h.created) == nil {
			hs = append(hs, h)
		}
	}
	rows.Close()
	leads := map[string]string{}
	ready := map[[2]string][]int64{}
	var order [][2]string
	for _, h := range hs {
		lead, ok := leads[h.room]
		if !ok {
			if r, err := s.Get(ctx, h.room); err == nil {
				lead = r.Lead
			}
			leads[h.room] = lead
		}
		if s.covered(ctx, h.room, h.name, h.id) {
			s.db.ExecContext(ctx, "DELETE FROM room_holds WHERE room=? AND name=? AND message=?", h.room, h.name, h.id)
			continue
		}
		if h.author != "" && s.held(ctx, h.room, lead, h.name, h.id, h.author, h.to, h.created) {
			continue
		}
		k := [2]string{h.room, h.name}
		if ready[k] == nil {
			order = append(order, k)
		}
		ready[k] = append(ready[k], h.id)
	}
	for _, k := range order {
		ids := ready[k]
		refs := make([]string, len(ids))
		for i, id := range ids {
			refs[i] = fmt.Sprintf("#%d", id)
		}
		what := fmt.Sprintf("The manager's %s to everyone no longer waits for the lead (%s).", strings.Join(refs, ", "), leads[k[0]])
		s.writes.Lock()
		if _, err := s.insert(ctx, k[0], "agent-hub", k[1], "message",
			what+" Check their marks and the replies to them, and act only on what is yours to."); err == nil {
			for _, id := range ids {
				s.db.ExecContext(ctx, `DELETE FROM room_holds WHERE room = ? AND name = ? AND message = ?`, k[0], k[1], id)
			}
		}
		s.writes.Unlock()
	}
}
