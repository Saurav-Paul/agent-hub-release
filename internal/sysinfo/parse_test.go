package sysinfo

import (
	"testing"
	"time"
)

func TestVMStat(t *testing.T) {
	const fixture = `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages active: 100.
Pages inactive: 300.
Pages wired down: 50.
Pages stored in compressor: 600.
Pages occupied by compressor: 20.`
	if n, err := parseVMStat(fixture); err != nil || n != 170*16384 {
		t.Fatal(n, err)
	}
	if _, err := parseVMStat("Pages active: 123."); err == nil {
		t.Fatal("missing counters")
	}
	if v := parseSwap("total = 2048.00M used = 3.50M free = 2044.50M"); v == nil || *v != 3670016 {
		t.Fatal(v)
	}
}
func TestDF(t *testing.T) {
	d, err := parseDF(`Filesystem 1024-blocks Used Available Capacity iused ifree %iused Mounted on
/dev/disk3   1234 1000 223 95% 999 578 10% /
/dev/disk3s5 1000 400 123 75% 288 337 13% /System/Volumes/Data`)
	if err != nil || d.Total != 1024000 || d.Free != 123*1024 {
		t.Fatal(d, err)
	}
	if _, err := parseDF("/dev/disk 100 1 98 1% /"); err == nil {
		t.Fatal("used the root mount")
	}
}
func TestPMSetBattery(t *testing.T) {
	for _, test := range []struct {
		out          string
		pct          int
		charging, ac bool
		minutes      int
	}{
		{"Now drawing from 'Battery Power'\n -InternalBattery-0 (id=5) 18%; discharging; 1:32 remaining present: true", 18, false, false, 92},
		{"Now drawing from 'AC Power'\n -InternalBattery-0 (id=5) 9%; charging; 0:44 remaining present: true", 9, true, true, 44},
		{"Now drawing from 'AC Power'\n -InternalBattery-0 (id=5) 85%; not charging; (no estimate)", 85, false, true, 0},
		{"Now drawing from 'AC Power'\n 100%; charged; 0:00 remaining", 100, false, true, 0},
	} {
		b, err := parseBattery(test.out)
		if err != nil || b.Percent != test.pct || b.Charging != test.charging || b.PluggedIn != test.ac || test.minutes == 0 && b.Minutes != nil || test.minutes > 0 && (b.Minutes == nil || *b.Minutes != test.minutes) {
			t.Fatal(test, b, err)
		}
	}
	if _, err := parseBattery("Now drawing from 'AC Power'"); err == nil {
		t.Fatal("no battery")
	}
}
func TestPMSetThermal(t *testing.T) {
	for text, want := range map[string]string{
		"Note: No thermal warning level has been recorded": "normal",
		"CPU_Speed_Limit = 100\nCPU_Scheduler_Limit = 65":  "throttled",
		"CPU_Available_CPUs = 4":                           "throttled",
		"Thermal_Level = 2":                                "warning",
		"Error: No CPU power status":                       "",
	} {
		if got := parseThermal(text, 8); got != want {
			t.Error(text, got, want)
		}
	}
}
func TestIORegistry(t *testing.T) {
	if closed := parseLid(`"AppleClamshellState" = Yes`); closed == nil || !*closed {
		t.Fatal(closed)
	}
	if closed := parseLid(`"AppleClamshellState" = No`); closed == nil || *closed {
		t.Fatal(closed)
	}
	if parseLid(`"AppleClamshellCausesSleep" = Yes`) != nil {
		t.Fatal("mistook sleep policy for lid state")
	}
	if n := registryNumber(`    "HIDIdleTime" = 5000345388`, idleValue); n == nil || *n/1e9 != 5 {
		t.Fatal(n)
	}
	if n := registryNumber(`    "CycleCount" = 89`, cycles); n == nil || *n != 89 {
		t.Fatal(n)
	}
	if registryNumber("", idleValue) != nil {
		t.Fatal("missing idle time")
	}
}
func TestCPU(t *testing.T) {
	const first = "      cpu    load average\n us sy id   1m   5m   15m\n  8  5 87  2.65 3.07 3.41\n"
	for _, bad := range []string{"", first, first + "  5 12", first + "  5 12 101  2.65 3.07 3.41"} {
		if parseCPU(bad) != nil {
			t.Fatalf("unexpected CPU reading from %q", bad)
		}
	}
	for row, want := range map[string]float64{
		"  5 12 82  2.65 3.07 3.41":  18,
		"  0  0 100  0.02 0.10 0.25": 0,
		" 99  1  0  9.40 8.15 7.31":  100,
	} {
		if pct := parseCPU(first + row + "\n"); pct == nil || *pct != want {
			t.Fatalf("expected %v%% CPU from %q", want, row)
		}
	}
}

func TestUptime(t *testing.T) {
	if s := parseUptime("{ sec = 1000, usec = 123 }", time.Unix(4020, 0)); s == nil || *s != 3020 {
		t.Fatal(s)
	}
}
