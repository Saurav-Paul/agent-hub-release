package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agent-hub/internal/events"
	"agent-hub/internal/rooms"
)

// A notification is shown exactly once: by the desktop app that claims it
// in time, otherwise through Fallback.
func TestNotifyIsShownOnce(t *testing.T) {
	var fallbacks atomic.Int32
	rs, _, _ := roomServer(t)
	a := &API{Rooms: rs, Bus: events.NewBus(), Fallback: func(room, title, subtitle, body string) { fallbacks.Add(1) }}
	a.notices.window = 150 * time.Millisecond
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/events", a.events)
	mux.HandleFunc("POST /api/notify/{id}/claim", a.claimNotice)
	mux.HandleFunc("POST /api/notify/{id}/release", a.releaseNotice)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	post := func(path string) int {
		resp, err := http.Post(srv.URL+path, "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	waitFallbacks := func(want int32) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for fallbacks.Load() != want && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond) // and no more after
		if got := fallbacks.Load(); got != want {
			t.Fatalf("fallbacks %d, want %d", got, want)
		}
	}

	// No desktop app: Fallback at once.
	a.Notify(rooms.Urgent, "room-1", "Room", "Jay asks you", "Which one?")
	waitFallbacks(1)

	// The desktop app's stream.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events?notifier=desktop", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	lines.Scan() // ": connected"
	next := func() events.Event {
		t.Helper()
		for lines.Scan() {
			if l, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				var e events.Event
				json.Unmarshal([]byte(l), &e)
				return e
			}
		}
		t.Fatal("stream ended")
		return events.Event{}
	}

	// Claimed in time: the app shows it; nobody else may.
	a.Notify(rooms.Urgent, "room-1", "Room", "Jay asks you", "Which one?")
	e := next()
	if e.Type != "notify" || e.ID == "" || e.Key != "room-1" || e.Subtitle != "Jay asks you" || e.Body != "Which one?" {
		t.Fatalf("event %+v", e)
	}
	if c := post("/api/notify/" + e.ID + "/claim"); c != 200 {
		t.Fatalf("claim %d", c)
	}
	if c := post("/api/notify/" + e.ID + "/claim"); c != http.StatusConflict {
		t.Fatalf("second claim %d", c)
	}
	waitFallbacks(1)

	// Not claimed (a stalled app): Fallback after the window, and a late
	// claim is refused.
	a.Notify(rooms.Urgent, "room-1", "Room", "Jay asks you", "Which one?")
	e = next()
	waitFallbacks(2)
	if c := post("/api/notify/" + e.ID + "/claim"); c != http.StatusConflict {
		t.Fatalf("late claim %d", c)
	}

	// Claimed, then the app could not show it: released, shown once.
	a.Notify(rooms.Urgent, "room-1", "Room", "Jay asks you", "Which one?")
	e = next()
	if c := post("/api/notify/" + e.ID + "/claim"); c != 200 {
		t.Fatalf("claim %d", c)
	}
	if c := post("/api/notify/" + e.ID + "/release"); c != 200 {
		t.Fatalf("release %d", c)
	}
	if c := post("/api/notify/" + e.ID + "/release"); c != http.StatusConflict {
		t.Fatalf("second release %d", c)
	}
	waitFallbacks(3)
	if c := post("/api/notify/nope/claim"); c != http.StatusConflict {
		t.Fatalf("unknown claim %d", c)
	}
}

func TestNotifyBrowserAndSharedReads(t *testing.T) {
	rs, _, _ := roomServer(t)
	a := &API{Rooms: rs, Bus: events.NewBus(), DisableNative: true, Fallback: func(room, title, subtitle, body string) { t.Error("unexpected native alert") }}
	mux := http.NewServeMux()
	a.registerNotifications(mux)
	eventsCh, cancel := a.Bus.Subscribe()
	defer cancel()
	next := func() events.Event {
		t.Helper()
		select {
		case e := <-eventsCh:
			return e
		default:
			t.Fatal("missing event")
			return events.Event{}
		}
	}
	request := func(method, path, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/notifications"+path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	a.NotifyRoom(rooms.Urgent, "sample", "Ready", "Report", "Open now", 71)
	e := next()
	if e.Type != "notify" || e.NotificationID == 0 || e.ID != "" || e.Message != 71 || e.Key != "sample" || e.Body != "Open now" || e.Subtitle != "Report" {
		t.Fatal(e)
	}
	inbox, err := rs.Notifications(t.Context(), 1)
	if err != nil || inbox.Unread != 1 || inbox.Notifications[0].Message != 71 || inbox.Notifications[0].ID != e.NotificationID {
		t.Fatal(inbox, err)
	}
	request("GET", "?limit=0", "", 400)
	request("POST", "/read", "{}", 400)
	if body := request("GET", "?limit=1", "", 200); !strings.Contains(body, `"unread":1`) {
		t.Fatal(body)
	}
	ids, _ := json.Marshal([]int64{e.NotificationID})
	request("POST", "/read", `{"ids":`+string(ids)+"}", 204)
	if next().Type != "notifications.read" {
		t.Fatal("read not broadcast")
	}
	if body := request("GET", "", "", 200); !strings.Contains(body, `"unread":0`) || !strings.Contains(body, `"read_at"`) {
		t.Fatal(body)
	}
	a.desktops.Add(1)
	a.Notify(rooms.Urgent, "", "Another", "", "")
	if e := next(); e.ID != "" || e.NotificationID == 0 {
		t.Fatal(e)
	}
	request("POST", "/read", `{"all":true}`, 204)
	if next().Type != "notifications.read" {
		t.Fatal("read all not broadcast")
	}
}
