package api

import (
	"net/http"

	"agent-hub/internal/rooms"
)

func (a *API) registerRoomControls(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/rooms/{id}/agents/{name}/review", func(w http.ResponseWriter, r *http.Request) {
		var in rooms.TurnReview
		if !decode(w, r, &in) {
			return
		}
		noContent(w, roomErr(a.Rooms.ReviewTurn(r.Context(), r.PathValue("id"), r.PathValue("name"), in)))
	})
	mux.HandleFunc("POST /api/rooms/{id}/summary", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, err := a.Rooms.Get(r.Context(), id); err != nil {
			respond(w, nil, roomErr(err))
			return
		}
		if a.Sessions == nil || !a.Sessions.QueueRoomSummary(a.Rooms, id) {
			fail(w, http.StatusServiceUnavailable, "Could not queue a summary. Try again shortly.")
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
}
