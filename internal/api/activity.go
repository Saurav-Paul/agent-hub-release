package api

import (
	"net/http"
	"strconv"

	"agent-hub/internal/activity"
)

func (a *API) registerActivity(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/activity", a.listActivity)
	mux.HandleFunc("GET /api/activity/facets", a.activityFacets)
	mux.HandleFunc("GET /api/activity/{id}", a.getActivity)
	mux.HandleFunc("DELETE /api/activity", a.clearActivity)
}

func (a *API) listActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	entries, err := a.Activity.List(r.Context(), activity.Filter{
		Kind: q.Get("kind"), Actor: q.Get("actor"), Tool: q.Get("tool"), Server: q.Get("server"), Session: q.Get("session"),
		Query: q.Get("q"), Errors: q.Get("errors") == "1", Before: before, Limit: limit,
	})
	respond(w, entries, err)
}

func (a *API) activityFacets(w http.ResponseWriter, r *http.Request) {
	f, err := a.Activity.Facets(r.Context())
	respond(w, f, err)
}

func (a *API) getActivity(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	e, err := a.Activity.Get(r.Context(), id)
	respond(w, e, err)
}

func (a *API) clearActivity(w http.ResponseWriter, r *http.Request) {
	if err := a.Activity.Clear(web(r)); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
