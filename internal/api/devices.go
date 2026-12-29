package api

import (
	"context"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const DeviceSchema = `
CREATE TABLE IF NOT EXISTS access_devices (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 label TEXT NOT NULL,
 ip TEXT NOT NULL,
 last_seen INTEGER NOT NULL,
 UNIQUE(label,ip)
);`

type device struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	IP       string `json:"ip"`
	LastSeen int64  `json:"last_seen"`
}

var tailscale4 = netip.MustParsePrefix("100.64.0.0/10")
var tailscale6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

// Only fixed labels leave this function, never an arbitrary user-agent.
func deviceLabel(ua string) string {
	has := func(token string) bool { return strings.Contains(ua, token) }
	os, browser := "unknown OS", "Other client"
	switch {
	case has("iPad") || (has("Macintosh") && has("Mobile/")):
		os = "iPadOS"
	case has("iPhone"):
		os = "iOS"
	case has("Android"):
		os = "Android"
	case has("Windows"):
		os = "Windows"
	case has("Mac OS X"):
		os = "macOS"
	case has("Linux"):
		os = "Linux"
	}
	switch {
	case has("Edg/") || has("EdgiOS/") || has("EdgA/"):
		browser = "Edge"
	case has("Firefox/") || has("FxiOS/"):
		browser = "Firefox"
	case has("Chrome/") || has("CriOS/"):
		browser = "Chrome"
	case has("Safari/"):
		browser = "Safari"
	}
	return browser + " on " + os
}

// The peer can be a loopback proxy. Never guess its client's address
// from forwarded headers. Identical browsers behind it share a row.
func (m *Maintenance) RecordDevice(ctx context.Context, remote, ua string) {
	ip := ""
	if peer, err := netip.ParseAddrPort(remote); err == nil {
		a := peer.Addr().Unmap()
		if tailscale4.Contains(a) || tailscale6.Contains(a) {
			ip = a.WithZone("").String()
		}
	}
	// Throttle in SQLite so concurrent requests and restarts share the limit.
	_, _ = m.DB.ExecContext(ctx, `INSERT INTO access_devices(label,ip,last_seen) SELECT ?1,?2,?3 WHERE NOT EXISTS (SELECT 1 FROM access_devices WHERE label=?1 AND ip=?2 AND last_seen>?3-60)
 ON CONFLICT(label,ip) DO UPDATE SET last_seen=excluded.last_seen
 WHERE excluded.last_seen>=access_devices.last_seen+60`, deviceLabel(ua), ip, time.Now().Unix())
}

func (m *Maintenance) registerDevices(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/access/devices", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		rows, err := m.DB.QueryContext(r.Context(), "SELECT id,label,ip,last_seen FROM access_devices ORDER BY last_seen DESC,id DESC")
		if err != nil {
			respond(w, nil, err)
			return
		}
		defer rows.Close()
		list := []device{}
		for rows.Next() {
			var d device
			if err := rows.Scan(&d.ID, &d.Label, &d.IP, &d.LastSeen); err != nil {
				respond(w, nil, err)
				return
			}
			list = append(list, d)
		}
		respond(w, map[string]any{"devices": list}, rows.Err())
	})
	mux.HandleFunc("DELETE /api/access/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			fail(w, 400, "Invalid device")
			return
		}
		_, err = m.DB.ExecContext(r.Context(), "DELETE FROM access_devices WHERE id=?", id)
		noContent(w, err)
	})
}
