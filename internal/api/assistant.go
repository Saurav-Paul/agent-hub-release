package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
)

func (a *API) registerAssistant(mux *http.ServeMux) {
	ask := a.Rooms.Assistant
	mux.HandleFunc("GET /api/assistant", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		v, err := ask.View(r.Context())
		respond(w, v, roomErr(err))
	})
	mux.HandleFunc("GET /api/assistant/defaults", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		opts, err := ask.Options(r.Context())
		respond(w, opts, roomErr(err))
	})
	mux.HandleFunc("PUT /api/assistant/defaults", func(w http.ResponseWriter, r *http.Request) {
		var d rooms.AssistantDefaults
		if !decode(w, r, &d) {
			return
		}
		noContent(w, roomErr(ask.SaveDefaults(r.Context(), d)))
	})
	mux.HandleFunc("POST /api/assistant/messages", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Body string }
		if !decode(w, r, &in) {
			return
		}
		m, err := ask.Send(r.Context(), in.Body)
		respond(w, m, roomErr(err))
	})
	mux.HandleFunc("POST /api/assistant/decisions/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Decision string }
		if !decode(w, r, &in) {
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			fail(w, 400, "Invalid message")
			return
		}
		switch in.Decision {
		case "confirm", "cancel":
			err = ask.Decide(r.Context(), id, in.Decision == "confirm", a.applyAssistantAction)
		case "approve", "decline":
			err = ask.DecideTool(r.Context(), id, in.Decision == "approve")
		default:
			fail(w, 400, "Choose a decision")
			return
		}
		noContent(w, roomErr(err))
	})
}

// These are the same store operations used by the manager's ordinary API.
// No direct dispatch to a URL selected by the assistant.
func (a *API) applyAssistantAction(ctx context.Context, p rooms.AssistantAction) (string, error) {
	switch p.Action {
	case "create_room":
		r, err := a.Rooms.CreateWithTeam(ctx, rooms.RoomTemplate{Title: p.Title, Purpose: p.Body}, p.Folder)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Created [room %s](/rooms/%s).", r.ID, r.ID), nil
	case "one_off":
		v, err := a.Rooms.SaveSchedule(ctx, rooms.Schedule{Folder: p.Folder, Task: p.Body, At: p.At, Agent: &rooms.PresetAgent{Kind: p.Kind, Access: "read", Model: p.Model}, Enabled: true, AutoEnd: true})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Scheduled [one-off %s](/schedules).", v.ID), nil
	case "post_message":
		if p.Room == rooms.AssistantID {
			return "", rooms.ErrInvalid
		}
		kind := "message"
		if p.ReplyTo > 0 {
			kind = "answer"
		}
		m, err := a.Rooms.Reply(ctx, p.Room, "manager", p.ReplyTo, nil, kind, p.Body)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Sent [message #%d](/rooms/%s#m-%d).", m.ID, p.Room, m.ID), nil
	case "add_task":
		if a.Projects == nil {
			return "", rooms.ErrInvalid
		}
		status := "todo"
		task, dup, err := a.Projects.AddTask(ctx, p.Project, projects.TaskInput{Title: &p.Title, Details: &p.Body, Status: &status}, "manager", "")
		if err != nil {
			return "", err
		}
		label := "Added"
		if dup {
			label = "Already on the board as"
		}
		return fmt.Sprintf("%s [task #%d](/projects/%s?task=%d).", label, task.ID, task.Project, task.ID), nil
	}
	return "", rooms.ErrInvalid
}
