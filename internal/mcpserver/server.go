// Package mcpserver exposes agent-hub to coding agents over MCP.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/activity"
	"agent-hub/internal/events"
	"agent-hub/internal/gateway"
	"agent-hub/internal/kb"
	"agent-hub/internal/library"
	"agent-hub/internal/memory"
	"agent-hub/internal/rooms"
	"agent-hub/internal/scope"
	"agent-hub/internal/sessions"
	"agent-hub/internal/vault"
)

// Instructions reach the agent at session start. Clients truncate long ones,
// so this stays short and points at tools for everything else.
const instructions = `agent-hub is the user's personal knowledge base, shared across all their coding agents.
- Before answering from memory about the user's tools, setup, conventions or past fixes, call search_knowledge.
- Memories are short lasting facts about the user and their work (preferences, corrections, decisions, project state). When the user asks you to remember something, call remember; get_memory reads one, forget removes one. They reach every agent the user runs, Claude Code and Codex alike. Claude Code's own memory files are synced into agent-hub, so Claude Code may keep saving project memories there; use remember for one that should apply everywhere.
- Problems solved before are kept as notes tagged case. When the user brings a bug, error or failure, search_knowledge for its symptoms first and check a matching case's cause before investigating; when one is resolved after real investigation, save or update its case (get_skill case has the shape).
- Read the built-in Docs with get_docs before answering questions about agent-hub or updating or removing it. Use get_docs with no arguments to list pages, query to search, or page to read.
- When you learn something worth keeping (a non-obvious fix, gotcha, technique), save it with save_note. To change an existing note, get_note first and pass its version. Notes, memories and board tasks are saved directly; pass unsure: true only when you doubt one, and it waits in the user's Suggestions instead.
- Each note sits in one area (a broad part of the user's life or work, listed below). Give a new note the area it fits; reuse an existing area rather than inventing a near-duplicate, and leave it out only when none fits.
- Notes link to each other with [[slug]]. get_note shows a note's links both ways; follow them for context, and link a note you write to the notes it builds on.
- Other MCP servers are reachable through this one: describe_server shows a server's tools, call_tool runs one.
- Secrets live in the vault (list_vault, save_vault_entry); never write one into a file, note or config.
- Skills, agents and servers are available everywhere unless limited to folders; set_scope changes that. When you add or suggest something that only makes sense in one project, ask the user whether it should be everywhere or only there.
- The user's projects each have a work board. Use project_task to add a task with status todo when the user asks for one, or with status doing when you start work that is not on the board yet. When the conversation only discusses work for later and nobody does it (a follow-up, an open case, something with a deadline), add it with status todo so it is not forgotten; leave status out to suggest it only when you doubt the user wants it. For existing work, move it to doing by id, then done with a note when finished. Use review only when someone needs to check it. When several projects share your folder, give project for the one the work is about. Tell the user in one line. project_board shows what is open.
- The user's skills and subagents are kept here too (most are installed already; list_skills and get_skill read one that is not). When a skill or agent you used turned out wrong or incomplete, or a task you repeat deserves a skill, call suggest_improvement.`

type searchIn struct {
	Query string `json:"query" jsonschema:"words to search for, in any order"`
	Area  string `json:"area,omitempty" jsonschema:"only notes in this area; omit to search every area"`
	Limit int    `json:"limit,omitempty" jsonschema:"maximum results, default 10"`
}

type searchOut struct {
	Hits []kb.Hit `json:"hits"`
}

// noteOut is a note with the notes around it.
type noteOut struct {
	kb.Note
	LinksTo    []kb.Ref `json:"links_to"`
	LinkedFrom []kb.Ref `json:"linked_from"`
	Related    []kb.Ref `json:"related" jsonschema:"notes sharing its subject that neither links to nor from it"`
}

type savedOut struct {
	kb.Note
	Related      []kb.Ref `json:"related"`
	MissingLinks []string `json:"missing_links"`
	Next         string   `json:"next,omitempty"`
}

func refs(hits []kb.Hit) []kb.Ref {
	out := []kb.Ref{}
	for _, h := range hits {
		out = append(out, kb.Ref{Slug: h.Slug, Title: h.Title})
	}
	return out
}

type getIn struct {
	Slug string `json:"slug" jsonschema:"the note's slug, as search_knowledge returns it"`
}

type imageIn struct {
	Image string `json:"image" jsonschema:"the image's link as it appears in the Markdown (/api/images/<id>), or its id"`
}

type saveIn struct {
	Slug    string   `json:"slug" jsonschema:"short kebab-case id, unique across the knowledge base"`
	Title   string   `json:"title"`
	Body    string   `json:"body" jsonschema:"the note in Markdown"`
	Tags    []string `json:"tags,omitempty" jsonschema:"2 to 5 lowercase tags, reusing the tags in use listed in the instructions; required for a new note; omit on update to keep the note's tags"`
	Area    *string  `json:"area,omitempty" jsonschema:"the area the note belongs to, one of those listed in the instructions if it fits; omit on update to keep the note's area, empty string for none"`
	Version int      `json:"version,omitempty" jsonschema:"omit to create a note; to update, the version get_note returned"`
	Unsure  bool     `json:"unsure,omitempty" jsonschema:"true only when you doubt it is right or worth keeping: it then waits in the user's Suggestions instead of being saved"`
}

// New builds the server for one agent session. It is called per session so
// the instructions list the downstream servers registered right now.
// A hint about the tool's effects, independent of client approval policy.
// room_read updates read receipts and wake cursors. Use room_history for
// a read-only view. call_tool delegates to a server and may write.
var readOnly = &mcp.ToolAnnotations{ReadOnlyHint: true}

// New makes the MCP server for one session. cwdHeader is the caller's folder
// if its client sends one (Codex, configured to); Claude Code reports it as
// a root instead.
func New(ctx context.Context, store *kb.Store, lib *library.Store, gw *gateway.Gateway, v *vault.Store, log *activity.Log, scopes *scope.Store, mem *memory.Store, pairing *Pairing, sess *sessions.Service, cwdHeader, userAgent string) *mcp.Server {
	here := newPlace(scopes, cwdHeader)
	intro := instructions
	private := pairing != nil && pairing.Headless && pairing.Room == rooms.AssistantID
	if private {
		intro = "You are Ask, a private assistant. Answer in the chat. Use read tools for lookup and propose_action for manager changes. Actions need confirmation. Never join a room. Read get_docs before answering questions about agent-hub.\n"
	}
	// Claude Desktop can include server instructions in model context before
	// any tool is called. Keep personal indexes out of its initial handshake.
	if userAgent != "claude-desktop" {
		intro += memoryIndex(ctx, mem, cwdHeader, userAgent) + areaIndex(ctx, store) + serverIndex(ctx, gw.Registry(), here, pairing) + skillIndex(ctx, lib, here)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "agent-hub", Version: "0.1.0"},
		&mcp.ServerOptions{Instructions: intro})
	s.AddReceivingMiddleware(logSession(log, here, private))
	addDocsTool(s)
	addGatewayTools(s, gw, here, pairing)
	addLibraryTools(s, lib, here)
	addScopeTool(s, scopes, here)
	addMemoryTools(s, mem, here, pairing, sess)
	addRoomTools(s, pairing, here)
	if pairing != nil {
		addProjectTools(s, pairing, here)
	}
	addSuggestTool(s, lib)
	addSuggestionTools(s, sess, lib)
	addVaultTools(s, v, gw)

	mcp.AddTool(s, &mcp.Tool{
		Name:        "search_knowledge",
		Annotations: readOnly,
		Description: "Full-text search over the knowledge base. Returns slug, title, tags and a matching snippet; open a note with get_note.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, searchOut, error) {
		limit := in.Limit
		if limit <= 0 || limit > 50 {
			limit = 10
		}
		hits, err := store.Search(ctx, in.Query, in.Area, limit)
		if err != nil {
			return nil, searchOut{}, err
		}
		if hits == nil {
			hits = []kb.Hit{}
		}
		// Agents read matches as bold Markdown.
		for i := range hits {
			hits[i].Snippet = strings.NewReplacer(kb.MatchStart, "**", kb.MatchEnd, "**").Replace(hits[i].Snippet)
		}
		return nil, searchOut{Hits: hits}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_note",
		Annotations: readOnly,
		Description: "Read one note in full, with its version for later updates, the notes it links to, the notes " +
			"linking to it, and related notes not linked yet. Open those with get_note when the task needs more context.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getIn) (*mcp.CallToolResult, *noteOut, error) {
		n, err := store.Get(ctx, in.Slug)
		if errors.Is(err, kb.ErrNotFound) {
			return errorResult("no note " + in.Slug + "; search_knowledge finds notes by their words"), nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		l, err := store.Links(ctx, n.Slug, 3)
		if err != nil {
			return nil, nil, err
		}
		out := &noteOut{Note: *n, LinksTo: l.Outgoing, LinkedFrom: []kb.Ref{}, Related: refs(l.Related)}
		for _, b := range l.Backlinks {
			out.LinkedFrom = append(out.LinkedFrom, kb.Ref{Slug: b.Slug, Title: b.Title})
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_image",
		Annotations: readOnly,
		Description: "Look at an image pasted into a note or a room message. They appear in the Markdown as " +
			"![…](/api/images/<id>); pass that link or the id.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in imageIn) (*mcp.CallToolResult, any, error) {
		img, err := store.Image(ctx, in.Image)
		if errors.Is(err, kb.ErrNoImage) {
			return errorResult(err.Error()), nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: img.Data, MIMEType: img.Type}}}, nil, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "save_note",
		Description: "Create a note, or update one by passing the version you read. Fails if someone changed it since; read it again and retry. " +
			"Before saving a new note, search_knowledge for its subject: if a note already covers it, update that one instead; " +
			"otherwise link the notes it builds on with [[slug]] in the body. The reply lists related notes still unlinked; " +
			"link them before you finish.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in saveIn) (*mcp.CallToolResult, *savedOut, error) {
		ctx = events.WithSource(ctx, clientName(req))
		if in.Tags != nil || in.Version == 0 {
			in.Tags = kb.AgentTags(in.Tags)
			if len(in.Tags) == 0 {
				return errorResult("tags are required: " + kb.TagRule), nil, nil
			}
		}
		if in.Unsure {
			return draftNote(ctx, req, here, store, sess, pairing, in), nil, nil
		}
		n, err := store.Save(ctx, in.Slug, in.Title, in.Body, in.Tags, in.Area, in.Version)
		// Tool errors the agent can read and act on, not protocol failures.
		if errors.Is(err, kb.ErrConflict) {
			return errorResult(err.Error() + "; call get_note and retry with its version"), nil, nil
		}
		if errors.Is(err, kb.ErrInvalid) {
			return errorResult(err.Error()), nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		out := &savedOut{Note: *n, Related: []kb.Ref{}, MissingLinks: []string{}}
		if l, err := store.Links(ctx, n.Slug, 5); err == nil {
			out.Related = refs(l.Related)
			for _, r := range l.Outgoing {
				if r.Missing {
					out.MissingLinks = append(out.MissingLinks, r.Slug)
				}
			}
		}
		switch {
		case len(out.Related) > 0:
			out.Next = "Not done yet: these notes share this note's subject but are not linked. If one already covers it, " +
				"merge this into that note and delete nothing else. Otherwise save this note again (version " +
				strconv.Itoa(n.Version) + ") with [[slug]] links to the ones a reader would follow, e.g. a short " +
				"\"Related\" list at the end. One link is enough: links count both ways."
		case len(out.MissingLinks) > 0:
			out.Next = "missing_links point to notes that do not exist yet. Fine if you mean to write them; otherwise fix the slug."
		}
		return nil, out, nil
	})

	return s
}

// areaIndex names the areas and tags in use so agents file and tag notes
// the way the rest of the knowledge base is.
func areaIndex(ctx context.Context, store *kb.Store) string {
	areas, err := store.Areas(ctx)
	if err != nil || len(areas) == 0 {
		return ""
	}
	names := make([]string, len(areas))
	for i, a := range areas {
		names[i] = fmt.Sprintf("%s (%d)", a.Area, a.Count)
	}
	out := "\n\nKnowledge areas: " + strings.Join(names, ", ") + "."
	if tags, err := store.TagVocabulary(ctx, 60); err == nil && tags != "" {
		out += "\n\n" + kb.TagRule + "\nTags in use: " + tags + "."
	}
	return out
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

// clientName is the connected agent's own name (claude-code, codex-mcp-client, ...).
func clientName(req *mcp.CallToolRequest) string {
	if req != nil {
		// ClientInfo also handles request-scoped identity on newer MCP versions.
		if client := req.ClientInfo(); client != nil && client.Name != "" {
			return client.Name
		}
	}
	return "mcp"
}

// skillIndex lists the skills agent-hub serves instead of installing.
// Agents learn of installed skills from their own folders; these they can
// only know about from here.
func skillIndex(ctx context.Context, lib *library.Store, here *place) string {
	items, err := lib.ServedSkills(ctx)
	if err != nil || len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nSkills served by agent-hub. They work like installed skills: when a task matches a description, call get_skill with its name before starting and follow it, without asking the user first. If you have a skill of the same name installed, use that one.\n")
	for _, it := range items {
		note, show := here.indexNote(ctx, "skill", it.Name)
		if !show {
			continue
		}
		desc := it.Description
		if len(desc) > 300 {
			desc = desc[:300] + "…"
		}
		b.WriteString("- " + it.Name + ": " + desc + note + "\n")
	}
	return b.String()
}
