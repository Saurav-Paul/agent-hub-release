package rooms

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReopenBringsBackPaneMembersInTheirOwnSessions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, ctx := newStore(t), context.Background()
	panes := &fakePanes{}
	s.Panes = panes
	r, err := s.Create(ctx, "Finch", "Annual report", "Report work", "/w/studio")
	if err != nil {
		t.Fatal(err)
	}
	id := r.ID
	for _, m := range [][3]string{{"Finch", "claude", "t1"}, {"Wren", "codex", "t2"}, {"Pip", "claude", "t3"}} {
		if _, err := s.Join(ctx, id, m[0], m[1], m[2]); err != nil {
			t.Fatal(err)
		}
	}
	// A one-off checker from an approved follow-up.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO room_members (room, name, kind, joined_at, left_at, mode, access, model) VALUES (?, 'Check-ab12', 'claude', ?, ?, 'headless', 'read', 'sonnet')`, id, now(), now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO room_followups (schedule, room, proposal, due, task, thread, approved, run_room, checker) VALUES ('s1', ?, 1, ?, 'look', 0, 1, ?, 'Check-ab12')`, id, now(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Post(ctx, id, "Finch", nil, "done", "Closing. PR waits for the queue."); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"Finch", "Wren", "Pip"} {
		if err := s.Leave(ctx, id, n, "the manager closed the room"); err != nil {
			t.Fatal(err)
		}
	}

	// Finch's Claude Code transcript, Wren's Codex one, and a Codex
	// guardian review that mentions Wren but is not its session.
	writeFile(t, filepath.Join(home, ".claude", "projects", "-w-studio-ai-ops", "sess-finch.jsonl"),
		`{"type":"user","cwd":"/w/studio/ai-ops","sessionId":"sess-finch"}`+"\n"+
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__agent-hub__room_post","input":{"as":"Finch","room":"`+id+`"}}]}}`+"\n")
	writeFile(t, filepath.Join(home, ".codex", "sessions", "2026", "12", "23", "rollout-a.jsonl"),
		`{"type":"session_meta","payload":{"id":"codex-wren","cwd":"/w/studio"}}`+"\n"+
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","server":"agent-hub","tool":"room_read","arguments":{"room":"`+id+`","as":"Wren"}}}}`+"\n")
	writeFile(t, filepath.Join(home, ".codex", "sessions", "2026", "12", "23", "rollout-b.jsonl"),
		`{"type":"session_meta","payload":{"id":"codex-guard","cwd":"/w/studio","parent_thread_id":"codex-wren"}}`+"\n"+
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","server":"agent-hub","tool":"room_read","arguments":{"room":"`+id+`","as":"Wren"}}}}`+"\n")
	// A newer session that only quotes Pip's call, in a message and in a
	// tool result, is not Pip's.
	writeFile(t, filepath.Join(home, ".claude", "projects", "-w-other", "sess-quote.jsonl"),
		`{"type":"user","cwd":"/w/other","message":{"content":"see {\"as\":\"Pip\",\"room\":\"`+id+`\"}"}}`+"\n"+
			`{"type":"user","cwd":"/w/other","message":{"content":[{"type":"tool_result","content":"\"as\":\"Pip\",\"room\":\"`+id+`\""}]}}`+"\n"+
			`{"type":"user","cwd":"/w/other","toolUseResult":{"as":"Pip","room":"`+id+`"}}`+"\n"+
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"mcp__agent-hub__room_post","input":{"as":"Heron","room":"`+id+`","body":"\"as\":\"Pip\""}}]}}`+"\n")

	plan, err := s.ReopenPreview(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	how := map[string]ReopenMember{}
	for _, m := range plan.Members {
		how[m.Name] = m
	}
	if plan.Status != "archived" || plan.Handoff == 0 || !plan.Panes {
		t.Fatalf("plan %+v", plan)
	}
	if m := how["Finch"]; m.How != "resume" || m.Session != "sess-finch" || m.Cwd != "/w/studio/ai-ops" || m.LeftNote != "the manager closed the room" {
		t.Fatalf("Finch %+v", m)
	}
	if m := how["Wren"]; m.How != "resume" || m.Session != "codex-wren" || m.Cwd != "/w/studio" {
		t.Fatalf("Wren %+v", m)
	}
	if m := how["Pip"]; m.How != "fresh" {
		t.Fatalf("Pip %+v", m)
	}
	if m := how["Check-ab12"]; m.How != "skip" {
		t.Fatalf("checker %+v", m)
	}

	// Posting to the archived room is refused, and wakes no one.
	if _, err := s.Post(ctx, id, "manager", nil, "", "Did we merge it?"); !errors.Is(err, ErrArchived) {
		t.Fatalf("post to an archived room: %v", err)
	}
	// The checker cannot be rejoined.
	if err := s.RejoinHeadless(ctx, id, "Check-ab12"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("checker rejoined: %v", err)
	}

	got, err := s.Reopen(ctx, id, ReopenRequest{Members: []string{"Finch", "Wren", "Pip"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(panes.splits) != 2 {
		t.Fatalf("opened %d panes, want 2 (Pip needs a fresh start): %v", len(panes.splits), panes.splits)
	}
	finch, wren := strings.Join(panes.splits[0], " "), strings.Join(panes.splits[1], " ")
	if !strings.Contains(finch, "cd '/w/studio/ai-ops' && claude --resume 'sess-finch' ") || !strings.Contains(finch, InviteMark) {
		t.Fatalf("Finch's pane %s", finch)
	}
	if !strings.Contains(wren, "codex resume 'codex-wren' ") || panes.splits[1][0] != "p9" {
		t.Fatalf("Wren's pane %s", wren)
	}
	for _, sp := range panes.splits {
		if strings.Contains(strings.Join(sp, " "), "trust") {
			t.Fatalf("a pane was started with a trust answer: %v", sp)
		}
	}
	pip := ReopenMember{}
	for _, m := range got.Members {
		if m.Name == "Pip" {
			pip = m
		}
	}
	if pip.Started {
		t.Fatalf("Pip started without fresh: %+v", got.Members)
	}
	if rr, _ := s.Get(ctx, id); rr.Status != "open" {
		t.Fatalf("room is %s", rr.Status)
	}
	// A second press starts no second session, and does not archive the
	// room again while Finch and Wren have not joined yet.
	if _, err := s.Reopen(ctx, id, ReopenRequest{Members: []string{"Finch"}}); !errors.Is(err, ErrInvalid) || len(panes.splits) != 2 {
		t.Fatalf("second reopen: %v, %d panes", err, len(panes.splits))
	}
	if rr, _ := s.Get(ctx, id); rr.Status != "open" {
		t.Fatalf("a losing press archived the room: %s", rr.Status)
	}
	// Finch joins from its pane with the invitation and is back.
	token := ""
	if i := strings.Index(finch, `invite: "`); i >= 0 {
		token, _, _ = strings.Cut(finch[i+9:], `"`)
	}
	terminal, err := s.Seat(ctx, id, "claude", "", "", token)
	if err != nil || terminal != "t9" {
		t.Fatalf("seat %q %v", terminal, err)
	}
	if _, err := s.Join(ctx, id, "Finch", "claude", terminal); err != nil {
		t.Fatal(err)
	}
	// Pip, chosen fresh, starts a new agent under its old name.
	if _, err := s.Reopen(ctx, id, ReopenRequest{Members: []string{"Pip"}, Fresh: true}); err != nil {
		t.Fatal(err)
	}
	if p := strings.Join(panes.splits[2], " "); !strings.Contains(p, "&& claude '") || !strings.Contains(p, "take the place of Pip") {
		t.Fatalf("Pip's pane %s", p)
	}
}

func TestReopenNeedsMembersWhoLeft(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, ctx := newStore(t), context.Background()
	s.Panes = &fakePanes{}
	id := room(t, s)
	if _, err := s.Reopen(ctx, id, ReopenRequest{Members: []string{"Nobody"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reopened an unknown member: %v", err)
	}
	if _, err := s.Reopen(ctx, id, ReopenRequest{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reopened nobody: %v", err)
	}
}

func TestReopenReportsEachMemberWhenOneFails(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, ctx := newStore(t), context.Background()
	panes := &fakePanes{failAt: 2}
	s.Panes = panes
	r, err := s.Create(ctx, "Ada", "Two", "Work", "/w")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range [][3]string{{"Ada", "claude", "t1"}, {"Bo", "claude", "t2"}} {
		if _, err := s.Join(ctx, r.ID, m[0], m[1], m[2]); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"Ada", "Bo"} {
		if err := s.Leave(ctx, r.ID, n, ""); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := s.Reopen(ctx, r.ID, ReopenRequest{Members: []string{"Ada", "Bo"}, Fresh: true})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ReopenMember{}
	for _, m := range plan.Members {
		got[m.Name] = m
	}
	if a := got["Ada"]; !a.Started || a.Terminal == "" || a.Error != "" {
		t.Fatalf("Ada %+v", a)
	}
	if b := got["Bo"]; b.Started || !strings.Contains(b.Error, "could not open") {
		t.Fatalf("Bo %+v", b)
	}
	if plan.Status != "open" {
		t.Fatalf("status %s", plan.Status)
	}
	// Bo failed, so it can be tried again at once; Ada is still starting.
	panes.failAt = 0
	plan, err = s.Reopen(ctx, r.ID, ReopenRequest{Members: []string{"Ada", "Bo"}, Fresh: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range plan.Members {
		if m.Name == "Ada" && (m.Started || m.Error == "") || m.Name == "Bo" && !m.Started {
			t.Fatalf("retry %+v", plan.Members)
		}
	}
}
