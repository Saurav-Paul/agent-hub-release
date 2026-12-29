package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/events"
	"agent-hub/internal/library"
)

type listSkillsIn struct {
	Kind  string `json:"kind,omitempty" jsonschema:"skill (default) or agent"`
	Query string `json:"query,omitempty" jsonschema:"words to search for in names, descriptions and instructions; omit to list all"`
}

type skillEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Files       int    `json:"files,omitempty"`
}

type listSkillsOut struct {
	Items []skillEntry `json:"items"`
}

type getSkillIn struct {
	Name string `json:"name"`
	Kind string `json:"kind,omitempty" jsonschema:"skill (default) or agent"`
	File string `json:"file,omitempty" jsonschema:"one of the skill's other files, by the path get_skill listed; omit for SKILL.md"`
}

type getSkillOut struct {
	Name    string   `json:"name"`
	Path    string   `json:"path"`
	Content string   `json:"content"`
	Files   []string `json:"files,omitempty"`
	Dir     string   `json:"dir,omitempty" jsonschema:"folder holding the skill's files, to run its scripts from"`
}

func addLibraryTools(s *mcp.Server, lib *library.Store, here *place) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_skills",
		Annotations: readOnly,
		Description: "List the user's skills (or, with kind agent, their subagent definitions) kept in agent-hub, with descriptions.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listSkillsIn) (*mcp.CallToolResult, listSkillsOut, error) {
		k, err := kindOf(in.Kind)
		if err != nil {
			return errorResult(err.Error()), listSkillsOut{}, nil
		}
		out := listSkillsOut{Items: []skillEntry{}}
		if in.Query != "" {
			hits, err := lib.Search(ctx, in.Query, k, 20)
			if err != nil {
				return nil, listSkillsOut{}, err
			}
			for _, h := range hits {
				if ok, _ := here.allows(ctx, req, string(k), h.Name); ok {
					out.Items = append(out.Items, skillEntry{Name: h.Name, Description: h.Description})
				}
			}
			return nil, out, nil
		}
		items, err := lib.List(ctx, k)
		if err != nil {
			return nil, listSkillsOut{}, err
		}
		for _, it := range items {
			if ok, _ := here.allows(ctx, req, string(k), it.Name); ok {
				out.Items = append(out.Items, skillEntry{it.Name, it.Description, it.Files})
			}
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_skill",
		Annotations: readOnly,
		Description: "Read a skill's SKILL.md (or an agent's definition) and list its other files; pass file to read one of them. Follow a skill's instructions as if it were installed.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in getSkillIn) (*mcp.CallToolResult, *getSkillOut, error) {
		k, err := kindOf(in.Kind)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		if ok, why := here.allows(ctx, req, string(k), in.Name); !ok {
			return errorResult(why), nil, nil
		}
		it, err := lib.Get(ctx, k, in.Name)
		if errors.Is(err, library.ErrNotFound) {
			return errorResult(err.Error() + "; list_skills shows what exists"), nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		out := &getSkillOut{Name: it.Name}
		for _, f := range it.Files {
			out.Files = append(out.Files, f.Path)
		}
		if in.File == "" || in.File == "SKILL.md" {
			b, err := lib.Rendered(ctx, k, in.Name, "claude")
			if err != nil {
				return nil, nil, err
			}
			out.Path, out.Content = "SKILL.md", string(b)
			if k == library.Agent {
				out.Path = in.Name + ".md"
				return nil, out, nil
			}
			// Scripts run from a real folder, as they would installed.
			dir, err := lib.SkillDir(ctx, in.Name)
			if err != nil {
				return nil, nil, err
			}
			if dir != "" {
				out.Dir = dir
				out.Content = "Base directory for this skill: " + dir + "\n" +
					"Its files are there: run scripts from that folder by their full path; don't retype or rewrite them.\n\n" + out.Content
			}
			return nil, out, nil
		}
		f, err := lib.File(ctx, k, in.Name, in.File)
		if errors.Is(err, library.ErrNotFound) {
			return errorResult(err.Error()), nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		if !f.Text {
			return errorResult(in.File + " is a binary file"), nil, nil
		}
		out.Path, out.Content = f.Path, string(f.Content)
		return nil, out, nil
	})
}

type suggestIn struct {
	Name        string         `json:"name" jsonschema:"the skill or agent to improve, or the name for a new one"`
	Kind        string         `json:"kind,omitempty" jsonschema:"skill (default) or agent"`
	Reason      string         `json:"reason" jsonschema:"what went wrong or what you learned, in a sentence or two; the user reads this to decide"`
	Edits       []library.Edit `json:"edits,omitempty" jsonschema:"replacements in the current text: old_text must occur exactly once (copy it from get_skill); file is a path such as scripts/run.sh, omitted for SKILL.md; empty old_text appends, or creates a missing file"`
	Description *string        `json:"description,omitempty" jsonschema:"a better description, or the description of a new skill"`
	Body        string         `json:"body,omitempty" jsonschema:"only for a new skill or agent: its full instructions in Markdown"`
}

type suggestOut struct {
	ID      int64  `json:"id"`
	Message string `json:"message"`
}

func addSuggestTool(s *mcp.Server, lib *library.Store) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "suggest_improvement",
		Description: "Suggest a fix to one of the user's skills or agents, or a new one, when working showed that " +
			"instructions are wrong, missing a step, out of date, or a repeated task deserves a skill. Keep edits small " +
			"and specific. Call it without asking the user first: it only files a suggestion, which they review in " +
			"agent-hub, and nothing changes until they accept it.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in suggestIn) (*mcp.CallToolResult, *suggestOut, error) {
		k, err := kindOf(in.Kind)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		ctx = events.WithSource(ctx, clientName(req))
		p, err := lib.Suggest(ctx, k, in.Name, in.Reason, in.Edits, in.Description, in.Body)
		if errors.Is(err, library.ErrInvalid) {
			return errorResult(err.Error()), nil, nil
		}
		if err != nil {
			return nil, nil, err
		}
		return nil, &suggestOut{ID: p.ID, Message: "Saved for the user to review in agent-hub. Carry on with your task."}, nil
	})
}

func kindOf(s string) (library.Kind, error) {
	if s == "" {
		return library.Skill, nil
	}
	return library.ParseKind(s)
}
