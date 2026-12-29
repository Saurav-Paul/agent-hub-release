package rooms

import (
	"context"
	"fmt"
)

// RecordServerUse stores only the relationship, never arguments or results.
func (s *Store) RecordServerUse(ctx context.Context, room, server string) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR IGNORE INTO room_server_use(room,server) VALUES (?,?)", room, server)
	return err
}

// ServerPolicyChanged also covers rooms that requested approval before
// room_server_use existed. A policy notice is context, not a new task.
func (s *Store) ServerPolicyChanged(ctx context.Context, server, from, to string) {
	if from == to {
		return
	}
	s.writes.Lock()
	defer s.writes.Unlock()
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM rooms WHERE status='open' AND id IN (
 SELECT room FROM room_server_use WHERE server=? UNION SELECT room FROM tool_approvals WHERE server=?)`, server, server)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		s.notice(ctx, id, "message", fmt.Sprintf("Headless access to %s changed from %s to %s. Check list_servers before the next call.", server, from, to))
	}
}
