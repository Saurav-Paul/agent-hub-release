package rooms

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A template's agents are headless (run by agent-hub, one turn at a time)
// or pane agents: a live Claude Code or Codex session in a Herdr pane,
// invited to join. A template with pane agents is a pair template: pair_start
// takes one by name, and starting it from the Rooms page opens a Herdr tab.

// addInviteRole adds the role an invited pane agent gets when it joins.
func addInviteRole(db *sql.DB) error {
	var has int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('room_invites') WHERE name = 'role'`).Scan(&has); err != nil {
		return err
	}
	if has > 0 {
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE room_invites ADD COLUMN role TEXT NOT NULL DEFAULT ''`); err != nil {
		return fmt.Errorf("adding role to room invites: %w", err)
	}
	return nil
}

// addLaterColumns adds the columns tables gained after they were first made.
func addLaterColumns(db *sql.DB) error {
	if err := addTaskAfter(db); err != nil {
		return err
	}
	if err := addInviteRole(db); err != nil {
		return err
	}
	return addLead(db)
}

// HasPanes says whether a template opens agents in Herdr panes.
func (t RoomTemplate) HasPanes() bool {
	for _, a := range t.Agents {
		if a.Pane {
			return true
		}
	}
	return false
}

// split separates a template's pane agents from its headless ones.
func split(agents []PresetAgent) (panes, headless []PresetAgent) {
	for _, a := range agents {
		if a.Pane {
			panes = append(panes, a)
		} else {
			headless = append(headless, a)
		}
	}
	return panes, headless
}

// checkPane tidies a pane agent: only its kind and role mean anything, as
// access, model and caps are the settings of the session it runs.
func (s *Store) checkPane(ctx context.Context, a PresetAgent) (PresetAgent, error) {
	a = PresetAgent{Kind: strings.ToLower(strings.TrimSpace(a.Kind)), Role: strings.TrimSpace(a.Role), Pane: true}
	if !isKind(a.Kind) {
		return a, fmt.Errorf("%w: choose claude or codex", ErrInvalid)
	}
	if a.Role != "" {
		if s.Roles == nil {
			return a, fmt.Errorf("%w: there are no roles here", ErrInvalid)
		}
		if !containsFold(s.Roles.RoleNames(ctx), a.Role) {
			return a, fmt.Errorf("%w: no agent called %q in the library", ErrInvalid, a.Role)
		}
	}
	return a, nil
}

// FindTemplate is a saved template by its id or, ignoring case, its
// title; an id wins over a title. Not finding one lists the templates.
func (s *Store) FindTemplate(ctx context.Context, ref string) (*RoomTemplate, error) {
	ref = strings.TrimSpace(ref)
	list, err := s.Templates(ctx)
	if err != nil {
		return nil, err
	}
	var named []RoomTemplate
	var all []string
	for _, t := range list {
		if t.ID == ref {
			return &t, nil
		}
		if strings.EqualFold(t.Title, ref) {
			named = append(named, t)
		}
		all = append(all, fmt.Sprintf("%q (%s)", t.Title, t.ID))
	}
	switch {
	case len(named) == 1:
		return &named[0], nil
	case len(named) > 1:
		var ids []string
		for _, t := range named {
			ids = append(ids, t.ID)
		}
		return nil, fmt.Errorf("%w: %d templates are called %q; pass one of their ids: %s", ErrInvalid, len(named), ref, strings.Join(ids, ", "))
	case len(all) == 0:
		return nil, fmt.Errorf("%w: there are no saved room templates; the manager makes them on the Rooms page", ErrNotFound)
	}
	return nil, fmt.Errorf("%w: no room template %q; the templates are %s", ErrNotFound, ref, strings.Join(all, ", "))
}

// undoRoom takes back a room whose start failed part way: it archives it,
// which stops its headless agents and closes the panes opened for it,
// then deletes it. Archive can fail after archiving, when the panes cannot
// be listed (no Herdr); the delete still runs, and refuses a room that
// did not archive.
func (s *Store) undoRoom(ctx context.Context, room string, cause error) error {
	return errors.Join(cause, s.Archive(ctx, room), s.Delete(ctx, room))
}

// inviteInto opens an invited agent: in a new Herdr tab when from is "",
// otherwise in a pane split off from. by is who it works with, for its
// brief. It returns the new pane.
// inviteBrief is an invited agent's first prompt. panes says whether it
// opens in a pane beside the starter's, or is pasted in by the manager.
//
// Only a pane's brief starts with InviteMark: it marks the panes agent-hub
// opened, and may close; a terminal the manager pasted into is theirs.
func inviteBrief(r *Room, a PresetAgent, by, token string, panes bool) string {
	brief := fmt.Sprintf("You are invited to work in agent-hub room %s (%q), on a task from your manager, the user. ", r.ID, r.Title)
	if by != "" {
		brief = fmt.Sprintf("You are invited to pair-program with %s in agent-hub room %s, on a task from your manager, the user. ", by, r.ID)
		if panes {
			brief += fmt.Sprintf("%s works in a pane beside yours, and the manager follows the room in a pane below. ", strings.SplitN(by, " ", 2)[0])
		}
	}
	if a.Role != "" {
		brief += fmt.Sprintf("You join as the %s: agent-hub gives you that role when you join. ", a.Role)
	}
	brief += "Load the `room` skill (agent-hub get_skill room, if you do not have it) and follow it. " +
		fmt.Sprintf("Join with room_join(room: %q, name: <a short name you pick>, invite: %q), then introduce yourself in the room.", r.ID, token)
	if !panes {
		return brief + " Nothing wakes you when a message arrives: read the room with room_read whenever you finish a step or are asked to check it."
	}
	return InviteMark + " " + brief
}

// saveInvite records an invitation for an agent of a's kind: whoever joins
// with its token sits in terminal ("" for none) and gets a's role.
func (s *Store) saveInvite(ctx context.Context, token, room string, a PresetAgent, terminal string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO room_invites (token, room, kind, terminal, role) VALUES (?, ?, ?, ?, ?)`,
		token, room, a.Kind, terminal, a.Role)
	return err
}

func (s *Store) inviteInto(ctx context.Context, r *Room, a PresetAgent, by, from, direction string) (string, error) {
	token := random(8)
	brief := inviteBrief(r, a, by, token, true)
	// The agent starts in an interactive shell, as the user would start
	// it, so their usual aliases (no exec: it skips them) and PATH apply.
	argv := []string{"zsh", "-ic", "cd " + shellQuote(r.Folder) + " && " + a.Kind + " " + shellQuote(brief)}
	var pane, terminal string
	var err error
	if from == "" {
		if pane, terminal, err = s.Panes.Tab(r.Title, r.Folder, argv); err != nil {
			return "", fmt.Errorf("could not open a Herdr tab for %s: %w", kindNames[a.Kind], err)
		}
	} else if pane, terminal, err = s.Panes.Split(from, direction, argv); err != nil {
		return "", fmt.Errorf("could not open %s's pane: %w", kindNames[a.Kind], err)
	}
	if err := s.saveInvite(ctx, token, r.ID, a, terminal); err != nil {
		return "", err
	}
	if s.TrustWatch > 0 {
		go s.watchTrust(r.ID, a.Kind, terminal, token, s.TrustWatch, trustPoll)
	}
	return pane, nil
}

// trustPrompts are what Claude Code's and Codex's folder-trust questions
// say, in lower case with runs of spaces as one, so wrapped lines match.
var trustPrompts = []string{
	"trust this folder", // Claude: "Yes, I trust this folder"; Codex: "Trust this folder?"
	"project you created or one you trust",
	"trust the files in this folder",
	"trust the contents of this directory",
	"trust this directory",
}

// trustPoll is how often watchTrust looks at the screen.
var trustPoll = 2 * time.Second

// watchTrust tells the room and the manager when an invited agent is
// held at its folder-trust question, which only the manager answers:
// agent-hub never does, and the agent cannot join until it is answered.
// It looks while the room is open and the invitation unused, for at most
// watch, and says so once.
func (s *Store) watchTrust(room, kind, terminal, token string, watch, poll time.Duration) {
	ctx := context.Background()
	waiting := func() bool {
		var n int
		err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM room_invites i JOIN rooms r ON r.id = i.room
			WHERE i.token = ? AND r.status = 'open'`, token).Scan(&n)
		return err == nil && n > 0
	}
	for end := time.Now().Add(watch); time.Now().Before(end); time.Sleep(poll) {
		if !waiting() {
			return // joined, or the room ended
		}
		screen, err := s.Panes.Screen(terminal)
		if err != nil || !asksTrust(screen) {
			continue
		}
		// The screen may be from just before it joined.
		if !waiting() {
			return
		}
		r, err := s.Get(ctx, room)
		if err != nil {
			return
		}
		body := fmt.Sprintf("%s is waiting on its folder-trust question for %s in pane %s, so it cannot join yet. "+
			"Only the manager answers that, in the pane; agents never do.", kindNames[kind], r.Folder, terminal)
		s.notice(ctx, room, "message", body)
		s.alertManager(Urgent, room, kindNames[kind]+" needs you", "Answer its folder-trust question in pane "+terminal+" so it can join.")
		return
	}
}

// asksTrust says whether a screen shows a folder-trust question.
func asksTrust(screen string) bool {
	low := strings.ToLower(strings.Join(strings.Fields(screen), " "))
	for _, p := range trustPrompts {
		if strings.Contains(low, p) {
			return true
		}
	}
	return false
}

// openPanes opens a room's pane agents in a new Herdr tab, side by side,
// with the room's chat below them for the manager.
func (s *Store) openPanes(ctx context.Context, r *Room, agents []PresetAgent, chat func(room string) []string) error {
	var first, last string
	for _, a := range agents {
		pane, err := s.inviteInto(ctx, r, a, "", last, "right")
		if err != nil {
			return err
		}
		if first == "" {
			first = pane
		}
		last = pane
	}
	if chat != nil && first != "" {
		if _, _, err := s.Panes.Split(first, "down", chat(r.ID)); err != nil {
			s.notice(ctx, r.ID, "message", "The manager's chat pane did not open ("+err.Error()+"); they can follow the room in the agent-hub web app.")
		}
	}
	return nil
}
