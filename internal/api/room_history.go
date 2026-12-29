package api

import "net/http"

func (a *API) searchRooms(w http.ResponseWriter, r *http.Request) {
	hits, err := a.Rooms.Search(r.Context(), "", r.URL.Query().Get("q"), intParam(r, "limit", 20))
	respond(w, hits, roomErr(err))
}

func (a *API) draftRoomNote(w http.ResponseWriter, r *http.Request) {
	if _, err := a.Rooms.Get(r.Context(), r.PathValue("id")); err != nil {
		respond(w, nil, roomErr(err))
		return
	}
	a.queueRoomNote(w, r)
}

func (a *API) queueRoomNote(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if a.Sessions == nil || !a.Sessions.QueueRoomNote(a.Rooms, id) {
		a.Rooms.NotifyRoomDraft(id, false)
		fail(w, http.StatusServiceUnavailable, "Could not queue the draft. Try Draft note again later.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
