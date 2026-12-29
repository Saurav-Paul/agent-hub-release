package mcpserver

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOnlyToolsHidesAndRefusesTheRest(t *testing.T) {
	ctx := t.Context()
	s := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	for _, name := range []string{"room_read", "call_tool", "save_note"} {
		mcp.AddTool(s, &mcp.Tool{Name: name}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, *struct{}, error) {
			return nil, &struct{}{}, nil
		})
	}
	OnlyTools(s, []string{"room_read"})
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
	if len(list.Tools) != 1 || list.Tools[0].Name != "room_read" {
		t.Fatalf("listed %+v", list.Tools)
	}
	if _, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "call_tool", Arguments: map[string]any{}}); err == nil {
		t.Fatal("called a tool headless agents do not get")
	}
	if res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "room_read", Arguments: map[string]any{}}); err != nil || res.IsError {
		t.Fatalf("room_read: %v %+v", err, res)
	}
}
