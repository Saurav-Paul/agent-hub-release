package api

import (
	"context"
	"net/http"
	"time"

	"agent-hub/internal/rooms"
)

// delivery says where each level of notification goes. The zero value keeps
// every alert on every device, as before levels existed.
type delivery struct {
	// LockScreen is "all" or "urgent": which levels go out as Web Push.
	LockScreen string `json:"lock_screen"`
	Quiet      quiet  `json:"quiet"`
}

// quiet holds info notifications in the bell between From and To, in the
// Mac's local time. A window that ends before it starts runs past midnight.
type quiet struct {
	On   bool   `json:"on"`
	From string `json:"from"` // HH:MM
	To   string `json:"to"`   // HH:MM
}

const deliveryKey = "alert-delivery"

// deliveryNow is the clock quiet hours are checked against; tests set it.
var deliveryNow = time.Now

func (a *API) delivery(ctx context.Context) delivery {
	d := delivery{LockScreen: "all", Quiet: quiet{From: "22:00", To: "08:00"}}
	if a.Settings != nil {
		a.Settings.LoadPreference(ctx, deliveryKey, &d)
	}
	return d
}

func clock(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// holds reports whether q keeps an info notification in the bell at now.
func (q quiet) holds(now time.Time) bool {
	from, ok1 := clock(q.From)
	to, ok2 := clock(q.To)
	if !q.On || !ok1 || !ok2 || from == to {
		return false
	}
	m := now.Hour()*60 + now.Minute()
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

func (a *API) registerDelivery(mux *http.ServeMux) {
	if a.Settings == nil {
		return
	}
	mux.HandleFunc("GET /api/settings/alert-delivery", func(w http.ResponseWriter, r *http.Request) {
		respond(w, a.delivery(r.Context()), nil)
	})
	mux.HandleFunc("PUT /api/settings/alert-delivery", func(w http.ResponseWriter, r *http.Request) {
		var in delivery
		if !decode(w, r, &in) {
			return
		}
		_, ok1 := clock(in.Quiet.From)
		_, ok2 := clock(in.Quiet.To)
		if (in.LockScreen != "all" && in.LockScreen != "urgent") || !ok1 || !ok2 || (in.Quiet.On && in.Quiet.From == in.Quiet.To) {
			fail(w, 400, "Choose all or urgent for the lock screen, and quiet hours as two different HH:MM times.")
			return
		}
		respond(w, in, a.Settings.SavePreference(r.Context(), deliveryKey, in))
	})
}

// route decides, for one saved notification, whether it may push and whether
// it is held quietly in the bell (no push, no Mac banner, no sound).
func (a *API) route(ctx context.Context, level rooms.Level, now time.Time) (push, held bool) {
	if level == rooms.Urgent {
		return true, false
	}
	d := a.delivery(ctx)
	if d.Quiet.holds(now) {
		return false, true
	}
	return d.LockScreen != "urgent", false
}
