package api

import (
	"errors"
	"net/http"

	"agent-hub/internal/rooms"
)

// The Agents page: every Claude Code and Codex pane on this Mac, what it
// shows, and the manager typing to it, from the phone too.
func (a *API) registerAgents(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/agents", func(w http.ResponseWriter, r *http.Request) {
		agents, err := a.Rooms.Agents(r.Context())
		agentRespond(w, agents, err)
	})
	mux.HandleFunc("GET /api/agents/{terminal}/screen", func(w http.ResponseWriter, r *http.Request) {
		text, err := a.Rooms.AgentScreen(r.Context(), r.PathValue("terminal"))
		w.Header().Set("Cache-Control", "no-store")
		agentRespond(w, map[string]string{"text": text}, err)
	})
	mux.HandleFunc("POST /api/agents/{terminal}/send", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Text string `json:"text"`
		}
		if !decode(w, r, &in) {
			return
		}
		agentRespond(w, map[string]bool{"ok": true}, a.Rooms.AgentSend(r.Context(), r.PathValue("terminal"), in.Text))
	})
	mux.HandleFunc("POST /api/agents/{terminal}/keys", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Keys []string `json:"keys"`
		}
		if !decode(w, r, &in) {
			return
		}
		agentRespond(w, map[string]bool{"ok": true}, a.Rooms.AgentPress(r.Context(), r.PathValue("terminal"), in.Keys))
	})
	mux.HandleFunc("POST /api/agents/{terminal}/interrupt", func(w http.ResponseWriter, r *http.Request) {
		agentRespond(w, map[string]bool{"ok": true}, a.Rooms.AgentInterrupt(r.Context(), r.PathValue("terminal")))
	})
}

func agentRespond(w http.ResponseWriter, v any, err error) {
	switch {
	case errors.Is(err, rooms.ErrNotAgent):
		fail(w, http.StatusNotFound, err.Error())
	case errors.Is(err, rooms.ErrInvalid):
		fail(w, http.StatusBadRequest, err.Error())
	case err != nil:
		fail(w, http.StatusBadGateway, err.Error())
	default:
		writeJSON(w, http.StatusOK, v)
	}
}
