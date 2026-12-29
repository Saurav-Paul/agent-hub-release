package rooms

import (
	"context"
	"fmt"
	"strings"
)

// Preset is a team of headless agents added to a room in one go.
type Preset struct {
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Agents      []PresetAgent `json:"agents"`
}

// PresetAgent is one member of a preset team; it gets a free name when added.
type PresetAgent struct {
	Kind     string  `json:"kind"`
	Role     string  `json:"role"`
	Access   string  `json:"access"`
	Model    string  `json:"model,omitempty"`
	CostCap  float64 `json:"cost_cap,omitempty"`
	TokenCap int64   `json:"token_cap,omitempty"`
	// Pane makes it a live session in a Herdr pane, invited to join,
	// instead of a headless agent; only its kind and role apply.
	Pane bool `json:"pane,omitempty"`
}

// Presets are the teams the Rooms page offers. Their roles are the room
// agents in the library (planner, builder, reviewer, tester).
var Presets = []Preset{
	{
		ID: "plan-build-review", Title: "Plan, build, review",
		Description: "A planner, a builder that can change files, and a reviewer from the other kind of agent.",
		Agents: []PresetAgent{
			{Kind: "claude", Role: "planner", Access: "read"},
			{Kind: "codex", Role: "builder", Access: "write"},
			{Kind: "claude", Role: "reviewer", Access: "read"},
		},
	},
	{
		ID: "build-pair", Title: "Builder and reviewer",
		Description: "Claude builds, Codex reviews what it built.",
		Agents: []PresetAgent{
			{Kind: "claude", Role: "builder", Access: "write"},
			{Kind: "codex", Role: "reviewer", Access: "read"},
		},
	},
	{
		ID: "second-opinions", Title: "Two reviewers",
		Description: "Claude and Codex each review the work, read only, for two independent opinions.",
		Agents: []PresetAgent{
			{Kind: "claude", Role: "reviewer", Access: "read"},
			{Kind: "codex", Role: "reviewer", Access: "read"},
		},
	},
	{
		ID: "build-test", Title: "Builder and tester",
		Description: "A builder that can change files and a tester that runs the failure paths.",
		Agents: []PresetAgent{
			{Kind: "codex", Role: "builder", Access: "write"},
			{Kind: "claude", Role: "tester", Access: "write"},
		},
	},
}

// teamNames are the names new members get, in order, skipping any the room
// has had; past the end they repeat with a number (Totoro2). No two share a
// first letter, so avatars stay apart. web/src/lib/roomDefaults.ts keeps the
// same list.
var teamNames = []string{
	"Totoro", "Ponyo", "Kiki", "Chopper", "Luffy", "Goku", "Naruto", "Hinata", "Sakura", "Zoro", "Deku",
	"Mikasa", "Asuka", "Rei", "Yuki", "Bulma", "Eren", "Frieren", "Ichigo", "Jiji", "Vegeta",
}

func teamName(i int) string {
	if i < len(teamNames) {
		return teamNames[i]
	}
	return fmt.Sprintf("%s%d", teamNames[i%len(teamNames)], i/len(teamNames)+1)
}

// AddTeam adds a preset's agents to a room under free names, with the same
// caps each, and gives them the task in one message to all of them. Every
// member is checked first; if adding one still fails, those added leave.
func (s *Store) AddTeam(ctx context.Context, room, preset, task string, costCap float64, tokenCap int64) (*Room, error) {
	var p *Preset
	for i := range Presets {
		if Presets[i].ID == preset {
			p = &Presets[i]
		}
	}
	if p == nil {
		return nil, fmt.Errorf("%w: no team preset %q", ErrInvalid, preset)
	}
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	agents := append([]PresetAgent(nil), p.Agents...)
	for i := range agents {
		agents[i].CostCap, agents[i].TokenCap = costCap, tokenCap
	}
	specs, err := s.teamSpecs(ctx, r.Members, agents)
	if err != nil {
		return nil, err
	}
	if err := usableFolder(r.Folder); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	if err := s.addPrepared(ctx, room, specs, task); err != nil {
		return nil, err
	}
	return s.Get(ctx, room)
}

// teamSpecs reserves free names and validates every member before starting any.
func (s *Store) teamSpecs(ctx context.Context, members []Member, agents []PresetAgent) ([]HeadlessSpec, error) {
	taken := map[string]bool{}
	for _, m := range members {
		taken[strings.ToLower(m.Name)] = true
	}
	specs := make([]HeadlessSpec, 0, len(agents))
	next := 0
	for _, a := range agents {
		for taken[strings.ToLower(teamName(next))] {
			next++
		}
		sp := HeadlessSpec{Name: teamName(next), Kind: a.Kind, Role: a.Role, Access: a.Access, Model: a.Model, CostCap: a.CostCap, TokenCap: a.TokenCap}
		taken[strings.ToLower(sp.Name)] = true
		if !isKind(sp.Kind) {
			return nil, fmt.Errorf("%w: choose claude or codex", ErrInvalid)
		}
		if sp.Role != "" && s.Roles == nil {
			return nil, fmt.Errorf("%w: there are no roles here", ErrInvalid)
		}
		if err := s.validateHeadless(ctx, &sp); err != nil {
			return nil, err
		}
		specs = append(specs, sp)
	}
	return specs, nil
}
