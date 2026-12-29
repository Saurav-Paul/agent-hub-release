package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/kb"
	"agent-hub/internal/memory"
	"agent-hub/internal/sessions"
)

// Notes and memories an agent is unsure of are drafts: each waits in
// Suggestions for the manager to keep, edit or dismiss. Everything else
// an agent saves is saved directly.

// draftFrom is who a draft comes from. A headless member: its kind of
// agent, its room and the room's folder. Any other agent: its client and
// folder, with the MCP session as where it came up.
func draftFrom(ctx context.Context, req *mcp.CallToolRequest, here *place, turn *Pairing) (sessions.Capture, error) {
	if turn == nil || !turn.Headless {
		agent := "claude"
		if strings.HasPrefix(clientName(req), "codex") {
			agent = "codex"
		}
		session := "mcp"
		if ss := sessionOf(req); ss != nil && ss.ID() != "" {
			session = "mcp-" + ss.ID()
		}
		return sessions.Capture{Agent: agent, Session: session, Folder: here.folder(ctx, sessionOf(req)),
			Why: "The agent was not sure about it and left it for you to decide."}, nil
	}
	if turn.Rooms == nil || turn.Room == "" || turn.Member == "" {
		return sessions.Capture{}, errors.New("agent-hub cannot tell which room this turn is in, so it cannot file a suggestion")
	}
	m, err := turn.Rooms.HeadlessMember(ctx, turn.Room, turn.Member)
	if err != nil {
		return sessions.Capture{}, err
	}
	r, err := turn.Rooms.Get(ctx, turn.Room)
	if err != nil {
		return sessions.Capture{}, err
	}
	return sessions.Capture{Agent: m.Kind, Session: r.ID, Folder: r.Folder,
		Why: fmt.Sprintf("%s, a headless agent in the room %q, was not sure about it.", m.Name, r.Title)}, nil
}

func draftNote(ctx context.Context, req *mcp.CallToolRequest, here *place, store *kb.Store, sess *sessions.Service, turn *Pairing, in saveIn) *mcp.CallToolResult {
	if sess == nil {
		return errorResult("suggestions are not available here")
	}
	c, err := draftFrom(ctx, req, here, turn)
	if err != nil {
		return errorResult(err.Error())
	}
	c.Kind, c.Title, c.Body, c.Tags = "note", in.Title, in.Body, in.Tags
	if in.Area != nil {
		c.Area = *in.Area
	}
	if in.Version > 0 {
		old, err := store.Get(ctx, in.Slug)
		if errors.Is(err, kb.ErrNotFound) {
			return errorResult("no note " + in.Slug + " to update; leave version out to suggest a new note")
		}
		if err != nil {
			return errorResult(err.Error())
		}
		if old.Version != in.Version {
			return errorResult(fmt.Sprintf("%s is at version %d now; call get_note and retry with its version", in.Slug, old.Version))
		}
		c.UpdateOf = fmt.Sprintf("%s@%d", in.Slug, in.Version)
		// Left out, tags and area stay as the note has them.
		if in.Tags == nil {
			c.Tags = old.Tags
		}
		if in.Area == nil {
			c.Area = old.Area
		}
	}
	got, err := sess.Propose(ctx, c)
	if err != nil {
		return errorResult(err.Error())
	}
	what := "a new note"
	if c.UpdateOf != "" {
		what = "this change to " + in.Slug
	}
	return textResult(fmt.Sprintf("Filed %s as suggestion note:%d, since you were unsure: the manager keeps, edits or dismisses it "+
		"in Suggestions. Do not save it again.", what, got.ID))
}

func draftMemory(ctx context.Context, req *mcp.CallToolRequest, here *place, mem *memory.Store, sess *sessions.Service, turn *Pairing, in rememberIn) *mcp.CallToolResult {
	if sess == nil {
		return errorResult("suggestions are not available here")
	}
	c, err := draftFrom(ctx, req, here, turn)
	if err != nil {
		return errorResult(err.Error())
	}
	c.Kind, c.Title, c.Body, c.Type = "memory", in.Description, in.Body, in.Type
	if strings.TrimSpace(c.Body) == "" {
		c.Body = in.Description
	}
	c.Scope = "everywhere"
	if in.Folders != nil && len(*in.Folders) > 0 {
		c.Scope = "project"
	}
	if in.Name != "" {
		if _, err := mem.Get(ctx, in.Name); err == nil {
			c.UpdateOf = in.Name
		}
	}
	got, err := sess.Propose(ctx, c)
	if err != nil {
		return errorResult(err.Error())
	}
	return textResult(fmt.Sprintf("Filed this memory as suggestion memory:%d, since you were unsure: the manager keeps, edits or "+
		"dismisses it in Suggestions. Do not save it again.", got.ID))
}

func textResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}
