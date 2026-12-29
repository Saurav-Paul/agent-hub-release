package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const hubURL = "http://127.0.0.1:7788/mcp"

// fakeClaude records calls and, like the real CLI, writes the entry.
func fakeClaude(t *testing.T, home string, fail bool) *[][]string {
	t.Helper()
	var calls [][]string
	old := Claude
	Claude = func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		if fail {
			return []byte("boom"), errors.New("exit status 1")
		}
		write(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"agent-hub":{"type":"http","url":"`+hubURL+`"}}}`)
		return nil, nil
	}
	t.Cleanup(func() { Claude = old })
	return &calls
}

func result(cs []Connection, agent string) string {
	for _, c := range cs {
		if c.Agent == agent {
			return c.Result
		}
	}
	return ""
}

func TestConnectAddsAgentHubOnceToBothAgents(t *testing.T) {
	s, home := newStore(t)
	ctx := context.Background()
	calls := fakeClaude(t, home, false)
	write(t, filepath.Join(home, ".claude.json"), `{"projects":{},"mcpServers":{"other":{}}}`)
	cfg := filepath.Join(home, ".codex", "config.toml")
	orig := "model = \"gpt-5\"\n\n[mcp_servers.other]\nurl = \"http://x\""
	write(t, cfg, orig)
	os.Chmod(cfg, 0o600)

	cs := s.Connect(ctx, hubURL)
	if result(cs, "claude") != "added" || result(cs, "codex") != "added" {
		t.Fatalf("first %+v", cs)
	}
	if len(*calls) != 1 || strings.Join((*calls)[0], " ") != "mcp add --transport http --scope user agent-hub "+hubURL {
		t.Fatalf("claude calls %v", *calls)
	}
	b, _ := os.ReadFile(cfg)
	if !strings.HasPrefix(string(b), orig+"\n\n") || !strings.Contains(string(b), "[mcp_servers.agent-hub]\nurl = \""+hubURL+"\"\nenv_http_headers = { \"X-Agent-Hub-Cwd\" = \"PWD\" }") {
		t.Fatalf("config.toml:\n%s", b)
	}
	if st, _ := os.Stat(cfg); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if bk, _ := os.ReadFile(cfg + ".agent-hub-backup"); string(bk) != orig {
		t.Fatalf("backup %q", bk)
	}

	// Removed by the user afterwards: never added back.
	write(t, cfg, orig)
	write(t, filepath.Join(home, ".claude.json"), `{}`)
	cs = s.Connect(ctx, hubURL)
	if result(cs, "claude") != "done" || result(cs, "codex") != "done" || len(*calls) != 1 {
		t.Fatalf("second %+v calls %d", cs, len(*calls))
	}
	if b, _ := os.ReadFile(cfg); string(b) != orig {
		t.Fatal("codex config changed again")
	}
}

func TestConnectLeavesConfiguredAgentsAlone(t *testing.T) {
	s, home := newStore(t)
	calls := fakeClaude(t, home, false)
	claudeJSON := `{"mcpServers":{"agent-hub":{"type":"http","url":"http://127.0.0.1:7788/mcp"}}}`
	write(t, filepath.Join(home, ".claude.json"), claudeJSON)
	cfg := filepath.Join(home, ".codex", "config.toml")
	orig := "[mcp_servers.\"agent-hub\"]\nurl = \"http://127.0.0.1:7788/mcp\"\n"
	write(t, cfg, orig)
	cs := s.Connect(context.Background(), hubURL)
	if result(cs, "claude") != "present" || result(cs, "codex") != "present" || len(*calls) != 0 {
		t.Fatalf("%+v calls %v", cs, *calls)
	}
	if b, _ := os.ReadFile(cfg); string(b) != orig {
		t.Fatal("codex config rewritten")
	}
	if _, err := os.Stat(cfg + ".agent-hub-backup"); err == nil {
		t.Fatal("backed up an untouched file")
	}
}

func TestConnectSkipsMissingAgentsAndRetriesFailures(t *testing.T) {
	s, home := newStore(t)
	ctx := context.Background()
	calls := fakeClaude(t, home, true)
	// Neither installed: nothing written, nothing recorded.
	if cs := s.Connect(ctx, hubURL); result(cs, "claude") != "absent" || result(cs, "codex") != "absent" || len(*calls) != 0 {
		t.Fatalf("absent %+v", cs)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); err == nil {
		t.Fatal("created ~/.codex")
	}
	// Folders holding only agent-hub's own hooks are not an install.
	write(t, filepath.Join(home, ".claude", "settings.json"), `{}`)
	write(t, filepath.Join(home, ".codex", "hooks.json"), `{}`)
	if cs := s.Connect(ctx, hubURL); result(cs, "claude") != "absent" || result(cs, "codex") != "absent" || len(*calls) != 0 {
		t.Fatalf("own files %+v", cs)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); err == nil {
		t.Fatal("wrote codex config for an agent that is not installed")
	}
	os.RemoveAll(filepath.Join(home, ".codex"))
	// Installed later, the CLI fails: reported, tried again next start.
	os.MkdirAll(filepath.Join(home, ".claude", "projects"), 0o755)
	if cs := s.Connect(ctx, hubURL); result(cs, "claude") != "failed" {
		t.Fatalf("failed %+v", cs)
	}
	if cs := s.Connect(ctx, hubURL); result(cs, "claude") != "failed" || len(*calls) != 2 {
		t.Fatalf("not retried %+v %d", cs, len(*calls))
	}
	// Broken JSON is left alone.
	write(t, filepath.Join(home, ".claude.json"), `{broken`)
	if cs := s.Connect(ctx, hubURL); result(cs, "claude") != "failed" || len(*calls) != 2 {
		t.Fatalf("broken %+v", cs)
	}
	// Codex installed with no config yet: a new file with only the entry.
	os.MkdirAll(filepath.Join(home, ".codex", "sessions"), 0o755)
	if cs := s.Connect(ctx, hubURL); result(cs, "codex") != "added" {
		t.Fatalf("codex %+v", cs)
	}
	b, _ := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if !strings.HasPrefix(string(b), "# Added by agent-hub") {
		t.Fatalf("new config %q", b)
	}
}

// Lark's review: other spellings count, broken or unextendable TOML is left
// alone, a symlink keeps pointing where it did, and backups are never replaced.
func TestConnectCodexIsCarefulWithItsConfig(t *testing.T) {
	cases := []struct {
		name, toml, want string
	}{
		{"inline under the table", "[mcp_servers]\nagent-hub = { url = \"http://127.0.0.1:7788/mcp\" }\n", "present"},
		{"dotted key", "mcp_servers.agent-hub.url = \"http://127.0.0.1:7788/mcp\"\n", "present"},
		{"quoted table", "[mcp_servers.'agent-hub']\nurl = \"x\"\n", "present"},
		{"broken", "[mcp_servers\nurl=", "failed"},
		{"inline table cannot grow", "mcp_servers = { other = { url = \"x\" } }\n", "failed"},
	}
	for _, c := range cases {
		s, home := newStore(t)
		fakeClaude(t, home, false)
		cfg := filepath.Join(home, ".codex", "config.toml")
		write(t, cfg, c.toml)
		if got := result(s.Connect(context.Background(), hubURL), "codex"); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		if b, _ := os.ReadFile(cfg); string(b) != c.toml {
			t.Errorf("%s: file changed:\n%s", c.name, b)
		}
	}

	s, home := newStore(t)
	fakeClaude(t, home, false)
	real := filepath.Join(home, "dotfiles", "codex.toml")
	write(t, real, "model = \"x\"\n")
	os.MkdirAll(filepath.Join(home, ".codex", "sessions"), 0o755)
	link := filepath.Join(home, ".codex", "config.toml")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	write(t, real+".agent-hub-backup", "older backup")
	if got := result(s.Connect(context.Background(), hubURL), "codex"); got != "added" {
		t.Fatalf("symlink: %s", got)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced by a file")
	}
	if b, _ := os.ReadFile(real); !strings.Contains(string(b), "[mcp_servers.agent-hub]") {
		t.Fatalf("target not edited: %s", b)
	}
	if b, _ := os.ReadFile(real + ".agent-hub-backup"); string(b) != "older backup" {
		t.Fatal("an existing backup was replaced")
	}
	if b, _ := os.ReadFile(real + ".agent-hub-backup-1"); string(b) != "model = \"x\"\n" {
		t.Fatalf("new backup %q", b)
	}
}

func TestConnectLeavesADanglingLinkAlone(t *testing.T) {
	s, home := newStore(t)
	fakeClaude(t, home, false)
	os.MkdirAll(filepath.Join(home, ".codex", "sessions"), 0o755)
	link := filepath.Join(home, ".codex", "config.toml")
	if err := os.Symlink(filepath.Join(home, "gone.toml"), link); err != nil {
		t.Fatal(err)
	}
	if got := result(s.Connect(context.Background(), hubURL), "codex"); got != "failed" {
		t.Fatalf("dangling: %s", got)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the dangling link was replaced")
	}
	if _, err := os.Stat(filepath.Join(home, "gone.toml")); err == nil {
		t.Fatal("created the link target")
	}
}
