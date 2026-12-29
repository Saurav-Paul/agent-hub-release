package api

import (
	"net/http"

	"agent-hub/internal/rooms"
)

func (a *API) registerRoomTemplates(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/room-templates", func(w http.ResponseWriter, r *http.Request) {
		list, err := a.Rooms.Templates(r.Context())
		respond(w, list, roomErr(err))
	})
	mux.HandleFunc("POST /api/room-templates", func(w http.ResponseWriter, r *http.Request) {
		var in rooms.RoomTemplate
		if !decode(w, r, &in) {
			return
		}
		saved, err := a.Rooms.SaveTemplate(r.Context(), in)
		respond(w, saved, roomErr(err))
	})
	mux.HandleFunc("DELETE /api/room-templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		noContent(w, roomErr(a.Rooms.DeleteTemplate(r.Context(), r.PathValue("id"))))
	})
}
