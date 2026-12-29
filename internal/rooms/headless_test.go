package rooms

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAgent stands in for claude -p: it prints a session id and a reply,
// then sleeps for as long as the test says, so turns can be caught running.
type fakeAgent struct {
	mu    sync.Mutex
	turns []TurnSpec
	sleep string
}

func (f *fakeAgent) command(ctx context.Context, t TurnSpec) (*exec.Cmd, error) {
	f.mu.Lock()
	f.turns = append(f.turns, t)
	sleep := f.sleep
	f.mu.Unlock()
	script := `echo '{"type":"system","subtype":"init","session_id":"sess-1"}'
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"On it."},{"type":"tool_use","name":"mcp__agent-hub__room_read","input":{"room":"r"}}]}}'
sleep ` + sleep + `
echo '{"type":"result","result":"Done.","total_cost_usd":0.5,"usage":{"input_tokens":100,"cache_read_input_tokens":900,"output_tokens":20},"session_id":"sess-1"}'`
	return exec.CommandContext(ctx, "sh", "-c", script), nil
}

func (f *fakeAgent) seen() []TurnSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]TurnSpec(nil), f.turns...)
}

func (f *fakeAgent) setSleep(s string) {
	f.mu.Lock()
	f.sleep = s
	f.mu.Unlock()
}

func headlessStore(t *testing.T) (*Store, *Runner, *fakeAgent, context.Context) {
	s := newStore(t)
	s.Roles = fakeRoles{"reviewer": "Review everything."}
	r := NewRunner(s)
	f := &fakeAgent{sleep: "0"}
	r.Command = f.command
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.Run(ctx, 20*time.Millisecond)
	return s, r, f, ctx
}

func memberOf(t *testing.T, s *Store, room, name string) Member {
	t.Helper()
	m, err := s.anyMember(context.Background(), room, name)
	if err != nil {
		t.Fatal(err)
	}
	return *m
}

func TestHeadlessMemberRunsTurns(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	id := headlessRoom(t, s)

	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "reviewer", "", "", ""); err != nil {
		t.Fatal(err)
	}
	// The first turn starts on its own, with the introduction, and the
	// session it reports is kept.
	eventually(t, "first turn done", func() bool {
		m := memberOf(t, s, id, "Kestrel")
		return turnsOf(m) == 1 && !runningOf(m)
	})
	first := f.seen()[0]
	if first.Session != "" || first.Access != "read" || !strings.Contains(first.Prompt, "do not call room_join") ||
		!strings.Contains(first.Prompt, "role reviewer") || first.Folder != memberRoom(t, s, id).Folder {
		t.Fatalf("first turn %+v", first)
	}
	if m := memberOf(t, s, id, "Kestrel"); !m.Headless || m.Role != "reviewer" || m.Access != "read" || m.LastError != "" {
		t.Fatalf("member %+v", m)
	}

	// A message for it resumes its session; one to someone else does not.
	s.Post(ctx, id, "Otter", []string{"Lark"}, "", "not for Kestrel")
	time.Sleep(100 * time.Millisecond)
	if n := len(f.seen()); n != 1 {
		t.Fatalf("%d turns after a message to Lark", n)
	}
	s.Post(ctx, id, "Otter", []string{"Kestrel"}, "", "review please")
	eventually(t, "second turn", func() bool { return len(f.seen()) == 2 })
	second := f.seen()[1]
	if second.Session != "sess-1" || !strings.Contains(second.Prompt, "new message from Otter") || !strings.Contains(second.Prompt, "not for Kestrel") || !strings.Contains(second.Prompt, "review please") {
		t.Fatalf("second turn %+v", second)
	}

	// The log has what it did.
	eventually(t, "second turn done", func() bool { return turnsOf(memberOf(t, s, id, "Kestrel")) == 2 })
	log, err := s.Log(ctx, id, "Kestrel", 0)
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, e := range log.Entries {
		types = append(types, e.Type)
	}
	if got := strings.Join(types, ","); got != "turn,text,tool,result,turn,text,tool,result" {
		t.Fatalf("log %s: %+v", got, log.Entries)
	}
	if later, _ := s.Log(ctx, id, "Kestrel", log.Next); len(later.Entries) != 0 {
		t.Fatalf("after next: %+v", later.Entries)
	}

	// Stop ends the running turn and it stays; exit takes it out; rejoin
	// brings it back with its session.
	f.setSleep("30")
	s.Post(ctx, id, "Otter", []string{"Kestrel"}, "", "a long one")
	eventually(t, "long turn running", func() bool { return r.Running(id, "Kestrel") })
	if m := memberOf(t, s, id, "Kestrel"); !runningOf(m) || m.State != "working" {
		t.Fatalf("running member %+v", m)
	}
	if err := s.StopTurn(ctx, id, "Kestrel"); err != nil {
		t.Fatal(err)
	}
	stopped := func() bool {
		log, _ := s.Log(ctx, id, "Kestrel", 0)
		for _, e := range log.Entries {
			if e.Type == "text" && e.Text == "Stopped by the manager." {
				return true
			}
		}
		return false
	}
	for i := 0; i < 400; i++ {
		if m := memberOf(t, s, id, "Kestrel"); !runningOf(m) && stopped() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// A stop is the manager's doing: logged, not shown as an error.
	if m := memberOf(t, s, id, "Kestrel"); runningOf(m) || !stopped() || m.LastError != "" {
		log, _ := s.Log(ctx, id, "Kestrel", 0)
		t.Fatalf("not stopped: %+v\nlog %+v\nturns %d", m, log.Entries, len(f.seen()))
	}
	if !memberOf(t, s, id, "Kestrel").In() {
		t.Fatal("stop took it out of the room")
	}
	f.setSleep("0")
	if err := s.ExitHeadless(ctx, id, "Kestrel", ""); err != nil {
		t.Fatal(err)
	}
	if memberOf(t, s, id, "Kestrel").In() {
		t.Fatal("still in after exit")
	}
	n := len(f.seen())
	s.Post(ctx, id, "Otter", nil, "", "everyone, but Kestrel is out")
	time.Sleep(100 * time.Millisecond)
	if len(f.seen()) != n {
		t.Fatal("a member that left ran a turn")
	}
	if err := s.RejoinHeadless(ctx, id, "Kestrel"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "rejoin turn", func() bool { return len(f.seen()) == n+1 })
	if back := f.seen()[n]; back.Session != "sess-1" || !strings.Contains(back.Prompt, "you are back in the room") {
		t.Fatalf("rejoin turn %+v", back)
	}
}

func TestHeadlessChecks(t *testing.T) {
	s, _, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	for _, tc := range []struct{ name, kind, role, access, model, why string }{
		{"Otter", "claude", "", "", "", "name taken"},
		{"Kite", "gemini", "", "", "", "kind"},
		{"Kite", "claude", "", "root", "", "access"},
		{"Kite", "claude", "nobody", "", "", "role"},
		{"Kite", "claude", "", "", "--dangerously-skip-permissions", "model as a flag"},
		{"Kite", "claude", "", "", "a b", "model with a space"},
		{"Kite", "claude", "", "", "opus-5.6", "unknown model"},
	} {
		if _, err := s.AddHeadless(ctx, id, tc.name, tc.kind, tc.role, tc.access, tc.model, ""); err == nil {
			t.Fatalf("%s: accepted", tc.why)
		}
	}
	// Pane members are not run, stopped or rejoined as headless ones.
	if err := s.StopTurn(ctx, id, "Lark"); err == nil {
		t.Fatal("stopped a pane member")
	}
	if !strings.Contains(memberRoom(t, s, id).JoinPrompt, "room_join") {
		t.Fatal("no join prompt")
	}
}

// Ending a room ends its turns.
func TestArchiveStopsHeadlessTurns(t *testing.T) {
	models.Lock()
	old, at := models.codex, models.at
	models.codex, models.at = []string{"gpt-6"}, time.Now()
	models.Unlock()
	t.Cleanup(func() { models.Lock(); models.codex, models.at = old, at; models.Unlock() })
	s, r, f, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	f.setSleep("30")
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "codex", "", "write", "gpt-6", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "running", func() bool { return r.Running(id, "Kestrel") && len(f.seen()) == 1 })
	if spec := f.seen()[0]; spec.Kind != "codex" || spec.Access != "write" || spec.Model != "gpt-6" {
		t.Fatalf("spec %+v", spec)
	}
	if err := s.Archive(ctx, id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "stopped", func() bool { return !r.Running(id, "Kestrel") })
}

func memberRoom(t *testing.T, s *Store, id string) *Room {
	t.Helper()
	r, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAgentCommand(t *testing.T) {
	ctx := context.Background()
	claude, _ := agentCommand(ctx, TurnSpec{Kind: "claude", Session: "s1", Access: "read", Model: "opus", Prompt: "hi"})
	args := strings.Join(claude.Args[1:], " ")
	if !strings.Contains(args, "-p hi") || !strings.Contains(args, "--resume s1") || !strings.Contains(args, "--model opus") ||
		strings.Contains(args, "acceptEdits") || strings.Contains(args, "skip-permissions") {
		t.Fatalf("claude read: %s", args)
	}
	wcmd, _ := agentCommand(ctx, TurnSpec{Kind: "claude", Access: "write", Prompt: "hi"})
	write := strings.Join(wcmd.Args, " ")
	if !strings.Contains(write, "acceptEdits") || !strings.Contains(write, " Edit ") {
		t.Fatalf("claude write: %s", write)
	}
	for access, cmd := range map[string]*exec.Cmd{"read": claude, "write": wcmd} {
		i := slices.Index(cmd.Args, "--allowedTools")
		if i < 0 || !slices.Contains(cmd.Args[i+1:], "WebSearch") || !slices.Contains(cmd.Args[i+1:], "WebFetch") {
			t.Errorf("claude %s missing allowed web tools: %v", access, cmd.Args)
		}
	}

	// Only the turn gets --search. Stub the separate MCP lookup so this
	// test never needs a local Codex installation or its configuration.
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	const disabled = "--disable plugins --disable apps --disable computer_use --disable browser_use --disable hooks"
	stub := `#!/bin/sh
[ "$*" = "` + disabled + ` mcp list --json" ] || exit 1
echo '[{"name":"agent-hub"},{"name":"other"}]'
`
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	ccmd, err := agentCommand(ctx, TurnSpec{Kind: "codex", Session: "th", Access: "read", Prompt: "hi", MCP: "http://h/mcp/headless", Folder: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Fields("--search exec --json --skip-git-repo-check -s read-only " + disabled +
		` -c mcp_servers.agent-hub.url="http://h/mcp/headless" -c mcp_servers.other.enabled=false resume th hi`)
	if !slices.Equal(ccmd.Args[1:], want) {
		t.Fatalf("codex: %q, want %q", ccmd.Args[1:], want)
	}
	if strings.Contains(write, "trust") {
		t.Fatal("a turn must never save folder trust")
	}
}

func TestParseCodexLines(t *testing.T) {
	var session string
	var all []entry
	for _, l := range []string{
		`{"type":"thread.started","thread_id":"th-9"}`,
		`{"type":"item.completed","item":{"type":"mcp_tool_call","tool":"room_post","arguments":{"body":"x"},"error":null}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"DONE"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}`,
	} {
		all = append(all, parseLine("codex", []byte(l), &session)...)
	}
	if session != "th-9" || len(all) != 3 || all[0].Type != "tool" || all[1].Text != "DONE" || all[2].Type != "result" ||
		all[2].Tokens != 12 {
		t.Fatalf("%s %+v", session, all)
	}
}

// A turn cut short because agent-hub stops runs again once it is back.
func TestRestartRerunsAnInterruptedTurn(t *testing.T) {
	s := newStore(t)
	id := headlessRoom(t, s)
	f := &fakeAgent{sleep: "30"}
	first := NewRunner(s)
	first.Command = f.command
	ctx, stop := context.WithCancel(context.Background())
	go first.Run(ctx, 20*time.Millisecond)
	if _, err := s.AddHeadless(context.Background(), id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "session reported", func() bool {
		log, _ := s.Log(context.Background(), id, "Kestrel", 0)
		return first.Running(id, "Kestrel") && len(log.Entries) >= 3
	})
	stop()
	first.Wait(10 * time.Second)
	if first.Running(id, "Kestrel") {
		t.Fatal("Wait returned with the turn still running")
	}
	if m := memberOf(t, s, id, "Kestrel"); !strings.Contains(m.LastError, "restarted") {
		t.Fatalf("member %+v", m)
	}
	f.setSleep("0")
	second := NewRunner(s)
	second.Command = f.command
	ctx2, stop2 := context.WithCancel(context.Background())
	t.Cleanup(stop2)
	go second.Run(ctx2, 20*time.Millisecond)
	eventually(t, "rerun", func() bool { return len(f.seen()) == 2 })
	if again := f.seen()[1]; again.Session != "sess-1" || !strings.Contains(again.Prompt, "cut your last turn short") {
		t.Fatalf("rerun %+v", again)
	}
}

func turnsOf(m Member) int {
	if m.Turns == nil {
		return -1
	}
	return *m.Turns
}

func runningOf(m Member) bool { return m.Running != nil && *m.Running }

// headlessRoom is room() in a folder that exists, as headless turns need.
func headlessRoom(t *testing.T, s *Store) string {
	t.Helper()
	ctx := context.Background()
	r, err := s.Create(ctx, "Otter", "", "Build the thing", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []struct{ name, kind, term string }{{"Otter", "claude", "t1"}, {"Lark", "codex", "t2"}, {"Finch", "codex", "t3"}} {
		if _, err := s.Join(ctx, r.ID, m.name, m.kind, m.term); err != nil {
			t.Fatal(err)
		}
	}
	return r.ID
}

// Pip's review: a name in the room, even one that left, cannot be added
// again (it comes back with Rejoin), and a pane cannot join as a headless
// member's name.
func TestHeadlessNamesAreReserved(t *testing.T) {
	s, _, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Bee", "claude", "", "write", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.ExitHeadless(ctx, id, "Bee", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddHeadless(ctx, id, "bee", "claude", "reviewer", "read", "", ""); err == nil {
		t.Fatal("added a departed member's name again")
	}
	if _, err := s.Join(ctx, id, "Bee", "claude", "t77"); err == nil {
		t.Fatal("a pane joined as a headless member")
	}
	if err := s.RejoinHeadless(ctx, id, "Bee"); err != nil {
		t.Fatal(err)
	}
	if m := memberOf(t, s, id, "Bee"); m.Terminal != "" || m.Access != "write" {
		t.Fatalf("rejoined %+v", m)
	}
}

// Pip's review: no turn runs without a reason. A CLI that fails before it
// reports a session is not run again until there is a message for it.
func TestAFailedFirstTurnIsNotRetried(t *testing.T) {
	s := newStore(t)
	r := NewRunner(s)
	var n int
	var mu sync.Mutex
	r.Command = func(ctx context.Context, t TurnSpec) (*exec.Cmd, error) {
		mu.Lock()
		n++
		mu.Unlock()
		return exec.CommandContext(ctx, "sh", "-c", "echo broken >&2; exit 1"), nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.Run(ctx, 10*time.Millisecond)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed", func() bool { return memberOf(t, s, id, "Kestrel").LastError == "broken" })
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	got := n
	mu.Unlock()
	if got != 1 {
		t.Fatalf("%d turns for one reason", got)
	}
	s.Post(ctx, id, "Otter", []string{"Kestrel"}, "", "try again")
	eventually(t, "a message runs it", func() bool { mu.Lock(); defer mu.Unlock(); return n == 2 })
}

// Pip's review: never run anywhere but the room's folder.
func TestHeadlessNeedsTheRoomsFolder(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	room, err := s.Create(ctx, "manager", "", "Gone", "/no/such/folder")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddHeadless(ctx, room.ID, "Kestrel", "claude", "", "write", "", ""); err == nil {
		t.Fatal("added to a room whose folder does not exist")
	}
	// A folder that disappears after the add stops the turn before it starts.
	dir := t.TempDir() + "/work"
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	room, _ = s.Create(ctx, "manager", "", "Soon gone", dir)
	if _, err := s.AddHeadless(ctx, room.ID, "Kestrel", "claude", "", "write", "", ""); err != nil {
		t.Fatal(err)
	}
	os.Remove(dir)
	_ = r
	eventually(t, "refused", func() bool { return strings.Contains(memberOf(t, s, room.ID, "Kestrel").LastError, "does not exist") })
	if len(f.seen()) != 0 {
		t.Fatal("a turn ran without its folder")
	}
}

// Pip's review: stopping a turn ends every process of it, also one that
// ignores SIGTERM.
func TestStopKillsTheWholeTurn(t *testing.T) {
	s := newStore(t)
	r := NewRunner(s)
	marker := t.TempDir() + "/outlived"
	r.Command = func(ctx context.Context, _ TurnSpec) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "sh", "-c", `trap "" TERM; (trap "" TERM; sleep 4; touch `+marker+`) & wait`), nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.Run(ctx, 10*time.Millisecond)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "running", func() bool { return r.Running(id, "Kestrel") })
	time.Sleep(100 * time.Millisecond)
	s.StopTurn(ctx, id, "Kestrel")
	time.Sleep(5 * time.Second)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a process of the stopped turn outlived it")
	}
}

// Pip's review: running and turns are in a headless member's JSON even at
// their zero values, and not in a pane member's.
func TestHeadlessMemberJSON(t *testing.T) {
	s, _, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	r, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range r.Members {
		b, _ := json.Marshal(m)
		has := strings.Contains(string(b), `"running":`) && strings.Contains(string(b), `"turns":`)
		if has != (m.Name == "Kestrel") {
			t.Fatalf("%s: %s", m.Name, b)
		}
	}
}

// The read access of a headless Claude: only agent-hub's headless
// endpoint, no settings files, writes refused; no Claude session variables
// reach it.
func TestReadOnlyClaudeIsIsolated(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	cmd, err := agentCommand(context.Background(), TurnSpec{Kind: "claude", Access: "read", Prompt: "hi", MCP: "http://127.0.0.1:7788/mcp/headless", Folder: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(cmd.Args, "\x00")
	for _, want := range []string{"--setting-sources\x00\x00", "--strict-mcp-config", "/mcp/headless", "dontAsk", "--disallowedTools\x00Write", "mcp__agent-hub__room_post"} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %q in %q", want, args)
		}
	}
	for _, arg := range cmd.Args {
		if arg == "mcp__agent-hub" || arg == "Bash" || arg == "Edit" && !strings.Contains(args, "--disallowedTools\x00Write\x00Edit") {
			t.Fatalf("read access allows %q", arg)
		}
	}
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "CLAUDE") {
			t.Fatalf("passed on %s", kv)
		}
	}
}

// Pip's review: a tick's view of a member can be old by the time it starts
// the turn. A member that left in between gets no turn, and neither does
// one in a room archived in between.
func TestAStaleTickStartsNoTurn(t *testing.T) {
	for _, how := range []string{"exit", "archive"} {
		t.Run(how, func(t *testing.T) {
			s := newStore(t)
			r := NewRunner(s)
			f := &fakeAgent{}
			r.Command = f.command
			ctx := context.Background()
			id := headlessRoom(t, s)
			if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "write", "", ""); err != nil {
				t.Fatal(err)
			}
			var d due
			s.db.QueryRow(`SELECT m.room, m.name, m.kind, r.folder, m.joined_at FROM room_members m JOIN rooms r ON r.id = m.room
				WHERE m.room = ? AND m.name = 'Kestrel'`, id).Scan(&d.room, &d.name, &d.kind, &d.folder, &d.joinedAt)
			if how == "exit" {
				if err := s.ExitHeadless(ctx, id, "Kestrel", ""); err != nil {
					t.Fatal(err)
				}
			} else if err := s.Archive(ctx, id); err != nil {
				t.Fatal(err)
			}
			r.slots <- struct{}{}
			if r.start(ctx, d, "hi", 0) {
				t.Fatal("started a turn for a member that is out")
			}
			r.Wait(time.Second)
			if len(f.seen()) != 0 || r.Running(id, "Kestrel") {
				t.Fatal("a turn ran")
			}
		})
	}
}

// Adding an agent to an archived room opens it again, as any join does.
func TestAddingAnAgentReopensTheRoom(t *testing.T) {
	s, _, f, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if err := s.Archive(ctx, id); err != nil {
		t.Fatal(err)
	}
	r, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "open" {
		t.Fatalf("room is %s", r.Status)
	}
	// Its history ended with "stop working on it": the newest message must
	// say that no longer holds, or the new agent stops at once.
	var last string
	s.db.QueryRow(`SELECT body FROM room_messages WHERE room = ? ORDER BY id DESC LIMIT 1`, id).Scan(&last)
	if !strings.Contains(last, "open again") {
		t.Fatalf("last message %q", last)
	}
	eventually(t, "its first turn", func() bool { return len(f.seen()) == 1 })
}

// A task given with the agent reaches it in its first turn, without a
// second turn just for the message.
func TestAddWithATaskStartsOnIt(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", "Review the diff in main.go"); err != nil {
		t.Fatal(err)
	}
	var to, author string
	s.db.QueryRow(`SELECT to_whom, author FROM room_messages WHERE room = ? AND body = 'Review the diff in main.go'`, id).Scan(&to, &author)
	if to != "Kestrel" || author != "manager" {
		t.Fatalf("task to %q by %q", to, author)
	}
	eventually(t, "first turn done", func() bool { return turnsOf(memberOf(t, s, id, "Kestrel")) == 1 && !r.Running(id, "Kestrel") })
	if p := f.seen()[0].Prompt; !strings.Contains(p, "Review the diff in main.go") {
		t.Fatalf("the first prompt does not give the task:\n%s", p)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(f.seen()); n != 1 {
		t.Fatalf("%d turns", n)
	}
}

// What a headless member's turns used adds up on the member.
func TestHeadlessMemberCountsWhatItUses(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "first turn", func() bool { return turnsOf(memberOf(t, s, id, "Kestrel")) == 1 && !r.Running(id, "Kestrel") })
	s.Post(ctx, id, "Otter", []string{"Kestrel"}, "", "again")
	eventually(t, "second turn", func() bool { return turnsOf(memberOf(t, s, id, "Kestrel")) == 2 && !r.Running(id, "Kestrel") })
	m := memberOf(t, s, id, "Kestrel")
	if m.Cost == nil || *m.Cost != 1.0 || m.Tokens == nil || *m.Tokens != 2040 {
		t.Fatalf("cost %v tokens %v", m.Cost, m.Tokens)
	}
}

func stateOf(t *testing.T, s *Store, room, name string) string {
	t.Helper()
	r, err := s.Get(context.Background(), room)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range r.Members {
		if strings.EqualFold(m.Name, name) {
			return m.State
		}
	}
	return ""
}

func TestAMemberWaitingForASlotShowsAsQueued(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	f.setSleep("30")
	id := headlessRoom(t, s)
	names := []string{"Kestrel", "Wren", "Heron", "Moth"}
	for _, n := range names[:MaxTurns] {
		if _, err := s.AddHeadless(ctx, id, n, "claude", "", "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "every slot busy", func() bool {
		for _, n := range names[:MaxTurns] {
			if !r.Running(id, n) {
				return false
			}
		}
		return true
	})
	if _, err := s.AddHeadless(ctx, id, "Moth", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "Moth queued", func() bool { return stateOf(t, s, id, "Moth") == "queued" })
	if r.Running(id, "Moth") || stateOf(t, s, id, "Kestrel") != "working" {
		t.Fatalf("Moth running %v, Kestrel %q", r.Running(id, "Moth"), stateOf(t, s, id, "Kestrel"))
	}
	// A freed slot goes to it, and it is no longer queued.
	r.Stop(id, "Kestrel")
	// Running shows first; the queue is cleared when that tick ends.
	eventually(t, "Moth running", func() bool { return r.Running(id, "Moth") && !r.Queued(id, "Moth") })
	if st := stateOf(t, s, id, "Moth"); st != "working" {
		t.Fatalf("Moth %q", st)
	}
	r.StopRoom(id)
}

func TestDeleteRemovesOnlyAnArchivedRoom(t *testing.T) {
	s, r, _, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	other := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", "a task"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "first turn", func() bool { return turnsOf(memberOf(t, s, id, "Kestrel")) == 1 && !r.Running(id, "Kestrel") })
	title := "Build it"
	if _, err := s.SaveTask(ctx, id, "Otter", TaskInput{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, id); !errors.Is(err, ErrInvalid) {
		t.Fatalf("deleting an open room: %v", err)
	}
	if err := s.Archive(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted room still there: %v", err)
	}
	for _, table := range []string{"room_messages", "room_tasks", "room_turn_log", "room_invites", "room_members"} {
		var n int
		s.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE room = ?`, id).Scan(&n)
		if n != 0 {
			t.Fatalf("%d rows left in %s", n, table)
		}
	}
	// Other rooms keep everything.
	if r2, err := s.Get(ctx, other); err != nil || len(r2.Members) != 3 {
		t.Fatalf("other room: %v %+v", err, r2)
	}
	if err := s.Delete(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting it twice: %v", err)
	}
}

// A headless member's session id is only in the manager's room detail, and
// one that has left shows as stopping until the turn Exit cancelled ends.
func TestHeadlessSessionAndStopping(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "first turn done", func() bool { m := memberOf(t, s, id, "Kestrel"); return turnsOf(m) == 1 && !runningOf(m) })

	room := memberRoom(t, s, id)
	if m := room.Members[len(room.Members)-1]; m.Session != "" {
		t.Fatalf("session in the plain room: %q", m.Session)
	}
	if err := s.ShowSessions(ctx, room); err != nil {
		t.Fatal(err)
	}
	for _, m := range room.Members {
		if want := map[bool]string{true: "sess-1", false: ""}[m.Headless]; m.Session != want {
			t.Fatalf("%s session %q, want %q", m.Name, m.Session, want)
		}
	}

	f.setSleep("30")
	s.Post(ctx, id, "Otter", []string{"Kestrel"}, "", "again")
	eventually(t, "running", func() bool { return r.Running(id, "Kestrel") })
	if err := s.ExitHeadless(ctx, id, "Kestrel", ""); err != nil {
		t.Fatal(err)
	}
	if m := memberOf(t, s, id, "Kestrel"); m.In() {
		t.Fatal("still in after exit")
	}
	if r.Running(id, "Kestrel") {
		var got Member
		for _, m := range memberRoom(t, s, id).Members {
			if m.Name == "Kestrel" {
				got = m
			}
		}
		if got.State != "stopping" || !runningOf(got) {
			t.Fatalf("left while running: state %q running %v", got.State, runningOf(got))
		}
	}
	eventually(t, "stopped", func() bool { return !r.Running(id, "Kestrel") })
	for _, m := range memberRoom(t, s, id).Members {
		if m.Name == "Kestrel" && (m.State != "" || runningOf(m)) {
			t.Fatalf("after stopping: state %q running %v", m.State, runningOf(m))
		}
	}
}

func TestHeadlessReplyMustCatchUp(t *testing.T) {
	s, r, f, ctx := headlessStore(t)
	f.setSleep("2")
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "running", func() bool { return len(f.seen()) == 1 })
	if _, err := s.Post(ctx, id, "manager", nil, "", "Correction"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Post(ctx, id, "Kestrel", []string{"manager"}, "", "stale"); err == nil || !strings.Contains(err.Error(), "room_read") {
		t.Fatal(err)
	}
	if _, err := s.Read(ctx, id, "Kestrel"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Post(ctx, id, "Kestrel", []string{"manager"}, "", "updated"); err != nil {
		t.Fatal(err)
	}
	r.Stop(id, "Kestrel")
	r.Wait(4 * time.Second)
}
