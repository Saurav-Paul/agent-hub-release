package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"agent-hub/internal/kb"
)

func (a *API) registerImages(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/images", a.uploadImage)
	mux.HandleFunc("GET /api/images/{id}", a.getImage)
	mux.HandleFunc("GET /api/images/{id}/usage", a.imageUsage)
	mux.HandleFunc("DELETE /api/images/{id}", a.deleteImage)
}

// uploadImage keeps an image pasted into a note or a room message. It comes
// as JSON (base64), like every other write, so the guard's JSON-only rule
// keeps other web pages out.
func (a *API) uploadImage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Data []byte `json:"data"` // base64 in JSON
	}
	r.Body = http.MaxBytesReader(w, r.Body, kb.MaxImage*4/3+1024)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "the image could not be read; images up to 10 MB can be pasted")
		return
	}
	id, err := a.Store.SaveImage(r.Context(), in.Data)
	if errors.Is(err, kb.ErrBadImage) {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "url": kb.ImagePath + id})
}

func (a *API) getImage(w http.ResponseWriter, r *http.Request) {
	img, err := a.Store.Image(r.Context(), r.PathValue("id"))
	if errors.Is(err, kb.ErrNoImage) {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	h := w.Header()
	h.Set("Content-Type", img.Type)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'")
	// The id is a hash of the bytes, so an image never changes.
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(img.Data)
}

func (a *API) imageUsage(w http.ResponseWriter, r *http.Request) {
	used, err := a.Store.ImageUsed(r.Context(), r.PathValue("id"))
	if errors.Is(err, kb.ErrNoImage) {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"used": used})
}

func (a *API) deleteImage(w http.ResponseWriter, r *http.Request) {
	err := a.Store.DeleteImage(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, kb.ErrNoImage):
		fail(w, http.StatusNotFound, err.Error())
	case errors.Is(err, kb.ErrImageInUse):
		fail(w, http.StatusConflict, err.Error())
	case err != nil:
		fail(w, http.StatusInternalServerError, err.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
