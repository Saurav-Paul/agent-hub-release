package rooms

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/settings"
)

func testAsk(t *testing.T, model func(context.Context, string, string) (json.RawMessage, error)) (*Assistant, *Runner, *fakeAgent) {
	t.Helper()
	s := newStore(t)
	if _, err := s.db.Exec(settings.Schema); err != nil {
		t.Fatal(err)
	}
	runner := NewRunner(s)
	fake := &fakeAgent{sleep: "0"}
	runner.Command = fake.command
	a := s.EnableAssistant(t.TempDir(), settings.New(s.db, nil, t.TempDir()), model)
	a.installed = func(k string) bool { return k == "claude" }
	return a, runner, fake
}

func TestAssistantTurnAndLegacyDefaults(t *testing.T) {
	a, r, f := testAsk(t, nil)
	ctx := t.Context()
	v, err := a.View(ctx)
	if err != nil || v.Kind != "claude" || v.Model != "sonnet" || v.Room != nil {
		t.Fatal(v, err)
	}
	if err := a.prefs.SavePreference(ctx, "assistant-defaults", map[string]any{"model": "sonnet", "cap": 0}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Send(ctx, "Start a private conversation"); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	turns := f.seen()
	if len(turns) != 1 || turns[0].Check || turns[0].Model != "sonnet" || !strings.Contains(turns[0].Prompt, "private conversation") {
		t.Fatal(turns)
	}
	v, err = a.View(ctx)
	if err != nil || len(v.Messages) != 2 || v.Messages[1].Body != "Done." || v.Room.Members[0].Cost != nil || v.Room.Kind != "assistant" || v.Room.Members[0].Session != "sess-1" {
		t.Fatal(v, err)
	}
	if err = a.SaveDefaults(ctx, AssistantDefaults{"claude", "opus"}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Send(ctx, "Now"); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	turns = f.seen()
	if len(turns) != 2 || turns[1].Session != "sess-1" || turns[1].Model != "opus" || turns[1].Check {
		t.Fatal(turns)
	}
	if v, err = a.View(ctx); err != nil || v.Kind != "claude" || v.Model != "opus" {
		t.Fatal(v, err)
	}
}

func TestAssistantAvailabilityAndSwitch(t *testing.T) {
	ctx := t.Context()
	a, r, f := testAsk(t, nil)
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+"/bin:/usr/bin")
	// Limit discovery to the fixture even on machines with Homebrew agents.
	a.installed = func(k string) bool { p, err := exec.LookPath(k); return err == nil && filepath.Dir(p) == bin }
	install := func(k, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, k), []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	view := func(kind string, n int) *AssistantView {
		t.Helper()
		v, err := a.View(ctx)
		if err != nil || v.Kind != kind || len(v.Models) != n {
			t.Fatal(v, err)
		}
		return v
	}
	send := func(text string) {
		t.Helper()
		if _, err := a.Send(ctx, text); err != nil {
			t.Fatal(err)
		}
		r.tick(ctx)
		r.Wait(3 * time.Second)
	}
	if v := view("", 0); v.Notice == "" {
		t.Fatal(v)
	}
	if _, err := a.Send(ctx, "unavailable"); err == nil {
		t.Fatal("no installed CLI")
	}
	install("claude", "exit 1")
	view("claude", 1)
	if err := a.SaveDefaults(ctx, AssistantDefaults{"codex", ""}); err == nil {
		t.Fatal("missing agent saved")
	}
	send("first")
	if len(f.seen()) != 1 || f.seen()[0].Kind != "claude" {
		t.Fatal(f.seen())
	}
	models.Lock()
	old, at := models.codex, models.at
	models.codex = nil
	models.Unlock()
	t.Cleanup(func() { models.Lock(); models.codex, models.at = old, at; models.Unlock() })
	install("codex", `case "$*" in
	"debug models") echo '{"models":[{"slug":"large","visibility":"list"},{"slug":"small-mini","visibility":"list"}]}' ;;
	*"mcp list"*) echo '[{"name":"other"},{"name":"agent-hub"}]' ;;
	*) echo "$*" >> calls
	echo '{"type":"thread.started","thread_id":"codex-session"}'
	echo '{"type":"item.completed","item":{"type":"agent_message","text":"Interim"}}'
	echo '{"type":"item.completed","item":{"type":"agent_message","text":"Final reply"}}'
	echo '{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":10}}' ;;
	esac`)
	view("claude", 2)
	if err := a.SaveDefaults(ctx, AssistantDefaults{"codex", "opus"}); err == nil {
		t.Fatal("cross-provider model accepted")
	}
	if err := a.SaveDefaults(ctx, AssistantDefaults{"codex", "large"}); err != nil {
		t.Fatal(err)
	}
	if v := view("codex", 2); v.Model != "large" || v.Room.Members[0].Session != "" {
		t.Fatal(v)
	}
	if err := os.Remove(filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	r.Command = agentCommand
	r.MCP = "http://localhost/mcp/headless"
	send("second")
	v := view("codex", 1)
	if len(v.Messages) != 4 || v.Messages[3].Body != "Final reply" || v.Room.Members[0].Session != "codex-session" {
		t.Fatal(v.Messages, v.Room.Members)
	}
	calls := func() string {
		b, err := os.ReadFile(filepath.Join(a.folder, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	first := calls()
	for _, want := range []string{"-s read-only", "--disable shell_tool", "--disable unified_exec", "--disable hooks", "--ignore-user-config", "approval_policy=\"never\"", "mcp_servers.other={enabled=false", "mcp_servers.agent-hub.enabled_tools=", `tools.propose_action.approval_mode="approve"`, `tools.navigate.approval_mode="approve"`, `tools.call_tool.approval_mode="approve"`, `tools.find_messages.approval_mode="approve"`, "-m large", "first", "second"} {
		if !strings.Contains(first, want) {
			t.Fatalf("missing %s in %s", want, first)
		}
	}
	for _, bad := range []string{"--search", "--max-budget-usd", "resume sess-1", "room_post"} {
		if strings.Contains(first, bad) {
			t.Fatal(first)
		}
	}
	send("third")
	if !strings.Contains(calls(), "resume codex-session") {
		t.Fatal(calls())
	}
	a.clock = func() time.Time { return time.Now().Add(time.Hour) }
	a.compact(ctx)
	v = view("codex", 1)
	if last := v.Messages[len(v.Messages)-1]; last.Kind != "summary" || last.Body != "Final reply" || v.Room.Members[0].Session != "" {
		t.Fatal(v.Messages)
	}
	if !strings.Contains(calls(), "--ephemeral") || !strings.Contains(calls(), "-m small-mini") {
		t.Fatal(calls())
	}
	install("claude", "exit 1")
	if err := os.Remove(filepath.Join(bin, "codex")); err != nil {
		t.Fatal(err)
	}
	if v := view("claude", 1); v.Notice == "" || v.Model != "sonnet" {
		t.Fatal(v)
	}
	install("codex", "exit 1")
	if v := view("codex", 2); v.Model != "large" {
		t.Fatal(v)
	}
}

func TestAssistantCodexOnlyFirstUse(t *testing.T) {
	a, r, _ := testAsk(t, nil)
	ctx := t.Context()
	a.installed = func(k string) bool { return k == "codex" }
	seen := make(chan TurnSpec, 1)
	r.Command = func(ctx context.Context, spec TurnSpec) (*exec.Cmd, error) {
		seen <- spec
		return exec.CommandContext(ctx, "sh", "-c", `echo '{"type":"thread.started","thread_id":"thread"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"Hello"}}'`), nil
	}
	if _, err := a.Send(ctx, "Start with Codex"); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	select {
	case turn := <-seen:
		if turn.Kind != "codex" || turn.Model != "" || turn.Session != "" {
			t.Fatal(turn)
		}
	default:
		t.Fatal("no Codex turn")
	}
	a.installed = func(string) bool { return false }
	a.clock = func() time.Time { return time.Now().Add(time.Hour) }
	a.compact(ctx)
	v, err := a.View(ctx)
	if err != nil || len(v.Messages) != 3 || v.Messages[2].Kind != "summary" || !strings.Contains(v.Messages[2].Body, "Start with Codex") {
		t.Fatal(v, err)
	}
}

func TestAssistantCompact(t *testing.T) {
	ctx := t.Context()
	calls := 0
	a, r, f := testAsk(t, func(_ context.Context, prompt, schema string) (json.RawMessage, error) {
		calls++
		if !strings.Contains(prompt, "manager message") {
			t.Fatal(prompt)
		}
		return json.RawMessage(`{"summary":"Keep decision #58 and room-abc"}`), nil
	})
	m, err := a.Send(ctx, "manager message")
	if err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	at, _ := time.Parse(time.RFC3339Nano, m.CreatedAt)
	a.clock = func() time.Time { return at.Add(idleAfter - time.Second) }
	a.compact(ctx)
	if calls != 0 {
		t.Fatal("too early")
	}
	a.clock = func() time.Time { return at.Add(idleAfter) }
	a.compact(ctx)
	a.compact(ctx)
	v, err := a.View(ctx)
	if err != nil || calls != 1 || v.Room.Members[0].Session != "" || len(v.Messages) != 3 || v.Messages[2].Kind != "summary" {
		t.Fatal(calls, v, err)
	}
	if _, err = a.Send(ctx, "remember?"); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	turns := f.seen()
	if len(turns) != 2 || turns[1].Session != "" || !strings.Contains(turns[1].Prompt, "decision #58") || !strings.Contains(turns[1].Prompt, "Done.") || !strings.Contains(turns[1].Prompt, "remember?") {
		t.Fatal(turns)
	}
}

func TestAssistantSendDuringCompaction(t *testing.T) {
	ctx := t.Context()
	var a *Assistant
	var r *Runner
	var f *fakeAgent
	a, r, f = testAsk(t, func(_ context.Context, prompt, schema string) (json.RawMessage, error) {
		if _, err := a.Send(ctx, "late message"); err != nil {
			t.Fatal(err)
		}
		r.tick(ctx)
		if len(f.seen()) != 1 {
			t.Fatal("turn started before summary")
		}
		return json.RawMessage(`{"summary":"Keep the first decision"}`), nil
	})
	if _, err := a.Send(ctx, "Start"); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	a.clock = func() time.Time { return time.Now().Add(time.Hour) }
	a.compact(ctx)
	r.tick(ctx)
	r.Wait(3 * time.Second)
	turns := f.seen()
	if len(turns) != 2 || turns[1].Session != "" || !strings.Contains(turns[1].Prompt, "late message") || !strings.Contains(turns[1].Prompt, "Keep the first decision") {
		t.Fatal(turns)
	}
}

func TestAssistantPrivate(t *testing.T) {
	a, _, _ := testAsk(t, nil)
	ctx, s := t.Context(), a.s
	if err := MigrateSearch(s.db); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Send(ctx, "Confidential"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join(ctx, AssistantID, "Guest", "codex", ""); err == nil {
		t.Fatal("joined assistant")
	}
	if _, err := s.Member(ctx, AssistantID, AssistantName, "claude"); err == nil {
		t.Fatal("normal MCP could impersonate assistant")
	}
	if _, err := s.db.Exec("UPDATE rooms SET created_at='2001-01-01',updated_at='2001-01-01';UPDATE room_messages SET created_at='2001-01-01';UPDATE room_members SET joined_at='2001-01-01'"); err != nil {
		t.Fatal(err)
	}
	if l, err := s.List(ctx); err != nil || len(l) != 0 {
		t.Fatal(l, err)
	}
	if l, err := s.CleanupRooms(ctx); err != nil || len(l) != 0 {
		t.Fatal(l, err)
	}
	if d, err := s.Digest(ctx, time.Time{}); err != nil || len(d.Rooms) != 0 {
		t.Fatal(d, err)
	}
	if h, err := s.Search(ctx, "", "confidential", 10); err != nil || len(h) != 0 {
		t.Fatal(h, err)
	}
	for _, path := range []string{"/hooks", "/settings/general", "/settings/access", "/settings/storage", "/settings/alerts", "/settings/mac", "/settings/about"} {
		if !assistantRoute.MatchString(path) {
			t.Fatal(path)
		}
	}
	for _, path := range []string{"/settings/access/rotate", "/settings/access#key=test", "https://example.com", "//example.com", "/\\evil.com", "/api/rooms", "/digest?go=evil", "/rooms/../api", "/notes/%2f%2fother", "javascript:go()"} {
		if _, err := a.Navigate(ctx, path); err == nil {
			t.Fatal(path)
		}
	}
}

func TestAssistantToolApproval(t *testing.T) {
	a, r, _ := testAsk(t, nil)
	ctx := t.Context()
	if _, err := a.Send(ctx, "look up a count"); err != nil {
		t.Fatal(err)
	}
	r.tick(ctx)
	r.Wait(3 * time.Second)
	call := func() (string, int64, error) {
		return a.s.AskTool(ctx, AssistantID, AssistantName, "data", "rev", "count", map[string]any{"x": 5})
	}
	status, id, err := call()
	if err != nil || status != CallAsked {
		t.Fatal(status, err)
	}
	if err := a.DecideTool(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if err := a.DecideTool(ctx, id, false); err == nil {
		t.Fatal("stale approval succeeded")
	}
	if status, _, err := call(); err != nil || status != CallApproved {
		t.Fatal(status, err)
	}
	if status, _, err := call(); err != nil || status == CallApproved {
		t.Fatal(status, err)
	}
}
