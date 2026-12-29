package mcpserver

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/activity"
	"agent-hub/internal/gateway"
	"agent-hub/internal/storage"
)

type echoIn struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

func TestDesktopHandshakeAndActivity(t *testing.T) {
	ctx := t.Context()
	f := newSuggestFixture(t)
	area := "PrivateTestArea"
	if _, err := f.notes.Save(ctx, "bridge-example", "Test note", "Test body", []string{"fixture"}, &area, 0); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(areaIndex(ctx, f.notes), area) {
		t.Fatal("missing test area")
	}
	gw := gateway.New(gateway.NewRegistry(f.db, nil))
	logs := activity.New(f.db, nil)
	s := New(ctx, f.notes, f.lib, gw, nil, logs, nil, f.mem, nil, f.sess, "", "claude-desktop")
	a, b := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	c, err := mcp.NewClient(&mcp.Implementation{Name: "claude-desktop", Version: "1"}, nil).Connect(ctx, b, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.InitializeResult().Instructions != instructions {
		t.Fatal("Desktop should receive only generic instructions")
	}
	res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "search_knowledge", Arguments: map[string]any{"query": "fixture"}})
	if err != nil || res.IsError {
		t.Fatalf("search: %v %v", res, err)
	}
	entries, err := logs.List(ctx, activity.Filter{Tool: "search_knowledge"})
	if err != nil || len(entries) != 1 || entries[0].Actor != "claude-desktop" {
		t.Fatalf("activity: %v %v", entries, err)
	}
}

func TestEveryCallIsLogged(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), activity.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	logs := activity.New(db, nil)

	s := mcp.NewServer(&mcp.Implementation{Name: "t"}, nil)
	s.AddReceivingMiddleware(logCalls(logs, nil))
	mcp.AddTool(s, &mcp.Tool{Name: "save_vault_entry"}, func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "saved " + in.Name}}}, nil, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "broken"}, func(context.Context, *mcp.CallToolRequest, echoIn) (*mcp.CallToolResult, any, error) {
		return nil, nil, errors.New("disk on fire")
	})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "9"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	cs.CallTool(ctx, &mcp.CallToolParams{Name: "save_vault_entry", Arguments: map[string]any{"name": "API_KEY", "value": "sk-very-secret"}})
	cs.CallTool(ctx, &mcp.CallToolParams{Name: "broken", Arguments: map[string]any{"name": "x"}})

	list, err := logs.List(ctx, activity.Filter{})
	// This client speaks the newest protocol, which has no initialize, so
	// no session entry; older clients (checked live) get one.
	if err != nil || len(list) != 2 {
		t.Fatalf("want 2 calls, got %d %v", len(list), err)
	}
	broken, saved := list[0], list[1]
	full, _ := logs.Get(ctx, saved.ID)
	if full.Actor != "claude-code" || full.Tool != "save_vault_entry" || full.Target != "API_KEY" || full.Output != "saved API_KEY" {
		t.Fatalf("call %+v", full)
	}
	if strings.Contains(full.Input, "sk-very-secret") || !strings.Contains(full.Input, "[redacted]") {
		t.Fatalf("secret logged: %s", full.Input)
	}
	if !strings.Contains(broken.Error, "disk on fire") {
		t.Fatalf("error not logged: %+v", broken)
	}
	if errs, _ := logs.List(ctx, activity.Filter{Errors: true}); len(errs) != 1 {
		t.Fatalf("errors filter %d", len(errs))
	}
	if byTool, _ := logs.List(ctx, activity.Filter{Tool: "broken"}); len(byTool) != 1 {
		t.Fatalf("tool filter %d", len(byTool))
	}
	if q, _ := logs.List(ctx, activity.Filter{Query: "API_KEY"}); len(q) != 1 {
		t.Fatalf("search %d", len(q))
	}
	f, _ := logs.Facets(ctx)
	if f.Total != 2 || f.Errors != 1 || len(f.Tools) != 2 {
		t.Fatalf("facets %+v", f)
	}
}
