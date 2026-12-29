package termhost

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Keep awake: macOS sleeps when the lid closes, and only root can stop
// that (pmset disablesleep). agent-hub runs as the user, so it opens a
// terminal that runs one fixed script through sudo: the user types their
// password there once. The script stays running as root and turns sleep
// back on itself when the time is up, when the Mac leaves the charger, or
// when it is stopped (Ctrl-C or the session ending), so stopping never
// asks for the password again. Nothing is changed on the system beyond
// the sleep setting, and no sudo rule is added.

// AwakeKind is the kind of a keep-awake terminal. It is not an agent:
// List leaves it out, and it only ever runs awakeScript.
const AwakeKind = "awake"

// awakeScript runs as root under sudo. $1 is minutes (0 for until
// stopped), $2 is 1 to stop when the Mac leaves the charger, or $1 is
// "off" to only turn sleep back on. sleep runs in the background so a
// signal reaches the trap at once.
const awakeScript = `PATH=/usr/bin:/bin:/usr/sbin:/sbin
restore() { pmset -a disablesleep 0 && echo "Sleep is back to normal."; }
if [ "$1" = off ]; then restore; exit; fi
trap 'echo; restore; exit 0' INT TERM HUP
pmset -a disablesleep 1 || exit 1
echo "AWAKE: the Mac stays awake with the lid closed."
end=0
[ "$1" -gt 0 ] && end=$(( $(date +%s) + $1 * 60 ))
while :; do
  if [ "$end" -gt 0 ] && [ "$(date +%s)" -ge "$end" ]; then echo "Time is up."; break; fi
  if [ "$2" = 1 ] && ! pmset -g batt | grep -q "AC Power"; then echo "The Mac left the charger."; break; fi
  sleep 20 & wait $!
done
restore`

// AwakeSession is how keep-awake stands: what pmset reports, and the
// session holding it, if any.
type AwakeSession struct {
	// SleepDisabled is pmset's own SleepDisabled, the real state.
	SleepDisabled bool `json:"sleep_disabled"`
	// Terminal is the live keep-awake session: waiting for the password,
	// or holding sleep off.
	Terminal     *Terminal `json:"terminal,omitempty"`
	Off          bool      `json:"off,omitempty"` // the session only turns sleep back on
	Minutes      int       `json:"minutes"`       // 0 until stopped
	ChargingOnly bool      `json:"charging_only"`
	Until        string    `json:"until,omitempty"`
	// Stranded: sleep is off but nothing of agent-hub holds it, for
	// example after a crash. Turning it back on needs the password again.
	Stranded bool `json:"stranded"`
	// Supported is false off macOS, where there is nothing to do.
	Supported bool `json:"supported"`
}

var sleepDisabledLine = regexp.MustCompile(`(?m)^\s*SleepDisabled\s+(\d)`)

// sleepDisabled reads pmset; no root is needed to read.
func (h *Host) sleepDisabled(ctx context.Context) (bool, error) {
	if h.ReadSleep != nil {
		return h.ReadSleep(ctx)
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g").Output()
	if err != nil {
		return false, err
	}
	m := sleepDisabledLine.FindSubmatch(out)
	return m != nil && string(m[1]) == "1", nil
}

// awakeTitle records a session's settings in its title, so they survive
// an agent-hub restart along with the session itself.
func awakeTitle(minutes int, chargingOnly, off bool) string {
	if off {
		return "awake off"
	}
	return fmt.Sprintf("awake %d %t", minutes, chargingOnly)
}

func parseAwakeTitle(title string) (minutes int, chargingOnly, off bool) {
	f := strings.Fields(title)
	if len(f) == 2 && f[1] == "off" {
		return 0, false, true
	}
	if len(f) == 3 {
		minutes, _ = strconv.Atoi(f[1])
		chargingOnly = f[2] == "true"
	}
	return minutes, chargingOnly, false
}

// liveAwake is the running keep-awake session, if there is one.
func (h *Host) liveAwake(ctx context.Context) (*Terminal, error) {
	_ = h.Reconcile(ctx)
	return h.currentAwake(ctx)
}

func (h *Host) currentAwake(ctx context.Context) (*Terminal, error) {
	var id string
	err := h.db.QueryRowContext(ctx, `SELECT id FROM terminals WHERE kind = ? AND ended_at IS NULL ORDER BY created_at DESC LIMIT 1`, AwakeKind).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return h.Get(ctx, id)
}

// Awake reports keep-awake's state.
func (h *Host) Awake(ctx context.Context) (*AwakeSession, error) {
	return h.awake(ctx, h.liveAwake)
}

// AwakeSnapshot uses the state already reconciled by Watch. A read-only
// system status request must not update terminal records.
func (h *Host) AwakeSnapshot(ctx context.Context) (*AwakeSession, error) {
	return h.awake(ctx, h.currentAwake)
}

func (h *Host) awake(ctx context.Context, current func(context.Context) (*Terminal, error)) (*AwakeSession, error) {
	a := &AwakeSession{Supported: h.ReadSleep != nil || fileExists("/usr/bin/pmset")}
	if !a.Supported {
		return a, nil
	}
	off, err := h.sleepDisabled(ctx)
	if err != nil {
		return nil, err
	}
	a.SleepDisabled = off
	t, err := current(ctx)
	if err != nil {
		return nil, err
	}
	if t != nil {
		a.Terminal = t
		a.Minutes, a.ChargingOnly, a.Off = parseAwakeTitle(t.Title)
		if a.Minutes > 0 {
			if start, err := time.Parse(time.RFC3339Nano, t.CreatedAt); err == nil {
				a.Until = start.Add(time.Duration(a.Minutes) * time.Minute).UTC().Format(time.RFC3339)
			}
		}
	}
	a.Stranded = a.SleepDisabled && (t == nil || a.Off)
	return a, nil
}

// StartAwake opens the keep-awake terminal: sudo asks for the password
// in it, then the script holds sleep off. minutes is 0 for until stopped.
func (h *Host) StartAwake(ctx context.Context, minutes int, chargingOnly bool) (*Terminal, error) {
	if minutes < 0 || minutes > 7*24*60 {
		return nil, fmt.Errorf("%w: minutes must be 0 (until stopped) to %d", ErrInvalid, 7*24*60)
	}
	return h.openAwake(ctx, minutes, chargingOnly, false)
}

// StopAwake turns sleep back on. A running session is interrupted, and
// its script restores sleep without a password. With none running but
// sleep still off (stranded), it opens a session that asks for the
// password once and turns sleep back on; that terminal is returned.
func (h *Host) StopAwake(ctx context.Context) (*Terminal, error) {
	t, err := h.liveAwake(ctx)
	if err != nil {
		return nil, err
	}
	if t != nil {
		if _, _, off := parseAwakeTitle(t.Title); off {
			return t, nil // already asking for the password to turn it back on
		}
		// Ctrl-C: the trap restores sleep; at the password prompt it cancels sudo.
		if err := h.Type(ctx, t.ID, []byte{3}); err != nil {
			return nil, err
		}
		return nil, nil
	}
	off, err := h.sleepDisabled(ctx)
	if err != nil || !off {
		return nil, err
	}
	return h.openAwake(ctx, 0, false, true)
}

func (h *Host) openAwake(ctx context.Context, minutes int, chargingOnly, off bool) (*Terminal, error) {
	if t, err := h.liveAwake(ctx); err != nil {
		return nil, err
	} else if t != nil {
		return nil, fmt.Errorf("%w: a keep-awake session is already open; stop it first", ErrInvalid)
	}
	arg := strconv.Itoa(minutes)
	if off {
		arg = "off"
	}
	charging := "0"
	if chargingOnly {
		charging = "1"
	}
	argv := []string{"/usr/bin/sudo", "-p", "Your Mac password (for pmset): ", "/bin/sh", "-c", awakeScript, "awake", arg, charging}
	if h.AwakeArgv != nil {
		argv = h.AwakeArgv(arg, charging)
	}
	return h.spawn(ctx, AwakeKind, h.home, awakeTitle(minutes, chargingOnly, off), "", "", argv)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
