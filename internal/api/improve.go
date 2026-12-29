package api

import (
	"net/http"
	"strconv"

	"agent-hub/internal/library"
	"agent-hub/internal/settings"
)

func (a *API) registerImprove(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/library/search", a.searchLibrary)
	mux.HandleFunc("GET /api/proposals", a.listProposals)
	mux.HandleFunc("POST /api/proposals/{id}/accept", a.acceptProposal)
	mux.HandleFunc("POST /api/proposals/{id}/dismiss", a.dismissProposal)
	mux.HandleFunc("GET /api/library/{kind}/{name}/history", a.history)
	mux.HandleFunc("GET /api/library/{kind}/{name}/history/{version}", a.historyVersion)
	mux.HandleFunc("POST /api/library/{kind}/{name}/history/{version}/restore", a.restoreVersion)

	mux.HandleFunc("GET /api/settings", a.getSettings)
	mux.HandleFunc("GET /api/settings/defaults", a.roomDefaults)
	mux.HandleFunc("PUT /api/settings/defaults", a.roomDefaults)
	mux.HandleFunc("POST /api/settings/import", a.importSettings)
	mux.HandleFunc("POST /api/settings/hooks", a.putHook)
	mux.HandleFunc("PUT /api/settings/hooks/{id}", a.putHook)
	mux.HandleFunc("DELETE /api/settings/hooks/{id}", a.deleteHook)
	mux.HandleFunc("POST /api/settings/rules", a.putRule)
	mux.HandleFunc("PUT /api/settings/rules/{id}", a.putRule)
	mux.HandleFunc("DELETE /api/settings/rules/{id}", a.deleteRule)
}

func (a *API) searchLibrary(w http.ResponseWriter, r *http.Request) {
	var k library.Kind
	if s := r.URL.Query().Get("kind"); s != "" {
		var err error
		if k, err = library.ParseKind(s); err != nil {
			respond(w, nil, err)
			return
		}
	}
	hits, err := a.Library.Search(r.Context(), r.URL.Query().Get("q"), k, intParam(r, "limit", 12))
	respond(w, hits, err)
}

func (a *API) listProposals(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "open"
	}
	if status == "all" {
		status = ""
	}
	ps, err := a.Library.Proposals(r.Context(), status)
	respond(w, ps, err)
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		fail(w, http.StatusBadRequest, "bad "+name)
		return 0, false
	}
	return id, true
}

func (a *API) acceptProposal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var in struct {
		Targets []string `json:"targets"` // for a new item: where to install it
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	it, err := a.Library.Accept(r.Context(), id, in.Targets)
	respond(w, it, err)
}

func (a *API) dismissProposal(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.Library.Dismiss(web(r), id); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) history(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	if !ok {
		return
	}
	h, err := a.Library.History(r.Context(), k, r.PathValue("name"))
	respond(w, h, err)
}

func (a *API) historyVersion(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	v, ok2 := pathID(w, r, "version")
	if !ok || !ok2 {
		return
	}
	sn, err := a.Library.Version(r.Context(), k, r.PathValue("name"), int(v))
	respond(w, sn, err)
}

func (a *API) restoreVersion(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	v, ok2 := pathID(w, r, "version")
	var in struct {
		Version int `json:"version"` // the current version, which the restore goes on top of
	}
	if !ok || !ok2 || !decode(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	it, err := a.Library.Restore(web(r), k, name, int(v), in.Version)
	a.respondItem(w, r, k, name, it, err)
}

// ---- hooks and permissions ----

func (a *API) getSettings(w http.ResponseWriter, r *http.Request) {
	hooks, err1 := a.Settings.Hooks(r.Context())
	rules, err2 := a.Settings.Rules(r.Context())
	if err1 != nil || err2 != nil {
		respond(w, nil, firstErr(err1, err2))
		return
	}
	respond(w, map[string]any{
		"hooks":     hooks,
		"rules":     rules,
		"events":    settings.Events,
		"status":    a.Settings.Status(),
		"approvals": a.Settings.Approvals(r.Context()),
	}, nil)
}

func (a *API) importSettings(w http.ResponseWriter, r *http.Request) {
	res, err := a.Settings.Import(web(r))
	respond(w, res, err)
}

func (a *API) putHook(w http.ResponseWriter, r *http.Request) {
	var h settings.Hook
	if !decode(w, r, &h) {
		return
	}
	h.ID = 0
	if r.PathValue("id") != "" {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		h.ID = id
	}
	h, err := a.Settings.PutHook(web(r), h)
	respond(w, h, err)
}

func (a *API) deleteHook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.Settings.DeleteHook(web(r), id); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) putRule(w http.ResponseWriter, r *http.Request) {
	var rl settings.Rule
	if !decode(w, r, &rl) {
		return
	}
	rl.ID = 0
	if r.PathValue("id") != "" {
		id, ok := pathID(w, r, "id")
		if !ok {
			return
		}
		rl.ID = id
	}
	rl, err := a.Settings.PutRule(web(r), rl)
	respond(w, rl, err)
}

func (a *API) deleteRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.Settings.DeleteRule(web(r), id); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}
