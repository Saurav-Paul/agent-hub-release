package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/gateway"
	"agent-hub/internal/rooms"
)

// maxIndex keeps the server list inside what clients show of instructions.
const maxIndex = 1200

type serverInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Transport   string `json:"transport"`
	Connected   bool   `json:"connected"`
}

type listServersOut struct {
	Servers []serverInfo `json:"servers"`
}

type describeIn struct {
	Server string `json:"server" jsonschema:"server name, as list_servers returns it"`
}

type toolInfo struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	InputSchema any    `json:"input_schema"`
}

type describeOut struct {
	Server string     `json:"server"`
	Tools  []toolInfo `json:"tools"`
}

type callIn struct {
	Server    string         `json:"server" jsonschema:"server name"`
	Tool      string         `json:"tool" jsonschema:"tool name, as describe_server returns it"`
	Arguments map[string]any `json:"arguments,omitempty" jsonschema:"the tool's arguments, matching its input_schema"`
}

// headlessServer is the server's settings when the caller is a headless
// room agent, nil otherwise: its Headless says what the agent may do, and
// its UpdatedAt is the revision a call is decided on and run against.
func headlessServer(ctx context.Context, gw *gateway.Gateway, turn *Pairing, name string) *gateway.Server {
	if turn == nil || !turn.Headless {
		return nil
	}
	sv, err := gw.Registry().Get(ctx, name)
	if err != nil || !sv.Enabled {
		return &gateway.Server{Name: name, Headless: gateway.HeadlessOff}
	}
	return sv
}

func addGatewayTools(s *mcp.Server, gw *gateway.Gateway, here *place, turn *Pairing) {
	headless := turn != nil && turn.Headless
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_servers",
		Annotations: readOnly,
		Description: "List the other MCP servers reachable through agent-hub.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, listServersOut, error) {
		servers, err := gw.Registry().List(ctx)
		if err != nil {
			return nil, listServersOut{}, err
		}
		out := listServersOut{Servers: []serverInfo{}}
		for _, sv := range servers {
			if headless && sv.Headless == gateway.HeadlessOff {
				continue
			}
			if ok, _ := here.allows(ctx, req, "server", sv.Name); sv.Enabled && ok {
				out.Servers = append(out.Servers, serverInfo{sv.Name, sv.Description, sv.Transport, gw.Connected(sv.Name)})
			}
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "describe_server",
		Annotations: readOnly,
		Description: "List a server's tools with their input schemas. Starts the server if it is not running.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in describeIn) (*mcp.CallToolResult, describeOut, error) {
		if ok, why := here.allows(ctx, req, "server", in.Server); !ok {
			return errorResult(why), describeOut{}, nil
		}
		if sv := headlessServer(ctx, gw, turn, in.Server); sv != nil && sv.Headless == gateway.HeadlessOff {
			return errorResult(in.Server + " is not available to headless agents; the manager can allow it on the Servers page"), describeOut{}, nil
		}
		tools, err := gw.Tools(ctx, in.Server)
		if err != nil {
			return errorResult(err.Error()), describeOut{}, nil
		}
		out := describeOut{Server: in.Server, Tools: []toolInfo{}}
		for _, t := range tools {
			out.Tools = append(out.Tools, toolInfo{t.Name, t.Description, t.InputSchema})
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "call_tool",
		Description: "Run a tool on another MCP server and return its result unchanged. Call describe_server first for the tool's arguments.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in callIn) (*mcp.CallToolResult, any, error) {
		if ok, why := here.allows(ctx, req, "server", in.Server); !ok {
			return errorResult(why), nil, nil
		}
		rev := ""
		var approval int64
		if headless {
			sv := headlessServer(ctx, gw, turn, in.Server)
			var refused *mcp.CallToolResult
			approval, refused = headlessCall(ctx, turn, sv, in)
			if refused != nil {
				return refused, nil, nil
			}
			rev = sv.UpdatedAt // run on the settings it was decided on
		}
		res, err := gw.CallAt(ctx, in.Server, rev, in.Tool, in.Arguments)
		if connectFailure(res, err) {
			hint := "The server could not be reached. It may need the VPN. Tell the manager."
			if approval != 0 {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				defer cancel()
				if restored, _ := turn.Rooms.RestoreToolApproval(cleanup, turn.Room, approval); restored {
					hint += " The approval is still available for the same call."
				}
			}
			if err != nil {
				return errorResult(err.Error() + "\n" + hint), nil, nil
			}
			res.Content = append(res.Content, &mcp.TextContent{Text: hint})
		}
		if errors.Is(err, gateway.ErrChanged) {
			return errorResult(in.Server + "'s settings changed just now; call again to be decided on the new ones"), nil, nil
		}
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		// Hand back the downstream result as is, structured output included.
		return &mcp.CallToolResult{Content: res.Content, StructuredContent: res.StructuredContent, IsError: res.IsError}, nil, nil
	})
}

// serverIndex is the "Servers:" block appended to the instructions.
func serverIndex(ctx context.Context, reg *gateway.Registry, here *place, turn *Pairing) string {
	servers, err := reg.List(ctx)
	if err != nil || len(servers) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nServers reachable through call_tool:")
	for _, sv := range servers {
		if !sv.Enabled || (turn != nil && turn.Headless && sv.Headless == gateway.HeadlessOff) {
			continue
		}
		line := fmt.Sprintf("\n- %s", sv.Name)
		if turn != nil && turn.Headless && sv.Headless == gateway.HeadlessAsk {
			line += " (each call waits for the manager's approval)"
		}
		if sv.Description != "" {
			line += ": " + sv.Description
		}
		if note, show := here.indexNote(ctx, "server", sv.Name); !show {
			continue
		} else {
			line += note
		}
		if b.Len()+len(line) > maxIndex {
			b.WriteString("\n- … more: call list_servers")
			break
		}
		b.WriteString(line)
	}
	return b.String()
}

// headlessCall decides a headless room agent's call: nil lets it run. A
// server set to ask runs a call only once the manager has approved that
// call, with those arguments, in the agent's room.
func headlessCall(ctx context.Context, turn *Pairing, sv *gateway.Server, in callIn) (int64, *mcp.CallToolResult) {
	level := sv.Headless
	if level != gateway.HeadlessAllow && level != gateway.HeadlessAsk {
		return 0, errorResult(in.Server + " is not available to headless agents; the manager can allow it on the Servers page")
	}
	if turn.Rooms == nil || turn.Room == "" || turn.Member == "" {
		return 0, errorResult("agent-hub cannot tell which room this turn is in, so it cannot call " + in.Server)
	}
	if _, err := turn.Rooms.HeadlessMember(ctx, turn.Room, turn.Member); err != nil {
		return 0, errorResult(err.Error())
	}
	if err := turn.Rooms.RecordServerUse(ctx, turn.Room, in.Server); err != nil {
		return 0, errorResult(err.Error())
	}
	if level == gateway.HeadlessAllow {
		return 0, nil
	}
	// An approval holds for the server's settings when it was asked.
	state, msg, err := turn.Rooms.AskTool(ctx, turn.Room, turn.Member, in.Server, sv.UpdatedAt, in.Tool, in.Arguments)
	if err != nil {
		return 0, errorResult(err.Error())
	}
	switch state {
	case rooms.CallApproved:
		return msg, nil
	case rooms.CallWaiting:
		return 0, errorResult(fmt.Sprintf("#%d still waits for the manager's approval. Go on with other work, or end your turn: "+
			"you are woken when the manager decides, and then call this again with exactly the same arguments.", msg))
	case rooms.CallDeclined:
		return 0, errorResult(fmt.Sprintf("The manager did not approve #%d, so this call did not run. Read the room for why "+
			"before asking again; calling again posts a new request.", msg))
	}
	return 0, errorResult(fmt.Sprintf("This call needs the manager's approval, so it did not run yet: agent-hub asked in the room as #%d. "+
		"Go on with other work, or end your turn. You are woken when the manager decides; if they approve, call call_tool again "+
		"with exactly the same server, tool and arguments, and it runs once.", msg))
}

// Only explicit connection setup failures are safe to retry. A read
// timeout or a lost response may follow a successful write.
var dialFailure = regexp.MustCompile(`(?i)(?:^|[\s:])(?:connect (?:ETIMEDOUT|ECONNREFUSED|ENETUNREACH|EHOSTUNREACH)|getaddrinfo (?:ENOTFOUND|EAI_AGAIN)|dial (?:tcp[46]?|udp) [^\n]*?: (?:connect: )?(?:connection refused|i/o timeout|no route to host|network is unreachable|no such host))\b`)

func connectFailure(res *mcp.CallToolResult, err error) bool {
	if err != nil {
		var op *net.OpError
		if errors.As(err, &op) {
			return op.Op == "dial"
		}
		return dialFailure.MatchString(err.Error())
	}
	if res != nil && res.IsError {
		for _, c := range res.Content {
			if t, ok := c.(*mcp.TextContent); ok && dialFailure.MatchString(t.Text) {
				return true
			}
		}
	}
	return false
}
