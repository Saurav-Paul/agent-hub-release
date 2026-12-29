package termhost

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-hub/internal/storage"
)

// newHost runs a host on a tmux server of its own, with cat standing in
// for the agents.
func newHost(t *testing.T) *Host {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h, err := New(db, nil, fmt.Sprintf("ah-test-%d-%d", os.Getpid(), time.Now().UnixNano()), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h.home = t.TempDir()
	h.Program = func(string) string { return "/bin/cat" }
	t.Cleanup(func() { _, _ = h.tmux(t.Context(), "kill-server") })
	return h
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 50; i++ {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal(what)
}

func TestOpenTypeReadClose(t *testing.T) {
	h := newHost(t)
	ctx := t.Context()
	term, err := h.Open(ctx, OpenAgent{Kind: "claude", Cwd: h.home, Room: "room-1", Member: "Otter"})
	if err != nil {
		t.Fatal(err)
	}
	if !ValidID(term.ID) || term.State != "live" || term.Room.Member != "Otter" || term.Title != filepath.Base(h.home) {
		t.Fatalf("terminal %+v", term)
	}
	// Text goes in literally: key names and tmux syntax are only text.
	if err := h.Send(ctx, term.ID, `hello é ✓ Enter ; kill-server "$HOME"`); err != nil {
		t.Fatal(err)
	}
	eventually(t, "typed text not shown", func() bool {
		s, _ := h.Screen(ctx, term.ID, 50)
		return strings.Count(s, `hello é ✓ Enter ; kill-server "$HOME"`) == 2 // typed, then echoed by cat
	})
	if err := h.Key(ctx, term.ID, "send-keys"); err == nil {
		t.Fatal("an unknown key was pressed")
	}
	if err := h.SetStatus(ctx, term.ID, "working"); err != nil {
		t.Fatal(err)
	}
	if err := h.SetStatus(ctx, term.ID, "sleeping"); err == nil {
		t.Fatal("an unknown status was set")
	}
	list, _ := h.List(ctx)
	if len(list) != 1 || list[0].Status != "working" {
		t.Fatalf("list %+v", list)
	}
	if err := h.Close(ctx, term.ID); err != nil {
		t.Fatal(err)
	}
	after, _ := h.Get(ctx, term.ID)
	if live, _ := h.live(ctx); after.State != "ended" || live[term.ID] {
		t.Fatalf("not ended: %+v", after)
	}
	if err := h.Input(ctx, term.ID, "x"); err != ErrEnded {
		t.Fatalf("typed into an ended terminal: %v", err)
	}
}

func TestOpenChecksKindAndFolder(t *testing.T) {
	h := newHost(t)
	ctx := t.Context()
	outside := t.TempDir() // not inside h.home
	for _, o := range []OpenAgent{
		{Kind: "bash", Cwd: h.home},
		{Kind: "claude", Cwd: "relative"},
		{Kind: "claude", Cwd: filepath.Join(h.home, "missing")},
		{Kind: "claude", Cwd: outside},
	} {
		if _, err := h.Open(ctx, o); err == nil {
			t.Errorf("opened %+v", o)
		}
	}
	// A link inside home that leads out of it is outside.
	link := filepath.Join(h.home, "out")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Open(ctx, OpenAgent{Kind: "codex", Cwd: link}); err == nil {
		t.Fatal("followed a link out of home")
	}
}

func TestProgramExitEnds(t *testing.T) {
	h := newHost(t)
	ctx := t.Context()
	term, err := h.Open(ctx, OpenAgent{Kind: "codex", Cwd: h.home})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Key(ctx, term.ID, "ctrl-c"); err != nil { // cat exits
		t.Fatal(err)
	}
	eventually(t, "the ended program still shows live", func() bool {
		_ = h.Reconcile(ctx)
		got, _ := h.Get(ctx, term.ID)
		return got.State == "ended"
	})
}

func TestViewIsReadOnly(t *testing.T) {
	h := newHost(t)
	ctx := t.Context()
	term, err := h.Open(ctx, OpenAgent{Kind: "claude", Cwd: h.home})
	if err != nil {
		t.Fatal(err)
	}
	v, err := h.View(ctx, term.ID, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	var seen bytes.Buffer
	done := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := v.Read(buf)
			seen.Write(buf[:n])
			if err != nil {
				close(done)
				return
			}
		}
	}()
	if err := h.Send(ctx, term.ID, "drawn"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the window did not follow the viewer", func() bool {
		out, _ := h.tmux(ctx, "display", "-p", "-t", "="+term.ID+":", "#{window_width}x#{window_height}")
		return strings.TrimSpace(string(out)) == "100x30"
	})
	if err := v.Resize(90, 25); err != nil {
		t.Fatal(err)
	}
	eventually(t, "resize not followed", func() bool {
		out, _ := h.tmux(ctx, "display", "-p", "-t", "="+term.ID+":", "#{window_width}x#{window_height}")
		return strings.TrimSpace(string(out)) == "90x25"
	})
	// Keys written into the view, tmux's own prefix and command included,
	// reach neither tmux nor the agent.
	_, _ = v.pty.Write([]byte("\x02:new-window\rtyped-in-view\r"))
	time.Sleep(300 * time.Millisecond)
	out, _ := h.tmux(ctx, "display", "-p", "-t", "="+term.ID+":", "#{session_windows}")
	screen, _ := h.Screen(ctx, term.ID, 50)
	if strings.TrimSpace(string(out)) != "1" || strings.Contains(screen, "typed-in-view") {
		t.Fatalf("the view wrote to the terminal: windows %s, screen %q", out, screen)
	}
	if v.Resize(2, 2) == nil {
		t.Fatal("a tiny size was accepted")
	}
	v.Close()
	<-done
	if !strings.Contains(seen.String(), "drawn") {
		t.Fatalf("view did not draw: %q", seen.String())
	}
}

func TestDetect(t *testing.T) {
	old := strings.Repeat("old output\n", 40)
	for _, c := range []struct{ screen, want string }{
		{old + "✻ Thinking… (12s · esc to interrupt)\n> \n", "working"},
		{old + "• Working (3s • Esc to interrupt)\n› \n", "working"},
		{old + " Do you want to proceed?\n ❯ 1. Yes\n   2. No\n\n Esc to cancel\n", "blocked"},
		{old + "Would you like to run the following command?\n  1. Yes\n", "blocked"},
		{"esc to interrupt\n" + old + "> \n  ? for shortcuts\n", "idle"}, // only old output says it
		{"", "idle"},
	} {
		if got := Detect(c.screen); got != c.want {
			t.Errorf("%q: %s, want %s", c.screen[len(c.screen)-min(60, len(c.screen)):], got, c.want)
		}
	}
}

// After tmux restarts it numbers panes afresh, so a new terminal can get
// the pane id an old one had. Typing to the old terminal must fail, never
// land in the new one.
func TestStaleTerminalNeverReachesAnother(t *testing.T) {
	h := newHost(t)
	ctx := t.Context()
	first, err := h.Open(ctx, OpenAgent{Kind: "claude", Cwd: h.home})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.tmux(ctx, "kill-server"); err != nil {
		t.Fatal(err)
	}
	second, err := h.Open(ctx, OpenAgent{Kind: "claude", Cwd: h.home})
	if err != nil {
		t.Fatal(err)
	}
	if first.pane != second.pane {
		t.Logf("panes %s and %s differ; the check still holds", first.pane, second.pane)
	}
	// Before any reconcile, the first still looks live in the table.
	for name, try := range map[string]func() error{
		"input":     func() error { return h.Input(ctx, first.ID, "stale draft") },
		"key":       func() error { return h.Key(ctx, first.ID, "enter") },
		"interrupt": func() error { return h.Interrupt(ctx, first.ID) },
	} {
		if err := try(); err == nil {
			t.Errorf("%s to a gone terminal succeeded", name)
		}
	}
	if _, err := h.Screen(ctx, first.ID, 10); err == nil {
		t.Error("read a gone terminal's screen")
	}
	time.Sleep(200 * time.Millisecond)
	if s, _ := h.Screen(ctx, second.ID, 50); strings.Contains(s, "stale draft") {
		t.Fatalf("the old terminal's input reached the new one: %q", s)
	}
	_ = h.Reconcile(ctx)
	if got, _ := h.Get(ctx, first.ID); got.State != "ended" {
		t.Fatalf("the gone terminal still shows %s", got.State)
	}
	if got, _ := h.Get(ctx, second.ID); got.State != "live" {
		t.Fatalf("the new terminal shows %s", got.State)
	}
}

func TestNoServer(t *testing.T) {
	for msg, want := range map[string]bool{
		"tmux list-sessions: no server running on /tmp/tmux-501/agent-hub":                            true,
		"tmux list-sessions: error connecting to /tmp/tmux-501/agent-hub (No such file or directory)": true,
		"tmux list-sessions: error connecting to /tmp/tmux-501/agent-hub (Connection refused)":        true,
		"tmux list-sessions: error connecting to /tmp/tmux-501/agent-hub (Permission denied)":         false,
		"tmux list-sessions: error connecting to /tmp/tmux-501/agent-hub (Operation timed out)":       false,
		"tmux list-sessions: signal: killed":                                                          false,
	} {
		if got := noServer(msg); got != want {
			t.Errorf("%q: %v, want %v", msg, got, want)
		}
	}
}

func TestIsReply(t *testing.T) {
	for in, want := range map[string]bool{
		"\x1b[?1;2c": true, "\x1b[>0;276;0c": true, "\x1b[12;40R": true, "\x1b[0n": true,
		"\x1b[?2026;2$y": true, "\x1b[8;30;100t": true, "\x1b[I": true, "\x1b[O": true,
		"\x1b]10;rgb:eded/eded/f0f0\x1b\\": true, "\x1b]11;rgb:1515/1515/1b1b\x07": true,
		"\x1bP>|xterm.js(6.0.0)\x1b\\": true,
		"a":                            false, "\r": false, "\x03": false, "\x1b": false, "\x1b[A": false, "\x1bOA": false,
		"\x1b[200~pasted\x1b[201~": false, "\x1b[3~": false, "hello \x1b[?1;2c": false,
	} {
		if got := IsReply([]byte(in)); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

// What a viewer types reaches the agent byte for byte; a terminal's own
// replies do not.
func TestTypeIsByteExact(t *testing.T) {
	h := newHost(t)
	ctx := t.Context()
	out := filepath.Join(t.TempDir(), "typed")
	// The stand-in records exactly the bytes it receives.
	h.Program = func(string) string { return "/bin/sh" }
	term, err := h.Open(ctx, OpenAgent{Kind: "claude", Cwd: h.home})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Send(ctx, term.ID, "stty raw -echo; exec cat > "+out); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	long := strings.Repeat("x", 5000) // more than one chunk
	for _, in := range []string{"aé✓", "\x1b[?1;2c", "\x1b[A\x03", "\x1b]11;rgb:0/0/0\x07", "\r" + long} {
		if err := h.Type(ctx, term.ID, []byte(in)); err != nil {
			t.Fatal(err)
		}
	}
	want := "aé✓\x1b[A\x03\r" + long
	eventually(t, "the bytes did not arrive", func() bool {
		b, _ := os.ReadFile(out)
		return len(b) >= len(want)
	})
	if b, _ := os.ReadFile(out); string(b) != want {
		t.Fatalf("received %q…, want %q…", b[:min(len(b), 20)], want[:20])
	}
	if h.Type(ctx, term.ID, nil) == nil || h.Type(ctx, term.ID, make([]byte, 65<<10)) == nil {
		t.Fatal("empty or oversized input accepted")
	}
}

// recorder opens a terminal whose program records every byte it receives
// in a file; setup is printed first, to turn terminal modes on.
func recorder(t *testing.T, h *Host, setup string) (string, string) {
	t.Helper()
	ctx := t.Context()
	out := filepath.Join(t.TempDir(), "typed")
	h.Program = func(string) string { return "/bin/sh" }
	term, err := h.Open(ctx, OpenAgent{Kind: "claude", Cwd: h.home})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Send(ctx, term.ID, "printf '"+setup+"'; stty raw -echo; exec cat > "+out); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the recorder did not start", func() bool {
		_, err := os.Stat(out)
		return err == nil
	})
	time.Sleep(200 * time.Millisecond)
	return term.ID, out
}

func received(t *testing.T, out string, n int) string {
	t.Helper()
	eventually(t, "the bytes did not arrive", func() bool {
		b, _ := os.ReadFile(out)
		return len(b) >= n
	})
	b, _ := os.ReadFile(out)
	return string(b)
}

// Keys and pastes reach the agent in the form it asked for, whatever form
// the viewer's terminal sent them in.
func TestTypeFollowsTheAgentsModes(t *testing.T) {
	ctx := t.Context()
	paste := "\x1b[200~one\ntwo\x1b[201~"
	for _, c := range []struct {
		name, setup, want string
	}{
		{"plain", "", "\x1b[A\x1b[Done\rtwo"},
		{"app cursor and bracketed paste", `\033[?1h\033[?2004h`, "\x1bOA\x1bOD\x1b[200~one\rtwo\x1b[201~"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHost(t)
			id, out := recorder(t, h, c.setup)
			for _, in := range []string{"\x1bOA", "\x1b[D", paste} {
				if err := h.Type(ctx, id, []byte(in)); err != nil {
					t.Fatal(err)
				}
			}
			if got := received(t, out, len(c.want)); got != c.want {
				t.Fatalf("received %q, want %q", got, c.want)
			}
		})
	}
}

// Two viewers typing at once: each one's input arrives whole.
func TestInputActionsNeverInterleave(t *testing.T) {
	h := newHost(t)
	ctx := t.Context()
	id, out := recorder(t, h, "")
	a, b := strings.Repeat("a", 9000), strings.Repeat("b", 9000)
	errs := make(chan error, 2)
	for _, s := range []string{a, b} {
		go func() { errs <- h.Type(ctx, id, []byte(s)) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if got := received(t, out, 18000); got != a+b && got != b+a {
		t.Fatalf("the inputs interleaved: %d bytes, first switch at %d", len(got), strings.IndexByte(got, got[len(got)-1]))
	}
}

// Every input path takes a full 64 KiB, beyond what one tmux command holds.
func TestLargeInputs(t *testing.T) {
	ctx := t.Context()
	utf := strings.Repeat("é✓x", 65536/6) // 2- and 3-byte runes across chunk edges
	body := strings.Repeat("y", 65536-len(pasteStart)-len(pasteEnd))
	for _, c := range []struct {
		name, setup string
		run         func(h *Host, id string) error
		want        string
	}{
		{"bracketed paste", `\033[?2004h`, func(h *Host, id string) error {
			return h.Type(ctx, id, []byte(pasteStart+body+pasteEnd))
		}, pasteStart + body + pasteEnd},
		{"raw typing", "", func(h *Host, id string) error { return h.Type(ctx, id, []byte(utf)) }, utf},
		{"input", "", func(h *Host, id string) error { return h.Input(ctx, id, utf) }, utf},
		{"send", "", func(h *Host, id string) error { return h.Send(ctx, id, utf) }, utf + "\r"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if len(c.want) > 65536+1 {
				t.Fatalf("input is %d bytes", len(c.want))
			}
			h := newHost(t)
			id, out := recorder(t, h, c.setup)
			if err := c.run(h, id); err != nil {
				t.Fatal(err)
			}
			got := received(t, out, len(c.want))
			time.Sleep(200 * time.Millisecond)
			got, _ = func() (string, error) { b, err := os.ReadFile(out); return string(b), err }()
			if got != c.want {
				t.Fatalf("received %d bytes, want %d; equal prefix %d", len(got), len(c.want), commonPrefix(got, c.want))
			}
			if bufs, _ := h.tmux(ctx, "list-buffers"); len(bufs) != 0 {
				t.Fatalf("a buffer was left behind: %q", bufs)
			}
		})
	}
}

func commonPrefix(a, b string) int {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	return i
}

// Text reaches the agent exactly: a ";" (tmux's command separator) or "\;"
// anywhere, the end included, and newlines as typed.
func TestLiteralTextIsExact(t *testing.T) {
	ctx := t.Context()
	h := newHost(t)
	id, out := recorder(t, h, "")
	texts := []string{strings.Repeat("x", 2047) + ";ok", `a\;`, "end;", "two\nlines;", ";"}
	want := ""
	for _, text := range texts {
		if err := h.Input(ctx, id, text); err != nil {
			t.Fatal(err)
		}
		want += text
	}
	if err := h.Send(ctx, id, "last;"); err != nil {
		t.Fatal(err)
	}
	want += "last;\r"
	got := received(t, out, len(want))
	time.Sleep(200 * time.Millisecond)
	if b, _ := os.ReadFile(out); string(b) != want {
		got = string(b)
		t.Fatalf("received %d bytes, want %d; equal prefix %d: %q", len(got), len(want), commonPrefix(got, want), got[max(0, commonPrefix(got, want)-5):])
	}
}
