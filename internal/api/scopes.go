package api

import (
	"net/http"
	"slices"
	"sort"
)

func (a *API) registerScopes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/scopes", a.listScopes)
	mux.HandleFunc("PUT /api/scopes/{kind}/{name}", a.putScope)
}

// listScopes returns every item limited to folders, keyed "kind/name", and
// folders to suggest: those agents worked in lately and those already used.
func (a *API) listScopes(w http.ResponseWriter, r *http.Request) {
	all := a.Scopes.All(r.Context())
	seen, err := a.Activity.Folders(r.Context())
	if err != nil {
		respond(w, nil, err)
		return
	}
	// The activity log keeps days; usage remembers folders for 90.
	if a.Sessions != nil {
		older, err := a.Sessions.Folders(r.Context())
		if err != nil {
			respond(w, nil, err)
			return
		}
		for _, f := range older {
			if !slices.Contains(seen, f) {
				seen = append(seen, f)
			}
		}
	}
	used := map[string]bool{}
	for _, fs := range all {
		for _, f := range fs {
			used[f] = true
		}
	}
	for _, f := range seen {
		used[f] = true
	}
	suggest := make([]string, 0, len(used))
	for f := range used {
		suggest = append(suggest, f)
	}
	sort.Strings(suggest)
	respond(w, map[string]any{"scopes": all, "seen": seen, "suggest": suggest}, nil)
}

func (a *API) putScope(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Folders []string `json:"folders"`
	}
	if !decode(w, r, &in) {
		return
	}
	got, err := a.Scopes.Set(web(r), r.PathValue("kind"), r.PathValue("name"), in.Folders)
	if got == nil {
		got = []string{}
	}
	respond(w, map[string]any{"folders": got}, err)
}
