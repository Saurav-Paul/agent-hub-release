package mcpserver

import (
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/gateway"
	"agent-hub/internal/rooms"
	"agent-hub/internal/sessions"
)

// A headless turn gets other servers and knowledge writes, held for the
// manager: calls to a server set to ask wait for approval in the room,
// off servers are refused, and notes and memories become suggestions.
func TestHeadlessTurnAsksAndSaves(t *testing.T) {
	ctx := t.Context()
	f := newSuggestFixture(t)
	for _, schema := range []string{rooms.Schema, gateway.Schema} {
		if _, err := f.db.Exec(schema); err != nil {
			t.Fatal(err)
		}
	}
	rs := rooms.New(f.db, nil)
	rooms.NewRunner(rs)
	r, err := rs.Create(ctx, "manager", "Phone work", "Work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.AddHeadless(ctx, r.ID, "Wren", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	reg := gateway.NewRegistry(f.db, nil)
	for _, name := range []string{"prod", "secret"} {
		if err := reg.Put(ctx, gateway.Server{Name: name, Transport: "http", URL: "http://127.0.0.1:1/mcp", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.SetHeadless(ctx, "secret", gateway.HeadlessOff); err != nil {
		t.Fatal(err)
	}
	turn := &Pairing{Rooms: rs, Headless: true, Room: r.ID, Member: "Wren"}
	server := OnlyTools(New(ctx, f.notes, f.lib, gateway.New(reg), nil, nil, nil, f.mem, turn, f.sess, "", "claude-code"), rooms.HeadlessTools)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), res.IsError
	}

	if text, _ := call("list_servers", nil); strings.Contains(text, "secret") || !strings.Contains(text, "prod") {
		t.Fatalf("list_servers shows off servers or hides others: %s", text)
	}
	if text, isErr := call("call_tool", map[string]any{"server": "secret", "tool": "q"}); !isErr || !strings.Contains(text, "not available to headless") {
		t.Fatalf("off server: %v %s", isErr, text)
	}
	text, isErr := call("call_tool", map[string]any{"server": "prod", "tool": "query", "arguments": map[string]any{"sql": "select 1"}})
	if !isErr || !strings.Contains(text, "needs the manager's approval") {
		t.Fatalf("ask server: %v %s", isErr, text)
	}
	room, _ := rs.Get(ctx, r.ID)
	if len(room.WaitingIDs) != 1 {
		t.Fatalf("no request for the manager: %+v", room.WaitingIDs)
	}

	// The fixture points at a closed loopback port. A failed connection
	// must leave this exact approval available on both attempts.
	if _, err := rs.SetState(ctx, r.ID, "manager", room.WaitingIDs[0], rooms.Approved); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		text, isErr = call("call_tool", map[string]any{"server": "prod", "tool": "query", "arguments": map[string]any{"sql": "select 1"}})
		if !isErr || !strings.Contains(text, "VPN") || !strings.Contains(text, "still available") {
			t.Fatalf("dial failure: %v %s", isErr, text)
		}
	}
	proposal := map[string]any{"room": r.ID, "as": "Wren", "at": time.Now().Add(time.Hour).Format(time.RFC3339), "task": "check the queue"}
	if text, isErr = call("room_follow_up", proposal); isErr || !strings.Contains(text, rooms.NeedsApproval) {
		t.Fatalf("propose: %v %s", isErr, text)
	}
	proposal["as"] = "Other"
	if _, isErr = call("room_follow_up", proposal); !isErr {
		t.Fatal("scheduled as another member")
	}

	// A new note needs tags, so the knowledge base stays searchable by them.
	if text, isErr := call("save_note", map[string]any{"slug": "phone-tip", "title": "Phone tip", "body": "Use Tailscale.", "tags": []string{"AI"}}); !isErr || !strings.Contains(text, "tags are required") {
		t.Fatalf("an untagged note was saved: %v %s", isErr, text)
	}
	// Saved directly, as any agent saves; authorship tags are dropped.
	if text, isErr := call("save_note", map[string]any{"slug": "phone-tip", "title": "Phone tip", "body": "Use Tailscale.", "tags": []string{"Tailscale", "ai", "phone setup"}}); isErr || strings.Contains(text, "suggestion") {
		t.Fatalf("save_note: %v %s", isErr, text)
	}
	note, err := f.notes.Get(ctx, "phone-tip")
	if err != nil {
		t.Fatal("a headless agent's note was not saved")
	}
	if got := strings.Join(note.Tags, ","); got != "tailscale,phone-setup" {
		t.Fatalf("tags %q, want tailscale,phone-setup", got)
	}
	// Unsure: it waits for the manager, traced to the room.
	if text, isErr := call("remember", map[string]any{"description": "Works from the phone", "body": "Over Tailscale.", "unsure": true}); isErr || !strings.Contains(text, "suggestion memory:") {
		t.Fatalf("remember: %v %s", isErr, text)
	}
	if text, isErr := call("save_note", map[string]any{"slug": note.Slug, "title": note.Title, "body": "Use Tailscale, Shields Up off.", "version": note.Version, "unsure": true}); isErr {
		t.Fatalf("update draft: %s", text)
	}
	caps, err := f.sess.Captures(ctx, "open")
	if err != nil || len(caps) != 2 {
		t.Fatalf("suggestions %+v %v", caps, err)
	}
	for _, c := range caps {
		if c.Session != r.ID || !strings.Contains(c.Why, "Wren") {
			t.Fatalf("suggestion not traced to the room: %+v", c)
		}
	}
	if after, _ := f.notes.Get(ctx, note.Slug); after.Version != note.Version {
		t.Fatal("an unsure change was saved")
	}
	// Accepting the draft of a change updates the note.
	if _, err := f.sess.Accept(ctx, caps[0].ID, sessions.Edit{}); err != nil {
		t.Fatal(err)
	}
	if after, _ := f.notes.Get(ctx, note.Slug); after.Body != "Use Tailscale, Shields Up off." || after.Version != note.Version+1 {
		t.Fatalf("update not applied: %+v", after)
	}
}
