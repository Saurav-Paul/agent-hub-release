package mcpserver

import (
	"context"
	"time"

	"agent-hub/internal/rooms"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Only the assistant endpoint registers these tools. Its allowlist is also
// enforced on calls, independently of what the client chooses to display.
func AssistantTools(s *mcp.Server, rs *rooms.Store) *mcp.Server {
	type find struct {
		Query  string `json:"query,omitempty" jsonschema:"search the text of messages across rooms, or omit to read a room by id"`
		Room   string `json:"room,omitempty"`
		Before int64  `json:"before,omitempty"`
	}
	type matches struct {
		Hits []rooms.SearchHit `json:"hits,omitempty"`
		Page *rooms.History    `json:"page,omitempty"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "find_messages", Annotations: readOnly, Description: "Search all rooms, or read a room by id without joining or marking it read."}, func(ctx context.Context, _ *mcp.CallToolRequest, in find) (*mcp.CallToolResult, matches, error) {
		var out matches
		var err error
		if in.Room == rooms.AssistantID {
			return errorResult("Private room"), out, nil
		}
		if in.Query != "" {
			out.Hits, err = rs.Search(ctx, in.Room, in.Query, 25)
		} else if in.Room != "" {
			out.Page, err = rs.History(ctx, in.Room, in.Before, 30)
		} else {
			return errorResult("Supply a query or a room id"), out, nil
		}
		return nil, out, err
	})
	type schedules struct {
		Schedules []rooms.Schedule `json:"schedules"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "list_schedules", Annotations: readOnly, Description: "Read one-off and recurring schedules."}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, schedules, error) {
		list, err := rs.Schedules(ctx)
		return nil, schedules{list}, err
	})
	mcp.AddTool(s, &mcp.Tool{Name: "digest", Annotations: readOnly, Description: "Read the room digest and waiting items from the last 12 hours."}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *rooms.Digest, error) {
		d, err := rs.Digest(ctx, time.Now().Add(-12*time.Hour))
		return nil, d, err
	})
	type nav struct {
		Path string `json:"path"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "navigate", Description: "Open an in-app page only when requested. Use /rooms/<id>, /rooms/<id>#m-<message>, /projects/<slug>?task=<id>, /notes/<slug>, /docs/<slug>#<heading>, /schedules, /digest or another page. No external URLs."}, func(ctx context.Context, _ *mcp.CallToolRequest, in nav) (*mcp.CallToolResult, *rooms.Message, error) {
		m, err := rs.Assistant.Navigate(ctx, in.Path)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, m, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "propose_action", Description: "Ask the manager for explicit confirmation. create_room opens an empty room, add_task adds a to-do, one_off schedules a read-only check with the current agent and model, post_message sends as manager to the room or given thread. Nothing runs until confirmed."}, func(ctx context.Context, _ *mcp.CallToolRequest, in rooms.AssistantAction) (*mcp.CallToolResult, *rooms.Message, error) {
		m, err := rs.Assistant.Propose(ctx, in)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, m, nil
	})
	return OnlyTools(s, rooms.AssistantTools)
}
