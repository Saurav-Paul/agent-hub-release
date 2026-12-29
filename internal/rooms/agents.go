package rooms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The manager's view of every coding agent running in a Herdr pane, room
// or not: what it shows, and a way to type to it. Only panes running
// Claude Code or Codex are reachable; a plain shell never is.

// PaneAgent is one agent the manager can open: running in a Herdr
// terminal, or a headless room member, which has no terminal. A headless
// member's session is its turn log (/api/rooms/{id}/agents/{name}/log);
// talking to it is a room message to it, and Stop ends its turn.
type PaneAgent struct {
	Terminal string    `json:"terminal,omitempty"`
	Headless bool      `json:"headless,omitempty"`
	Agent    string    `json:"agent"`  // claude or codex
	Status   string    `json:"status"` // working, done, idle, blocked, or empty when Herdr cannot tell; headless: working or idle
	Cwd      string    `json:"cwd"`
	Where    string    `json:"where"`
	Room     *PaneRoom `json:"room,omitempty"`
}

// PaneRoom is the open room a pane agent is a member of.
type PaneRoom struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Member string `json:"member"`
}

// ErrNotAgent is a terminal that is not a running coding agent.
var ErrNotAgent = errors.New("not a running Claude Code or Codex pane")

var paneAgentKinds = map[string]string{"claude-code": "claude", "codex": "codex"}

var terminalID = regexp.MustCompile(`^t[0-9a-z]+$`) // this Mac's panes only

// AgentKeys are the keys the manager may press in a pane: enough to answer
// an agent's menus and questions.
var AgentKeys = []string{"enter", "esc", "up", "down", "tab", "space", "1", "2", "3", "4", "5", "6", "7", "8", "9"}

// Agents lists every agent the manager can open: those in Herdr panes,
// then the headless members of open rooms. Without Herdr, the headless
// members still come.
func (s *Store) Agents(ctx context.Context) ([]PaneAgent, error) {
	agents, err := s.PaneAgents(ctx)
	if err != nil {
		agents = []PaneAgent{}
	}
	rows, qerr := s.db.QueryContext(ctx, `SELECT r.id, r.title, r.folder, m.name, m.kind FROM room_members m JOIN rooms r ON r.id = m.room
		WHERE r.kind!='assistant' AND m.mode = 'headless' AND m.left_at IS NULL AND r.status = 'open' ORDER BY r.updated_at DESC, m.name`)
	if qerr != nil {
		return nil, qerr
	}
	defer rows.Close()
	headless := 0
	for rows.Next() {
		var p PaneRoom
		var folder, kind string
		if rows.Scan(&p.ID, &p.Title, &folder, &p.Member, &kind) != nil {
			continue
		}
		status := "idle"
		if s.runner != nil && s.runner.Running(p.ID, p.Member) {
			status = "working"
		}
		room := p
		agents = append(agents, PaneAgent{Headless: true, Agent: kind, Status: status, Cwd: folder, Where: p.Title, Room: &room})
		headless++
	}
	if headless == 0 && err != nil {
		return nil, err // Herdr failed and there is nothing else to show
	}
	return agents, rows.Err()
}

// PaneAgents lists the coding agents running in Herdr panes.
func (s *Store) PaneAgents(ctx context.Context) ([]PaneAgent, error) {
	out, err := run("hc", "ls", "--json")
	if err != nil {
		return nil, err
	}
	var ls struct {
		Terminals []struct {
			Address, Agent, Cwd, State, Status, Where string
		} `json:"terminals"`
	}
	if err := json.Unmarshal(out, &ls); err != nil {
		return nil, fmt.Errorf("hc ls: %w", err)
	}
	rooms := s.paneRooms(ctx)
	agents := []PaneAgent{}
	for _, t := range ls.Terminals {
		kind, ok := paneAgentKinds[t.Agent]
		if !ok || t.State != "live" || !terminalID.MatchString(t.Address) {
			continue
		}
		agents = append(agents, PaneAgent{Terminal: t.Address, Agent: kind, Status: t.Status, Cwd: t.Cwd, Where: t.Where, Room: rooms[t.Address]})
	}
	return agents, nil
}

// paneRooms maps terminals to the open rooms whose pane members sit in them.
func (s *Store) paneRooms(ctx context.Context) map[string]*PaneRoom {
	out := map[string]*PaneRoom{}
	rows, err := s.db.QueryContext(ctx, `SELECT m.terminal, r.id, r.title, m.name FROM room_members m JOIN rooms r ON r.id = m.room
		WHERE m.terminal != '' AND m.left_at IS NULL AND m.mode != 'headless' AND r.status = 'open' ORDER BY r.updated_at`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		var p PaneRoom
		if rows.Scan(&t, &p.ID, &p.Title, &p.Member) == nil {
			out[t] = &p
		}
	}
	return out
}

// paneAgent checks a terminal is a running coding agent.
func (s *Store) paneAgent(ctx context.Context, terminal string) error {
	if !terminalID.MatchString(terminal) {
		return fmt.Errorf("%w: %q", ErrNotAgent, terminal)
	}
	agents, err := s.PaneAgents(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(agents, func(a PaneAgent) bool { return a.Terminal == terminal }) {
		return fmt.Errorf("%w: %s", ErrNotAgent, terminal)
	}
	return nil
}

// AgentScreen is what a pane agent shows: its screen and recent history.
func (s *Store) AgentScreen(ctx context.Context, terminal string) (string, error) {
	if err := s.paneAgent(ctx, terminal); err != nil {
		return "", err
	}
	out, err := run("hc", "read", terminal)
	return string(out), err
}

// AgentSend types text into a pane agent and presses enter.
func (s *Store) AgentSend(ctx context.Context, terminal, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("%w: empty message", ErrInvalid)
	}
	if err := s.paneAgent(ctx, terminal); err != nil {
		return err
	}
	_, err := run("hc", "send", terminal, text)
	return err
}

// AgentPress presses keys in a pane agent, from AgentKeys only.
func (s *Store) AgentPress(ctx context.Context, terminal string, keys []string) error {
	if len(keys) == 0 || len(keys) > 10 {
		return fmt.Errorf("%w: press 1 to 10 keys", ErrInvalid)
	}
	for _, k := range keys {
		if !slices.Contains(AgentKeys, k) {
			return fmt.Errorf("%w: key %q; use %s", ErrInvalid, k, strings.Join(AgentKeys, ", "))
		}
	}
	if err := s.paneAgent(ctx, terminal); err != nil {
		return err
	}
	_, err := run("hc", append([]string{"keys", terminal}, keys...)...)
	return err
}

// AgentInterrupt presses a pane agent's stop key.
func (s *Store) AgentInterrupt(ctx context.Context, terminal string) error {
	if err := s.paneAgent(ctx, terminal); err != nil {
		return err
	}
	_, err := run("hc", "interrupt", terminal)
	return err
}
