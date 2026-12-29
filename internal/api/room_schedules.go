package api

import (
	"net/http"

	"agent-hub/internal/rooms"
)

// Schedules run saved room templates on a timetable.
func (a *API) registerRoomSchedules(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/room-schedules", func(w http.ResponseWriter, r *http.Request) {
		list, err := a.Rooms.Schedules(r.Context())
		respond(w, list, roomErr(err))
	})
	mux.HandleFunc("POST /api/room-schedules", func(w http.ResponseWriter, r *http.Request) {
		var in rooms.Schedule
		if !decode(w, r, &in) {
			return
		}
		saved, err := a.Rooms.SaveSchedule(r.Context(), in)
		respond(w, saved, roomErr(err))
	})
	mux.HandleFunc("GET /api/room-schedules/{id}/one-off", func(w http.ResponseWriter, r *http.Request) {
		draft, err := a.Rooms.OneOffDraft(r.Context(), r.PathValue("id"))
		respond(w, draft, roomErr(err))
	})
	mux.HandleFunc("POST /api/room-schedules/{id}/one-off", func(w http.ResponseWriter, r *http.Request) {
		var in rooms.ScheduleConversion
		if !decode(w, r, &in) {
			return
		}
		saved, err := a.Rooms.ConvertSchedule(r.Context(), r.PathValue("id"), in)
		respond(w, saved, roomErr(err))
	})
	mux.HandleFunc("DELETE /api/room-schedules/{id}", func(w http.ResponseWriter, r *http.Request) {
		noContent(w, roomErr(a.Rooms.DeleteSchedule(r.Context(), r.PathValue("id"))))
	})
	mux.HandleFunc("GET /api/room-schedules/{id}/runs", func(w http.ResponseWriter, r *http.Request) {
		runs, err := a.Rooms.ScheduleHistory(r.Context(), r.PathValue("id"), 50)
		respond(w, runs, roomErr(err))
	})
	mux.HandleFunc("POST /api/room-schedules/{id}/run", func(w http.ResponseWriter, r *http.Request) {
		room, err := a.Rooms.RunSchedule(r.Context(), r.PathValue("id"))
		respond(w, room, roomErr(err))
	})
}
