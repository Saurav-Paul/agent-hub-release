package rooms

import (
	"context"
	"encoding/json"
	"fmt"
)

const notificationSchema = `
CREATE TABLE IF NOT EXISTS notifications (
 id INTEGER PRIMARY KEY,
 title TEXT NOT NULL,
 subtitle TEXT NOT NULL DEFAULT '',
 body TEXT NOT NULL,
 room TEXT NOT NULL,
 author TEXT NOT NULL,
 message INTEGER NOT NULL DEFAULT 0,
 level TEXT NOT NULL DEFAULT 'info',
 created_at TEXT NOT NULL,
 read_at TEXT
);
CREATE INDEX IF NOT EXISTS notifications_unread ON notifications(id) WHERE read_at IS NULL;
`

// Level says how much a notification needs the manager. Urgent always
// comes through; info can wait in the bell during quiet hours and can be
// kept off the lock screen.
type Level = string

const (
	Info   Level = "info"
	Urgent Level = "urgent"
)

// NotifyFunc sends one notification at a level.
type NotifyFunc = func(level Level, room, title, subtitle, body string)

// RoomNotifyFunc carries the originating room message, or zero for room-wide alerts.
type RoomNotifyFunc = func(level Level, room, title, subtitle, body string, message int64)

// Notification is kept even after the room goes away. The durable ID is
// independent of the short-lived token a desktop uses to claim delivery.
type Notification struct {
	ID        int64  `json:"id"`
	Message   int64  `json:"message,omitempty"`
	Title     string `json:"title"`
	Subtitle  string `json:"subtitle,omitempty"`
	Body      string `json:"body"`
	Room      string `json:"room"`
	Author    string `json:"author"`
	Level     Level  `json:"level"`
	CreatedAt string `json:"created_at"`
	ReadAt    string `json:"read_at,omitempty"`
}

type InboxNotifications struct {
	Notifications []Notification `json:"notifications"`
	Unread        int            `json:"unread"`
}

func (s *Store) SaveNotification(ctx context.Context, n Notification) (Notification, error) {
	n.CreatedAt, n.ReadAt = now(), ""
	if n.Level != Urgent {
		n.Level = Info
	}
	err := s.db.QueryRowContext(ctx, `INSERT INTO notifications(title,subtitle,body,room,author,level,created_at,message)
 VALUES(?,?,?,?,?,?,?,?) RETURNING id`, n.Title, n.Subtitle, n.Body, n.Room, n.Author, n.Level, n.CreatedAt, n.Message).Scan(&n.ID)
	return n, err
}

func (s *Store) Notifications(ctx context.Context, limit int) (InboxNotifications, error) {
	out := InboxNotifications{Notifications: []Notification{}}
	rows, err := s.db.QueryContext(ctx, `SELECT id,message,title,subtitle,body,room,author,level,created_at,coalesce(read_at,''),
 (SELECT count(*) FROM notifications WHERE read_at IS NULL)
 FROM notifications ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Message, &n.Title, &n.Subtitle, &n.Body, &n.Room, &n.Author, &n.Level, &n.CreatedAt, &n.ReadAt, &out.Unread); err != nil {
			return out, err
		}
		out.Notifications = append(out.Notifications, n)
	}
	return out, rows.Err()
}

func (s *Store) ReadNotifications(ctx context.Context, ids []int64, all bool) error {
	if all == (len(ids) > 0) {
		return fmt.Errorf("%w: specify ids or all", ErrInvalid)
	}
	query := "UPDATE notifications SET read_at=? WHERE read_at IS NULL"
	args := []any{now()}
	if !all {
		for _, id := range ids {
			if id <= 0 {
				return fmt.Errorf("%w: invalid notification id", ErrInvalid)
			}
		}
		data, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		query += " AND id IN (SELECT value FROM json_each(?))"
		args = append(args, string(data))
	}
	_, err := s.db.ExecContext(ctx, query, args...)
	return err
}
