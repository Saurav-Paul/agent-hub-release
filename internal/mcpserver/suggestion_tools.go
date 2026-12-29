package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"agent-hub/internal/library"
	"agent-hub/internal/memory"
	"agent-hub/internal/sessions"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The user's review queue: notes and memories sessions proposed, and changes
// to skills and agents. Agents file suggestions on their own; reviewing them
// is the user's, so these tools act only when the user asks in the session.
// Headless room agents never get them: their endpoint offers an allowlist.

// Suggestion is one open suggestion, whichever queue it is in. Its ref says
// both: note:6, memory:3, skill:2, agent:4.
type Suggestion struct {
	Ref     string   `json:"ref"`
	Kind    string   `json:"kind"`
	Title   string   `json:"title"`
	Why     string   `json:"why"`
	From    string   `json:"from"`
	Created string   `json:"created"`
	Area    string   `json:"area,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Type    string   `json:"type,omitempty"`
	Scope   string   `json:"scope,omitempty"`
	// Folder is where the session ran: a project-scoped memory applies there.
	Folder string `json:"folder,omitempty"`
	// UpdateOf names the memory this one would overwrite.
	UpdateOf string `json:"update_of,omitempty"`
	// Body is the note or memory.
	Body string `json:"body,omitempty"`
	// Before and After are a skill or agent now and as it would become:
	// description, body and any other files the suggestion edits.
	Before *library.Change `json:"before,omitempty"`
	After  *library.Change `json:"after,omitempty"`
	// Stale says why a skill change no longer applies.
	Stale string `json:"stale,omitempty"`
}

type listSuggestionsOut struct {
	Suggestions []Suggestion `json:"suggestions"`
}

type decideIn struct {
	Ref    string `json:"ref" jsonschema:"the suggestion's ref from list_suggestions, e.g. note:6 or skill:2"`
	Action string `json:"action" jsonschema:"accept or dismiss"`
	// Edits apply to notes and memories only: what to change before keeping it.
	Title *string   `json:"title,omitempty" jsonschema:"notes and memories: a better title or description"`
	Body  *string   `json:"body,omitempty" jsonschema:"notes and memories: the corrected text"`
	Tags  *[]string `json:"tags,omitempty" jsonschema:"notes: the tags to keep"`
	Area  *string   `json:"area,omitempty" jsonschema:"notes: the area"`
	Type  *string   `json:"type,omitempty" jsonschema:"memories: user, feedback, project or reference"`
	Scope *string   `json:"scope,omitempty" jsonschema:"memories: project or everywhere"`
}

type decideOut struct {
	Ref    string `json:"ref"`
	Status string `json:"status"`
	Result string `json:"result,omitempty"`
}

func addSuggestionTools(s *mcp.Server, sess *sessions.Service, lib *library.Store) {
	if sess == nil || lib == nil {
		return
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_suggestions",
		Annotations: readOnly,
		Description: "The user's open suggestions: notes and memories agents proposed at the end of sessions, and " +
			"changes to skills and agents (suggest_improvement). Use it when the user asks you to go through their " +
			"suggestions. Each has a ref for decide_suggestion.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *listSuggestionsOut, error) {
		out := &listSuggestionsOut{Suggestions: []Suggestion{}}
		caps, err := sess.Captures(ctx, "open")
		if err != nil {
			return nil, nil, err
		}
		for _, c := range caps {
			out.Suggestions = append(out.Suggestions, Suggestion{
				Ref: fmt.Sprintf("%s:%d", c.Kind, c.ID), Kind: c.Kind, Title: c.Title, Why: c.Why, From: c.Agent,
				Created: c.CreatedAt, Area: c.Area, Tags: c.Tags, Type: c.Type, Scope: c.Scope, Body: c.Body,
				Folder: c.Folder, UpdateOf: c.UpdateOf,
			})
		}
		props, err := lib.Proposals(ctx, "open")
		if err != nil {
			return nil, nil, err
		}
		for _, p := range props {
			out.Suggestions = append(out.Suggestions, Suggestion{
				Ref: fmt.Sprintf("%s:%d", p.Kind, p.ID), Kind: string(p.Kind), Title: p.Name, Why: p.Reason,
				From: p.Source, Created: p.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"), Stale: p.Error,
				Before: p.Before, After: p.After,
			})
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "decide_suggestion",
		Description: "Accept or dismiss one of the user's suggestions, by its ref from list_suggestions. Only when the " +
			"user has asked you in this session to review suggestions, and only as they decide or agree: never to " +
			"approve your own suggestion on your own. Accepting a note or memory saves it, with any edits you pass; " +
			"accepting a skill or agent change saves it as a new version. What is saved stays credited to the agent " +
			"that proposed it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in decideIn) (*mcp.CallToolResult, *decideOut, error) {
		kind, idText, ok := strings.Cut(in.Ref, ":")
		id, err := strconv.ParseInt(idText, 10, 64)
		if !ok || err != nil || id <= 0 {
			return errorResult("ref must look like note:6 or skill:2, as list_suggestions gives it"), nil, nil
		}
		if in.Action != "accept" && in.Action != "dismiss" {
			return errorResult("action must be accept or dismiss"), nil, nil
		}
		out := &decideOut{Ref: in.Ref, Status: in.Action + "ed"}
		if in.Action == "dismiss" {
			out.Status = "dismissed"
		}
		switch kind {
		case "note", "memory":
			if kind == "note" && (in.Type != nil || in.Scope != nil) {
				return errorResult("type and scope are for memories; a note takes title, body, tags and area"), nil, nil
			}
			if kind == "memory" && (in.Tags != nil || in.Area != nil) {
				return errorResult("tags and area are for notes; a memory takes title, body, type and scope"), nil, nil
			}
			if err := sameCaptureKind(ctx, sess, id, kind, in.Scope != nil); err != nil {
				return errorResult(err.Error()), nil, nil
			}
			if in.Action == "dismiss" {
				err = sess.Dismiss(ctx, id)
			} else {
				var c *sessions.Capture
				c, err = sess.Accept(ctx, id, sessions.Edit{Title: in.Title, Body: in.Body, Tags: in.Tags, Area: in.Area, Type: in.Type, Scope: in.Scope})
				if c != nil {
					out.Result = c.Result
				}
			}
		case "skill", "agent":
			if in.Title != nil || in.Body != nil || in.Tags != nil || in.Area != nil || in.Type != nil || in.Scope != nil {
				return errorResult("edits apply to notes and memories; to change a skill suggestion, accept it and then edit the skill, or dismiss it"), nil, nil
			}
			p, perr := lib.Proposal(ctx, id)
			if perr != nil || string(p.Kind) != kind {
				return errorResult("no " + kind + " suggestion " + idText), nil, nil
			}
			if in.Action == "dismiss" {
				err = lib.Dismiss(ctx, id)
			} else {
				var it *library.Item
				it, err = lib.Accept(ctx, id, nil)
				// A new skill is served by agent-hub, like the built-in ones, so
				// nothing has to be installed anywhere.
				if err == nil && p.New && p.Kind == library.Skill {
					it, err = lib.SetServed(ctx, p.Kind, p.Name, true)
				}
				if it != nil {
					out.Result = fmt.Sprintf("%s %s v%d", it.Kind, it.Name, it.Version)
				}
			}
		default:
			return errorResult("ref must start with note, memory, skill or agent"), nil, nil
		}
		if errors.Is(err, sessions.ErrNotFound) || errors.Is(err, library.ErrNotFound) {
			return errorResult("no suggestion " + in.Ref), nil, nil
		}
		if errors.Is(err, memory.ErrInvalid) || errors.Is(err, library.ErrInvalid) || errors.Is(err, library.ErrConflict) {
			return errorResult(err.Error()), nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})
}

// sameCaptureKind stops note:3 from accepting memory 3.
// It also refuses a scope edit on a memory update, which would do nothing:
// an update keeps the memory's own scope.
func sameCaptureKind(ctx context.Context, sess *sessions.Service, id int64, kind string, scopeEdited bool) error {
	caps, err := sess.Captures(ctx, "open")
	if err != nil {
		return err
	}
	for _, c := range caps {
		if c.ID == id {
			if c.Kind != kind {
				return fmt.Errorf("suggestion %d is a %s, not a %s", id, c.Kind, kind)
			}
			if scopeEdited && c.UpdateOf != "" {
				return fmt.Errorf("this updates the memory %s, which keeps its own scope; change that with set_scope", c.UpdateOf)
			}
			return nil
		}
	}
	return fmt.Errorf("no open %s suggestion %d", kind, id)
}
