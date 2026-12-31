package api

import (
	"errors"
	"net/http"

	"agent-hub/internal/phone"
)

// Previews share an app under development on a private tailnet link.
func (a *API) registerPreviews(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/previews", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, a.Previews.List())
	})
	mux.HandleFunc("GET /api/previews/access", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, a.Previews.Access(r.Context()))
	})
	mux.HandleFunc("POST /api/previews", func(w http.ResponseWriter, r *http.Request) {
		var spec phone.PreviewSpec
		if !decode(w, r, &spec) {
			return
		}
		pv, err := a.Previews.Start(r.Context(), spec)
		previewRespond(w, pv, err)
	})
	mux.HandleFunc("DELETE /api/previews/{id}", func(w http.ResponseWriter, r *http.Request) {
		previewRespond(w, map[string]bool{"stopped": true}, a.Previews.Stop(r.Context(), r.PathValue("id")))
	})
}

func previewRespond(w http.ResponseWriter, v any, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, v)
	case errors.Is(err, phone.ErrPreviewNotFound):
		fail(w, http.StatusNotFound, err.Error())
	case errors.Is(err, phone.ErrPreviewInvalid):
		fail(w, http.StatusBadRequest, err.Error())
	default:
		// Tailscale refused or is not ready: the agent reports it.
		fail(w, http.StatusConflict, err.Error())
	}
}
