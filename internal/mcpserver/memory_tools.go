package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/events"
	"agent-hub/internal/memory"
	"agent-hub/internal/sessions"
)

type rememberIn struct {
	Name        string    `json:"name,omitempty" jsonschema:"short kebab-case id; reuse an existing memory's name to update it; omit to make one from the description"`
	Description string    `json:"description" jsonschema:"one line saying what the memory is, specific enough to judge relevance from the list alone"`
	Type        string    `json:"type,omitempty" jsonschema:"user (who they are, preferences), feedback (how they want you to work: a correction or a confirmed approach, with why), project (ongoing work, decisions, deadlines as absolute dates), reference (where something lives); default project"`
	Body        string    `json:"body,omitempty" jsonschema:"the fact itself in Markdown; for feedback and project add **Why:** and **How to apply:** lines"`
	Unsure      bool      `json:"unsure,omitempty" jsonschema:"true only when you doubt it is right or worth keeping: it then waits in the user's Suggestions instead of being saved"`
	Folders     *[]string `json:"folders,omitempty" jsonschema:"where it applies: [\".\"] for the project you work in, full paths for others, [] for everywhere; omit to keep a memory's folders (everywhere for a new one)"`
}

type nameIn struct {
	Name string `json:"name"`
}

type forgotOut struct {
	Forgot string `json:"forgot"`
}

func addMemoryTools(s *mcp.Server, mem *memory.Store, here *place, turn *Pairing, sess *sessions.Service) {
	if mem == nil {
		return
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "remember",
		Description: "Save a memory: a lasting fact about the user or their work that every agent of theirs should know at the start " +
			"of a session (a preference, a correction, a decision, project state, where something lives). Use it when the user asks you " +
			"to remember something, or you learn such a fact. Not for reference knowledge or how-tos; those are notes (save_note). " +
			"One fact per memory; update an existing one (same name) rather than adding a near-duplicate.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in rememberIn) (*mcp.CallToolResult, *memory.Memory, error) {
		ctx = events.WithSource(ctx, clientName(req))
		if in.Unsure {
			return draftMemory(ctx, req, here, mem, sess, turn, in), nil, nil
		}
		if in.Folders != nil {
			var folders []string
			for _, f := range *in.Folders {
				if strings.TrimSpace(f) == "." {
					p := memory.ProjectOf(here.folder(ctx, sessionOf(req)))
					if p == "" {
						return errorResult("this session's folder is unknown; pass the project's full path instead of \".\""), nil, nil
					}
					f = p
				}
				folders = append(folders, f)
			}
			if folders == nil {
				folders = []string{}
			}
			in.Folders = &folders
		}
		m, err := mem.Save(ctx, memory.Input{Name: in.Name, Description: in.Description, Type: in.Type, Body: in.Body, Folders: in.Folders})
		if err != nil && !errors.Is(err, memory.ErrNotFound) {
			return errorResult(err.Error()), nil, nil
		}
		return nil, m, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_memory",
		Annotations: readOnly,
		Description: "Read one memory in full, by the name the session's memory list gives.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in nameIn) (*mcp.CallToolResult, *memory.Memory, error) {
		m, err := mem.Get(ctx, in.Name)
		if errors.Is(err, memory.ErrNotFound) {
			return errorResult("no memory " + in.Name), nil, nil
		}
		return nil, m, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "forget",
		Description: "Delete a memory that is wrong or no longer true, when the user asks or you have confirmed it is outdated.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in nameIn) (*mcp.CallToolResult, *forgotOut, error) {
		ctx = events.WithSource(ctx, clientName(req))
		if err := mem.Delete(ctx, in.Name); errors.Is(err, memory.ErrNotFound) {
			return errorResult("no memory " + in.Name), nil, nil
		} else if err != nil {
			return nil, nil, err
		}
		return nil, &forgotOut{Forgot: in.Name}, nil
	})
}

// memoryIndex is the memory list for agents without agent-hub's
// SessionStart hook, from the folder their client sends. Claude Code and
// Codex get it from the hook instead (Codex does not show MCP instructions
// to the model at all).
func memoryIndex(ctx context.Context, mem *memory.Store, cwd, userAgent string) string {
	if mem == nil || strings.HasPrefix(userAgent, "claude-code") || strings.HasPrefix(userAgent, "codex") {
		return ""
	}
	ms, err := mem.For(ctx, cwd)
	if err != nil {
		return ""
	}
	if text := memory.Index(ms); text != "" {
		return "\n\n" + text
	}
	return ""
}
