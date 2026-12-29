package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Connecting the agents: on its first start on a machine, agent-hub adds
// itself as an MCP server to Claude Code and Codex, so a new install works
// without editing their configs by hand. Each agent is handled once: when
// agent-hub is already there, or after it adds itself, that is recorded,
// and it is never added again, so removing it from an agent sticks.

// Connection is what Connect did for one agent.
type Connection struct {
	Agent  string `json:"agent"`
	Result string `json:"result"` // added, present, absent (agent not installed), done (handled before), failed
	Detail string `json:"detail,omitempty"`
}

// Claude runs the claude CLI; tests replace it. It returns the combined output.
var Claude = func(ctx context.Context, args ...string) ([]byte, error) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		for _, p := range []string{filepath.Join(os.Getenv("HOME"), ".local", "bin", "claude"), "/opt/homebrew/bin/claude", "/usr/local/bin/claude"} {
			if st, e := os.Stat(p); e == nil && !st.IsDir() {
				bin, err = p, nil
				break
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("the claude command was not found")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, bin, args...).CombinedOutput()
}

// Connect adds agent-hub at url (http://127.0.0.1:7788/mcp) to the agents
// that do not have it yet and have never been connected before.
func (s *Store) Connect(ctx context.Context, url string) []Connection {
	return []Connection{
		s.connectOnce(ctx, "claude", func() Connection { return s.connectClaude(ctx, url) }),
		s.connectOnce(ctx, "codex", func() Connection { return s.connectCodex(url) }),
	}
}

func (s *Store) connectOnce(ctx context.Context, agent string, do func() Connection) Connection {
	var done bool
	s.load(ctx, "connect", agent, &done)
	if done {
		return Connection{Agent: agent, Result: "done"}
	}
	c := do()
	c.Agent = agent
	// Only a settled outcome is recorded: an agent installed later, or a
	// failed attempt, is tried again on the next start.
	if c.Result == "added" || c.Result == "present" {
		if err := s.save(ctx, "connect", agent, true); err != nil {
			c.Detail = strings.TrimSpace(c.Detail + " (not recorded: " + err.Error() + ")")
		}
	}
	return c
}

// connectClaude reads ~/.claude.json only to see whether agent-hub is
// there; adding goes through `claude mcp add`, since Claude Code itself
// rewrites that file while it runs.
func (s *Store) connectClaude(ctx context.Context, url string) Connection {
	b, err := os.ReadFile(filepath.Join(s.home, ".claude.json"))
	if os.IsNotExist(err) {
		if !installed(filepath.Join(s.home, ".claude")) {
			return Connection{Result: "absent"}
		}
	} else if err != nil {
		return Connection{Result: "failed", Detail: err.Error()}
	} else {
		var doc struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(b, &doc); err != nil {
			return Connection{Result: "failed", Detail: "~/.claude.json is not valid JSON, so agent-hub left it alone"}
		}
		if _, ok := doc.MCPServers["agent-hub"]; ok {
			return Connection{Result: "present"}
		}
	}
	out, err := Claude(ctx, "mcp", "add", "--transport", "http", "--scope", "user", "agent-hub", url)
	if err != nil {
		return Connection{Result: "failed", Detail: strings.TrimSpace(err.Error() + " " + string(out))}
	}
	return Connection{Result: "added"}
}

var keyedServers = regexp.MustCompile(`(?m)^\s*("mcp_servers"|'mcp_servers'|mcp_servers)\s*[.=]`)

// codexHas says whether a Codex config already names agent-hub as an MCP
// server, however the TOML spells it.
func codexHas(doc map[string]any) bool {
	servers, _ := doc["mcp_servers"].(map[string]any)
	_, ok := servers["agent-hub"]
	return ok
}

// connectCodex adds agent-hub's entry to ~/.codex/config.toml. A symlinked
// config is edited where it points. The original is kept as a backup that
// never replaces an older one, the result must still parse as TOML, and it
// is written by rename, so the file is never left broken or half written.
func (s *Store) connectCodex(url string) Connection {
	dir := filepath.Join(s.home, ".codex")
	if !installed(dir) {
		return Connection{Result: "absent"}
	}
	path := filepath.Join(dir, "config.toml")
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	} else if _, lerr := os.Lstat(path); !os.IsNotExist(lerr) {
		// Something is there that does not resolve: a dangling symlink.
		return Connection{Result: "failed", Detail: "config.toml is a link to a file that does not exist; agent-hub left it alone"}
	}
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return Connection{Result: "failed", Detail: err.Error()}
	}
	var doc map[string]any
	if _, err := toml.Decode(string(old), &doc); err != nil {
		return Connection{Result: "failed", Detail: "config.toml does not parse, so agent-hub left it alone: " + err.Error()}
	}
	if codexHas(doc) {
		return Connection{Result: "present"}
	}
	// A table defined inline or by dotted keys cannot take a [header]
	// later; TOML parsers differ on it, Codex's is strict, so leave it be.
	if keyedServers.Match(old) {
		return Connection{Result: "failed", Detail: "config.toml defines mcp_servers inline or with dotted keys; add agent-hub there by hand"}
	}
	var buf bytes.Buffer
	buf.Write(old)
	if len(old) > 0 && !bytes.HasSuffix(old, []byte("\n")) {
		buf.WriteByte('\n')
	}
	if len(old) > 0 {
		buf.WriteByte('\n')
	}
	fmt.Fprintf(&buf, "# Added by agent-hub. The header tells it the folder Codex works in.\n[mcp_servers.agent-hub]\nurl = %q\nenv_http_headers = { \"X-Agent-Hub-Cwd\" = \"PWD\" }\n", url)
	var check map[string]any
	if _, err := toml.Decode(buf.String(), &check); err != nil || !codexHas(check) {
		return Connection{Result: "failed", Detail: "adding agent-hub would not leave valid TOML (an inline mcp_servers table?); add it by hand"}
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
		if err := backupOnce(path, old, mode); err != nil {
			return Connection{Result: "failed", Detail: "backing up config.toml: " + err.Error()}
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config.toml.agent-hub-*")
	if err != nil {
		return Connection{Result: "failed", Detail: err.Error()}
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return Connection{Result: "failed", Detail: err.Error()}
	}
	if err := errorsJoin(tmp.Chmod(mode), tmp.Sync(), tmp.Close()); err != nil {
		return Connection{Result: "failed", Detail: err.Error()}
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return Connection{Result: "failed", Detail: err.Error()}
	}
	return Connection{Result: "added"}
}

// backupOnce writes data beside path as <path>.agent-hub-backup, or with a
// number added when that name is taken: an existing backup is never replaced.
func backupOnce(path string, data []byte, mode os.FileMode) error {
	for i := 0; i < 100; i++ {
		name := path + ".agent-hub-backup"
		if i > 0 {
			name = fmt.Sprintf("%s.agent-hub-backup-%d", path, i)
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			return err
		}
		return errorsJoin(f.Sync(), f.Close())
	}
	return fmt.Errorf("too many backups beside %s", path)
}

func errorsJoin(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// ownFiles are what agent-hub itself writes into an agent's folder.
var ownFiles = map[string]bool{
	"settings.json": true, "settings.json.agent-hub-backup": true,
	"hooks.json": true, "hooks.json.agent-hub-backup": true, "rules": true,
	"config.toml.agent-hub-backup": true,
}

// installed says whether the agent has used its folder: holding only what
// agent-hub wrote there (hooks, rules) does not count.
func installed(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !ownFiles[e.Name()] && !strings.HasPrefix(e.Name(), ".") {
			return true
		}
	}
	return false
}
