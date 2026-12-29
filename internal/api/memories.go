package api

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"

	"agent-hub/internal/memory"
)

func (a *API) registerMemories(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/memories", a.listMemories)
	mux.HandleFunc("GET /api/memories/context", a.memoryContext)
	mux.HandleFunc("POST /api/memories/hook", a.memoryHook)
	mux.HandleFunc("POST /api/memories/sync", a.syncMemories)
	mux.HandleFunc("GET /api/memories/{name}", a.getMemory)
	mux.HandleFunc("PUT /api/memories/{name}", a.putMemory)
	mux.HandleFunc("DELETE /api/memories/{name}", a.deleteMemory)
}

func (a *API) listMemories(w http.ResponseWriter, r *http.Request) {
	ms, err := a.Memory.List(r.Context())
	respond(w, ms, err)
}

func (a *API) getMemory(w http.ResponseWriter, r *http.Request) {
	m, err := a.Memory.Get(r.Context(), r.PathValue("name"))
	respond(w, m, err)
}

func (a *API) putMemory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Description string    `json:"description"`
		Type        string    `json:"type"`
		Body        string    `json:"body"`
		Folders     *[]string `json:"folders"`
	}
	if !decode(w, r, &in) {
		return
	}
	m, err := a.Memory.Save(web(r), memory.Input{Name: r.PathValue("name"), Description: in.Description, Type: in.Type, Body: in.Body, Folders: in.Folders})
	respond(w, m, err)
}

func (a *API) deleteMemory(w http.ResponseWriter, r *http.Request) {
	if err := a.Memory.Delete(web(r), r.PathValue("name")); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) syncMemories(w http.ResponseWriter, r *http.Request) {
	n, err := a.Memory.SyncClaude(r.Context())
	respond(w, map[string]int{"changed": n}, err)
}

// sessionIndex is what a session in cwd starts with. Claude Code loads its
// own memory files for the project, so those are left out for it.
func (a *API) sessionIndex(r *http.Request, cwd, agent string) (string, error) {
	ms, err := a.Memory.For(r.Context(), cwd)
	if err != nil {
		return "", err
	}
	var skip []string
	if agent == "claude" {
		skip = a.Memory.ClaudeDirFor(cwd)
	}
	text := memory.Index(ms, skip...)
	if a.Projects != nil {
		// The board rides along: Codex never shows MCP instructions to the
		// model, so this is where both agents learn to keep it current.
		brief, err := a.Projects.Brief(r.Context(), cwd)
		if err != nil {
			log.Printf("projects: session brief for %s: %v", cwd, err) // keep the memories
		}
		if brief != "" {
			if text != "" {
				text += "\n"
			}
			text += brief
		}
	}
	return text, nil
}

// memoryContext shows what a session in a folder would be told.
func (a *API) memoryContext(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	text, err := a.sessionIndex(r, q.Get("cwd"), q.Get("agent"))
	respond(w, map[string]string{"context": text}, err)
}

// memoryHook answers a SessionStart hook: the hook's JSON input on the
// body, the memories for its cwd back as additional context.
func (a *API) memoryHook(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Cwd string `json:"cwd"`
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	json.Unmarshal(b, &in)
	text, err := a.sessionIndex(r, in.Cwd, r.URL.Query().Get("agent"))
	if err != nil || strings.TrimSpace(text) == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hookSpecificOutput": map[string]string{"hookEventName": "SessionStart", "additionalContext": text},
	})
}
