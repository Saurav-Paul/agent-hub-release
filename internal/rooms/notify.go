package rooms

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"agent-hub/internal/events"
)

// NotifyManager calls notify for each message a member addresses to the
// manager as a question or as done, so the manager hears about it without
// watching the room. It runs until ctx ends.
func (s *Store) NotifyManager(ctx context.Context, bus *events.Bus, notify RoomNotifyFunc) {
	if bus == nil || notify == nil {
		return
	}
	in, stop := bus.Subscribe()
	defer stop()
	// Headless members' failures and caps reach the manager through it too.
	s.alert.Store(notify)
	defer s.alert.Store(RoomNotifyFunc(nil))
	// Only what is posted from now on: nothing from before the service
	// started. Without that mark it would notify the whole history, so it
	// waits until it can read it.
	var start int64
	for s.db.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM room_messages`).Scan(&start) != nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
	seen := map[string]int64{}
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-in:
			// Events can be dropped under load; reading from the last message
			// seen in the room picks up any that were.
			if e.Type != "room.message" || e.Key == "" {
				continue
			}
			after, ok := seen[e.Key]
			if !ok {
				after = start
			}
			ms, err := s.Messages(ctx, e.Key, after, 0)
			if err != nil || len(ms) == 0 {
				continue
			}
			seen[e.Key] = ms[len(ms)-1].ID
			var title string
			headless := map[string]bool{}
			for _, m := range ms {
				// A question or done for the manager; and done from a headless
				// member to anyone, since nobody watches its pane.
				done := m.Kind == "done" && (m.To == "manager" || s.isHeadless(ctx, e.Key, m.Author, headless))
				if !done && (m.To != "manager" || m.Kind != "question") {
					continue
				}
				// Scheduled results and approved follow-ups notify directly. Never
				// also send a generic done alert for the same work.
				if done {
					var scheduled bool
					s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM room_schedule_runs WHERE room=?) OR EXISTS(SELECT 1 FROM room_followups WHERE run_room=? AND result=?)`, e.Key, e.Key, m.ID).Scan(&scheduled)
					if scheduled {
						continue
					}
				}
				if title == "" {
					title = e.Key
					if r, err := s.Get(ctx, e.Key); err == nil {
						title = r.Title
					}
				}
				what, level := m.Author+" asks you", Urgent
				if m.Kind == "done" {
					what, level = m.Author+" is done", Info
				}
				notify(level, e.Key, title, what, clip(strings.Join(strings.Fields(m.Body), " "), 180), m.ID)
			}
		}
	}
}

// MacNotify shows a macOS notification. The texts go to AppleScript as
// arguments after "--", never into the script and never where osascript
// reads options, so a title like "-e ..." cannot run as code. It cannot open
// anything when clicked: the desktop app's own notifications do.
func MacNotify(room, title, subtitle, body string) {
	exec.Command("osascript", notifyArgs(title, subtitle, body)...).Run()
}

func notifyArgs(title, subtitle, body string) []string {
	return []string{
		"-e", "on run argv",
		"-e", "display notification (item 3 of argv) with title (item 1 of argv) subtitle (item 2 of argv)",
		"-e", "end run",
		"--", title, subtitle, body,
	}
}

// isHeadless says whether an author is a headless member of a room,
// remembering answers in seen.
func (s *Store) isHeadless(ctx context.Context, room, author string, seen map[string]bool) bool {
	h, ok := seen[author]
	if !ok {
		s.db.QueryRowContext(ctx, `SELECT count(*) > 0 FROM room_members WHERE room = ? AND name = ? AND mode = 'headless'`, room, author).Scan(&h)
		seen[author] = h
	}
	return h
}
