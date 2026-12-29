package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"time"

	"agent-hub/internal/library"
	"agent-hub/internal/memory"
	"agent-hub/internal/sessions"
)

func (a *API) registerSessions(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/sessions/end", a.sessionEnd)
	mux.HandleFunc("GET /api/captures", a.listCaptures)
	mux.HandleFunc("POST /api/captures/{id}/accept", a.acceptCapture)
	mux.HandleFunc("POST /api/captures/{id}/dismiss", a.dismissCapture)
	mux.HandleFunc("GET /api/memories/review", a.memoryReview)
	mux.HandleFunc("POST /api/memories/{name}/confirm", a.confirmMemory)
	mux.HandleFunc("POST /api/memories/conflicts/check", a.checkConflicts)
	mux.HandleFunc("POST /api/memories/conflicts/{id}/resolve", a.resolveConflict)
	mux.HandleFunc("GET /api/usage", a.usage)
}

// sessionEnd answers a SessionEnd hook. It never fails the hook: the
// session is over, and the work happens in the background.
func (a *API) sessionEnd(w http.ResponseWriter, r *http.Request) {
	var in sessions.HookInput
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	json.Unmarshal(b, &in)
	if a.Sessions != nil {
		a.Sessions.End(r.URL.Query().Get("agent"), in)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) listCaptures(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "open"
	}
	cs, err := a.Sessions.Captures(r.Context(), status)
	respond(w, cs, err)
}

func (a *API) acceptCapture(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	var e sessions.Edit
	if r.ContentLength != 0 && !decode(w, r, &e) {
		return
	}
	c, err := a.Sessions.Accept(r.Context(), id, e)
	respond(w, c, notFound(err))
}

func (a *API) dismissCapture(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := a.Sessions.Dismiss(web(r), id); err != nil {
		respond(w, nil, notFound(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// notFound maps the sessions package's not-found to the shared one.
func notFound(err error) error {
	if errors.Is(err, sessions.ErrNotFound) {
		return memory.ErrNotFound
	}
	return err
}

func (a *API) memoryReview(w http.ResponseWriter, r *http.Request) {
	counts, _, err := a.Sessions.Counts(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	used := map[string]string{}
	for name, c := range counts["memory"] {
		used[name] = c.Last
	}
	items, err := a.Memory.Review(r.Context(), used)
	if items == nil {
		items = []memory.ReviewItem{}
	}
	respond(w, map[string]any{"items": items, "conflicts_checked_at": a.Memory.ConflictsCheckedAt(r.Context())}, err)
}

func (a *API) confirmMemory(w http.ResponseWriter, r *http.Request) {
	if err := a.Memory.Confirm(web(r), r.PathValue("name")); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) resolveConflict(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := a.Memory.ResolveConflict(web(r), id); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) checkConflicts(w http.ResponseWriter, r *http.Request) {
	if a.LLM == nil {
		fail(w, http.StatusServiceUnavailable, "no model to check with")
		return
	}
	n, err := a.Memory.CheckConflicts(r.Context(), a.LLM)
	respond(w, map[string]int{"found": n}, err)
}

// UsageItem is one thing that can be used, and how much it was.
type UsageItem struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Uses      int    `json:"uses"`
	LastUsed  string `json:"last_used,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type usageKind struct {
	Kind  string      `json:"kind"`
	Items []UsageItem `json:"items"`
}

// usage is how much each note, skill, agent, server and memory was used in
// the last 90 days, the unused first.
func (a *API) usage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	counts, since, err := a.Sessions.Counts(ctx)
	if err != nil {
		respond(w, nil, err)
		return
	}
	var kinds []usageKind
	add := func(kind string, items []UsageItem) {
		for i := range items {
			c := counts[kind][items[i].Name]
			items[i].Uses, items[i].LastUsed = c.Uses, c.Last
		}
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Uses != items[j].Uses {
				return items[i].Uses < items[j].Uses
			}
			return items[i].Name < items[j].Name
		})
		kinds = append(kinds, usageKind{Kind: kind, Items: items})
	}
	stamp := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }

	notes, err := a.Store.List(ctx, "", "", 5000)
	if err != nil {
		respond(w, nil, err)
		return
	}
	var items []UsageItem
	for _, n := range notes {
		items = append(items, UsageItem{Name: n.Slug, Title: n.Title, UpdatedAt: stamp(n.UpdatedAt)})
	}
	add("note", items)
	for _, k := range []library.Kind{"skill", "agent"} {
		list, err := a.Library.List(ctx, k)
		if err != nil {
			respond(w, nil, err)
			return
		}
		items = nil
		for _, it := range list {
			items = append(items, UsageItem{Name: it.Name, Title: it.Description, UpdatedAt: stamp(it.UpdatedAt)})
		}
		add(string(k), items)
	}
	servers, err := a.Gateway.Registry().List(ctx)
	if err != nil {
		respond(w, nil, err)
		return
	}
	items = nil
	for _, s := range servers {
		items = append(items, UsageItem{Name: s.Name, Title: s.Description})
	}
	add("server", items)
	ms, err := a.Memory.List(ctx)
	if err != nil {
		respond(w, nil, err)
		return
	}
	items = nil
	for _, m := range ms {
		items = append(items, UsageItem{Name: m.Name, Title: m.Description, UpdatedAt: m.UpdatedAt})
	}
	add("memory", items)
	writeJSON(w, http.StatusOK, map[string]any{"since": since, "days": 90, "kinds": kinds})
}
