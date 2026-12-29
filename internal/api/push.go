package api

import (
	"errors"
	"net/http"
	"strconv"

	"agent-hub/internal/push"
)

func (a *API) registerPush(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/push/key", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"public_key": a.Push.PublicKey()})
	})
	mux.HandleFunc("GET /api/push/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		devices, err := a.Push.Devices(r.Context())
		respond(w, devices, err)
	})
	mux.HandleFunc("POST /api/push/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		var in push.Registration
		if !decode(w, r, &in) {
			return
		}
		device, err := a.Push.Subscribe(r.Context(), in)
		if errors.Is(err, push.ErrInvalid) {
			fail(w, 400, "Invalid or unsupported push subscription. Try Safari, Chrome or Firefox.")
			return
		}
		respond(w, device, err)
	})
	mux.HandleFunc("DELETE /api/push/subscriptions/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			fail(w, 400, "invalid device id")
			return
		}
		noContent(w, a.Push.Remove(r.Context(), id))
	})
	mux.HandleFunc("POST /api/push/banner", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Device       int64 `json:"device"`
			Notification int64 `json:"notification_id"`
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Device < 1 || in.Notification < 1 {
			fail(w, 400, "invalid notification or device id")
			return
		}
		a.Push.Banner(in.Notification, in.Device)
		w.WriteHeader(http.StatusNoContent)
	})
}
