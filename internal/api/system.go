package api

import "net/http"

// system is covered by the same access guard as other /api routes. The
// collector caches samples, but a proxy must never retain machine status.
func (a *API) system(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, a.System(r.Context()))
}
