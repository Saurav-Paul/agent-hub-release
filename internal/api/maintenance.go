package api

import (
	"database/sql"
	"net/http"
	"path/filepath"
	"sync"

	"agent-hub/internal/rooms"
	"agent-hub/internal/storage"
)

type Maintenance struct {
	DB   *sql.DB
	Path string
	mu   sync.Mutex
}

func (a *API) registerMaintenance(mux *http.ServeMux) {
	m := a.Maintenance
	a.registerPreferences(mux)
	m.registerDevices(mux)
	mux.HandleFunc("GET /api/database", func(w http.ResponseWriter, r *http.Request) {
		usage, err := storage.Usage(r.Context(), m.Path)
		respond(w, usage, err)
	})
	mux.HandleFunc("GET /api/room-cleanup", func(w http.ResponseWriter, r *http.Request) {
		list, err := a.Rooms.CleanupRooms(r.Context())
		respond(w, list, err)
	})
	action := func(clean bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Confirm bool                  `json:"confirm"`
				Rooms   []rooms.CleanupChoice `json:"rooms"`
			}
			if !decode(w, r, &in) {
				return
			}
			if !in.Confirm {
				fail(w, 400, "Confirmation required.")
				return
			}
			if !m.mu.TryLock() {
				fail(w, 409, "Another maintenance operation is in progress.")
				return
			}
			defer m.mu.Unlock()
			var backup string
			var err error
			if clean {
				backup, err = a.Rooms.CleanRooms(r.Context(), m.Path, in.Rooms)
			} else {
				backup, err = storage.Compact(r.Context(), m.DB, m.Path)
			}
			respond(w, map[string]string{"backup": filepath.Join("backups", filepath.Base(backup))}, roomErr(err))
		}
	}
	mux.HandleFunc("POST /api/database/compact", action(false))
	mux.HandleFunc("POST /api/room-cleanup", action(true))
}
