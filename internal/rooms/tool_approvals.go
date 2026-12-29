package rooms

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// A headless member has no one at its terminal to approve a call to
// another MCP server. For a server set to ask, its call becomes a room
// message waiting for the manager's approval; once approved, the same
// call, with the same arguments, runs once.

// toolApprovalsSchema is part of Schema.
const toolApprovalsSchema = `
CREATE TABLE IF NOT EXISTS room_server_use (
 room TEXT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
 server TEXT NOT NULL,
 PRIMARY KEY (server,room)
);
CREATE TABLE IF NOT EXISTS tool_approvals (
	id         INTEGER PRIMARY KEY,
	room       TEXT NOT NULL,
	member     TEXT NOT NULL,
	server     TEXT NOT NULL,
	server_rev TEXT NOT NULL DEFAULT '',       -- the server's settings when asked: a change voids the approval
	tool       TEXT NOT NULL,
	args       TEXT NOT NULL,                  -- the arguments as canonical JSON
	message    INTEGER NOT NULL,               -- the room message the manager decides on
	used       INTEGER NOT NULL DEFAULT 0,     -- an approved call runs once
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS tool_approvals_call ON tool_approvals (room, member, server, tool);
`

// What became of a call waiting for approval.
const (
	CallApproved = "approved" // run it now; the approval is spent
	CallWaiting  = "waiting"  // the manager has not decided
	CallDeclined = "declined" // the manager asked for changes or cleared it
	CallAsked    = "asked"    // a new request was just posted
)

// maxShownArgs bounds the arguments of a call that asks: the manager sees
// them in full, so a longer call is refused rather than shown in part.
const maxShownArgs = 3000

// CanonicalArgs is the arguments as compared between the request and the
// call that follows its approval: JSON with sorted keys.
func CanonicalArgs(args map[string]any) (string, error) {
	if args == nil {
		args = map[string]any{}
	}
	b, err := json.Marshal(args) // maps marshal with sorted keys
	return string(b), err
}

// AskTool settles a headless member's call to a server that needs the
// manager's approval. An approved request for exactly this call is spent
// and reported approved; one still undecided is reported waiting. Without
// either, it posts a request in the room and reports asked, with the
// message's id.
func (s *Store) AskTool(ctx context.Context, room, member, server, rev, tool string, args map[string]any) (string, int64, error) {
	canon, err := CanonicalArgs(args)
	if err != nil {
		return "", 0, fmt.Errorf("%w: arguments: %v", ErrInvalid, err)
	}
	if utf8.RuneCountInString(shownArgs(args)) > maxShownArgs {
		return "", 0, fmt.Errorf("%w: these arguments are too long for the manager to review in one message (over %d characters); split the work into smaller calls", ErrInvalid, maxShownArgs)
	}
	m, err := s.HeadlessMember(ctx, room, member)
	if err != nil {
		return "", 0, err
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	var id, msg int64
	var state string
	err = s.db.QueryRowContext(ctx, `
		SELECT a.id, a.message, coalesce(rm.state, '') FROM tool_approvals a
		LEFT JOIN room_messages rm ON rm.room = a.room AND rm.id = a.message
		WHERE a.room = ? AND a.member = ? AND a.server = ? AND a.server_rev = ? AND a.tool = ? AND a.args = ? AND a.used = 0
		ORDER BY a.id DESC LIMIT 1`, room, m.Name, server, rev, tool, canon).Scan(&id, &msg, &state)
	switch {
	case err == nil && state == Approved:
		if _, err := s.db.ExecContext(ctx, `UPDATE tool_approvals SET used = 1 WHERE id = ?`, id); err != nil {
			return "", 0, err
		}
		return CallApproved, msg, nil
	case err == nil && state == NeedsApproval:
		return CallWaiting, msg, nil
	case err == nil:
		// Declined or cleared: spent, so asking again makes a new request.
		if _, err := s.db.ExecContext(ctx, `UPDATE tool_approvals SET used = 1 WHERE id = ?`, id); err != nil {
			return "", 0, err
		}
		return CallDeclined, msg, nil
	case !errors.Is(err, sql.ErrNoRows):
		return "", 0, err
	}
	r, err := s.Get(ctx, room)
	if err != nil {
		return "", 0, err
	}
	if r.Status != "open" {
		return "", 0, fmt.Errorf("%w: the room is archived", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	posted, err := writeMessage(ctx, tx, room, m.Name, "manager", "message", approvalBody(server, tool, args), 0)
	if err != nil {
		return "", 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE room_messages SET state = ?, state_by = ? WHERE id = ?`, NeedsApproval, m.Name, posted.ID); err != nil {
		return "", 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tool_approvals (room, member, server, server_rev, tool, args, message, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		room, m.Name, server, rev, tool, canon, posted.ID, now()); err != nil {
		return "", 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE rooms SET updated_at = ? WHERE id = ?`, now(), room); err != nil {
		return "", 0, err
	}
	if err := tx.Commit(); err != nil {
		return "", 0, err
	}
	s.publish("room.message", room, clip(posted.Body, 120), m.Name)
	s.alertMessage(Urgent, room, m.Name+" needs your approval", fmt.Sprintf("Run %s › %s", server, tool), posted.ID)
	return CallAsked, posted.ID, nil
}

// RestoreToolApproval releases only this call's reservation after a failed
// dial. Never resurrect a superseded request or change its argument or revision key.
func (s *Store) RestoreToolApproval(ctx context.Context, room string, msg int64) (bool, error) {
	s.writes.Lock()
	defer s.writes.Unlock()
	res, err := s.db.ExecContext(ctx, `UPDATE tool_approvals AS a SET used = 0
 WHERE room = ? AND message = ? AND used = 1
 AND EXISTS (SELECT 1 FROM room_messages WHERE room=a.room AND id=a.message AND state=?)
 AND NOT EXISTS (SELECT 1 FROM tool_approvals b WHERE b.room=a.room AND b.member=a.member
 AND b.server=a.server AND b.server_rev=a.server_rev AND b.tool=a.tool AND b.args=a.args AND b.id>a.id)`, room, msg, Approved)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// approvalBody is the request the manager reads before deciding.
func approvalBody(server, tool string, args map[string]any) string {
	text := strings.ReplaceAll(shownArgs(args), "```", "`\u200b``")
	return fmt.Sprintf("**Approval needed:** run `%s` \u203a `%s` once, with these arguments:\n\n```json\n%s\n```\n\nApprove to let it run once. Request changes to refuse.",
		server, tool, text)
}

func shownArgs(args map[string]any) string {
	if len(args) == 0 {
		return "{}"
	}
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(args) // CanonicalArgs already validated the input.
	return strings.TrimSuffix(out.String(), "\n")
}

// HeadlessMember is a member agent-hub runs headless, in the room now.
// The room and name come from the address agent-hub gave the turn: they
// route a call, and any process on this machine could send them, but such
// a process could use the keyless loopback /mcp anyway.
func (s *Store) HeadlessMember(ctx context.Context, room, name string) (*Member, error) {
	m, err := s.member(ctx, room, name)
	if err != nil {
		return nil, err
	}
	if !m.Headless {
		return nil, fmt.Errorf("%w: %s is not a headless member", ErrInvalid, m.Name)
	}
	return m, nil
}
