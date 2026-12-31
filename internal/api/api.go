// Package api is the REST API and live event stream behind the web interface.
package api

import (
	"agent-hub/internal/termhost"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync/atomic"
	"time"

	"agent-hub/internal/activity"
	"agent-hub/internal/events"
	"agent-hub/internal/gateway"
	"agent-hub/internal/kb"
	"agent-hub/internal/library"
	"agent-hub/internal/llm"
	"agent-hub/internal/memory"
	"agent-hub/internal/phone"
	"agent-hub/internal/projects"
	"agent-hub/internal/push"
	"agent-hub/internal/rooms"
	"agent-hub/internal/scope"
	"agent-hub/internal/sessions"
	"agent-hub/internal/settings"
	"agent-hub/internal/sysinfo"
	"agent-hub/internal/vault"
)

type API struct {
	// Fallback shows a notification when no desktop app listens for them
	// (osascript on a Mac); nil shows none.
	Fallback      func(room, title, subtitle, body string)
	Push          *push.Service
	DisableNative bool         // scratch servers still deliver in-app alerts
	desktops      atomic.Int64 // event streams of desktop apps, which show notifications themselves
	notices       notices
	alerts        alertState

	Maintenance *Maintenance
	System      func(context.Context) sysinfo.Snapshot
	Store       *kb.Store
	Gateway     *gateway.Gateway
	Library     *library.Store
	Settings    *settings.Store
	Vault       *vault.Store
	Activity    *activity.Log
	Scopes      *scope.Store
	Memory      *memory.Store
	Sessions    *sessions.Service
	Rooms       *rooms.Store
	// Terminals hosts agents in terminals of its own, in place of Herdr.
	Terminals *termhost.Host
	Projects  *projects.Store
	Previews  *phone.Previews // nil in a test copy, which never touches Tailscale
	LLM       llm.Runner      // agent-hub's own model work, such as conflict checks
	Bus       *events.Bus

	ticketLookup func(ctx context.Context, key string) (Ticket, error)              // tests stand in for taskdock
	ticketList   func(ctx context.Context, assignee string) ([]OpenTicket, error)   // tests stand in for taskdock
	gitState     func(ctx context.Context, dir, branch string) (BranchState, error) // tests stand in for git and gh
}

// Register adds the /api routes to mux.
func (a *API) Register(mux *http.ServeMux) {
	if a.Previews != nil {
		a.registerPreviews(mux)
	}
	if a.System != nil {
		mux.HandleFunc("GET /api/system", a.system)
	}
	a.registerMemories(mux)
	a.registerSessions(mux)
	a.registerRooms(mux)
	if a.Rooms != nil && a.Rooms.Assistant != nil {
		a.registerAssistant(mux)
	}
	if a.Rooms != nil {
		a.registerAgents(mux)
	}
	if a.Projects != nil {
		a.registerProjects(mux)
	}
	if a.Terminals != nil {
		a.registerTerminals(mux)
	}
	registerDocs(mux)
	a.registerDigest(mux)
	if a.Maintenance != nil {
		a.registerMaintenance(mux)
	}
	if a.Settings != nil && a.Rooms != nil {
		mux.HandleFunc("GET /api/alerts", a.getAlerts)
		mux.HandleFunc("PUT /api/settings/alerts", a.setAlerts)
	}
	mux.HandleFunc("GET /api/rooms/search", a.searchRooms)
	mux.HandleFunc("POST /api/rooms/{id}/note", a.draftRoomNote)
	a.registerImages(mux)
	mux.HandleFunc("GET /api/notes", a.listNotes)
	mux.HandleFunc("GET /api/search", a.search)
	mux.HandleFunc("GET /api/tags", a.tags)
	mux.HandleFunc("GET /api/areas", a.areas)
	mux.HandleFunc("PUT /api/areas/{name}", a.renameArea)
	mux.HandleFunc("POST /api/notes", a.createNote)
	mux.HandleFunc("GET /api/notes/{slug}", a.getNote)
	mux.HandleFunc("GET /api/notes/{slug}/links", a.noteLinks)
	mux.HandleFunc("GET /api/graph", a.graph)
	mux.HandleFunc("PUT /api/notes/{slug}", a.updateNote)
	mux.HandleFunc("DELETE /api/notes/{slug}", a.deleteNote)

	mux.HandleFunc("GET /api/servers", a.listServers)
	mux.HandleFunc("PUT /api/servers/{name}", a.putServer)
	mux.HandleFunc("DELETE /api/servers/{name}", a.removeServer)
	mux.HandleFunc("POST /api/servers/{name}/test", a.testServer)
	mux.HandleFunc("PUT /api/servers/{name}/headless", a.putServerHeadless)
	mux.HandleFunc("GET /api/server-defaults", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]string{"headless": a.Gateway.Registry().DefaultHeadless(r.Context())}, nil)
	})
	mux.HandleFunc("PUT /api/server-defaults", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Headless string `json:"headless"`
		}
		if !decode(w, r, &in) {
			return
		}
		if err := a.Gateway.Registry().SetDefaultHeadless(r.Context(), in.Headless); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		respond(w, map[string]string{"headless": in.Headless}, nil)
	})

	a.registerImprove(mux)
	a.registerVault(mux)
	a.registerActivity(mux)
	a.registerScopes(mux)
	a.registerLibrary(mux)

	mux.HandleFunc("GET /api/events", a.events)
	if a.Push != nil {
		a.registerPush(mux)
	}
	if a.Rooms != nil {
		a.registerNotifications(mux)
		a.registerDelivery(mux)
	}
	mux.HandleFunc("POST /api/notify/{id}/claim", a.claimNotice)
	mux.HandleFunc("POST /api/notify/{id}/release", a.releaseNotice)
}

// ---- notes ----

func (a *API) listNotes(w http.ResponseWriter, r *http.Request) {
	limit := intParam(r, "limit", 500)
	q := r.URL.Query()
	notes, err := a.Store.List(r.Context(), q.Get("tag"), q.Get("area"), limit)
	respond(w, notes, err)
}

func (a *API) search(w http.ResponseWriter, r *http.Request) {
	hits, err := a.Store.Search(r.Context(), r.URL.Query().Get("q"), r.URL.Query().Get("area"), intParam(r, "limit", 20))
	if hits == nil {
		hits = []kb.Hit{}
	}
	respond(w, hits, err)
}

func (a *API) areas(w http.ResponseWriter, r *http.Request) {
	areas, err := a.Store.Areas(r.Context())
	respond(w, areas, err)
}

// renameArea moves an area's notes to another name, merging when that area exists.
func (a *API) renameArea(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	n, err := a.Store.RenameArea(web(r), r.PathValue("name"), in.Name)
	respond(w, map[string]int{"moved": n}, err)
}

func (a *API) tags(w http.ResponseWriter, r *http.Request) {
	tags, err := a.Store.Tags(r.Context())
	respond(w, tags, err)
}

func (a *API) getNote(w http.ResponseWriter, r *http.Request) {
	n, err := a.Store.Get(r.Context(), r.PathValue("slug"))
	respond(w, n, err)
}

func (a *API) noteLinks(w http.ResponseWriter, r *http.Request) {
	l, err := a.Store.Links(r.Context(), r.PathValue("slug"), 5)
	respond(w, l, err)
}

func (a *API) graph(w http.ResponseWriter, r *http.Request) {
	g, err := a.Store.Graph(r.Context())
	respond(w, g, err)
}

type noteBody struct {
	Slug    string   `json:"slug"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	Tags    []string `json:"tags"`
	Area    *string  `json:"area"`
	Version int      `json:"version"`
}

func (a *API) createNote(w http.ResponseWriter, r *http.Request) {
	var in noteBody
	if !decode(w, r, &in) {
		return
	}
	n, err := a.Store.Save(web(r), in.Slug, in.Title, in.Body, in.Tags, in.Area, 0)
	if err == nil {
		writeJSON(w, http.StatusCreated, n)
		return
	}
	respond(w, nil, err)
}

func (a *API) updateNote(w http.ResponseWriter, r *http.Request) {
	var in noteBody
	if !decode(w, r, &in) {
		return
	}
	if in.Version <= 0 {
		fail(w, http.StatusBadRequest, "version is required to update a note")
		return
	}
	slug := r.PathValue("slug")
	n, err := a.Store.Save(web(r), slug, in.Title, in.Body, in.Tags, in.Area, in.Version)
	if errors.Is(err, kb.ErrConflict) {
		// Send the current note so the interface can show what changed.
		current, _ := a.Store.Get(r.Context(), slug)
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "current": current})
		return
	}
	respond(w, n, err)
}

func (a *API) deleteNote(w http.ResponseWriter, r *http.Request) {
	version := intParam(r, "version", 0)
	if version <= 0 {
		fail(w, http.StatusBadRequest, "version is required to delete a note")
		return
	}
	err := a.Store.Delete(web(r), r.PathValue("slug"), version)
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	respond(w, nil, err)
}

// ---- servers ----

// serverView is a server as the interface sees it: credential names only,
// never their values.
type serverView struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Transport   string   `json:"transport"`
	Command     string   `json:"command"`
	Args        []string `json:"args"`
	URL         string   `json:"url"`
	EnvKeys     []string `json:"env_keys"`
	HeaderKeys  []string `json:"header_keys"`
	Enabled     bool     `json:"enabled"`
	Connected   bool     `json:"connected"`
	Headless    string   `json:"headless"`
}

func (a *API) listServers(w http.ResponseWriter, r *http.Request) {
	servers, err := a.Gateway.Registry().List(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	out := make([]serverView, 0, len(servers))
	for _, s := range servers {
		out = append(out, serverView{
			Name: s.Name, Description: s.Description, Transport: s.Transport,
			Command: s.Command, Args: nonNil(s.Args), URL: s.URL,
			EnvKeys: keys(s.Env), HeaderKeys: keys(s.Headers),
			Enabled: s.Enabled, Connected: a.Gateway.Connected(s.Name), Headless: s.Headless,
		})
	}
	respond(w, out, nil)
}

// serverBody updates a server. In env and headers, a null value keeps the
// stored secret, so the interface can save without ever having read it.
type serverBody struct {
	Description string             `json:"description"`
	Transport   string             `json:"transport"`
	Command     string             `json:"command"`
	Args        []string           `json:"args"`
	URL         string             `json:"url"`
	Env         map[string]*string `json:"env"`
	Headers     map[string]*string `json:"headers"`
	Enabled     *bool              `json:"enabled"`
}

func (a *API) putServer(w http.ResponseWriter, r *http.Request) {
	var in serverBody
	if !decode(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	reg := a.Gateway.Registry()
	old, err := reg.Get(r.Context(), name)
	if err != nil && !errors.Is(err, gateway.ErrUnknownServer) {
		respond(w, nil, err)
		return
	}
	if old == nil {
		old = &gateway.Server{}
	}
	s := gateway.Server{
		Name: name, Description: in.Description, Transport: in.Transport,
		Command: in.Command, Args: in.Args, URL: in.URL,
		Env: mergeSecrets(in.Env, old.Env), Headers: mergeSecrets(in.Headers, old.Headers),
		Enabled: in.Enabled == nil || *in.Enabled,
	}
	if err := reg.Put(r.Context(), s); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name})
}

// putServerHeadless sets what headless room agents may do with a server:
// off, ask (each call waits for the manager's approval) or allow.
func (a *API) putServerHeadless(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Headless string `json:"headless"`
	}
	if !decode(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	prior, _ := a.Gateway.Registry().Get(r.Context(), name)
	err := a.Gateway.Registry().SetHeadless(r.Context(), name, in.Headless)
	if err != nil && !errors.Is(err, gateway.ErrUnknownServer) {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err == nil && a.Rooms != nil && prior != nil && prior.Headless != in.Headless {
		a.Rooms.ServerPolicyChanged(context.WithoutCancel(r.Context()), name, prior.Headless, in.Headless)
	}
	respond(w, map[string]string{"name": name, "headless": in.Headless}, err)
}

func (a *API) removeServer(w http.ResponseWriter, r *http.Request) {
	err := a.Gateway.Registry().Remove(r.Context(), r.PathValue("name"))
	if err == nil {
		a.Scopes.Forget(r.Context(), "server", r.PathValue("name"))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	respond(w, nil, err)
}

type toolView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// testServer connects to a server and lists its tools.
func (a *API) testServer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	start := time.Now()
	tools, err := a.Gateway.Tools(ctx, r.PathValue("name"))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	out := make([]toolView, 0, len(tools))
	for _, t := range tools {
		out = append(out, toolView{t.Name, t.Description})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tools": out, "ms": time.Since(start).Milliseconds()})
}

// ---- live events ----

func (a *API) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	ch, cancel := a.Bus.Subscribe()
	defer cancel()
	// The desktop app shows notifications itself while its stream is open.
	if r.URL.Query().Get("notifier") == "desktop" {
		a.desktops.Add(1)
		defer a.desktops.Add(-1)
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		case e := <-ch:
			b, _ := json.Marshal(e)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		flusher.Flush()
	}
}

// ---- helpers ----

func web(r *http.Request) context.Context { return events.WithSource(r.Context(), "web") }

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

// respond writes v as JSON, or maps err to a status code.
func respond(w http.ResponseWriter, v any, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, v)
	case errors.Is(err, kb.ErrNotFound), errors.Is(err, gateway.ErrUnknownServer), errors.Is(err, library.ErrNotFound), errors.Is(err, settings.ErrNotFound), errors.Is(err, vault.ErrNotFound), errors.Is(err, activity.ErrNotFound), errors.Is(err, memory.ErrNotFound), errors.Is(err, termhost.ErrNotFound):
		fail(w, http.StatusNotFound, err.Error())
	case errors.Is(err, library.ErrDiskChanged):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "disk_changed"})
	case errors.Is(err, kb.ErrConflict), errors.Is(err, library.ErrConflict), errors.Is(err, termhost.ErrEnded):
		fail(w, http.StatusConflict, err.Error())
	case errors.Is(err, kb.ErrInvalid), errors.Is(err, library.ErrInvalid), errors.Is(err, settings.ErrInvalid), errors.Is(err, vault.ErrInvalid), errors.Is(err, scope.ErrInvalid), errors.Is(err, memory.ErrInvalid), errors.Is(err, termhost.ErrInvalid):
		fail(w, http.StatusBadRequest, err.Error())
	default:
		fail(w, http.StatusInternalServerError, err.Error())
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func intParam(r *http.Request, name string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil && v > 0 {
		return v
	}
	return def
}

func mergeSecrets(in map[string]*string, old map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		if k == "" {
			continue
		}
		if v == nil {
			if prev, ok := old[k]; ok {
				out[k] = prev
			}
			continue
		}
		out[k] = *v
	}
	return out
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
