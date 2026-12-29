package api

import (
	"context"
	"errors"
	"net/http"

	"agent-hub/internal/vault"
)

func (a *API) registerVault(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/vault", a.listVault)
	mux.HandleFunc("PUT /api/vault/{name}", a.putVault)
	mux.HandleFunc("DELETE /api/vault/{name}", a.deleteVault)
	mux.HandleFunc("POST /api/vault/{name}/reveal", a.revealVault)
}

// VaultEntries lists entries with the servers that use each.
func VaultEntries(ctx context.Context, v *vault.Store, servers interface {
	UsedBy(context.Context) (map[string][]string, error)
}) ([]vault.Entry, error) {
	entries, err := v.List(ctx)
	if err != nil {
		return nil, err
	}
	used, err := servers.UsedBy(ctx)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if u := used[entries[i].Name]; u != nil {
			entries[i].UsedBy = u
		}
	}
	return entries, nil
}

func (a *API) listVault(w http.ResponseWriter, r *http.Request) {
	entries, err := VaultEntries(r.Context(), a.Vault, a.Gateway.Registry())
	if err != nil {
		respond(w, nil, err)
		return
	}
	// References to entries that don't exist yet, so the page can offer them.
	used, _ := a.Gateway.Registry().UsedBy(r.Context())
	have := map[string]bool{}
	for _, e := range entries {
		have[e.Name] = true
	}
	missing := map[string][]string{}
	for name, servers := range used {
		if !have[name] {
			missing[name] = servers
		}
	}
	respond(w, map[string]any{"entries": entries, "missing": missing}, nil)
}

func (a *API) putVault(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Description *string `json:"description"`
		Value       *string `json:"value"` // omit to keep the current one
		Viewable    *bool   `json:"viewable"`
	}
	if !decode(w, r, &in) {
		return
	}
	e, err := a.Vault.Put(web(r), r.PathValue("name"), in.Description, in.Value, in.Viewable, false)
	respond(w, e, err)
}

func (a *API) deleteVault(w http.ResponseWriter, r *http.Request) {
	if err := a.Vault.Delete(web(r), r.PathValue("name")); err != nil {
		respond(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// revealVault returns a value the user marked viewable. A POST, so it
// passes the same-origin guard and is never cached or prefetched.
func (a *API) revealVault(w http.ResponseWriter, r *http.Request) {
	v, err := a.Vault.Reveal(r.Context(), r.PathValue("name"))
	if errors.Is(err, vault.ErrHidden) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	respond(w, map[string]string{"value": v}, err)
}
