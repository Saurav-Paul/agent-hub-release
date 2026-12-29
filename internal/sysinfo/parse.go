// Package sysinfo collects read-only status for the host running agent-hub.
package sysinfo

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// All sizes in the API are bytes. vm_stat reports counts in host pages
// (often 16 KiB on Apple Silicon), and df -k uses 1024-byte blocks.
func parseVMStat(out string) (uint64, error) {
	var page uint64
	if _, err := fmt.Sscanf(out, "Mach Virtual Memory Statistics: (page size of %d bytes)", &page); err != nil || page == 0 {
		return 0, fmt.Errorf("missing page size")
	}
	var pages uint64
	found := 0
	for line := range strings.Lines(out) {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch key {
		case "Pages active", "Pages wired down", "Pages occupied by compressor":
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(value), "."), 10, 64)
			if err != nil {
				return 0, err
			}
			pages += n
			found++
		}
	}
	if found != 3 {
		return 0, fmt.Errorf("missing page count")
	}
	return pages * page, nil
}

func parseDF(out string) (Storage, error) {
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 5 || f[len(f)-1] != dataVolume {
			continue
		}
		total, e1 := strconv.ParseUint(f[1], 10, 64)
		free, e2 := strconv.ParseUint(f[3], 10, 64)
		if e1 == nil && e2 == nil && total > 0 && free <= total {
			return Storage{Total: total * 1024, Free: free * 1024}, nil
		}
	}
	return Storage{}, fmt.Errorf("missing Data volume")
}

var swapUsed = regexp.MustCompile(`\bused\s*=\s*([0-9.]+)([KMGT]?)\b`)

func parseSwap(out string) *uint64 {
	m := swapUsed.FindStringSubmatch(out)
	if m == nil {
		return nil
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return nil
	}
	unit := map[string]float64{"": 1, "K": 1 << 10, "M": 1 << 20, "G": 1 << 30, "T": 1 << 40}
	return new(uint64(n * unit[m[2]]))
}

var charge = regexp.MustCompile(`([0-9]{1,3})%;\s*([^;]+);\s*([^;]*)`)
var estimate = regexp.MustCompile(`([0-9]+):([0-9]{2})\s+remaining`)

func parseBattery(out string) (Battery, error) {
	m := charge.FindStringSubmatch(out)
	if m == nil {
		return Battery{}, fmt.Errorf("no battery reading")
	}
	pct, _ := strconv.Atoi(m[1])
	if pct > 100 {
		return Battery{}, fmt.Errorf("invalid battery percentage")
	}
	state := strings.TrimSpace(m[2])
	b := Battery{Percent: pct, Charging: state == "charging", PluggedIn: strings.Contains(out, "'AC Power'")}
	if match := estimate.FindStringSubmatch(m[3]); match != nil && (b.Charging || !b.PluggedIn) {
		h, _ := strconv.Atoi(match[1])
		min, _ := strconv.Atoi(match[2])
		if min < 60 && h*60+min > 0 {
			b.Minutes = new(h*60 + min)
		}
	}
	return b, nil
}

// The lid switch measures only the physical lid position.
var lidState = regexp.MustCompile(`"AppleClamshellState"\s*=\s*(Yes|No)\b`)

func parseLid(out string) *bool {
	if m := lidState.FindStringSubmatch(out); m != nil {
		return new(m[1] == "Yes")
	}
	return nil
}

var idleValue = regexp.MustCompile(`"HIDIdleTime"\s*=\s*([0-9]+)`)
var cycles = regexp.MustCompile(`(?m)^\s*"CycleCount"\s*=\s*([0-9]+)\s*$`)

func registryNumber(out string, field *regexp.Regexp) *uint64 {
	if m := field.FindStringSubmatch(out); m != nil {
		if n, err := strconv.ParseUint(m[1], 10, 64); err == nil {
			return &n
		}
	}
	return nil
}

// With disk columns disabled, iostat reports user, system and idle
// percentages followed by load averages. The first row is since boot.
var cpuIdle = regexp.MustCompile(`(?m)^[ \t]*[0-9]+[ \t]+[0-9]+[ \t]+([0-9]+)[ \t]+`)

func parseCPU(out string) *float64 {
	samples := cpuIdle.FindAllStringSubmatch(out, -1)
	if len(samples) != 2 {
		return nil
	}
	idle, err := strconv.Atoi(samples[1][1])
	if err != nil || idle > 100 {
		return nil
	}
	return new(float64(100 - idle))
}

var thermValues = regexp.MustCompile(`(?m)^\s*(CPU_Speed_Limit|CPU_Scheduler_Limit|CPU_Available_CPUs|Thermal_Level|Performance_Level)\s*=\s*([0-9]+)`)

func parseThermal(out string, cores int) string {
	known := strings.Contains(out, "No thermal warning level has been recorded") && !strings.Contains(out, "Error:")
	for _, m := range thermValues.FindAllStringSubmatch(out, -1) {
		v, err := strconv.Atoi(m[2])
		if err != nil {
			continue
		}
		known = true
		switch m[1] {
		case "CPU_Speed_Limit", "CPU_Scheduler_Limit":
			if v < 100 {
				return "throttled"
			}
		case "CPU_Available_CPUs":
			if v < cores {
				return "throttled"
			}
		default:
			if v > 0 {
				return "warning"
			}
		}
	}
	if known {
		return "normal"
	}
	return ""
}

func parseUptime(out string, now time.Time) *int64 {
	var sec int64
	if _, err := fmt.Sscanf(out, "{ sec = %d,", &sec); err != nil || sec <= 0 || sec > now.Unix() {
		return nil
	}
	return new(now.Unix() - sec)
}
