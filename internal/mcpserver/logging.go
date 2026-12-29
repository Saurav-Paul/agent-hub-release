package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/activity"
)

// logCalls records every tool call and every session start in the activity log.
func logCalls(log *activity.Log, here *place) mcp.Middleware {
	return logSession(log, here, false)
}

func logSession(log *activity.Log, here *place, private bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if log == nil || (method != "tools/call" && method != "initialize") {
				return next(ctx, method, req)
			}
			start := time.Now()
			res, err := next(ctx, method, req)
			e := activity.Entry{At: start, DurationMS: time.Since(start).Milliseconds()}
			if ss, ok := req.GetSession().(*mcp.ServerSession); ok && ss != nil {
				e.Session = ss.ID()
				if method == "tools/call" {
					e.Folder = here.folder(ctx, ss)
				}
			} else if method == "initialize" && here != nil {
				e.Folder = here.header
			}
			switch method {
			case "initialize":
				p, _ := req.GetParams().(*mcp.InitializeParams)
				if p == nil || p.ClientInfo == nil {
					return res, err
				}
				e.Kind, e.Actor, e.Tool = "session", p.ClientInfo.Name, "session started"
				b, _ := json.Marshal(map[string]string{"client": p.ClientInfo.Name, "version": p.ClientInfo.Version, "protocol": p.ProtocolVersion})
				e.Input = string(b)
			case "tools/call":
				p, _ := req.GetParams().(*mcp.CallToolParamsRaw)
				if p == nil {
					return res, err
				}
				e.Kind, e.Tool, e.Input = "call", p.Name, string(p.Arguments)
				e.Actor = "mcp"
				if r, ok := req.(*mcp.CallToolRequest); ok {
					e.Actor = clientName(r)
				}
				e.Server, e.Target = targetOf(p.Name, p.Arguments)
				e.Output, e.Error = resultText(res, err)
				if private {
					// Keep operational metadata without copying the chat to Activity.
					e.Input, e.Output, e.Target = "", "", ""
					if e.Error != "" {
						e.Error = "Assistant tool failed"
					}
				}
			}
			log.Add(e)
			return res, err
		}
	}
}

// targetOf is what a call acts on: the downstream server and tool for the
// gateway tools, the note or library item for the others.
func targetOf(tool string, raw json.RawMessage) (server, target string) {
	var in map[string]any
	json.Unmarshal(raw, &in)
	str := func(k string) string { s, _ := in[k].(string); return s }
	switch tool {
	case "call_tool":
		return str("server"), str("tool")
	case "describe_server":
		return str("server"), ""
	}
	for _, k := range []string{"slug", "name", "title"} {
		if s := str(k); s != "" {
			return "", s
		}
	}
	return "", ""
}

// resultText is what the agent got back, and the error if the call failed.
func resultText(res mcp.Result, err error) (output, errText string) {
	if err != nil {
		return "", err.Error()
	}
	r, ok := res.(*mcp.CallToolResult)
	if !ok || r == nil {
		return "", ""
	}
	var parts []string
	for _, c := range r.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			parts = append(parts, c.Text)
		case *mcp.ImageContent:
			parts = append(parts, "[image "+c.MIMEType+"]")
		case *mcp.EmbeddedResource:
			if c.Resource != nil {
				parts = append(parts, "[resource "+c.Resource.URI+"]\n"+c.Resource.Text)
			}
		default:
			b, _ := json.Marshal(c)
			parts = append(parts, string(b))
		}
	}
	output = strings.Join(parts, "\n\n")
	if r.IsError {
		errText = output
		if len(errText) > 300 {
			errText = errText[:300] + "…"
		}
	}
	return output, errText
}
