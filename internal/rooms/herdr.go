package rooms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Herdr drives the Herdr desktop app: it finds the pane an agent's terminal
// is in, splits panes with new programs, and types into terminals.
type Herdr struct{}

type paneState struct {
	ready chan struct{}
	state string
}

// ShowPresence shares short-lived lookups between the web and terminal
// polls. Send and Gone still check the terminal directly. A slow hc must
// not hold up the whole conversation.
func (s *Store) ShowPresence(ctx context.Context, r *Room) {
	p, ok := s.Waker.(Presence)
	if !ok || r.Status != "open" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	pending := make(map[int]*paneState)
	for i, m := range r.Members {
		if !m.In() || m.Terminal == "" {
			continue
		}
		entry, loaded := s.states.LoadOrStore(m.Terminal, &paneState{ready: make(chan struct{})})
		state := entry.(*paneState)
		pending[i] = state
		if !loaded {
			go func() {
				state.state = p.State(m.Terminal)
				close(state.ready)
				time.AfterFunc(2*time.Second, func() { s.states.Delete(m.Terminal) })
			}()
		}
	}
	for i, state := range pending {
		select {
		case <-state.ready:
			r.Members[i].State = state.state
		case <-ctx.Done():
		}
	}
}

func herdrBin(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{filepath.Join(home, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin"} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s is not installed: pairing needs the Herdr desktop app", name)
}

func run(name string, args ...string) ([]byte, error) {
	bin, err := herdrBin(name)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, args...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return nil, fmt.Errorf("%s %s: %v: %s", name, args[0], err, strings.TrimSpace(stderr.String()+out.String()))
		}
	case <-time.After(20 * time.Second):
		cmd.Process.Kill()
		return nil, fmt.Errorf("%s %s: no answer; is the Herdr app open?", name, args[0])
	}
	// herdr-app reports failures as {"error": ...} with a zero exit.
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(out.Bytes(), &e) == nil && e.Error != "" {
		return nil, fmt.Errorf("%s %s: %s", name, args[0], e.Error)
	}
	return out.Bytes(), nil
}

type shown struct {
	Terminal string  `json:"terminal"`
	Pane     string  `json:"pane"`
	App      *string `json:"app"`
}

// window lists the terminals shown in the open Herdr window.
func window() ([]shown, error) {
	out, err := run("herdr-app", "ls")
	if err != nil {
		return nil, err
	}
	var ls struct {
		Spaces []struct {
			Tabs []struct {
				Terminals []shown `json:"terminals"`
			} `json:"tabs"`
		} `json:"spaces"`
	}
	if err := json.Unmarshal(out, &ls); err != nil {
		return nil, fmt.Errorf("herdr-app ls: %v", err)
	}
	var all []shown
	for _, s := range ls.Spaces {
		for _, t := range s.Tabs {
			all = append(all, t.Terminals...)
		}
	}
	return all, nil
}

// PaneOf finds the pane showing a terminal in the open Herdr window.
func (Herdr) PaneOf(terminal string) (string, error) {
	all, err := window()
	if err != nil {
		return "", err
	}
	for _, x := range all {
		if x.Terminal == terminal && x.Pane != "" {
			return x.Pane, nil
		}
	}
	return "", fmt.Errorf("terminal %s is not shown in the Herdr window", terminal)
}

// Running lists the terminals Herdr sees running an app (claude-code, codex).
func (Herdr) Running(app string) ([]string, error) {
	all, err := window()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, x := range all {
		if x.App != nil && *x.App == app {
			out = append(out, x.Terminal)
		}
	}
	return out, nil
}

// Screen is a terminal's screen and recent history.
func (Herdr) Screen(terminal string) (string, error) {
	out, err := run("hc", "read", terminal)
	return string(out), err
}

// Split opens argv in a new pane right of or below pane.
func (Herdr) Split(pane, direction string, argv []string) (newPane, terminal string, err error) {
	req, _ := json.Marshal(map[string]any{"direction": direction, "pane": pane, "argv": argv})
	out, err := run("herdr-app", "do", "pane.split", string(req))
	if err != nil {
		return "", "", err
	}
	var res struct {
		Pane     string `json:"pane"`
		Terminal string `json:"terminal"`
	}
	if err := json.Unmarshal(out, &res); err != nil || res.Terminal == "" {
		return "", "", errors.New("herdr-app pane.split: unexpected answer: " + strings.TrimSpace(string(out)))
	}
	return res.Pane, res.Terminal, nil
}

// Tab opens argv in a new tab of the selected space, shown at once.
func (h Herdr) Tab(name, folder string, argv []string) (pane, terminal string, err error) {
	req, _ := json.Marshal(map[string]any{"name": name, "folder": folder, "argv": argv})
	out, err := run("herdr-app", "do", "tab.new", string(req))
	if err != nil {
		return "", "", err
	}
	var res struct {
		Terminal string `json:"terminal"`
	}
	if err := json.Unmarshal(out, &res); err != nil || res.Terminal == "" {
		return "", "", errors.New("herdr-app tab.new: unexpected answer: " + strings.TrimSpace(string(out)))
	}
	// tab.new names the terminal; the pane is found the usual way. The
	// window can take a moment to show it.
	for i := 0; i < 20; i++ {
		if pane, err = h.PaneOf(res.Terminal); err == nil {
			return pane, res.Terminal, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", res.Terminal, err
}

// State is the agent's state in its pane: working, idle, done, blocked, or
// empty when Herdr cannot tell.
func (Herdr) State(terminal string) string {
	t, err := status(terminal)
	if err != nil || t.State != "live" {
		return ""
	}
	if t.Status == nil {
		return ""
	}
	if t.Status.State == "done" {
		return "idle"
	}
	return t.Status.State
}

type termStatus struct {
	State  string `json:"state"`
	Status *struct {
		State string `json:"state"`
	} `json:"status"`
}

func status(terminal string) (*termStatus, error) {
	out, err := run("hc", "get", terminal, "--json")
	if err != nil {
		return nil, err
	}
	var t termStatus
	if err := json.Unmarshal(out, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// Gone is true only when Herdr says the terminal no longer exists or its
// program has ended; when Herdr cannot be asked, it is not gone.
func (Herdr) Gone(terminal string) bool {
	t, err := status(terminal)
	if err != nil {
		return strings.Contains(err.Error(), "not_found")
	}
	return t.State != "live"
}

// ErrBusy means the agent is mid-turn or waiting on a prompt: typing into
// it then would interrupt, so its Stop hook delivers the messages instead.
var ErrBusy = errors.New("busy")

// Send types text into a terminal and presses enter, only when the agent in
// it is idle.
func (Herdr) Send(terminal, text string) error {
	t, err := status(terminal)
	if err != nil {
		return err
	}
	if t.State != "live" {
		return fmt.Errorf("terminal %s is %s", terminal, t.State)
	}
	if t.Status != nil && (t.Status.State == "working" || t.Status.State == "blocked") {
		return ErrBusy
	}
	_, err = run("hc", "send", terminal, text)
	return err
}

// Opened lists the live terminals launched for the room: the partner (its
// brief) and the chat (agent-hub room <id>).
func (Herdr) Opened(room string) ([]string, error) {
	out, err := run("hc", "ls", "--json")
	if err != nil {
		return nil, err
	}
	var ls struct {
		Terminals []struct {
			Address string   `json:"address"`
			State   string   `json:"state"`
			Argv    []string `json:"argv"`
		} `json:"terminals"`
	}
	if err := json.Unmarshal(out, &ls); err != nil {
		return nil, fmt.Errorf("hc ls: %v", err)
	}
	var found []string
	for _, t := range ls.Terminals {
		if t.State != "live" {
			continue
		}
		argv := t.Argv
		if len(argv) == 0 { // ls leaves it out; get has it
			b, err := run("hc", "get", t.Address, "--json")
			if err != nil {
				continue
			}
			var one struct {
				Argv []string `json:"argv"`
			}
			json.Unmarshal(b, &one)
			argv = one.Argv
		}
		if launchedFor(argv, room) {
			found = append(found, t.Address)
		}
	}
	return found, nil
}

// Close closes a terminal's pane, or ends its program when it has none.
func (h Herdr) Close(terminal string) error {
	pane, err := h.PaneOf(terminal)
	if err != nil {
		_, err = run("hc", "kill", terminal)
		return err
	}
	req, _ := json.Marshal(map[string]string{"pane": pane})
	_, err = run("herdr-app", "do", "pane.close", string(req))
	return err
}

// launchedFor says whether a command line is one StartPair launched for the
// room, not merely one that mentions it.
func launchedFor(argv []string, room string) bool {
	cmd := strings.Join(argv, " ")
	if !strings.Contains(cmd, room) {
		return false
	}
	// The partner's first prompt: the invitation, or the first model's brief.
	if strings.Contains(cmd, InviteMark) || strings.Contains(cmd, "You are pair-programming with") {
		return true
	}
	n := len(argv)
	return n >= 2 && argv[n-1] == room && contains(argv, "room") && strings.HasSuffix(argv[0], "agent-hub")
}
