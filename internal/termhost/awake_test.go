package termhost

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// awakeHost stands in for sudo and pmset: the stand-in asks for a
// password like sudo, and pmset writes the sleep setting and reads the
// power source from files.
func awakeHost(t *testing.T) (h *Host, setting, power string) {
	h = newHost(t)
	dir := t.TempDir()
	setting, power = filepath.Join(dir, "setting"), filepath.Join(dir, "power")
	write(t, setting, "0")
	write(t, power, "Now drawing from 'AC Power'")
	h.ReadSleep = func(context.Context) (bool, error) {
		b, err := os.ReadFile(setting)
		return strings.TrimSpace(string(b)) == "1", err
	}
	fake := `pmset() { case "$*" in "-a disablesleep 1") echo 1 > '` + setting + `';; "-a disablesleep 0") echo 0 > '` + setting + `';; "-g batt") cat '` + power + `';; esac; }
printf 'Password:'; read pw; [ "$pw" = right ] || { echo "Sorry, try again."; exit 1; }
`
	script := fake + strings.Replace(awakeScript, "sleep 20", "sleep 0.2", 1)
	h.AwakeArgv = func(minutes, charging string) []string {
		return []string{"/bin/sh", "-c", script, "awake", minutes, charging}
	}
	return h, setting, power
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func awakeNow(t *testing.T, h *Host) *AwakeSession {
	t.Helper()
	a, err := h.Awake(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAwakeHoldsSleepUntilUnplugged(t *testing.T) {
	h, _, power := awakeHost(t)
	ctx := t.Context()
	term, err := h.StartAwake(ctx, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := h.List(ctx); len(list) != 0 {
		t.Fatalf("keep-awake listed as an agent: %+v", list)
	}
	if _, err := h.StartAwake(ctx, 30, false); err == nil {
		t.Fatal("a second keep-awake session opened")
	}
	if a := awakeNow(t, h); a.SleepDisabled || a.Terminal == nil || !a.ChargingOnly {
		t.Fatalf("before the password: %+v", a)
	}
	if err := h.Type(ctx, term.ID, []byte("right\r")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "sleep not turned off", func() bool { return awakeNow(t, h).SleepDisabled })
	write(t, power, "Now drawing from 'Battery Power'")
	eventually(t, "sleep not restored after unplugging", func() bool {
		a := awakeNow(t, h)
		return !a.SleepDisabled && a.Terminal == nil
	})
}

func TestAwakeStopAndTimer(t *testing.T) {
	h, _, _ := awakeHost(t)
	ctx := t.Context()
	term, err := h.StartAwake(ctx, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = h.Type(ctx, term.ID, []byte("right\r"))
	eventually(t, "sleep not turned off", func() bool { return awakeNow(t, h).SleepDisabled })
	// Stop needs no password: the running script restores sleep.
	if again, err := h.StopAwake(ctx); err != nil || again != nil {
		t.Fatalf("stop: %v %+v", err, again)
	}
	eventually(t, "sleep not restored on stop", func() bool {
		a := awakeNow(t, h)
		return !a.SleepDisabled && a.Terminal == nil
	})

	// A timed session records its end time.
	term, err = h.StartAwake(ctx, 90, false)
	if err != nil {
		t.Fatal(err)
	}
	a := awakeNow(t, h)
	until, _ := time.Parse(time.RFC3339, a.Until)
	if a.Minutes != 90 || time.Until(until) < 85*time.Minute {
		t.Fatalf("timed session: %+v", a)
	}
	// A wrong password ends the session without changing anything.
	_ = h.Type(ctx, term.ID, []byte("wrong\r"))
	eventually(t, "wrong password left a session", func() bool { return awakeNow(t, h).Terminal == nil })
	if awakeNow(t, h).SleepDisabled {
		t.Fatal("a wrong password changed the setting")
	}
	if _, err := h.StartAwake(ctx, -1, false); err == nil {
		t.Fatal("negative minutes accepted")
	}
}

func TestAwakeStrandedAsksOnceToRestore(t *testing.T) {
	h, setting, _ := awakeHost(t)
	ctx := t.Context()
	write(t, setting, "1") // sleep off, nothing holding it: agent-hub crashed
	if a := awakeNow(t, h); !a.Stranded {
		t.Fatalf("not stranded: %+v", a)
	}
	term, err := h.StopAwake(ctx)
	if err != nil || term == nil {
		t.Fatalf("stop when stranded: %v", err)
	}
	if a := awakeNow(t, h); !a.Off || !a.Stranded {
		t.Fatalf("restoring session: %+v", a)
	}
	_ = h.Type(ctx, term.ID, []byte("right\r"))
	eventually(t, "stranded sleep not restored", func() bool {
		a := awakeNow(t, h)
		return !a.SleepDisabled && !a.Stranded && a.Terminal == nil
	})
}

func TestAwakeSnapshotDoesNotReconcile(t *testing.T) {
	h, setting, _ := awakeHost(t)
	write(t, setting, "1")
	ctx := t.Context()
	id := "ah-12345678"
	if _, err := h.db.ExecContext(ctx, "INSERT INTO terminals(id,kind,cwd,title,pane,created_at) VALUES(?,?,?,?,?,?)", id, AwakeKind, t.TempDir(), awakeTitle(30, true, false), "missing", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	a, err := h.AwakeSnapshot(ctx)
	if err != nil || !a.SleepDisabled || !a.ChargingOnly || a.Minutes != 30 || a.Until == "" || a.Stranded {
		t.Fatalf("snapshot %+v, %v", a, err)
	}
	if term, err := h.Get(ctx, id); err != nil || term.State != "live" {
		t.Fatal("a status read changed the terminal", term, err)
	}
}
