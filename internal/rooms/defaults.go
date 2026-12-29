package rooms

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// FormDefaults seed new drafts only. Existing templates and scheduled runs
// use their own stored agents, including any deliberately empty fields.
type FormDefaults struct {
	Team        string      `json:"team"`
	Folder      string      `json:"folder"`
	Purpose     string      `json:"purpose"`
	Kind        string      `json:"kind"`
	Access      string      `json:"access"`
	Role        string      `json:"role"`
	Task        string      `json:"task"`
	ClaudeModel string      `json:"claude_model"`
	CodexModel  string      `json:"codex_model"`
	CostCap     float64     `json:"cost_cap"`
	TokenCap    int64       `json:"token_cap"`
	OnceTask    string      `json:"once_task"`
	Once        PresetAgent `json:"once"`
	Recurring   string      `json:"recurring"`
}

func InitialDefaults() FormDefaults {
	return FormDefaults{
		Team: "build-pair", Purpose: "Confirm the goal and what counts as done with the manager before changing files. Complete the agreed work, verify it and report the result.",
		Kind: "claude", Access: "read", Role: "reviewer", ClaudeModel: "sonnet",
		Task:     "Read the room, then take the work the lead gives you.",
		OnceTask: "Summarize recent changes in this folder and flag anything that needs attention.",
		Once:     PresetAgent{Kind: "claude", Access: "read"},
	}
}

func (s *Store) ValidateDefaults(ctx context.Context, d *FormDefaults) error {
	d.Folder = strings.TrimSpace(d.Folder)
	if d.Folder != "" {
		if err := usableFolder(d.Folder); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalid, err)
		}
	}
	if d.Team != "" && !slices.ContainsFunc(Presets, func(p Preset) bool { return p.ID == d.Team }) {
		return fmt.Errorf("%w: choose a built-in team or a blank room", ErrInvalid)
	}
	if d.Recurring != "" {
		t, err := s.template(ctx, d.Recurring)
		if err != nil || slices.ContainsFunc(t.Agents, func(a PresetAgent) bool { return a.Pane }) {
			return fmt.Errorf("%w: choose a saved template without pane agents", ErrInvalid)
		}
	}
	if !isKind(d.Kind) || !contains(Access, d.Access) || d.Once.Pane || !contains(Access, d.Once.Access) {
		return fmt.Errorf("%w: choose a headless agent and access", ErrInvalid)
	}
	if d.TokenCap > 1<<53-1 || d.Once.TokenCap > 1<<53-1 {
		return fmt.Errorf("%w: token cap is too large", ErrInvalid)
	}
	// Check both models, including the operator not currently selected.
	_, err := s.teamSpecs(ctx, nil, []PresetAgent{
		{Kind: "claude", Access: d.Access, Role: d.Role, Model: d.ClaudeModel, CostCap: d.CostCap},
		{Kind: "codex", Access: d.Access, Model: d.CodexModel, TokenCap: d.TokenCap},
		d.Once,
	})
	return err
}
