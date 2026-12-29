package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"agent-hub/internal/events"
	"agent-hub/internal/push"
	"agent-hub/internal/rooms"
)

// A notification goes to a desktop app only when one claims it: an open
// event stream alone does not prove the app is reading it. Unclaimed within
// the window, it is shown through Fallback; a claim that comes later is
// refused, so it is shown exactly once.
const (
	claimWindow = 3 * time.Second
	// How long a claimed notification can still be released, when the app
	// could not show it after all.
	releaseWindow = 30 * time.Second
)

type notice struct {
	room, title, subtitle, body string
	claimed                     bool
	timer                       *time.Timer
}

type notices struct {
	mu      sync.Mutex
	pending map[string]*notice
	window  time.Duration // claimWindow; tests shorten it
}

func (a *API) registerNotifications(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notifications", func(w http.ResponseWriter, r *http.Request) {
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 {
				fail(w, 400, "limit must be positive")
				return
			}
			limit = n
		}
		out, err := a.Rooms.Notifications(r.Context(), limit)
		respond(w, out, err)
	})
	mux.HandleFunc("POST /api/notifications/read", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			IDs []int64 `json:"ids"`
			All bool    `json:"all"`
		}
		if !decode(w, r, &in) {
			return
		}
		err := a.Rooms.ReadNotifications(r.Context(), in.IDs, in.All)
		if err == nil {
			a.Bus.Publish(events.Event{Type: "notifications.read"})
		}
		noContent(w, roomErr(err))
	})
}

// Notify is the common entry point for automatic alerts and reminders.
func (a *API) Notify(level rooms.Level, room, title, subtitle, body string) {
	a.NotifyRoom(level, room, title, subtitle, body, 0)
}

func (a *API) NotifyRoom(level rooms.Level, room, title, subtitle, body string, message int64) {
	if _, err := a.SendNotification(context.Background(), rooms.Notification{Message: message, Level: level, Room: room, Title: title, Subtitle: subtitle, Body: body, Author: "agent-hub"}); err != nil {
		log.Printf("saving notification: %v", err)
	}
}

// SendNotification commits the inbox row before any device can show it.
// An info notification during quiet hours only reaches the bell.
func (a *API) SendNotification(ctx context.Context, in rooms.Notification) (rooms.Notification, error) {
	saved, err := a.Rooms.SaveNotification(ctx, in)
	if err != nil {
		return rooms.Notification{}, err
	}
	pushes, held := a.route(ctx, saved.Level, deliveryNow())
	if held {
		a.Bus.Publish(events.Event{Type: "notify", NotificationID: saved.ID, Message: saved.Message, Key: saved.Room, Title: saved.Title, Subtitle: saved.Subtitle, Body: saved.Body, Source: saved.Author, Level: saved.Level, Quiet: true})
		return saved, nil
	}
	if a.Push != nil && !a.DisableNative && pushes {
		body := saved.Body
		if saved.Subtitle != "" {
			if body != "" {
				body = " · " + body
			}
			body = saved.Subtitle + body
		}
		a.Push.Queue(push.Message{ID: saved.ID, Message: saved.Message, Title: saved.Title, Room: saved.Room, Body: body})
	}
	e := events.Event{Type: "notify", NotificationID: saved.ID, Message: saved.Message, Key: saved.Room, Title: saved.Title, Subtitle: saved.Subtitle, Body: saved.Body, Source: saved.Author, Level: saved.Level}
	n := &notice{room: saved.Room, title: saved.Title, subtitle: saved.Subtitle, body: saved.Body}
	if a.DisableNative || a.desktops.Load() == 0 {
		a.Bus.Publish(e)
		if !a.DisableNative {
			a.fallback(n)
		}
		return saved, nil
	}
	b := make([]byte, 8)
	rand.Read(b)
	id := hex.EncodeToString(b)
	a.notices.mu.Lock()
	window := a.notices.window
	if window == 0 {
		window = claimWindow
	}
	if a.notices.pending == nil {
		a.notices.pending = map[string]*notice{}
	}
	a.notices.pending[id] = n
	n.timer = time.AfterFunc(window, func() {
		if a.take(id, false) != nil {
			a.fallback(n)
		}
	})
	a.notices.mu.Unlock()
	e.ID = id
	a.Bus.Publish(e)
	return saved, nil
}

func (a *API) fallback(n *notice) {
	if a.Fallback != nil {
		a.Fallback(n.room, n.title, n.subtitle, n.body)
	}
}

// take removes a notification that is pending (claimed false) or claimed
// (claimed true) and returns it; nil when there is no such one.
func (a *API) take(id string, claimed bool) *notice {
	a.notices.mu.Lock()
	defer a.notices.mu.Unlock()
	n := a.notices.pending[id]
	if n == nil || n.claimed != claimed {
		return nil
	}
	delete(a.notices.pending, id)
	n.timer.Stop()
	return n
}

// claimNotice lets one desktop app show a notification: the first claim in
// time wins; a second, or a late one, is refused.
func (a *API) claimNotice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.notices.mu.Lock()
	n := a.notices.pending[id]
	if n == nil || n.claimed {
		a.notices.mu.Unlock()
		fail(w, http.StatusConflict, "already shown, or too late: it was shown another way")
		return
	}
	n.claimed = true
	n.timer.Stop()
	n.timer = time.AfterFunc(releaseWindow, func() { a.take(id, true) })
	a.notices.mu.Unlock()
	respond(w, map[string]bool{"claimed": true}, nil)
}

// releaseNotice hands a claimed notification back when the app could not
// show it, so Fallback shows it instead.
func (a *API) releaseNotice(w http.ResponseWriter, r *http.Request) {
	n := a.take(r.PathValue("id"), true)
	if n == nil {
		fail(w, http.StatusConflict, "not claimed, or released already")
		return
	}
	a.fallback(n)
	respond(w, map[string]bool{"released": true}, nil)
}
