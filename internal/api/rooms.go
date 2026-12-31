package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"agent-hub/internal/kb"
	"agent-hub/internal/memory"
	"agent-hub/internal/projects"
	"agent-hub/internal/rooms"
)

func (a *API) registerRooms(mux *http.ServeMux) {
	a.registerRoomTemplates(mux)
	a.registerRoomControls(mux)
	a.registerRoomSchedules(mux)
	a.registerRoomCode(mux)
	mux.HandleFunc("GET /api/rooms", a.listRooms)
	mux.HandleFunc("GET /api/inbox", func(w http.ResponseWriter, r *http.Request) {
		items, err := a.Rooms.Inbox(r.Context())
		respond(w, items, err)
	})
	mux.HandleFunc("GET /api/rooms/{id}", a.getRoom)
	mux.HandleFunc("GET /api/rooms/{id}/messages", a.roomMessages)
	mux.HandleFunc("POST /api/rooms/{id}/messages", a.postRoomMessage)
	mux.HandleFunc("POST /api/rooms/{id}/messages/{mid}/marks", a.markRoomMessage)
	mux.HandleFunc("POST /api/rooms/{id}/messages/{mid}/state", a.setMessageState)
	mux.HandleFunc("PUT /api/rooms/{id}/lead", a.setRoomLead)
	mux.HandleFunc("PUT /api/rooms/{id}/title", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Title string `json:"title"`
		}
		if !decode(w, r, &in) {
			return
		}
		noContent(w, roomErr(a.Rooms.SetTitle(r.Context(), r.PathValue("id"), "manager", in.Title)))
	})
	mux.HandleFunc("POST /api/rooms/{id}/seen", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Through int64 `json:"through"`
		}
		if !decode(w, r, &in) {
			return
		}
		noContent(w, roomErr(a.Rooms.Seen(r.Context(), r.PathValue("id"), in.Through)))
	})
	mux.HandleFunc("POST /api/rooms/{id}/close", a.closeRoom)
	mux.HandleFunc("POST /api/rooms/{id}/keep-open", func(w http.ResponseWriter, r *http.Request) {
		noContent(w, roomErr(a.Rooms.KeepOpen(r.Context(), r.PathValue("id"))))
	})
	mux.HandleFunc("DELETE /api/rooms/{id}", a.deleteRoom)
	mux.HandleFunc("POST /api/rooms/{id}/role", a.roomRole)
	mux.HandleFunc("POST /api/rooms", a.createRoom)
	mux.HandleFunc("POST /api/rooms/{id}/agents", a.addHeadless)
	mux.HandleFunc("POST /api/rooms/{id}/agents/{name}/stop", a.stopHeadless)
	mux.HandleFunc("POST /api/rooms/{id}/agents/{name}/cap", a.capHeadless)
	mux.HandleFunc("POST /api/rooms/{id}/agents/{name}/recover", a.recoverHeadless)
	mux.HandleFunc("GET /api/rooms/presets", a.teamPresets)
	mux.HandleFunc("POST /api/rooms/{id}/team", a.addTeam)
	mux.HandleFunc("POST /api/rooms/{id}/agents/{name}/exit", a.exitHeadless)
	mux.HandleFunc("POST /api/rooms/{id}/agents/{name}/rejoin", a.rejoinHeadless)
	mux.HandleFunc("GET /api/rooms/{id}/reopen", func(w http.ResponseWriter, r *http.Request) {
		plan, err := a.Rooms.ReopenPreview(r.Context(), r.PathValue("id"))
		respond(w, plan, roomErr(err))
	})
	mux.HandleFunc("POST /api/rooms/{id}/reopen", func(w http.ResponseWriter, r *http.Request) {
		var in rooms.ReopenRequest
		if !decode(w, r, &in) {
			return
		}
		plan, err := a.Rooms.Reopen(r.Context(), r.PathValue("id"), in)
		respond(w, plan, roomErr(err))
	})
	mux.HandleFunc("GET /api/rooms/{id}/agents/{name}/log", a.headlessLog)
	mux.HandleFunc("POST /api/rooms/{id}/agents/{name}/log/{n}/undo", a.undoTurn)
	mux.HandleFunc("GET /api/rooms/models", a.agentModels)
}

// createRoom is the manager opening a room from the web app, optionally with a team.
func (a *API) createRoom(w http.ResponseWriter, r *http.Request) {
	var in struct {
		rooms.RoomTemplate
		Folder string `json:"folder"`
		// ProjectTask is the board task the room is started on.
		ProjectTask int64 `json:"project_task"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.ProjectTask != 0 {
		if a.Projects == nil {
			fail(w, http.StatusBadRequest, "this core has no projects")
			return
		}
		a.Projects.BeginStart(in.ProjectTask)
		defer a.Projects.EndStart()
		if err := a.Projects.CanStart(r.Context(), in.ProjectTask, a.roomOpen(r.Context())); err != nil {
			projectRespond(w, http.StatusOK, nil, nil, err)
			return
		}
	}
	folder := strings.TrimSpace(in.Folder)
	if home, err := os.UserHomeDir(); err == nil && (folder == "~" || strings.HasPrefix(folder, "~/")) {
		folder = filepath.Join(home, strings.TrimPrefix(folder, "~"))
	}
	if st, err := os.Stat(folder); folder == "" || !filepath.IsAbs(folder) || err != nil || !st.IsDir() {
		fail(w, http.StatusBadRequest, "folder must be an existing folder, as an absolute path")
		return
	}
	room, err := a.Rooms.CreateWithTeam(r.Context(), in.RoomTemplate, filepath.Clean(folder))
	if err == nil && in.ProjectTask != 0 {
		// The room exists either way; a failed link is said, not hidden.
		// The team is launched and paid for: link it even if the page went away.
		ctx := context.WithoutCancel(r.Context())
		if _, lerr := a.Projects.StartRoom(ctx, in.ProjectTask, room.ID); lerr != nil {
			status := http.StatusInternalServerError
			if errors.Is(lerr, projects.ErrConflict) {
				status = http.StatusConflict
			}
			writeJSON(w, status, map[string]any{"error": "room " + room.ID + " started but is not linked to the task: " + lerr.Error(), "room": room})
			return
		}
		a.showProjectTask(ctx, room)
	}
	respond(w, room, roomErr(err))
}

func (a *API) addHeadless(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string `json:"name"`
		Kind        string `json:"kind"`
		Role        string `json:"role"`
		Access      string `json:"access"`
		Model       string `json:"model"`
		Task        string `json:"task"`
		ReviewTurns bool   `json:"review_turns"`
		// Optional caps: no turn once its cost (US dollars) or tokens reach them.
		CostCap  float64 `json:"cost_cap"`
		TokenCap int64   `json:"token_cap"`
	}
	if !decode(w, r, &in) {
		return
	}
	room, err := a.Rooms.AddHeadlessSpec(r.Context(), r.PathValue("id"), rooms.HeadlessSpec{
		Name: in.Name, Kind: in.Kind, Role: in.Role, Access: in.Access, Model: in.Model,
		CostCap: in.CostCap, TokenCap: in.TokenCap, ReviewTurns: in.ReviewTurns,
	}, in.Task)
	respond(w, room, roomErr(err))
}

// capHeadless sets, raises or clears a headless member's caps.
func (a *API) capHeadless(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CostCap  float64 `json:"cost_cap"`
		TokenCap int64   `json:"token_cap"`
	}
	if !decode(w, r, &in) {
		return
	}
	noContent(w, roomErr(a.Rooms.SetCap(r.Context(), r.PathValue("id"), r.PathValue("name"), in.CostCap, in.TokenCap)))
}

func (a *API) stopHeadless(w http.ResponseWriter, r *http.Request) {
	noContent(w, roomErr(a.Rooms.StopTurn(r.Context(), r.PathValue("id"), r.PathValue("name"))))
}

func (a *API) exitHeadless(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Note string `json:"note"`
	}
	if r.ContentLength > 0 && !decode(w, r, &in) {
		return
	}
	noContent(w, roomErr(a.Rooms.ExitHeadless(r.Context(), r.PathValue("id"), r.PathValue("name"), in.Note)))
}

func (a *API) rejoinHeadless(w http.ResponseWriter, r *http.Request) {
	noContent(w, roomErr(a.Rooms.RejoinHeadless(r.Context(), r.PathValue("id"), r.PathValue("name"))))
}

func (a *API) headlessLog(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	log, err := a.Rooms.Log(r.Context(), r.PathValue("id"), r.PathValue("name"), after)
	respond(w, log, roomErr(err))
}

// undoTurn puts back the files a headless member's turn changed. Only the
// manager can: agents reach rooms through MCP, which has no such tool.
func (a *API) undoTurn(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.ParseInt(r.PathValue("n"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad log entry")
		return
	}
	u, err := a.Rooms.UndoTurn(r.Context(), r.PathValue("id"), r.PathValue("name"), n)
	respond(w, u, roomErr(err))
}

// agentModels suggests models for headless agents, by kind.
func (a *API) agentModels(w http.ResponseWriter, r *http.Request) {
	respond(w, rooms.Models(r.Context()), nil)
}

func noContent(w http.ResponseWriter, err error) {
	if err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// roomErr maps the rooms package's errors to the shared ones respond knows.
func roomErr(err error) error {
	switch {
	case errors.Is(err, rooms.ErrArchived):
		return statusErr{kb.ErrConflict, err}
	case errors.Is(err, rooms.ErrNotFound):
		return statusErr{memory.ErrNotFound, err}
	case errors.Is(err, rooms.ErrInvalid):
		return statusErr{memory.ErrInvalid, err}
	}
	return err
}

// statusErr gives a rooms error the API status of kind, keeping its own
// message: errors.Join would print kind's message on a line before it.
type statusErr struct{ kind, err error }

func (e statusErr) Error() string   { return e.err.Error() }
func (e statusErr) Unwrap() []error { return []error{e.kind, e.err} }

func (a *API) listRooms(w http.ResponseWriter, r *http.Request) {
	rs, err := a.Rooms.List(r.Context())
	respond(w, rs, roomErr(err))
}

// getRoom is a room with its board, for the chat pane and the web app.
func (a *API) getRoom(w http.ResponseWriter, r *http.Request) {
	room, err := a.Rooms.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		respond(w, nil, roomErr(err))
		return
	}
	a.Rooms.ShowPresence(r.Context(), room)
	if err := a.Rooms.ShowWork(r.Context(), room); err != nil {
		respond(w, nil, err)
		return
	}
	a.Rooms.ShowChanges(r.Context(), room)
	a.Rooms.ShowSchedule(r.Context(), room)
	a.showProjectTask(r.Context(), room)
	if err := a.Rooms.ShowSessions(r.Context(), room); err != nil {
		respond(w, nil, err)
		return
	}
	if a.Sessions != nil {
		a.Sessions.ShowRoomSummary(r.Context(), a.Rooms, room)
	}
	tasks, err := a.Rooms.Tasks(r.Context(), room.ID)
	respond(w, map[string]any{"room": room, "tasks": tasks}, roomErr(err))
}

func (a *API) roomMessages(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	ms, err := a.Rooms.Messages(r.Context(), r.PathValue("id"), after, intParam(r, "limit", 1000))
	respond(w, ms, roomErr(err))
}

// postRoomMessage is the manager writing to the room, or to members by
// name. It answers pending questions from those recipients.
func (a *API) postRoomMessage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Body    string   `json:"body"`
		To      []string `json:"to"` // empty: the whole room, or in a thread the people in it; or member names
		Kind    string   `json:"kind"`
		ReplyTo int64    `json:"reply_to"` // a message: reply in its thread
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Kind != "" && in.Kind != "message" && in.Kind != "answer" {
		fail(w, http.StatusBadRequest, "kind must be message or answer")
		return
	}
	m, err := a.Rooms.Reply(r.Context(), r.PathValue("id"), "manager", in.ReplyTo, in.To, in.Kind, in.Body)
	respond(w, m, roomErr(err))
}

// markRoomMessage is the manager reacting to a message, or picking it for
// a member (for) or taking a pick back (remove).
func (a *API) markRoomMessage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mark   string `json:"mark"`
		Remove bool   `json:"remove"`
		For    string `json:"for"`
		Note   string `json:"note"`
	}
	if !decode(w, r, &in) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("mid"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad message id")
		return
	}
	m, err := a.Rooms.SetMark(r.Context(), r.PathValue("id"), "manager", rooms.MarkInput{Message: id, Mark: in.Mark, Remove: in.Remove, For: in.For, Note: in.Note})
	respond(w, m, roomErr(err))
}

// setMessageState sets where a message stands, as the manager.
func (a *API) setMessageState(w http.ResponseWriter, r *http.Request) {
	var in struct {
		State string `json:"state"`
	}
	if !decode(w, r, &in) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("mid"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad message id")
		return
	}
	m, err := a.Rooms.SetState(r.Context(), r.PathValue("id"), "manager", id, in.State)
	respond(w, m, roomErr(err))
}

// setRoomLead makes a member the lead; an empty name goes back to the
// member longest in the room.
func (a *API) setRoomLead(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	err := a.Rooms.SetLead(r.Context(), r.PathValue("id"), in.Name)
	respond(w, map[string]bool{"ok": err == nil}, roomErr(err))
}

// roomRole is the manager giving a member a role, or taking it away with
// role "" or "none". A role the manager gives sticks.
func (a *API) roomRole(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		Role string `json:"role"`
	}
	if !decode(w, r, &in) {
		return
	}
	brief, err := a.Rooms.SetRole(r.Context(), r.PathValue("id"), in.Name, in.Role, "manager")
	if err != nil {
		respond(w, nil, roomErr(err))
		return
	}
	out := map[string]string{"member": in.Name, "role": "none"}
	if brief != nil {
		out["role"] = brief.Name
	}
	respond(w, out, nil)
}

func (a *API) closeRoom(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Draft bool `json:"draft"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	if err := a.Rooms.Archive(r.Context(), r.PathValue("id")); err != nil {
		respond(w, nil, roomErr(err))
		return
	}
	if in.Draft {
		a.queueRoomNote(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteRoom removes an archived room for good.
func (a *API) deleteRoom(w http.ResponseWriter, r *http.Request) {
	// Older clients have no backup confirmation or activity timestamp.
	fail(w, http.StatusConflict, "Use Rooms → Clean up to confirm the selection and make a backup first.")
}

func (a *API) teamPresets(w http.ResponseWriter, r *http.Request) {
	respond(w, rooms.Presets, nil)
}

// addTeam adds a preset team of headless agents to a room.
func (a *API) addTeam(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Preset   string  `json:"preset"`
		Task     string  `json:"task"`
		CostCap  float64 `json:"cost_cap"`
		TokenCap int64   `json:"token_cap"`
	}
	if !decode(w, r, &in) {
		return
	}
	room, err := a.Rooms.AddTeam(r.Context(), r.PathValue("id"), in.Preset, in.Task, in.CostCap, in.TokenCap)
	respond(w, room, roomErr(err))
}

// recoverHeadless runs a stuck headless member again, on another model,
// or hands its task to another member.
func (a *API) recoverHeadless(w http.ResponseWriter, r *http.Request) {
	var in rooms.Recovery
	if !decode(w, r, &in) {
		return
	}
	noContent(w, roomErr(a.Rooms.Recover(r.Context(), r.PathValue("id"), r.PathValue("name"), in)))
}
