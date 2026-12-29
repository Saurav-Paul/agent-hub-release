package api

import (
	"testing"

	"agent-hub/internal/rooms"
	"agent-hub/internal/sysinfo"
)

func TestAlertsHysteresis(t *testing.T) {
	s := alertState{}
	d := initialAlerts()
	x := sysinfo.Snapshot{Storage: sysinfo.Storage{Free: 10, Total: 100}, Battery: sysinfo.Battery{Percent: 20, PluggedIn: true}, Mac: sysinfo.Mac{LidClosed: new(true)}}
	check := func(state string, raised, active int) {
		t.Helper()
		x.VPN = sysinfo.Network{Name: "office", State: state, Up: state == "Connected"}
		got := s.update(d, x, nil, true)
		if len(got) != raised || len(s.active) != active {
			t.Fatalf("%s: raised %+v active %+v", state, got, s.active)
		}
	}
	const up = "Connected"
	const down = "Disconnected"
	check(down, 0, 0)
	check(down, 0, 0)
	check(up, 0, 0)
	check(down, 0, 0)
	check(up, 0, 0)
	check(down, 0, 0)
	check(down, 1, 1)
	check(up, 0, 1)
	check(down, 0, 1)
	check(down, 0, 1)
	check(up, 0, 1)
	check(up, 0, 0)
	check(down, 0, 0)
	check(down, 1, 1)
	d.Enabled["vpn"] = false
	x.Battery.Percent = 19
	x.Battery.PluggedIn = false
	x.CPU.Thermal = "throttled"
	x.Storage.Free = 9
	check(down, 4, 4)
	check(down, 0, 4)
	x.Storage.Error = "unavailable"
	x.CPU.Thermal = ""
	x.Battery.Error = "unknown"
	check(up, 0, 4)
	x.Storage.Error = ""
	x.Storage.Free = 10
	x.CPU.Thermal = "normal"
	x.Battery = sysinfo.Battery{Percent: 17, Charging: true, PluggedIn: true}
	check(up, 0, 0)
	waiting := []rooms.Overdue{{ID: "r", Title: "Test", Kind: "approval"}, {ID: "r", Title: "Test", Kind: "question"}}
	if len(s.update(d, x, waiting, true)) != 2 || len(s.update(d, x, nil, false)) != 0 || len(s.active) != 2 || len(s.update(d, x, waiting, true)) != 0 {
		t.Fatal(s.active)
	}
	check(up, 0, 0)
	if len(s.update(d, x, waiting, true)) != 2 {
		t.Fatal("failed to rearm")
	}
}

func TestNoVPNAlertsWithoutAName(t *testing.T) {
	s := alertState{}
	d := initialAlerts()
	x := sysinfo.Snapshot{Storage: sysinfo.Storage{Free: 50, Total: 100}, Battery: sysinfo.Battery{Percent: 80, PluggedIn: true}}
	for _, state := range []string{"Connected", "Connected", "Disconnected", "Disconnected", "Disconnected"} {
		x.VPN = sysinfo.Network{State: state, Up: state == "Connected"}
		if got := s.update(d, x, nil, true); len(got) != 0 {
			t.Fatalf("%s raised %+v with no VPN named", state, got)
		}
	}
	for name, ok := range map[string]bool{"": true, "office": true, "Work VPN (eu-1)": true, "-option": false, "a;b": false, " x": false} {
		if vpnName.MatchString(name) != ok {
			t.Errorf("vpnName(%q) = %v", name, !ok)
		}
	}
}
