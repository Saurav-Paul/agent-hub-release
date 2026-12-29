package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"agent-hub/internal/events"
	"agent-hub/internal/rooms"
	"agent-hub/internal/settings"
	"agent-hub/internal/storage"
)

func TestQuietHours(t *testing.T) {
	at := func(hm string) time.Time {
		t, _ := time.Parse("15:04", hm)
		return t
	}
	night := quiet{On: true, From: "22:00", To: "08:00"}
	day := quiet{On: true, From: "12:00", To: "13:30"}
	for _, c := range []struct {
		q    quiet
		at   string
		want bool
	}{
		{night, "21:59", false}, {night, "22:00", true}, {night, "03:00", true}, {night, "07:59", true}, {night, "08:00", false},
		{day, "11:59", false}, {day, "12:00", true}, {day, "13:29", true}, {day, "13:30", false},
		{quiet{From: "22:00", To: "08:00"}, "23:00", false}, // off
		{quiet{On: true, From: "09:00", To: "09:00"}, "09:00", false},
		{quiet{On: true, From: "bad", To: "08:00"}, "03:00", false},
	} {
		if got := c.q.holds(at(c.at)); got != c.want {
			t.Errorf("%+v at %s: %v, want %v", c.q, c.at, got, c.want)
		}
	}
}

// Info waits quietly in the bell during quiet hours; urgent always comes
// through. Outside quiet hours both reach the Mac as before.
func TestQuietHoursHoldInfoButNotUrgent(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "hub.db"), settings.Schema, rooms.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var banners atomic.Int32
	a := &API{Rooms: rooms.New(db, nil), Bus: events.NewBus(), Settings: settings.New(db, nil, dir),
		Fallback: func(string, string, string, string) { banners.Add(1) }}
	mux := http.NewServeMux()
	a.registerDelivery(mux)
	put := func(body string, want int) {
		t.Helper()
		if code, out := do(t, mux, "PUT", "/api/settings/alert-delivery", body); code != want {
			t.Fatalf("%s: %d %v", body, code, out)
		}
	}
	if code, out := do(t, mux, "GET", "/api/settings/alert-delivery", ""); code != 200 || out["lock_screen"] != "all" || out["quiet"].(map[string]any)["on"] != false {
		t.Fatal(code, out)
	}
	put(`{"lock_screen":"some","quiet":{"from":"22:00","to":"08:00"}}`, 400)
	put(`{"lock_screen":"all","quiet":{"on":true,"from":"22:00","to":"22:00"}}`, 400)
	put(`{"lock_screen":"all","quiet":{"from":"25:00","to":"08:00"}}`, 400)
	put(`{"lock_screen":"urgent","quiet":{"on":true,"from":"22:00","to":"08:00"}}`, 200)

	in, stop := a.Bus.Subscribe()
	defer stop()
	next := func() events.Event {
		t.Helper()
		select {
		case e := <-in:
			return e
		case <-time.After(time.Second):
			t.Fatal("missing event")
			return events.Event{}
		}
	}
	defer func() { deliveryNow = time.Now }()
	deliveryNow = func() time.Time { return time.Date(2026, 12, 24, 23, 0, 0, 0, time.Local) }
	a.Notify(rooms.Info, "", "Build", "Finished", "")
	if e := next(); !e.Quiet || e.Level != rooms.Info {
		t.Fatalf("info at night %+v", e)
	}
	a.Notify(rooms.Urgent, "", "Approve", "Needs you", "")
	if e := next(); e.Quiet || e.Level != rooms.Urgent {
		t.Fatalf("urgent at night %+v", e)
	}
	deliveryNow = func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local) }
	a.Notify(rooms.Info, "", "Build", "Finished", "")
	if e := next(); e.Quiet {
		t.Fatalf("info by day %+v", e)
	}
	if got := banners.Load(); got != 2 {
		t.Fatalf("Mac banners %d, want 2 (urgent at night, info by day)", got)
	}
	inbox, err := a.Rooms.Notifications(t.Context(), 10)
	if err != nil || len(inbox.Notifications) != 3 || inbox.Notifications[1].Level != rooms.Urgent || inbox.Notifications[2].Level != rooms.Info {
		raw, _ := json.Marshal(inbox)
		t.Fatal(string(raw), err)
	}

	// Urgent-only lock screen: info by day is not pushed, urgent is.
	if push, held := a.route(t.Context(), rooms.Info, deliveryNow()); push || held {
		t.Fatal("info pushed with urgent-only lock screen", push, held)
	}
	if push, held := a.route(t.Context(), rooms.Urgent, deliveryNow()); !push || held {
		t.Fatal("urgent not pushed", push, held)
	}
	put(`{"lock_screen":"all","quiet":{"on":false,"from":"22:00","to":"08:00"}}`, 200)
	if push, _ := a.route(t.Context(), rooms.Info, deliveryNow()); !push {
		t.Fatal("info not pushed with everything on the lock screen")
	}
}
