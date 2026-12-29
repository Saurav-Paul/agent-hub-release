package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/events"
	"agent-hub/internal/scope"
)

type setScopeIn struct {
	Kind    string   `json:"kind" jsonschema:"skill, agent or server"`
	Name    string   `json:"name"`
	Folders []string `json:"folders" jsonschema:"full paths where it may be used (and their subfolders); \".\" means the folder you work in; an empty list makes it available everywhere"`
}

type setScopeOut struct {
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Folders []string `json:"folders"`
	Note    string   `json:"note"`
}

func addScopeTool(s *mcp.Server, scopes *scope.Store, here *place) {
	if scopes == nil {
		return
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "set_scope",
		Description: "Limit one of the user's skills, agents or MCP servers to folders, or make it available everywhere again " +
			"(empty folders). Outside its folders an agent doesn't see it. Do this when the user asks, or after asking them.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in setScopeIn) (*mcp.CallToolResult, *setScopeOut, error) {
		ctx = events.WithSource(ctx, clientName(req))
		var folders []string
		for _, f := range in.Folders {
			if strings.TrimSpace(f) == "." {
				cwd := here.folder(ctx, sessionOf(req))
				if cwd == "" {
					return errorResult("can't tell which folder this session works in; give the full path"), nil, nil
				}
				f = cwd
			}
			folders = append(folders, f)
		}
		got, err := scopes.Set(ctx, strings.ToLower(in.Kind), in.Name, folders)
		if errors.Is(err, scope.ErrInvalid) || err != nil && strings.Contains(err.Error(), "not found") {
			return errorResult(err.Error()), nil, nil
		}
		if err != nil {
			return errorResult("couldn't change it: " + err.Error()), nil, nil
		}
		out := &setScopeOut{Kind: in.Kind, Name: in.Name, Folders: got}
		if len(got) == 0 {
			out.Note = "Available everywhere."
		} else {
			out.Note = "Only available in these folders and below."
		}
		if out.Folders == nil {
			out.Folders = []string{}
		}
		return nil, out, nil
	})
}
