package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/docs"
	"agent-hub/internal/gateway"
)

func TestGetDocs(t *testing.T) {
	ctx := t.Context()
	f := newSuggestFixture(t)
	s := New(ctx, f.notes, f.lib, gateway.New(gateway.NewRegistry(f.db, nil)), nil, nil, nil, f.mem, nil, f.sess, "", "claude-desktop")
	a, b := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	intro := client.InitializeResult().Instructions
	if !strings.Contains(intro, "get_docs") || strings.Contains(intro, "agent-hub-guide") {
		t.Fatal("wrong manual instructions")
	}
	list, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	readOnly := false
	for _, tool := range list.Tools {
		if tool.Name == "get_docs" {
			readOnly = tool.Annotations != nil && tool.Annotations.ReadOnlyHint
		}
	}
	if !readOnly {
		t.Fatal("manual tool missing or writable")
	}
	call := func(args map[string]string, bad bool) docsOut {
		t.Helper()
		res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "get_docs", Arguments: args})
		if err != nil || res.IsError != bad {
			t.Fatalf("%v: %v %v", args, res, err)
		}
		if bad {
			return docsOut{}
		}
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var out docsOut
		if err = json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	contents := call(map[string]string{}, false)
	if contents.Pages == nil || len(*contents.Pages) < 10 || (*contents.Pages)[0].Body != "" {
		t.Fatal("missing contents")
	}
	item := call(map[string]string{"page": "rooms-and-agents"}, false)
	page, _, _ := docs.Get("rooms-and-agents")
	if item.Page == nil || item.Page.Body != page.Body {
		t.Fatal("wrong manual page")
	}
	hits := call(map[string]string{"query": "follow-up"}, false)
	if hits.Pages == nil || len(*hits.Pages) == 0 {
		t.Fatal("no hits")
	}
	empty := call(map[string]string{"query": "unmatchableword"}, false)
	if empty.Pages == nil || len(*empty.Pages) != 0 {
		t.Fatal("empty results should be a list")
	}
	call(map[string]string{"page": "../private"}, true)
	call(map[string]string{"query": "abc", "page": "ask"}, true)
}
