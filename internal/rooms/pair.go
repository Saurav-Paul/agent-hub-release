package rooms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Panes is what rooms need from the terminal app.
type Panes interface {
	PaneOf(terminal string) (string, error)
	Split(pane, direction string, argv []string) (newPane, terminal string, err error)
	// Tab opens argv in a new tab, named name, in folder.
	Tab(name, folder string, argv []string) (pane, terminal string, err error)
	// Running lists the terminals in the window running an agent's app.
	Running(app string) ([]string, error)
	// Screen is what a terminal shows, with recent history.
	Screen(terminal string) (string, error)
	// Opened lists the live terminals agent-hub launched for a room.
	Opened(room string) ([]string, error)
	// Close closes a terminal's pane and ends its program.
	Close(terminal string) error
}

// InviteMark starts the first prompt of an agent agent-hub opened for a
// room; with the room id it marks the pane as the room's to close.
const InviteMark = "[agent-hub invite]"

// ErrNoPane says an agent is not in a Herdr window agent-hub can reach: the
// Herdr app is missing or closed, no window of its kind is open, or Claude
// Code passed no terminal. Such an agent works in a room without a pane.
var ErrNoPane = fmt.Errorf("%w: not in a Herdr window", ErrInvalid)

// CheckNeeded asks an agent to show a code in its own pane, so agent-hub
// can tell which of several windows of that agent it is.
type CheckNeeded struct{ Code string }

func (c *CheckNeeded) Error() string {
	return fmt.Sprintf("agent-hub cannot tell which Herdr window is yours. To identify it, run `echo pair-check-%[1]s` as a separate shell command. "+
		"If the output is collapsed or wraps, show `pair-check-%[1]s` on its own line in a visible progress update in this pane. "+
		"Then call this tool again with the same arguments and check: %[1]q. "+
		"If you are not running in a Herdr window, skip the check: call this tool again with headless: true", c.Code)
}

// Locate finds the terminal an agent is in. Claude Code's shell knows its
// own terminal, so a claim Herdr has is believed. Nothing else is: Codex
// runs its commands from one shared background process, whose terminal is
// whichever Codex window started it, and any agent may run outside Herdr
// while one of its kind runs inside. So the only window of a kind is never
// assumed to be the caller's; a check code on its screen proves it. An
// agent that cannot show one is not in Herdr and says so (headless).
func Locate(panes Panes, kind, claimed, check string) (string, error) {
	if panes == nil {
		return "", nil
	}
	// Claude Code in Herdr always knows its terminal; without one it is
	// elsewhere.
	if kind == "claude" && claimed == "" && check == "" {
		return "", fmt.Errorf("%w: Claude Code passed no terminal", ErrNoPane)
	}
	running, err := panes.Running(apps[kind])
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrNoPane, err)
	}
	if len(running) == 0 {
		return "", fmt.Errorf("%w: no %s window is open in the Herdr app", ErrNoPane, kindNames[kind])
	}
	if kind == "claude" && contains(running, claimed) {
		return claimed, nil
	}
	if check != "" {
		var found []string
		for _, t := range running {
			if screen, err := panes.Screen(t); err == nil && strings.Contains(screen, "pair-check-"+check) {
				found = append(found, t)
			}
		}
		if len(found) == 1 {
			return found[0], nil
		}
		if len(found) == 0 {
			return "", fmt.Errorf("%w: no Herdr window showed the check. Show `pair-check-%s` on its own line in a visible progress update in this pane, then retry. "+
				"If you are not running in a Herdr window, call again with headless: true instead", ErrInvalid, check)
		}
		return "", fmt.Errorf("%w: found the check in %d windows; retry without check to get a new code", ErrInvalid, len(found))
	}
	return "", &CheckNeeded{Code: random(3)}
}

// Seat is where a member sits: the pane agent-hub opened for it, named by
// its invitation, or its own pane, found by Locate.
func (s *Store) Seat(ctx context.Context, room, kind, claimed, check, invite string) (string, error) {
	if invite = strings.TrimSpace(invite); invite != "" {
		var r, k, terminal string
		err := s.db.QueryRowContext(ctx, `SELECT room, kind, terminal FROM room_invites WHERE token = ?`, invite).Scan(&r, &k, &terminal)
		if errors.Is(err, sql.ErrNoRows) || r != room || k != kind {
			return "", fmt.Errorf("%w: that invitation is not for a %s joining %s", ErrInvalid, kindNames[kind], room)
		}
		if err != nil {
			return "", err
		}
		return terminal, nil
	}
	return Where(s.Panes, kind, claimed, check)
}

// Where is Locate for an agent that may be outside Herdr: there it has no
// pane, which is no error.
func Where(panes Panes, kind, claimed, check string) (string, error) {
	t, err := Locate(panes, kind, strings.TrimSpace(claimed), strings.TrimSpace(check))
	if errors.Is(err, ErrNoPane) {
		return "", nil
	}
	return t, err
}

// Used spends an invitation once its agent has joined as name, giving it
// the role the invitation was for, as the manager's: the template it came
// from is the manager's.
func (s *Store) Used(ctx context.Context, room, name, invite string) {
	invite = strings.TrimSpace(invite)
	var role string
	s.db.QueryRowContext(ctx, `SELECT role FROM room_invites WHERE token = ? AND room = ?`, invite, room).Scan(&role)
	s.db.ExecContext(ctx, `DELETE FROM room_invites WHERE token = ?`, invite)
	if role == "" {
		return
	}
	if _, err := s.SetRole(ctx, room, name, role, "manager"); err != nil {
		s.notice(ctx, room, "message", fmt.Sprintf("%s joined, but did not get the role %s it was invited for: %s", name, role, err))
	}
}

// StartPair opens a room for a task with its starter in it, and the other
// kind of agent in a pane right of the starter's, invited to join, with the
// room's chat below it for the manager. chat makes the chat's command.
func (s *Store) StartPair(ctx context.Context, starter, name, partner, terminal, check, folder, title, task string, chat func(room string) []string) (*Room, error) {
	p, err := s.Pair(ctx, starter, name, partner, terminal, check, folder, title, task, chat)
	if err != nil {
		return nil, err
	}
	return p.Room, nil
}

// PairResult is the room a pair works in, and whether it was the starter's
// room already.
type PairResult struct {
	Room *Room
	// Paste is set when the starter is not in Herdr, so no partner pane
	// opened: one prompt per partner, for the manager to paste into it.
	Paste []Paste
	// Reused is set when the task went to the starter's open room; Me is
	// its name there and Mate the partner the task was posted to, or ""
	// when a new partner was invited.
	Reused   bool
	Me, Mate string
}

// Pair is StartPair, saying whether the room was reused.
func (s *Store) Pair(ctx context.Context, starter, name, partner, terminal, check, folder, title, task string, chat func(room string) []string) (*PairResult, error) {
	return s.PairWith(ctx, PairRequest{Starter: starter, Name: name, Partner: partner, Terminal: terminal, Check: check,
		Folder: folder, Title: title, Task: task, Chat: chat})
}

// Paste is a prompt the manager pastes into an agent of a kind, started in
// the room's folder, to bring it into the room.
type Paste struct {
	Kind   string `json:"kind"` // claude or codex
	Role   string `json:"role,omitempty"`
	Prompt string `json:"prompt"`
}

// PairRequest is a pair_start call. Template, a saved room template's id
// or title, gives the room its standing purpose, the starter and its
// partners their roles, and any headless helpers; its pane agents of the
// other kind are the partners.
type PairRequest struct {
	Starter, Name, Partner, Terminal, Check, Folder, Title, Task, Template string
	Headless                                                               bool // the starter says it is not in a Herdr window
	Chat                                                                   func(room string) []string
}

// PairWith is Pair, from a request.
func (s *Store) PairWith(ctx context.Context, in PairRequest) (*PairResult, error) {
	starter, partner, name := in.Starter, in.Partner, strings.TrimSpace(in.Name)
	task, title := strings.TrimSpace(in.Task), in.Title
	var myRole string
	var partners, headless []PresetAgent
	if strings.TrimSpace(in.Template) != "" {
		t, err := s.FindTemplate(ctx, in.Template)
		if err != nil {
			return nil, err
		}
		if task == "" {
			task = strings.TrimSpace(t.Task)
		}
		if task != "" {
			task = fmt.Sprintf("Task:\n\n%s\n\nHow this room works (template %q):\n\n%s", task, t.Title, t.Purpose)
		}
		if strings.TrimSpace(title) == "" {
			title = t.Title
		}
		var panes []PresetAgent
		panes, headless = split(t.Agents)
		mine := false
		for _, a := range panes {
			if a.Kind == starter && !mine {
				mine, myRole = true, a.Role
				continue
			}
			partners = append(partners, a)
		}
		// The partner a reused room looks for is of the other kind, if
		// the template has one.
		for _, a := range partners {
			if partner == "" && a.Kind != starter {
				partner = a.Kind
			}
		}
		if partner == "" && len(partners) > 0 {
			partner = partners[0].Kind
		}
		if partner == "" {
			partner = other(starter)
		}
	}
	if !isKind(starter) || !isKind(partner) {
		return nil, fmt.Errorf("%w: a pair is Claude Code and Codex", ErrInvalid)
	}
	if len(partners) == 0 {
		if starter == partner {
			return nil, fmt.Errorf("%w: pair with the other kind of agent (you are %s); for more agents of a kind, create a room and have them join", ErrInvalid, kindNames[starter])
		}
		partners = []PresetAgent{{Kind: partner, Pane: true}}
	}
	if strings.TrimSpace(in.Folder) == "" {
		return nil, fmt.Errorf("%w: pass the folder to work in", ErrInvalid)
	}
	if task == "" {
		return nil, fmt.Errorf("%w: pass the task in full", ErrInvalid)
	}
	folder := filepath.Clean(strings.TrimSpace(in.Folder))
	if !validName.MatchString(name) || containsFold(reserved, name) {
		return nil, fmt.Errorf("%w: pick a name for yourself of 1 to 20 letters, digits, - or _", ErrInvalid)
	}
	// A starter outside Herdr still gets its room; its partners come in by
	// prompts the manager pastes, instead of panes agent-hub opens.
	var terminal, pane string
	var err error
	manual := s.Panes == nil || in.Headless
	if !manual {
		terminal, err = Locate(s.Panes, starter, strings.TrimSpace(in.Terminal), strings.TrimSpace(in.Check))
		if errors.Is(err, ErrNoPane) {
			manual, err = true, nil
		}
		if err != nil {
			return nil, err
		}
	}
	if !manual {
		if pane, err = s.Panes.PaneOf(terminal); err != nil {
			return nil, err
		}
	}
	s.pairs.Lock()
	defer s.pairs.Unlock()
	// One room per session: a starter already in an open room for this
	// folder gets its new task there, with the partner it has. Without a
	// terminal there is no telling sessions apart, so a new room it is.
	if !manual {
		if p, err := s.reusePair(ctx, terminal, starter, partner, folder, task, pane); p != nil || err != nil {
			return p, err
		}
	}
	// Headless helpers are checked before anything opens.
	var specs []HeadlessSpec
	if len(headless) > 0 {
		if specs, err = s.teamSpecs(ctx, []Member{{Name: name}}, headless); err != nil {
			return nil, err
		}
	}
	r, err := s.Create(ctx, name, title, task, folder)
	if err != nil {
		return nil, err
	}
	if _, err := s.Join(ctx, r.ID, name, starter, terminal); err != nil {
		s.db.ExecContext(ctx, `DELETE FROM rooms WHERE id = ?`, r.ID)
		return nil, err
	}
	s.notice(ctx, r.ID, "message", "Task from the manager:\n\n"+r.Task)
	if myRole != "" {
		if _, err := s.SetRole(ctx, r.ID, name, myRole, "manager"); err != nil {
			s.notice(ctx, r.ID, "message", fmt.Sprintf("%s did not get the role %s from the template: %s", name, myRole, err))
		}
	}
	// Partners open before any headless helper starts; a failure takes the
	// whole room back, closing the panes that did open.
	bg := context.WithoutCancel(ctx)
	by := name + " (" + kindNames[starter] + ")"
	if manual {
		var paste []Paste
		for _, a := range partners {
			token := random(8)
			if err := s.saveInvite(ctx, token, r.ID, a, ""); err != nil {
				return nil, s.undoRoom(bg, r.ID, err)
			}
			paste = append(paste, Paste{Kind: a.Kind, Role: a.Role, Prompt: inviteBrief(r, a, by, token, false)})
		}
		if len(specs) > 0 {
			if err := s.addPrepared(ctx, r.ID, specs, ""); err != nil {
				return nil, s.undoRoom(bg, r.ID, err)
			}
		}
		if r, err = s.Get(ctx, r.ID); err != nil {
			return nil, err
		}
		return &PairResult{Room: r, Me: name, Paste: paste}, nil
	}
	from, direction := pane, "right"
	for _, a := range partners {
		p, err := s.inviteInto(ctx, r, a, by, from, direction)
		if err != nil {
			return nil, s.undoRoom(bg, r.ID, err)
		}
		from, direction = p, "down"
	}
	if len(specs) > 0 {
		if err := s.addPrepared(ctx, r.ID, specs, ""); err != nil {
			return nil, s.undoRoom(bg, r.ID, err)
		}
	}
	if in.Chat != nil {
		if _, _, err := s.Panes.Split(from, "down", in.Chat(r.ID)); err != nil {
			s.notice(ctx, r.ID, "message", "The manager's chat pane did not open ("+err.Error()+"); they can follow the room in the agent-hub web app.")
		}
	}
	r, err = s.Get(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	return &PairResult{Room: r, Me: name}, nil
}

// other is the other kind of agent.
func other(kind string) string {
	if kind == "claude" {
		return "codex"
	}
	return "claude"
}

// reusePair finds the open room the starter's terminal is in for this
// folder, newest first, and gives it the new task: to the partner still
// in it, woken by the message, or to a new partner invited into it. It
// returns nil when there is no such room, so a new one is made.
func (s *Store) reusePair(ctx context.Context, terminal, starter, partner, folder, task, pane string) (*PairResult, error) {
	var id, me string
	err := s.db.QueryRowContext(ctx, `
		SELECT r.id, m.name FROM rooms r JOIN room_members m ON m.room = r.id
		WHERE r.status = 'open' AND r.folder = ? AND m.terminal = ? AND m.kind = ? AND m.left_at IS NULL
		ORDER BY r.created_at DESC LIMIT 1`, folder, terminal, starter).Scan(&id, &me)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil // none: start a new room
	}
	if err != nil {
		return nil, err
	}
	r, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	pr, _ := s.Waker.(Presence)
	var mate string
	for _, m := range r.Members {
		if m.In() && m.Kind == partner && !strings.EqualFold(m.Name, me) && !m.Headless && m.Terminal != "" && (pr == nil || !pr.Gone(m.Terminal)) {
			mate = m.Name
		}
	}
	body := "New task from the manager:\n\n" + strings.TrimSpace(task)
	if mate != "" {
		if _, err := s.Post(ctx, id, me, []string{mate}, "message", body+"\n\nSame room and pair as before: plan it together here, then build and review as usual."); err != nil {
			return nil, err
		}
		r, err := s.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return &PairResult{Room: r, Reused: true, Me: me, Mate: mate}, nil
	}
	// The partner left or its pane closed: invite a new one into this
	// room, unless one already invited is still starting.
	rows, err := s.db.QueryContext(ctx, `SELECT terminal FROM room_invites WHERE room = ? AND kind = ?`, id, partner)
	if err != nil {
		return nil, err
	}
	var invited []string
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			invited = append(invited, t)
		}
	}
	rows.Close()
	for _, t := range invited {
		if pr == nil || !pr.Gone(t) {
			s.notice(ctx, id, "message", body)
			return &PairResult{Room: r, Reused: true, Me: me}, nil
		}
	}
	s.notice(ctx, id, "message", body)
	if _, err := s.inviteInto(ctx, r, PresetAgent{Kind: partner, Pane: true}, me+" ("+kindNames[kindOf(r, me)]+")", pane, "right"); err != nil {
		return nil, err
	}
	if r, err = s.Get(ctx, id); err != nil {
		return nil, err
	}
	return &PairResult{Room: r, Reused: true, Me: me}, nil
}

func kindOf(r *Room, name string) string {
	for _, m := range r.Members {
		if strings.EqualFold(m.Name, name) {
			return m.Kind
		}
	}
	return ""
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
