package rooms

import (
	"errors"
	"testing"
)

func TestNotificationHistory(t *testing.T) {
	ctx, s := t.Context(), newStore(t)
	check := func(limit, count, unread int) []Notification {
		t.Helper()
		out, err := s.Notifications(ctx, limit)
		if err != nil || out.Notifications == nil || len(out.Notifications) != count || out.Unread != unread {
			t.Fatalf("inbox %+v, %v", out, err)
		}
		return out.Notifications
	}
	check(1, 0, 0)
	for _, title := range []string{"First", "Second"} {
		if _, err := s.SaveNotification(ctx, Notification{Message: 71, Title: title, Body: "Ready", Author: "Robin"}); err != nil {
			t.Fatal(err)
		}
	}
	latest := check(1, 1, 2)[0]
	if latest.Message != 71 || latest.Title != "Second" || latest.ReadAt != "" || latest.CreatedAt == "" {
		t.Fatal(latest)
	}
	for _, bad := range []struct {
		ids []int64
		all bool
	}{{nil, false}, {[]int64{0}, false}, {[]int64{latest.ID}, true}} {
		if !errors.Is(s.ReadNotifications(ctx, bad.ids, bad.all), ErrInvalid) {
			t.Fatal(bad)
		}
	}
	check(1, 1, 2)
	if err := s.ReadNotifications(ctx, []int64{latest.ID}, false); err != nil {
		t.Fatal(err)
	}
	rows := check(2, 2, 1)
	if rows[0].ReadAt == "" || rows[1].ReadAt != "" {
		t.Fatal(rows)
	}
	if err := s.ReadNotifications(ctx, nil, true); err != nil {
		t.Fatal(err)
	}
	both := check(10, 2, 0)
	if both[0] != rows[0] || both[1].Title != "First" || both[1].ReadAt == "" {
		t.Fatal(both)
	}
}

func TestNotificationMessageMigration(t *testing.T) {
	ctx, s := t.Context(), newStore(t)
	if _, err := s.db.Exec("ALTER TABLE notifications DROP COLUMN message"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO notifications(title,body,room,author,created_at) VALUES ('Old','Done','room-1','Jay',?)", now()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Migrate(s.db); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SaveNotification(ctx, Notification{Title: "New", Room: "room-1", Message: 71}); err != nil {
		t.Fatal(err)
	}
	inbox, err := s.Notifications(ctx, 10)
	if err != nil || len(inbox.Notifications) != 2 || inbox.Notifications[0].Message != 71 || inbox.Notifications[1].Message != 0 || inbox.Notifications[1].Title != "Old" {
		t.Fatalf("migration: %+v, %v", inbox, err)
	}
}
