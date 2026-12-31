package api

import (
	"net/http"
)

// The Code tab: a room's folders, and read-only views of their changes and
// files for the manager's review.
func (a *API) registerRoomCode(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rooms/{id}/folders", func(w http.ResponseWriter, r *http.Request) {
		fs, err := a.Rooms.Folders(r.Context(), r.PathValue("id"))
		respond(w, fs, roomErr(err))
	})
	mux.HandleFunc("POST /api/rooms/{id}/folders", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Path string `json:"path"`
		}
		if !decode(w, r, &in) {
			return
		}
		f, err := a.Rooms.AddFolder(r.Context(), r.PathValue("id"), in.Path, "manager")
		respond(w, f, roomErr(err))
	})
	mux.HandleFunc("DELETE /api/rooms/{id}/folders", func(w http.ResponseWriter, r *http.Request) {
		err := a.Rooms.RemoveFolder(r.Context(), r.PathValue("id"), r.URL.Query().Get("path"))
		respond(w, map[string]bool{"removed": true}, roomErr(err))
	})
	mux.HandleFunc("GET /api/rooms/{id}/code/changes", func(w http.ResponseWriter, r *http.Request) {
		c, err := a.Rooms.CodeChanges(r.Context(), r.PathValue("id"), r.URL.Query().Get("folder"))
		respond(w, c, roomErr(err))
	})
	mux.HandleFunc("GET /api/rooms/{id}/code/diff", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		d, err := a.Rooms.CodeDiff(r.Context(), r.PathValue("id"), q.Get("folder"), q.Get("path"))
		respond(w, d, roomErr(err))
	})
	mux.HandleFunc("GET /api/rooms/{id}/code/tree", func(w http.ResponseWriter, r *http.Request) {
		t, err := a.Rooms.CodeTree(r.Context(), r.PathValue("id"), r.URL.Query().Get("folder"))
		respond(w, t, roomErr(err))
	})
	mux.HandleFunc("GET /api/rooms/{id}/code/file", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f, err := a.Rooms.CodeFile(r.Context(), r.PathValue("id"), q.Get("folder"), q.Get("path"))
		respond(w, f, roomErr(err))
	})
}
