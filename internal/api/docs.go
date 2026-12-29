package api

import (
	"net/http"

	"agent-hub/docs"
)

func registerDocs(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/docs", func(w http.ResponseWriter, r *http.Request) {
		list, err := docs.Search(r.URL.Query().Get("q"))
		respond(w, list, err)
	})
	mux.HandleFunc("GET /api/docs/{slug}", func(w http.ResponseWriter, r *http.Request) {
		page, found, err := docs.Get(r.PathValue("slug"))
		if err == nil && !found {
			fail(w, http.StatusNotFound, "no such documentation page")
			return
		}
		respond(w, page, err)
	})
}
