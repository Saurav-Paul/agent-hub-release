package rooms

import (
	"context"
	"fmt"
	"strings"
)

// RoleBook is where roles come from: the agents in agent-hub's library.
type RoleBook interface {
	// Role returns an agent's name as the library spells it, and its
	// instructions; an error when there is no such agent.
	Role(ctx context.Context, name string) (canonical, instructions string, err error)
	// RoleNames lists the agents there are.
	RoleNames(ctx context.Context) []string
}

// RoleBrief is a member's role as it reads it.
type RoleBrief struct {
	Name string `json:"name"`
	By   string `json:"given_by"` // self or manager
	// Instructions are the role's agent, to work by while it holds it.
	Instructions string `json:"instructions,omitempty"`
}

// SetRole gives a member a role, or takes it away with role "" (or
// "none"). by is self, when the member takes or drops one itself, or
// manager. A role the manager gave sticks: only the manager changes it.
func (s *Store) SetRole(ctx context.Context, room, name, role, by string) (*RoleBrief, error) {
	if by != "self" && by != "manager" {
		return nil, fmt.Errorf("%w: by is self or manager", ErrInvalid)
	}
	s.writes.Lock() // who gave the role is checked, then written
	defer s.writes.Unlock()
	r, err := s.Get(ctx, room)
	if err != nil {
		return nil, err
	}
	if r.Status != "open" {
		return nil, fmt.Errorf("%w: the room is archived; join it to open it again", ErrInvalid)
	}
	m, err := s.member(ctx, room, name)
	if err != nil {
		return nil, err
	}
	role = strings.TrimSpace(role)
	if strings.EqualFold(role, "none") {
		role = ""
	}
	var body string
	if role != "" {
		if s.Roles == nil {
			return nil, fmt.Errorf("%w: there are no roles here", ErrInvalid)
		}
		found, instructions, err := s.Roles.Role(ctx, role)
		if err != nil {
			return nil, fmt.Errorf("%w: there is no agent %q to work as; the roles are the agents in agent-hub's library: %s",
				ErrInvalid, role, strings.Join(s.Roles.RoleNames(ctx), ", "))
		}
		role, body = found, instructions
	}
	if by == "self" && m.RoleBy == "manager" && !strings.EqualFold(role, m.Role) {
		return nil, fmt.Errorf("%w: the manager made %s the %s; only the manager can change that", ErrInvalid, m.Name, m.Role)
	}
	// Restating the role it has changes nothing, and never turns a role the
	// manager gave into one the member may drop. The manager restating a
	// role the member took does: it makes it stick.
	if strings.EqualFold(role, m.Role) && (role == "" || by == m.RoleBy || by == "self") {
		return s.brief(ctx, m.Name, role, m.RoleBy, body), nil
	}
	roleBy := by
	if role == "" {
		roleBy = ""
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE room_members SET role = ?, role_by = ? WHERE room = ? AND name = ?`, role, roleBy, room, m.Name); err != nil {
		return nil, err
	}
	switch {
	case role == "" && by == "manager":
		_, err = s.insert(ctx, room, "agent-hub", m.Name, "role", fmt.Sprintf("The manager took %s off the %s role: it works without a role now.", m.Name, m.Role))
	case role == "":
		s.notice(ctx, room, "role", fmt.Sprintf("%s dropped the %s role.", m.Name, m.Role))
	case by == "manager":
		// To the member, so it is woken and reads its instructions.
		_, err = s.insert(ctx, room, "agent-hub", m.Name, "role", fmt.Sprintf("The manager made %s the %s.", m.Name, role))
	default:
		s.notice(ctx, room, "role", fmt.Sprintf("%s is now the %s.", m.Name, role))
	}
	if err != nil {
		return nil, err
	}
	s.publish("room.updated", room, "", by)
	return s.brief(ctx, m.Name, role, roleBy, body), nil
}

func (s *Store) brief(ctx context.Context, name, role, by, body string) *RoleBrief {
	if role == "" {
		return nil
	}
	b := &RoleBrief{Name: role, By: by}
	if body == "" {
		b.Instructions = s.instructions(ctx, name, role, by)
	} else {
		b.Instructions = frame(name, role, by, body)
	}
	return b
}

// instructions are a role's agent, framed for the member holding it.
func (s *Store) instructions(ctx context.Context, name, role, by string) string {
	if s.Roles == nil {
		return ""
	}
	_, body, err := s.Roles.Role(ctx, role)
	if err != nil {
		return fmt.Sprintf("The %s agent is no longer in agent-hub's library; keep to the role as its name says.", role)
	}
	return frame(name, role, by, body)
}

func frame(name, role, by, body string) string {
	who := "You took this role yourself: drop it with room_role(role: \"none\") if the work changes."
	if by == "manager" {
		who = "The manager gave you this role: keep to it until they change it, and do not take on work outside it; hand that to the member whose role it is, or to whoever has none."
	}
	return fmt.Sprintf("You are %s, the %s in this room. %s Work by these instructions, alongside the room skill (where they differ, these win for how you work, the room skill for how you talk to the room):\n\n%s",
		name, role, who, strings.TrimSpace(body))
}
