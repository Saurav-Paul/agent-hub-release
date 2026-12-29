package mcpserver

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/rooms"
	"agent-hub/internal/storage"
)

func TestRoomHistoryTool(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rs := rooms.New(db, nil)
	r, err := rs.Create(ctx, "Lark", "Test", "Work together", "")
	if err != nil {
		t.Fatal(err)
	}
	for name, kind := range map[string]string{"Lark": "codex", "Otter": "claude"} {
		if _, err := rs.Join(ctx, r.ID, name, kind, ""); err != nil {
			t.Fatal(err)
		}
	}
	m, err := rs.Post(ctx, r.ID, "Lark", nil, "plan", "Start here")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Post(ctx, r.ID, "Otter", nil, "review", "Agreed"); err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	addRoomTools(server, &Pairing{Rooms: rs}, nil)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "codex", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := rooms.MigrateSearch(db); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(rooms.HeadlessTools, "room_search") {
		t.Fatal("room_search must stay off the headless allowlist")
	}
	for _, name := range []string{"Lark", "Otter", "Stranger"} {
		found, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "room_search", Arguments: map[string]any{
			"room": r.ID, "as": name, "query": "start",
		}})
		if err != nil || found.IsError != (name != "Lark") {
			t.Fatalf("search as %s: %+v, %v", name, found, err)
		}
		if !found.IsError {
			var result roomSearchOut
			if err := json.Unmarshal([]byte(found.Content[0].(*mcp.TextContent).Text), &result); err != nil || len(result.Hits) != 1 || result.Hits[0].ID != m.ID || result.Hits[0].Snippet != "Start here" {
				t.Fatalf("search: %+v, %v", result, err)
			}
		}
		out, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "room_history", Arguments: map[string]any{
			"room": r.ID, "as": name, "before": m.ID + 1, "limit": 1,
		}})
		if err != nil {
			t.Fatal(err)
		}
		if out.IsError != (name != "Lark") {
			t.Fatalf("%s: %+v", name, out.Content)
		}
		if out.IsError {
			continue
		}
		var page rooms.History
		if err := json.Unmarshal([]byte(out.Content[0].(*mcp.TextContent).Text), &page); err != nil {
			t.Fatal(err)
		}
		if page.Earlier != 2 || len(page.Messages) != 1 || page.Messages[0].ID != m.ID {
			t.Fatalf("history: %+v", page)
		}
	}
	member, err := rs.Member(ctx, r.ID, "Lark", "codex")
	if err != nil || member.LastRead != 0 {
		t.Fatalf("history changed receipt: %+v, %v", member, err)
	}
	// A new member starts at the latest page. A returning member instead
	// picks up every unread message, even if they missed more than a page.
	postBatch := func() {
		t.Helper()
		if _, err := db.Exec(`WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<45)
			INSERT INTO room_messages (room,author,body,created_at)
			SELECT ?, 'manager', i, 'x' FROM seq`, r.ID); err != nil {
			t.Fatal(err)
		}
	}
	call := func(tool string, args map[string]any, dst any) {
		t.Helper()
		args["room"] = r.ID
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		raw := res.Content[0].(*mcp.TextContent).Text
		if res.IsError {
			t.Fatal(raw)
		}
		if err := json.Unmarshal([]byte(raw), dst); err != nil {
			t.Fatal(err)
		}
	}
	postBatch()
	var joined joinedOut
	call("room_join", map[string]any{"name": "Bee"}, &joined)
	if joined.Inbox.Earlier != 10 || len(joined.Inbox.Messages) != 40 || joined.Inbox.Messages[0].Body != "7" || joined.Inbox.Messages[39].Kind != "joined" {
		t.Fatalf("wrong initial window: %+v", joined.Inbox)
	}
	if err := rs.Leave(ctx, r.ID, "Bee", "break"); err != nil {
		t.Fatal(err)
	}
	postBatch()
	joined = joinedOut{}
	call("room_join", map[string]any{"name": "Bee"}, &joined)
	if joined.Inbox.Remaining != 7 || len(joined.Inbox.Messages) != 40 || joined.Inbox.Messages[0].Kind != "left" || joined.Inbox.Messages[39].Body != "39" {
		t.Fatalf("rejoin skipped unread messages: %+v", joined.Inbox)
	}
	var next rooms.Inbox
	call("room_read", map[string]any{"as": "Bee"}, &next)
	if next.Remaining != 0 || len(next.Messages) != 7 || next.Messages[0].Body != "40" || next.Messages[6].Kind != "joined" {
		t.Fatalf("wrong continuation: %+v", next)
	}
}

// twoPanes is a Herdr app with two windows of every agent running.
type twoPanes struct{}

func (twoPanes) PaneOf(string) (string, error)                          { return "", nil }
func (twoPanes) Split(string, string, []string) (string, string, error) { return "", "", nil }
func (twoPanes) Running(string) ([]string, error)                       { return []string{"t1", "t2"}, nil }
func (twoPanes) Screen(string) (string, error)                          { return "", nil }
func (twoPanes) Opened(string) ([]string, error)                        { return nil, nil }
func (twoPanes) Close(string) error                                     { return nil }
func (twoPanes) Tab(string, string, []string) (string, string, error)   { return "", "", nil }

// With several windows of its kind open, a join is asked for a pair-check,
// and the request must reach the agent as text, not as an empty result. A
// headless agent has no window and skips the check.
func TestJoinAsksForACheckOrJoinsHeadless(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rs := rooms.New(db, nil)
	rs.Panes = twoPanes{}
	r, err := rs.Create(ctx, "Lark", "Test", "Work together", "")
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	addRoomTools(server, &Pairing{Rooms: rs}, nil)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// A terminal Herdr does not know, with two Claude windows open: which
	// one is it?
	res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "room_join", Arguments: map[string]any{"room": r.ID, "name": "Otter", "terminal": "t-unknown"}})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !res.IsError || res.StructuredContent != nil || !strings.Contains(text, "pair-check-") {
		t.Fatalf("check request: error %v, structured %s, text %q", res.IsError, res.StructuredContent, text)
	}

	res, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "room_join", Arguments: map[string]any{"room": r.ID, "name": "Otter", "headless": true}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatal(res.Content[0].(*mcp.TextContent).Text)
	}
	m, err := rs.Member(ctx, r.ID, "Otter", "claude")
	if err != nil || m.Terminal != "" {
		t.Fatalf("headless member: %+v, %v", m, err)
	}
}

// A headless Haiku wrote to: "manager" and lost its post to a schema error.
// One name as a string is taken as a list of one.
func TestPostTakesOneNameAsAString(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rs := rooms.New(db, nil)
	r, err := rs.Create(ctx, "Lark", "Test", "Work together", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(ctx, r.ID, "Lark", "claude", "t1"); err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	addRoomTools(server, &Pairing{Rooms: rs}, nil)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, to := range []any{"manager", []string{"manager"}} {
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "room_post",
			Arguments: map[string]any{"room": r.ID, "as": "Lark", "body": "hi", "to": to}})
		if err != nil || res.IsError {
			t.Fatalf("to %v: %v %+v", to, err, res)
		}
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM room_messages WHERE room = ? AND to_whom = 'manager'`, r.ID).Scan(&n)
	if n != 2 {
		t.Fatalf("%d posts to the manager", n)
	}
}

func TestRoomStateTitle(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rs := rooms.New(db, nil)
	r, err := rs.Create(ctx, "Lark", "Test", "Work together", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(ctx, r.ID, "Lark", "claude", "t1"); err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	addRoomTools(server, &Pairing{Rooms: rs}, nil)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	call := func(args map[string]any, bad bool) {
		t.Helper()
		args["room"] = r.ID
		if args["as"] == nil {
			args["as"] = "Lark"
		}
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "room_state", Arguments: args})
		if err != nil || result.IsError != bad {
			t.Fatalf("%v: %v %+v", args, err, result)
		}
	}
	call(map[string]any{"status": "coding"}, false)
	call(map[string]any{"title": "Fix imports"}, false)
	m, err := rs.Member(ctx, r.ID, "Lark", "claude")
	if err != nil || m.Status != "coding" {
		t.Fatal(m, err)
	}
	call(map[string]any{"title": "Check exports", "status": "testing"}, false)
	call(map[string]any{"title": " "}, true)
	call(map[string]any{"title": "Wrong", "message": 1}, true)
	call(map[string]any{"title": "Wrong", "as": "Outsider"}, true)
	call(map[string]any{"title": "Wrong", "status": strings.Repeat("x", 81)}, true)
	current, err := rs.Get(ctx, r.ID)
	if err != nil || current.Title != "Check exports" || current.TitleBy != "Lark" || current.Members[0].Status != "testing" {
		t.Fatal(current, err)
	}
	call(map[string]any{"title": "Test again", "status": ""}, false)
	if err := rs.SetTitle(ctx, r.ID, "manager", "Locked"); err != nil {
		t.Fatal(err)
	}
	call(map[string]any{"title": "Wrong", "status": "should not change"}, true)
	m, err = rs.Member(ctx, r.ID, "Lark", "claude")
	if err != nil || m.Status != "" {
		t.Fatal(m, err)
	}
}
