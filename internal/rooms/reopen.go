package rooms

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Reopening brings back the members who left a room: a pane agent in its
// own Claude Code or Codex session, resumed in a new Herdr pane, so it
// keeps what it knew; a fresh agent under its old name when its session
// cannot be found; a headless member by rejoining. A one-off checker is
// never brought back.

// ReopenMember is what reopening does for one member who left.
type ReopenMember struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// How is resume (its session was found), fresh (a new agent starts
	// from the hand-off), rejoin (a headless member) or skip.
	How      string `json:"how"`
	Reason   string `json:"reason,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	Session  string `json:"session,omitempty"`
	LeftAt   string `json:"left_at,omitempty"`
	LeftNote string `json:"left_note,omitempty"`
	// After a reopen: the pane it was started in, or why it was not.
	Terminal string `json:"terminal,omitempty"`
	Started  bool   `json:"started,omitempty"`
	Error    string `json:"error,omitempty"`
}

// ReopenPlan is what reopening a room would do, or did.
type ReopenPlan struct {
	Room    string         `json:"room"`
	Status  string         `json:"status"`
	Members []ReopenMember `json:"members"`
	// Handoff is the last message a pane member marked done: what a fresh
	// agent starts from.
	Handoff int64 `json:"handoff,omitempty"`
	// Panes says agent-hub can open Herdr panes; without them only
	// headless members come back.
	Panes bool `json:"panes"`
}

// ReopenRequest names the members to bring back. Fresh allows starting a
// new agent for a member whose session was not found.
type ReopenRequest struct {
	Members []string `json:"members"`
	Fresh   bool     `json:"fresh"`
}

// reopenGrace is how long a member being started is not started again,
// so a repeated press opens no second session.
const reopenGrace = 3 * time.Minute

type reopenState struct {
	sync.Mutex
	started map[string]time.Time // room/name → when its pane was opened
	found   map[string]sessionHit
}

type sessionHit struct {
	id, cwd string
	at      time.Time
}

var reopening = reopenState{started: map[string]time.Time{}, found: map[string]sessionHit{}}

// ReopenPreview says what reopening a room would do, member by member.
func (s *Store) ReopenPreview(ctx context.Context, room string) (*ReopenPlan, error) {
	if room == AssistantID {
		return nil, ErrNotFound
	}
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()
	headlessSessions := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT session FROM room_members WHERE session != ''`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			headlessSessions[id] = true
		}
	}
	rows.Close()
	plan := &ReopenPlan{Room: r.ID, Status: r.Status, Members: []ReopenMember{}, Panes: s.Panes != nil}
	s.db.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM room_messages m WHERE room = ? AND kind = 'done'
		AND EXISTS (SELECT 1 FROM room_members x WHERE x.room = m.room AND x.name = m.author AND x.mode != 'headless')`, room).Scan(&plan.Handoff)
	for _, m := range r.Members {
		if m.In() {
			continue
		}
		rm := ReopenMember{Name: m.Name, Kind: m.Kind, LeftAt: m.LeftAt, LeftNote: s.leftNote(ctx, room, m.Name)}
		switch {
		case m.Checker:
			rm.How, rm.Reason = "skip", "a one-off follow-up check, already done"
		case m.Headless:
			rm.How = "rejoin"
		default:
			if hit, ok := findSession(home, m.Kind, room, m.Name, m.JoinedAt, headlessSessions); ok {
				rm.How, rm.Session, rm.Cwd = "resume", hit.id, hit.cwd
			} else {
				rm.How, rm.Reason, rm.Cwd = "fresh", "its session was not found", r.Folder
			}
			if s.Panes == nil {
				rm.How, rm.Reason = "skip", "agent-hub cannot open Herdr panes on this Mac"
			}
		}
		plan.Members = append(plan.Members, rm)
	}
	return plan, nil
}

// leftNote is what the member said when it left, from the room's notice.
func (s *Store) leftNote(ctx context.Context, room, name string) string {
	var body string
	s.db.QueryRowContext(ctx, `SELECT body FROM room_messages WHERE room = ? AND kind = 'left' AND author = 'agent-hub'
		AND (body = ? OR body LIKE ? ESCAPE '\') ORDER BY id DESC LIMIT 1`, room, name+" left.", likeEscape(name)+" left: %").Scan(&body)
	if _, note, ok := strings.Cut(body, " left: "); ok {
		return clip(note, 300)
	}
	return ""
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Reopen brings back the named members who left. It opens the room, so
// the manager can post while they start, and reports each member: one
// that fails does not stop the others.
func (s *Store) Reopen(ctx context.Context, room string, in ReopenRequest) (*ReopenPlan, error) {
	plan, err := s.ReopenPreview(ctx, room)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, n := range in.Members {
		want[strings.ToLower(strings.TrimSpace(n))] = true
	}
	if len(want) == 0 {
		return nil, fmt.Errorf("%w: name the members to bring back", ErrInvalid)
	}
	known := 0
	for _, m := range plan.Members {
		if want[strings.ToLower(m.Name)] {
			known++
		}
	}
	if known != len(want) {
		return nil, fmt.Errorf("%w: bring back only members who left this room", ErrInvalid)
	}
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	wasArchived := r.Status == "archived"
	if wasArchived {
		if _, err := s.db.ExecContext(ctx, `UPDATE rooms SET status = 'open', updated_at = ? WHERE id = ?`, now(), room); err != nil {
			return nil, err
		}
	}
	var names []string
	var from string // the pane the next one splits off
	started := 0
	for i := range plan.Members {
		m := &plan.Members[i]
		if !want[strings.ToLower(m.Name)] {
			continue
		}
		switch m.How {
		case "skip":
			m.Error = "not brought back: " + m.Reason
			continue
		case "fresh":
			if !in.Fresh {
				m.Error = "its session was not found; choose to start a fresh agent"
				continue
			}
		case "rejoin":
			if err := s.RejoinHeadless(ctx, room, m.Name); err != nil {
				m.Error = err.Error()
			} else {
				m.Started, started = true, started+1
				names = append(names, m.Name)
			}
			continue
		}
		if !s.claimReopen(room, m.Name) {
			m.Error = "it is already starting; give it a minute to join"
			continue
		}
		pane, terminal, err := s.reopenPane(ctx, r, m, plan.Handoff, from)
		if err != nil {
			s.releaseReopen(room, m.Name)
			m.Error = err.Error()
			continue
		}
		from, m.Terminal, m.Started = pane, terminal, true
		started++
		names = append(names, m.Name)
	}
	if started == 0 {
		// Back to archived, unless another press is still bringing
		// someone back who has not joined yet.
		if wasArchived && !pendingReopen(room) {
			s.db.ExecContext(ctx, `UPDATE rooms SET status = 'archived' WHERE id = ? AND NOT EXISTS (SELECT 1 FROM room_members WHERE room = ? AND left_at IS NULL)`, room, room)
		}
		var why []string
		for _, m := range plan.Members {
			if m.Error != "" {
				why = append(why, m.Name+": "+m.Error)
			}
		}
		return plan, fmt.Errorf("%w: nobody was brought back. %s", ErrInvalid, strings.Join(why, "; "))
	}
	text := "The manager is bringing back " + strings.Join(names, ", ") + "."
	if wasArchived {
		text = "The room is open again: the manager reopened it and is bringing back " + strings.Join(names, ", ") +
			". Earlier messages saying it ended or telling you to stop no longer apply."
	}
	s.notice(ctx, room, "joined", text)
	s.publish("room.updated", room, "", "manager")
	plan.Status = "open"
	return plan, nil
}

func (s *Store) claimReopen(room, name string) bool {
	reopening.Lock()
	defer reopening.Unlock()
	k := room + "/" + strings.ToLower(name)
	if at, ok := reopening.started[k]; ok && time.Since(at) < reopenGrace {
		return false
	}
	reopening.started[k] = time.Now()
	return true
}

// pendingReopen says whether a member of room is being started.
func pendingReopen(room string) bool {
	reopening.Lock()
	defer reopening.Unlock()
	for k, at := range reopening.started {
		if strings.HasPrefix(k, room+"/") && time.Since(at) < reopenGrace {
			return true
		}
	}
	return false
}

func (s *Store) releaseReopen(room, name string) {
	reopening.Lock()
	defer reopening.Unlock()
	delete(reopening.started, room+"/"+strings.ToLower(name))
}

// reopenPane opens one member in a new pane: its own session resumed, or
// a fresh agent told to take its place. Neither is given a trust or
// permission answer: it starts as the user would start it.
func (s *Store) reopenPane(ctx context.Context, r *Room, m *ReopenMember, handoff int64, from string) (pane, terminal string, err error) {
	token := random(8)
	var brief, cmd string
	cwd := m.Cwd
	if cwd == "" {
		cwd = r.Folder
	}
	if m.How == "resume" {
		brief = fmt.Sprintf("%s The manager reopened agent-hub room %s (%q) and brought you back: you are %s, and you left it earlier. "+
			"Rejoin with room_join(room: %q, name: %q, invite: %q), then read the room with room_read to see what was posted while you were away, and carry on with its purpose. "+
			"Messages from before saying the room ended or telling you to stop no longer apply.",
			InviteMark, r.ID, r.Title, m.Name, r.ID, m.Name, token)
		if m.Kind == "claude" {
			cmd = "claude --resume " + shellQuote(m.Session) + " " + shellQuote(brief)
		} else {
			cmd = "codex resume " + shellQuote(m.Session) + " " + shellQuote(brief)
		}
	} else {
		from := ""
		if handoff > 0 {
			from = fmt.Sprintf(" Start from its hand-off, message #%d (room_history around it), and the room's purpose.", handoff)
		}
		brief = fmt.Sprintf("%s You are invited to agent-hub room %s (%q), on a task from your manager, the user. "+
			"You take the place of %s, who left the room; you join under that name.%s "+
			"Load the `room` skill (agent-hub get_skill room, if you do not have it) and follow it. "+
			"Join with room_join(room: %q, name: %q, invite: %q), read the room, then tell the room you are back and what you will do next.",
			InviteMark, r.ID, r.Title, m.Name, from, r.ID, m.Name, token)
		cmd = m.Kind + " " + shellQuote(brief)
	}
	// As in inviteInto: an interactive shell, so the user's aliases and
	// PATH apply.
	argv := []string{"zsh", "-ic", "cd " + shellQuote(cwd) + " && " + cmd}
	if from == "" {
		pane, terminal, err = s.Panes.Tab(r.Title, cwd, argv)
	} else {
		pane, terminal, err = s.Panes.Split(from, "right", argv)
	}
	if err != nil {
		return "", "", fmt.Errorf("could not open a Herdr pane for %s: %w", m.Name, err)
	}
	if err := s.saveInvite(ctx, token, r.ID, PresetAgent{Kind: m.Kind}, terminal); err != nil {
		return "", "", err
	}
	if s.TrustWatch > 0 {
		go s.watchTrust(r.ID, m.Kind, terminal, token, s.TrustWatch, trustPoll)
	}
	return pane, terminal, nil
}

// findSession looks through the user's Claude Code and Codex transcripts
// for the session of a pane member: the latest one that called a room tool
// as name in room. Headless members' sessions are not pane sessions.
func findSession(home, kind, room, name, joinedAt string, skip map[string]bool) (sessionHit, bool) {
	if home == "" {
		return sessionHit{}, false
	}
	key := kind + "/" + room + "/" + strings.ToLower(name)
	reopening.Lock()
	if hit, ok := reopening.found[key]; ok && time.Since(hit.at) < 5*time.Minute {
		reopening.Unlock()
		return hit, hit.id != ""
	}
	reopening.Unlock()
	since, err := time.Parse(time.RFC3339Nano, joinedAt)
	if err != nil {
		since = time.Time{}
	} else {
		since = since.Add(-time.Hour)
	}
	var files []string
	switch kind {
	case "claude":
		files, _ = filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl"))
	case "codex":
		filepath.WalkDir(filepath.Join(home, ".codex", "sessions"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
				files = append(files, p)
			}
			return nil
		})
	}
	type cand struct {
		path string
		mod  time.Time
	}
	var cands []cand
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && !st.ModTime().Before(since) {
			cands = append(cands, cand{f, st.ModTime()})
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
	hit := sessionHit{at: time.Now()}
	for _, c := range cands {
		id, cwd, ok := sessionIn(c.path, kind, room, name)
		if ok && !skip[id] {
			hit.id, hit.cwd = id, cwd
			break
		}
	}
	reopening.Lock()
	reopening.found[key] = hit
	reopening.Unlock()
	return hit, hit.id != ""
}

// sessionIn says whether a transcript is name's in room: one of its own
// agent-hub room tool calls was made as name in room. Text that only
// quotes such a call, or another member's call, does not count. It returns the session id
// and the folder it ran in.
func sessionIn(path, kind, room, name string) (id, cwd string, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	roomB := []byte(room)
	asB := []byte(`"as":"` + name + `"`)
	if kind == "claude" {
		id = strings.TrimSuffix(filepath.Base(path), ".jsonl")
	}
	br := bufio.NewReaderSize(f, 1<<20)
	first := true
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if first && kind == "codex" {
				// A Codex subagent (a guardian review) has a parent: it is
				// not the session the member typed in.
				var meta struct {
					Type    string `json:"type"`
					Payload struct {
						ID     string `json:"id"`
						Cwd    string `json:"cwd"`
						Parent string `json:"parent_thread_id"`
					} `json:"payload"`
				}
				if json.Unmarshal(line, &meta) != nil || meta.Type != "session_meta" || meta.Payload.Parent != "" || meta.Payload.ID == "" {
					return "", "", false
				}
				id, cwd = meta.Payload.ID, meta.Payload.Cwd
			}
			first = false
			if kind == "claude" && cwd == "" && bytes.Contains(line, []byte(`"cwd":"`)) {
				var l struct {
					Cwd string `json:"cwd"`
				}
				if json.Unmarshal(line, &l) == nil {
					cwd = l.Cwd
				}
			}
			if bytes.Contains(line, roomB) && bytes.Contains(line, asB) && callsRoomTool(line, kind, room, name) {
				ok = true
				if cwd != "" {
					break
				}
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return "", "", false
			}
			break
		}
	}
	return id, cwd, ok && id != "" && cwd != ""
}

// callsRoomTool says whether a transcript line is the agent calling an
// agent-hub room tool with room and as both given: a Claude Code tool_use
// block, or a Codex McpToolCall item.
func callsRoomTool(line []byte, kind, room, name string) bool {
	type args struct {
		Room string `json:"room"`
		As   string `json:"as"`
	}
	match := func(a args) bool { return a.Room == room && a.As == name }
	if kind == "claude" {
		var l struct {
			Type    string `json:"type"`
			Message struct {
				Role    string `json:"role"`
				Content []struct {
					Type  string `json:"type"`
					Name  string `json:"name"`
					Input args   `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &l) != nil || l.Type != "assistant" {
			return false
		}
		for _, c := range l.Message.Content {
			if c.Type == "tool_use" && strings.HasPrefix(c.Name, "mcp__agent-hub__room_") && match(c.Input) {
				return true
			}
		}
		return false
	}
	var l struct {
		Type    string `json:"type"`
		Payload struct {
			Type string `json:"type"`
			Item struct {
				Type      string `json:"type"`
				Server    string `json:"server"`
				Tool      string `json:"tool"`
				Arguments args   `json:"arguments"`
			} `json:"item"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &l) != nil || l.Type != "event_msg" {
		return false
	}
	it := l.Payload.Item
	return it.Type == "McpToolCall" && it.Server == "agent-hub" && strings.HasPrefix(it.Tool, "room_") && match(it.Arguments)
}
