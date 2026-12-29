package api

import (
	"net/http"
	"os"
	"path/filepath"

	"agent-hub/internal/rooms"
)

func (a *API) roomDefaults(w http.ResponseWriter, r *http.Request) {
	const key = "room-defaults"
	ctx := r.Context()
	var d *rooms.FormDefaults
	if r.Method == http.MethodPut {
		d = &rooms.FormDefaults{}
		if !decode(w, r, d) {
			return
		}
		if err := a.Rooms.ValidateDefaults(ctx, d); err != nil {
			respond(w, nil, roomErr(err))
			return
		}
		if err := a.Settings.SavePreference(ctx, key, d); err != nil {
			respond(w, nil, err)
			return
		}
	} else if err := a.Settings.LoadPreference(ctx, key, &d); err != nil {
		respond(w, nil, err)
		return
	} else if d == nil {
		builtins := rooms.InitialDefaults()
		d = &builtins
	}
	home, _ := os.UserHomeDir()
	respond(w, map[string]any{"defaults": d, "developments": filepath.Join(home, "Developments")}, nil)
}
