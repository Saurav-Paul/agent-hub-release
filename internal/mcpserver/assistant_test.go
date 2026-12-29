package mcpserver

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/gateway"
	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
	"agent-hub/internal/settings"
)

func TestAssistantToolsAreRestricted(t *testing.T) {
	ctx := t.Context()
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	f := newSuggestFixture(t)
	for _, schema := range []string{rooms.Schema, gateway.Schema, projects.Schema, settings.Schema} {
		if _, err := f.db.Exec(schema); err != nil {
			t.Fatal(err)
		}
	}
	rs := rooms.New(f.db, nil)
	rooms.NewRunner(rs)
	ask := rs.EnableAssistant(t.TempDir(), settings.New(f.db, nil, t.TempDir()), nil)
	if _, err := ask.Send(ctx, "open the board"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE room_members SET prompted=(SELECT max(id) FROM room_messages)"); err != nil {
		t.Fatal(err)
	}
	reg := gateway.NewRegistry(f.db, nil)
	if err := reg.Put(ctx, gateway.Server{Name: "fixture", Transport: "http", URL: "http://127.0.0.1:1/mcp", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	p := &Pairing{Rooms: rs, Projects: projects.New(f.db, nil), Headless: true, Room: rooms.AssistantID, Member: rooms.AssistantName}
	s := AssistantTools(New(ctx, f.notes, f.lib, gateway.New(reg), nil, nil, nil, f.mem, p, f.sess, "", "claude-code"), rs)
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	list, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		wantRead := !slices.Contains([]string{"propose_action", "navigate", "call_tool"}, tool.Name)
		if got := tool.Annotations != nil && tool.Annotations.ReadOnlyHint; got != wantRead {
			t.Fatalf("%s read-only hint = %t, want %t", tool.Name, got, wantRead)
		}
	}
	for _, name := range rooms.AssistantTools {
		if !slices.Contains(names, name) {
			t.Fatal(names)
		}
	}
	call := func(name string, args map[string]any, fail bool) {
		t.Helper()
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError != fail {
			t.Fatal(name, res, err)
		}
		if name == "call_tool" && !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "needs the manager's approval") {
			t.Fatal(res.Content)
		}
	}
	call("navigate", map[string]any{"path": "//other.invalid"}, true)
	call("navigate", map[string]any{"path": "/projects/example?task=4"}, false)
	call("propose_action", map[string]any{"action": "add_task", "project": "example", "title": "Test", "body": "Details"}, false)
	call("call_tool", map[string]any{"server": "fixture", "tool": "test"}, true)
	for _, name := range []string{"room_post", "room_create", "project_task", "room_join", "save_note"} {
		if slices.Contains(names, name) {
			t.Fatal(name)
		}
		if _, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}}); err == nil {
			t.Fatal(name)
		}
	}
}
