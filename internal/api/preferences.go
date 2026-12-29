package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"agent-hub/internal/rooms"
)

type awakeDefaults struct {
	Minutes  int  `json:"minutes"`
	Charging bool `json:"charging"`
}
type preferences struct {
	Keep  int           `json:"keep"` // zero keeps all
	Awake awakeDefaults `json:"awake"`
	// KeepRooms never appear in the weekly cleanup list.
	KeepRooms []string `json:"keep_rooms,omitempty"`
}

func (a *API) preferences(ctx context.Context) (preferences, error) {
	p := preferences{Awake: awakeDefaults{240, true}}
	err := a.Settings.LoadPreference(ctx, "app-defaults", &p)
	return p, err
}

func (a *API) registerPreferences(mux *http.ServeMux) {
	m := a.Maintenance
	if a.Settings == nil {
		return
	}
	mux.HandleFunc("POST /api/settings/connect/{target}", func(w http.ResponseWriter, r *http.Request) {
		if !IsLocal(r) {
			fail(w, http.StatusForbidden, "Connect apps on the Mac running agent-hub.")
			return
		}
		var in struct {
			Confirm bool `json:"confirm"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirm {
			fail(w, 400, "Confirm the app connection first.")
			return
		}
		target := r.PathValue("target")
		_, port, err := net.SplitHostPort(r.Host)
		if err != nil || (target == "claude-desktop" && port != "7788") {
			fail(w, 400, "Claude Desktop requires the local core on port 7788.")
			return
		}
		c := a.Settings.ConnectTarget(r.Context(), target, "http://127.0.0.1:"+port+"/mcp")
		if c.Result == "failed" {
			fail(w, 400, c.Detail)
			return
		}
		if c.Result == "absent" {
			if c.Detail == "" {
				c.Detail = "Open the app on this Mac once, then try again."
			}
			fail(w, 404, c.Detail)
			return
		}
		respond(w, c, nil)
	})
	mux.HandleFunc("GET /api/settings/preferences", func(w http.ResponseWriter, r *http.Request) {
		p, err := a.preferences(r.Context())
		respond(w, p, err)
	})
	mux.HandleFunc("PUT /api/settings/preferences", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Keep      *int           `json:"keep"`
			Awake     *awakeDefaults `json:"awake"`
			KeepRooms *[]string      `json:"keep_rooms"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.KeepRooms != nil {
			if len(*in.KeepRooms) > 100 || slices.ContainsFunc(*in.KeepRooms, func(id string) bool { return id == "" || len(id) > 64 }) {
				fail(w, 400, "List up to 100 room ids to keep.")
				return
			}
		}
		if (in.Keep == nil && in.Awake == nil && in.KeepRooms == nil) || (in.Keep != nil && *in.Keep < 0) || (in.Awake != nil && !slices.Contains([]int{0, 30, 60, 240, 480}, in.Awake.Minutes)) {
			fail(w, 400, "Choose a valid duration or number of backups.")
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		p, err := a.preferences(r.Context())
		if err != nil {
			respond(w, nil, err)
			return
		}
		if in.Keep != nil {
			p.Keep = *in.Keep
		}
		if in.Awake != nil {
			p.Awake = *in.Awake
		}
		if in.KeepRooms != nil {
			p.KeepRooms = *in.KeepRooms
		}
		respond(w, p, a.Settings.SavePreference(r.Context(), "app-defaults", p))
	})
	mux.HandleFunc("GET /api/settings/paths", func(w http.ResponseWriter, r *http.Request) {
		home, _ := os.UserHomeDir()
		path, err := filepath.Abs(m.Path)
		if err != nil {
			respond(w, nil, err)
			return
		}
		log := filepath.Join(home, "Library", "Logs", "agent-hub.log")
		if runtime.GOOS == "linux" {
			log = filepath.Join(home, ".local", "state", "agent-hub.log")
		}
		if dir := filepath.Dir(path); filepath.Base(dir) == "data" {
			log = filepath.Join(filepath.Dir(dir), "agent-hub.log")
		}
		respond(w, map[string]string{"database": path, "backups": filepath.Join(filepath.Dir(path), "backups"), "log": log}, nil)
	})
	mux.HandleFunc("POST /api/settings/test-notification", func(w http.ResponseWriter, r *http.Request) {
		if a.Rooms == nil {
			fail(w, 503, "Notification inbox unavailable.")
			return
		}
		_, err := a.SendNotification(r.Context(), rooms.Notification{Level: rooms.Urgent, Title: "Test notification", Body: "Notifications are working.", Author: "agent-hub"})
		noContent(w, err)
	})
	mux.HandleFunc("GET /api/settings/backups", func(w http.ResponseWriter, r *http.Request) {
		root, err := backupRoot(m.Path)
		if err != nil {
			respond(w, nil, err)
			return
		}
		if root != nil {
			defer root.Close()
		}
		list, err := listBackups(root)
		respond(w, map[string]any{"backups": list}, err)
	})
	mux.HandleFunc("POST /api/settings/backups/prune", a.pruneBackups)
}

type backupFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Identity string `json:"identity"`
}
type backup struct {
	backupFile
	Sidecars []backupFile `json:"sidecars"`
}

// Only operate inside the database's own backups directory. Refuse a
// redirected directory, non-regular files and incomplete backup files.
func backupRoot(path string) (*os.Root, error) {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	st, err := parent.Lstat("backups")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, errors.New("backups is not a directory")
	}
	return parent.OpenRoot("backups")
}

func backupInfo(root *os.Root, name string) (backupFile, error) {
	f, err := root.Lstat(name)
	if err != nil {
		return backupFile{}, err
	}
	if !f.Mode().IsRegular() {
		return backupFile{}, errors.New("invalid backup file")
	}
	var identity string
	if st, ok := f.Sys().(*syscall.Stat_t); ok {
		identity = fmt.Sprintf("%d-%d", st.Dev, st.Ino)
	}
	return backupFile{name, f.Size(), f.ModTime().UTC().Format(time.RFC3339Nano), identity}, nil
}

func listBackups(root *os.Root) ([]backup, error) {
	list := []backup{}
	if root == nil {
		return list, nil
	}
	entries, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer entries.Close()
	files, err := entries.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		name := f.Name()
		if !strings.HasPrefix(name, "hub-") || !strings.HasSuffix(name, ".db") || !f.Type().IsRegular() {
			continue
		}
		info, err := backupInfo(root, name)
		if err != nil {
			return nil, err
		}
		b := backup{info, []backupFile{}}
		for _, ext := range []string{"-shm", "-wal", "-journal"} {
			side, err := backupInfo(root, name+ext)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			b.Sidecars = append(b.Sidecars, side)
		}
		list = append(list, b)
	}
	slices.SortFunc(list, func(a, b backup) int {
		left, _ := time.Parse(time.RFC3339Nano, a.Modified)
		right, _ := time.Parse(time.RFC3339Nano, b.Modified)
		if order := right.Compare(left); order != 0 {
			return order
		}
		return strings.Compare(b.Name, a.Name)
	})
	return list, nil
}

func (a *API) pruneBackups(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm bool     `json:"confirm"`
		Keep    int      `json:"keep"`
		Files   []backup `json:"files"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !in.Confirm || in.Keep <= 0 || len(in.Files) == 0 {
		fail(w, 400, "Confirm the displayed backups first.")
		return
	}
	m := a.Maintenance
	if !m.mu.TryLock() {
		fail(w, 409, "Another maintenance operation is in progress.")
		return
	}
	defer m.mu.Unlock()
	p, err := a.preferences(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	root, err := backupRoot(m.Path)
	if err != nil {
		respond(w, nil, err)
		return
	}
	if root != nil {
		defer root.Close()
	}
	list, err := listBackups(root)
	if err != nil {
		respond(w, nil, err)
		return
	}
	if p.Keep != in.Keep || p.Keep >= len(list) || !reflect.DeepEqual(list[p.Keep:], in.Files) {
		fail(w, 409, "The backup list or retention setting changed. Review the current files and confirm again.")
		return
	}
	// Delete only server-enumerated paths. Recheck each identity immediately
	// before removal so a newly replaced file cannot silently join the batch.
	for _, b := range list[p.Keep:] {
		for _, f := range append(b.Sidecars, b.backupFile) {
			if current, err := backupInfo(root, f.Name); err != nil || current != f {
				fail(w, 409, "A file changed during cleanup. Refresh the list.")
				return
			}
			if err := root.Remove(f.Name); err != nil {
				respond(w, nil, err)
				return
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
