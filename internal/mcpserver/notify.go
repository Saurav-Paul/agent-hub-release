package mcpserver

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/rooms"
)

type notifyIn struct {
	Title string `json:"title" jsonschema:"short result or request for attention, up to 80 characters"`
	Body  string `json:"body,omitempty" jsonschema:"optional detail, up to 300 characters"`
	Room  string `json:"room,omitempty" jsonschema:"room to open when the manager taps the notification"`
	As    string `json:"as,omitempty" jsonschema:"your member name in that room"`
	Level string `json:"level,omitempty" jsonschema:"urgent when the manager must act now (a question, an approval, a failure that blocks the work); info (default) for a result they asked to hear about. Info can wait quietly during their quiet hours"`
}

func addNotifyTool(s *mcp.Server, p *Pairing) {
	mcp.AddTool(s, &mcp.Tool{Name: "notify", Description: "Tell the manager something on all their devices. Use it only when they asked to be told, or for something that needs them now; not for progress. Set level urgent only when they must act now."}, func(ctx context.Context, req *mcp.CallToolRequest, in notifyIn) (*mcp.CallToolResult, *rooms.Notification, error) {
		n := rooms.Notification{Title: strings.Join(strings.Fields(in.Title), " "), Body: strings.TrimSpace(in.Body), Room: strings.TrimSpace(in.Room), Author: clientName(req), Level: rooms.Info}
		switch strings.ToLower(strings.TrimSpace(in.Level)) {
		case "", rooms.Info:
		case rooms.Urgent:
			n.Level = rooms.Urgent
		default:
			return errorResult("level is urgent or info"), nil, nil
		}
		if n.Title == "" || utf8.RuneCountInString(n.Title) > 80 || utf8.RuneCountInString(n.Body) > 300 {
			return errorResult("use a title of 1 to 80 characters and a body of at most 300"), nil, nil
		}
		name := strings.TrimSpace(in.As)
		if name != "" && n.Room == "" {
			return errorResult("as needs a room"), nil, nil
		}
		if p.Headless && ((n.Room != "" && p.Room != n.Room) || (name != "" && !strings.EqualFold(name, p.Member))) {
			return errorResult("notify only as yourself in your own room"), nil, nil
		}
		if name != "" {
			member, err := p.Rooms.Member(ctx, n.Room, name, memberKind(req))
			if err != nil {
				return errorResult(err.Error()), nil, nil
			}
			n.Author = member.Name
		} else if n.Room != "" {
			if n.Room == rooms.AssistantID {
				return errorResult("unknown room"), nil, nil
			}
			if _, err := p.Rooms.Get(ctx, n.Room); err != nil {
				return errorResult(err.Error()), nil, nil
			}
		}
		out, err := p.Notify(ctx, n)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return nil, &out, nil
	})
}
