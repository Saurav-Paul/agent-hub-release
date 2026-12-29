package settings

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-hub/internal/storage"
)

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	home := t.TempDir()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db, nil, home), home
}

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const claudeSettings = `{
  "env": {
    "A": "1"
  },
  "permissions": {
    "defaultMode": "auto",
    "allow": [
      "Read(~/notes/**)"
    ]
  },
  "hooks": {
    "SessionStart": [
      {
        "matcher": "*",
        "hooks": [
          {
            "type": "command",
            "command": "notify.sh",
            "timeout": 10
          }
        ]
      }
    ],
    "Notification": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "beep"
          }
        ]
      }
    ]
  },
  "theme": "dark"
}
`

func TestImportAndShareHooks(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	cs := filepath.Join(home, ".claude", "settings.json")
	write(t, cs, claudeSettings)
	write(t, filepath.Join(home, ".codex", "hooks.json"), `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"notify.sh","timeout":10}]}]}}`)

	res, err := s.Import(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hooks, _ := s.Hooks(ctx)
	if res.Hooks != 1 || len(hooks) != 1 || !hooks[0].Claude || !hooks[0].Codex {
		t.Fatalf("imported %+v from %+v", hooks, res)
	}
	// Taking them over rewrote nothing visible: still one copy each.
	if n := strings.Count(read(t, cs), "notify.sh"); n != 1 {
		t.Fatalf("claude has %d copies:\n%s", n, read(t, cs))
	}

	if _, err := s.PutHook(ctx, Hook{Event: "Stop", Command: "say done", Claude: true, Codex: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutRule(ctx, Rule{Pattern: "git  status", Decision: "allow", Claude: true, Codex: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutRule(ctx, Rule{Pattern: "rm -rf", Decision: "deny", Claude: true, Codex: true}); err != nil {
		t.Fatal(err)
	}
	got := read(t, cs)
	for _, want := range []string{`"say done"`, `"Bash(git status:*)"`, `"Bash(rm -rf:*)"`, `"Read(~/notes/**)"`, `"beep"`, `"theme": "dark"`, `"defaultMode": "auto"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("claude settings lost or lack %s:\n%s", want, got)
		}
	}
	if strings.Index(got, `"env"`) > strings.Index(got, `"theme"`) {
		t.Fatalf("key order changed:\n%s", got)
	}
	if read(t, cs+".agent-hub-backup") != claudeSettings {
		t.Fatal("no backup of the original")
	}
	rules := read(t, filepath.Join(home, ".codex", "rules", "agent-hub.rules"))
	if !strings.Contains(rules, `prefix_rule(pattern=["git", "status"], decision="allow")`) || !strings.Contains(rules, `decision="forbidden"`) {
		t.Fatalf("codex rules:\n%s", rules)
	}
	if !strings.Contains(read(t, filepath.Join(home, ".codex", "hooks.json")), "say done") {
		t.Fatal("codex hook missing")
	}

	// Switching a hook off for Claude removes only that entry.
	hooks, _ = s.Hooks(ctx)
	for _, h := range hooks {
		if h.Command == "say done" {
			h.Claude = false
			s.PutHook(ctx, h)
		}
	}
	rs, _ := s.Rules(ctx)
	for _, r := range rs {
		s.DeleteRule(ctx, r.ID)
	}
	got = read(t, cs)
	if strings.Contains(got, "say done") || strings.Contains(got, "Bash(") || !strings.Contains(got, "notify.sh") || !strings.Contains(got, "Read(~/notes/**)") {
		t.Fatalf("after removal:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "rules", "agent-hub.rules")); !os.IsNotExist(err) {
		t.Fatal("empty rules file left behind")
	}
}

func TestBrokenSettingsAreLeftAlone(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	cs := filepath.Join(home, ".claude", "settings.json")
	write(t, cs, "{ not json")
	s.PutHook(ctx, Hook{Event: "Stop", Command: "x", Claude: true})
	if read(t, cs) != "{ not json" {
		t.Fatal("broken file rewritten")
	}
	if st := s.Status(); st[0].Error == "" {
		t.Fatal("no error reported")
	}
}

func TestApprovalsOffersGenericPrefixes(t *testing.T) {
	ctx := context.Background()
	s, home := newStore(t)
	write(t, filepath.Join(home, ".codex", "rules", "default.rules"), `prefix_rule(pattern=["gh", "pr", "view"], decision="allow")
prefix_rule(pattern=["git", "-C", "/home/x/repo", "push"], decision="allow")
prefix_rule(pattern=["/bin/zsh", "-lc", "make test"], decision="allow")
prefix_rule(pattern=["git", "push"], decision="allow")
prefix_rule(pattern=["kill", "3481"], decision="allow")
prefix_rule(pattern=["curl", "http://localhost:8141/x"], decision="allow")
`)
	s.PutRule(ctx, Rule{Pattern: "git push", Decision: "allow", Codex: true})
	if got := strings.Join(s.Approvals(ctx), "|"); got != "gh pr view" {
		t.Fatalf("approvals %q", got)
	}
}
