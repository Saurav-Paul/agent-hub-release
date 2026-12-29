package sysinfo

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agent-hub/internal/phone"
	"agent-hub/internal/termhost"
)

const dataVolume = "/System/Volumes/Data"
const cacheTime = 5 * time.Second

type Snapshot struct {
	At        time.Time `json:"at"`
	VPN       Network   `json:"vpn"`
	Tailscale Network   `json:"tailscale"`
	Memory    Memory    `json:"memory"`
	Storage   Storage   `json:"storage"`
	Battery   Battery   `json:"battery"`
	CPU       CPU       `json:"cpu"`
	Idle      Idle      `json:"idle"`
	Mac       Mac       `json:"mac"`
	Hub       Hub       `json:"hub"`
}

type Network struct {
	// Name is the VPN connection watched, as macOS names it; empty when none is set.
	Name  string `json:"name,omitempty"`
	Up    bool   `json:"up"`
	State string `json:"state,omitempty"`
	IP    string `json:"ip,omitempty"`
	HTTPS string `json:"https,omitempty"`
	Error string `json:"error,omitempty"`
}
type Memory struct {
	Used     uint64  `json:"used"`
	Total    uint64  `json:"total"`
	SwapUsed *uint64 `json:"swap_used,omitempty"`
	Pressure string  `json:"pressure,omitempty"`
	Error    string  `json:"error,omitempty"`
}
type Storage struct {
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
	Error string `json:"error,omitempty"`
}
type Battery struct {
	Percent   int     `json:"percent"`
	PluggedIn bool    `json:"plugged_in"`
	Charging  bool    `json:"charging"`
	Minutes   *int    `json:"minutes,omitempty"`
	Cycles    *uint64 `json:"cycles,omitempty"`
	Error     string  `json:"error,omitempty"`
}
type CPU struct {
	Usage   *float64  `json:"usage,omitempty"`
	Cores   int       `json:"cores"`
	Load    []float64 `json:"load,omitempty"`
	Thermal string    `json:"thermal,omitempty"`
	Error   string    `json:"error,omitempty"`
}
type Idle struct {
	Seconds uint64 `json:"seconds"`
	Error   string `json:"error,omitempty"`
}
type Mac struct {
	Host      string `json:"host,omitempty"`
	Model     string `json:"model,omitempty"`
	Version   string `json:"version,omitempty"`
	Uptime    *int64 `json:"uptime,omitempty"`
	LidClosed *bool  `json:"lid_closed,omitempty"`
	Error     string `json:"error,omitempty"`
}
type Hub struct {
	Version   string `json:"version"`
	Uptime    int64  `json:"uptime"`
	Database  *int64 `json:"database,omitempty"`
	Rooms     *int   `json:"rooms,omitempty"`
	Terminals *int   `json:"terminals,omitempty"`
	Awake     *Awake `json:"awake,omitempty"`
	Error     string `json:"error,omitempty"`
}
type Awake struct {
	Disabled     bool   `json:"sleep_disabled"`
	ChargingOnly bool   `json:"charging_only"`
	Stranded     bool   `json:"stranded"`
	Until        string `json:"until,omitempty"`
	Pending      bool   `json:"pending"`
}

// Only the fixed literals below reach exec. Do not send command output,
// registry dumps, environment variables or error paths back to the client.
func command(ctx context.Context, path string, args ...string) string {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

type Monitor struct {
	corePort string
	mu       sync.Mutex
	cached   Snapshot
	readHub  func(context.Context) Hub
	request  chan struct{}
	cpu      atomic.Pointer[sample]
	// VPN names the VPN connection to watch; empty or nil watches none.
	VPN func(context.Context) string
}
type sample struct {
	at    time.Time
	usage *float64
}

func New(ctx context.Context, db *sql.DB, path, version string, started time.Time, terms *termhost.Host, addr string) *Monitor {
	_, port, _ := net.SplitHostPort(addr)
	m := &Monitor{corePort: port, request: make(chan struct{}, 1)}
	m.readHub = func(ctx context.Context) Hub {
		h := Hub{Version: version, Uptime: int64(time.Since(started).Seconds())}
		if stat, err := os.Stat(path); err == nil {
			h.Database = new(stat.Size())
		}
		var rooms, live int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM rooms WHERE status='open' AND kind!='assistant'").Scan(&rooms); err == nil {
			h.Rooms = &rooms
		}
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM terminals WHERE ended_at IS NULL AND kind!=?", termhost.AwakeKind).Scan(&live); err == nil {
			h.Terminals = &live
		}
		if a, err := terms.AwakeSnapshot(ctx); err == nil && a.Supported {
			h.Awake = &Awake{Disabled: a.SleepDisabled, ChargingOnly: a.ChargingOnly, Until: a.Until, Stranded: a.Stranded, Pending: a.Terminal != nil && !a.SleepDisabled}
		}
		if h.Terminals == nil || h.Rooms == nil || h.Database == nil || h.Awake == nil {
			h.Error = "Some agent-hub details are unavailable."
		}
		return h
	}
	if runtime.GOOS == "darwin" {
		go m.sampleCPU(ctx)
	}
	return m
}

// Get shares one collection across viewers. Each section writes only its
// own fields. A disconnected phone cannot cancel another viewer's refresh.
func (m *Monitor) Get(ctx context.Context) Snapshot {
	if runtime.GOOS == "darwin" {
		select {
		case m.request <- struct{}{}:
		default:
		}
	}
	return m.Snapshot(ctx)
}

// Snapshot reads thermal state without starting the CPU usage sampler.
func (m *Monitor) Snapshot(ctx context.Context) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Since(m.cached.At) >= cacheTime {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		var s Snapshot
		wg.Go(func() { s.Hub = m.readHub(ctx) })
		wg.Go(func() { s.Tailscale = readTailscale(ctx, m.corePort) })
		vpn := ""
		if m.VPN != nil {
			vpn = m.VPN(ctx)
		}
		if runtime.GOOS == "darwin" {
			if vpn != "" {
				wg.Go(func() { s.VPN = readVPN(ctx, vpn) })
			}
			wg.Go(func() { s.Memory = readMemory(ctx) })
			wg.Go(func() { s.CPU = readCPU(ctx) })
			wg.Go(func() { s.Mac = readMac(ctx) })
			wg.Go(func() {
				v, err := parseDF(command(ctx, "/bin/df", "-k", dataVolume))
				if err != nil {
					v.Error = "Data volume unavailable."
				}
				s.Storage = v
			})
			wg.Go(func() {
				b, err := parseBattery(command(ctx, "/usr/bin/pmset", "-g", "batt"))
				if err != nil {
					b.Error = "No battery reading."
				} else {
					b.Cycles = registryNumber(command(ctx, "/usr/sbin/ioreg", "-r", "-c", "AppleSmartBattery", "-d", "1"), cycles)
				}
				s.Battery = b
			})
			wg.Go(func() {
				n := registryNumber(command(ctx, "/usr/sbin/ioreg", "-r", "-c", "IOHIDSystem", "-d", "1"), idleValue)
				if n == nil {
					s.Idle.Error = "Input idle time unavailable."
				} else {
					s.Idle.Seconds = *n / 1e9
				}
			})
		} else {
			s.VPN.Name = vpn
			for _, e := range []*string{&s.VPN.Error, &s.Memory.Error, &s.CPU.Error, &s.Mac.Error, &s.Storage.Error, &s.Battery.Error, &s.Idle.Error} {
				*e = "Available on macOS only."
			}
		}
		wg.Wait()
		s.At = time.Now().UTC()
		m.cached = s
	}
	out := m.cached
	if sample := m.cpu.Load(); sample != nil && time.Since(sample.at) < 3*cacheTime {
		out.CPU.Usage = sample.usage
		if sample.usage == nil {
			out.CPU.Error = "CPU usage unavailable."
		}
	}
	return out
}

// Keep iostat's one-second sample off the request path. Sleep between samples
// and go completely idle once the visible page's 10-second polling stops.
func (m *Monitor) sampleCPU(ctx context.Context) {
	var last time.Time
	for {
		if time.Since(last) > 15*time.Second {
			select {
			case <-ctx.Done():
				return
			case <-m.request:
				last = time.Now()
			}
		}
		sampleCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		usage := parseCPU(command(sampleCtx, "/usr/sbin/iostat", "-n", "0", "-c", "2", "-w", "1"))
		cancel()
		m.cpu.Store(&sample{time.Now(), usage})
		select {
		case <-ctx.Done():
			return
		case <-time.After(cacheTime):
		}
		select {
		case <-m.request:
			last = time.Now()
		default:
		}
	}
}

func readMemory(ctx context.Context) Memory {
	used, err := parseVMStat(command(ctx, "/usr/bin/vm_stat"))
	total, e := strconv.ParseUint(command(ctx, "/usr/sbin/sysctl", "-n", "hw.memsize"), 10, 64)
	if err != nil || e != nil || total == 0 {
		return Memory{Error: "Memory usage unavailable."}
	}
	swap := parseSwap(command(ctx, "/usr/sbin/sysctl", "-n", "vm.swapusage"))
	pressure := map[string]string{"1": "normal", "2": "warning", "4": "critical"}[command(ctx, "/usr/sbin/sysctl", "-n", "kern.memorystatus_vm_pressure_level")]
	m := Memory{Used: used, Total: total, SwapUsed: swap, Pressure: pressure}
	if swap == nil {
		m.Error = "Swap usage unavailable."
	}
	return m
}

func readCPU(ctx context.Context) CPU {
	c := CPU{Cores: runtime.NumCPU()}
	var a, b, d float64
	if _, err := fmt.Sscanf(command(ctx, "/usr/sbin/sysctl", "-n", "vm.loadavg"), "{ %f %f %f }", &a, &b, &d); err == nil {
		c.Load = []float64{a, b, d}
	}
	c.Thermal = parseThermal(command(ctx, "/usr/bin/pmset", "-g", "therm"), c.Cores)
	if c.Load == nil || c.Thermal == "" {
		c.Error = "Some CPU details are unavailable."
	}
	return c
}

func readMac(ctx context.Context) Mac {
	host, _ := os.Hostname()
	model := command(ctx, "/usr/sbin/sysctl", "-n", "hw.model")
	version := command(ctx, "/usr/bin/sw_vers", "-productVersion")
	uptime := parseUptime(command(ctx, "/usr/sbin/sysctl", "-n", "kern.boottime"), time.Now())
	lid := parseLid(command(ctx, "/usr/sbin/ioreg", "-r", "-k", "AppleClamshellState", "-d", "1"))
	m := Mac{Host: host, Version: version, Model: model, Uptime: uptime, LidClosed: lid}
	if host == "" || model == "" || version == "" || uptime == nil {
		m.Error = "Some Mac details are unavailable."
	}
	return m
}

func readVPN(ctx context.Context, name string) Network {
	out := command(ctx, "/usr/sbin/scutil", "--nc", "status", name)
	state, _, _ := strings.Cut(out, "\n")
	switch state {
	case "Connected", "Disconnected", "Connecting", "Disconnecting":
		return Network{Name: name, Up: state == "Connected", State: state}
	}
	return Network{Name: name, Error: "Could not read the VPN connection " + name + "."}
}

func readTailscale(ctx context.Context, port string) Network {
	state, ip, https := phone.Address(ctx, port)
	if state == "" {
		return Network{Error: "Tailscale status unavailable."}
	}
	return Network{State: state, Up: state == "Running", IP: ip, HTTPS: https}
}
