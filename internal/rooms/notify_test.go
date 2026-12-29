package rooms

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agent-hub/internal/events"
	"agent-hub/internal/storage"
)

func TestNotifyManagerOnQuestionsAndDone(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bus := events.NewBus()
	s := New(db, bus)
	s.NudgeDelay = 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	id := room(t, s) // before the watcher starts: these must not notify
	s.Post(ctx, id, "Lark", nil, "question", "An old question")

	var mu sync.Mutex
	var got []string
	var targets []int64
	go s.NotifyManager(ctx, bus, func(level Level, room, title, subtitle, body string, message int64) {
		mu.Lock()
		targets = append(targets, message)
		got = append(got, level+" | "+title+" | "+subtitle+" | "+body)
		mu.Unlock()
	})
	settle()
	s.Post(ctx, id, "Lark", nil, "", "chatter to the room")
	s.Post(ctx, id, "Otter", []string{"Lark"}, "question", "a question between members")
	q, _ := s.Post(ctx, id, "Lark", nil, "question", "Keep the old\nAPI?")
	done, _ := s.Post(ctx, id, "Finch", []string{"manager"}, "done", "All finished.")
	s.Post(ctx, id, "manager", nil, "", "Thanks")
	eventually(t, "two notifications", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) >= 2
	})
	settle()
	mu.Lock()
	defer mu.Unlock()
	if len(targets) != 2 || targets[0] != q.ID || targets[1] != done.ID {
		t.Fatalf("wrong notification targets: %v", targets)
	}
	want := []string{"urgent | Build the thing | Lark asks you | Keep the old API?", "info | Build the thing | Finch is done | All finished."}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
}

// A headless member's done reaches the manager wherever it was addressed,
// since nobody watches its pane; a pane member's done to the room does not.
func TestNotifyManagerOnHeadlessDone(t *testing.T) {
	s, _, _, ctx := headlessStore(t)
	bus := events.NewBus()
	s.bus = bus
	id := headlessRoom(t, s)
	if _, err := s.AddHeadless(ctx, id, "Kestrel", "claude", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	nctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.NotifyManager(nctx, bus, func(level Level, room, title, subtitle, body string, message int64) {
		mu.Lock()
		got = append(got, subtitle+" | "+body)
		mu.Unlock()
	})
	settle()
	s.Post(ctx, id, "Lark", nil, "done", "done, to the room")
	s.Post(ctx, id, "Kestrel", nil, "done", "Reviewed it all.")
	eventually(t, "one notification", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) >= 1
	})
	settle()
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(got, "\n") != "Kestrel is done | Reviewed it all." {
		t.Fatalf("got %q", got)
	}
}

// Texts come after "--", where osascript takes them as arguments only.
func TestNotifyArgsCannotBeOptions(t *testing.T) {
	args := notifyArgs("-e", `display dialog "x"`, "-l")
	if len(args) != 10 || args[6] != "--" || args[7] != "-e" || args[8] != `display dialog "x"` || args[9] != "-l" {
		t.Fatalf("%q", args)
	}
	for _, a := range args[:6] {
		if strings.Contains(a, "dialog") {
			t.Fatalf("a text reached the script: %q", args)
		}
	}
}

func TestNotificationLevelIsKept(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	for _, level := range []Level{Urgent, "", "loud"} {
		if _, err := s.SaveNotification(ctx, Notification{Title: "t", Level: level}); err != nil {
			t.Fatal(err)
		}
	}
	inbox, err := s.Notifications(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	var got []Level
	for _, n := range inbox.Notifications {
		got = append(got, n.Level)
	}
	if strings.Join(got, ",") != "info,info,urgent" {
		t.Fatal(got)
	}
}
