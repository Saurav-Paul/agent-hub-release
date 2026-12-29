package api

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"agent-hub/internal/rooms"
	"agent-hub/internal/sysinfo"
)

type alertSettings struct {
	Disk    int             `json:"disk_percent"`
	Enabled map[string]bool `json:"enabled"`
	// VPN is the macOS VPN connection to watch, by its name in Network
	// settings; empty watches none and hides the System page's VPN card.
	VPN string `json:"vpn_name"`
}

// vpnName allows the names macOS shows for a VPN connection, nothing a
// command could read as an option.
var vpnName = regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9 ._()-]{0,63})?$`)

// VPNName is the VPN connection the manager asked to watch, if any.
func (a *API) VPNName(ctx context.Context) string {
	prefs := initialAlerts()
	if a.Settings.LoadPreference(ctx, "alerts", &prefs) != nil {
		return ""
	}
	return prefs.VPN
}

func initialAlerts() alertSettings {
	return alertSettings{Disk: 10, Enabled: map[string]bool{"disk": true, "lid": true, "battery": true, "vpn": true, "thermal": true, "approval": true, "question": true}}
}

type alert struct {
	Kind string `json:"kind"`
	Room string `json:"room,omitempty"`
	Text string `json:"text"`
}
type alertState struct {
	mu        sync.Mutex
	active    map[string]alert
	vpnSeenUp bool
	down, up  int
}

func (a *API) getAlerts(w http.ResponseWriter, r *http.Request) {
	a.alerts.mu.Lock()
	defer a.alerts.mu.Unlock()
	prefs := initialAlerts()
	if err := a.Settings.LoadPreference(r.Context(), "alerts", &prefs); err != nil {
		respond(w, nil, err)
		return
	}
	list := []alert{}
	for _, v := range a.alerts.active {
		if prefs.Enabled[v.Kind] {
			list = append(list, v)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Kind+list[i].Room < list[j].Kind+list[j].Room })
	respond(w, map[string]any{"settings": prefs, "active": list}, nil)
}

func (a *API) setAlerts(w http.ResponseWriter, r *http.Request) {
	var d alertSettings
	if !decode(w, r, &d) {
		return
	}
	kinds := initialAlerts().Enabled
	if d.Disk < 1 || d.Disk > 99 || len(d.Enabled) != len(kinds) {
		fail(w, 400, "Choose all switches and a disk threshold from 1 to 99.")
		return
	}
	for kind := range d.Enabled {
		if !kinds[kind] {
			fail(w, 400, "Unknown alert kind.")
			return
		}
	}
	d.VPN = strings.TrimSpace(d.VPN)
	if !vpnName.MatchString(d.VPN) {
		fail(w, 400, "Use the VPN's name as it appears in macOS Network settings: letters, digits, spaces, dots, dashes or brackets.")
		return
	}
	a.alerts.mu.Lock()
	defer a.alerts.mu.Unlock()
	if err := a.Settings.SavePreference(web(r), "alerts", d); err != nil {
		respond(w, nil, err)
		return
	}
	for k, v := range a.alerts.active {
		if !d.Enabled[v.Kind] {
			delete(a.alerts.active, k)
		}
	}
	if !d.Enabled["vpn"] || d.VPN == "" {
		a.alerts.resetVPN()
	}
	respond(w, d, nil)
}

func (s *alertState) resetVPN() { s.down, s.up, s.vpnSeenUp = 0, 0, false }

// A missing reading is not a recovery. Keep an existing episode until
// the sensor has a definite answer. VPN loss and recovery both need two
// consecutive readings, and a disconnected start is not a drop.
func (s *alertState) update(d alertSettings, x sysinfo.Snapshot, waiting []rooms.Overdue, waitOK bool) []alert {
	next := make(map[string]alert)
	var raised []alert
	add := func(v alert) {
		if !d.Enabled[v.Kind] {
			return
		}
		key := v.Kind + ":" + v.Room
		if _, ok := s.active[key]; !ok {
			raised = append(raised, v)
		}
		next[key] = v
	}
	check := func(kind string, known, on bool, text string) {
		if !known {
			if old, ok := s.active[kind+":"]; ok {
				add(old)
			}
		} else if on {
			add(alert{Kind: kind, Text: text})
		}
	}
	disk := x.Storage
	free := 100 * float64(disk.Free) / float64(disk.Total)
	check("disk", disk.Total > 0 && disk.Error == "", free < float64(d.Disk), fmt.Sprintf("Only %.1f%% of the Data volume is free.", free))
	b := x.Battery
	lid := x.Mac.LidClosed
	check("lid", b.Error == "" && (b.PluggedIn || lid != nil), !b.PluggedIn && lid != nil && *lid, "The lid is closed and the Mac is on battery.")
	check("battery", b.Error == "", b.Percent < 20 && !b.Charging, fmt.Sprintf("Battery is at %d%% and isn’t charging.", b.Percent))
	check("thermal", x.CPU.Thermal != "", x.CPU.Thermal == "throttled", "macOS is limiting CPU performance.")
	vpn := x.VPN
	if !d.Enabled["vpn"] || vpn.Name == "" {
		s.resetVPN()
	} else {
		if vpn.Error == "" && vpn.Up {
			s.up++
			s.down = 0
			s.vpnSeenUp = true
		} else if vpn.Error == "" && vpn.State == "Disconnected" && s.vpnSeenUp {
			s.down++
			s.up = 0
		} else {
			s.up, s.down = 0, 0
		}
		check("vpn", s.down >= 2 || s.up >= 2, s.down >= 2, "The VPN "+vpn.Name+" disconnected.")
	}
	if !waitOK {
		for _, v := range s.active {
			if v.Room != "" {
				add(v)
			}
		}
	} else {
		for _, v := range waiting {
			label := "A manager question"
			if v.Kind == "approval" {
				label = "A tool approval"
			}
			add(alert{v.Kind, v.ID, label + " has waited over 10 minutes in " + v.Title + "."})
		}
	}
	s.active = next
	return raised
}

func (a *API) WatchAlerts(ctx context.Context, snapshot func(context.Context) sysinfo.Snapshot, notify rooms.NotifyFunc) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		x := snapshot(ctx)
		waiting, err := a.Rooms.Overdue(ctx, time.Now().Add(-10*time.Minute))
		a.alerts.mu.Lock()
		prefs := initialAlerts()
		var raised []alert
		if a.Settings.LoadPreference(ctx, "alerts", &prefs) == nil {
			raised = a.alerts.update(prefs, x, waiting, err == nil)
		}
		a.alerts.mu.Unlock()
		for _, v := range raised {
			target := v.Room
			if target == "" {
				target = "system"
			}
			notify(rooms.Urgent, target, "agent-hub", "Needs attention", v.Text)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
