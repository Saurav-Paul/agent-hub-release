package termhost

import "context"

// ForTest makes h start /bin/cat in place of an agent and accept any folder
// under home, so tests of other packages never start a real agent.
func (h *Host) ForTest(home string) {
	h.home = home
	h.Program = func(string) string { return "/bin/cat" }
}

// Kill stops h's tmux server, ending every terminal on it.
func (h *Host) Kill() { _, _ = h.tmux(context.Background(), "kill-server") }
