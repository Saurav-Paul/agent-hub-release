package api

import (
	"errors"
	"net/http"

	"agent-hub/internal/events"
	"agent-hub/internal/library"
)

func (a *API) registerLibrary(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/library/import", a.importLibrary)
	mux.HandleFunc("GET /api/library/{kind}", a.listLibrary)
	mux.HandleFunc("POST /api/library/{kind}", a.createItem)
	mux.HandleFunc("GET /api/library/{kind}/{name}", a.getItem)
	mux.HandleFunc("PUT /api/library/{kind}/{name}", a.updateItem)
	mux.HandleFunc("DELETE /api/library/{kind}/{name}", a.deleteItem)
	mux.HandleFunc("GET /api/library/{kind}/{name}/rendered/{target}", a.renderedItem)
	mux.HandleFunc("GET /api/library/{kind}/{name}/files/{path...}", a.getFile)
	mux.HandleFunc("PUT /api/library/{kind}/{name}/files/{path...}", a.putFile)
	mux.HandleFunc("DELETE /api/library/{kind}/{name}/files/{path...}", a.deleteFile)
	mux.HandleFunc("PUT /api/library/{kind}/{name}/targets/{target}", a.setTarget)
	mux.HandleFunc("PUT /api/library/{kind}/{name}/served", a.setServed)
	mux.HandleFunc("POST /api/library/{kind}/{name}/targets/{target}/adopt", a.adoptTarget)
}

// kind reads the {kind} path value, which is plural in URLs: skills, agents.
func kind(w http.ResponseWriter, r *http.Request) (library.Kind, bool) {
	k := r.PathValue("kind")
	if len(k) > 1 && k[len(k)-1] == 's' {
		k = k[:len(k)-1]
	}
	kd, err := library.ParseKind(k)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return "", false
	}
	return kd, true
}

func (a *API) importLibrary(w http.ResponseWriter, r *http.Request) {
	// With a folder, import that project's own skills, commands and agents;
	// without, what is installed in the home folder.
	var in struct {
		Dir string `json:"dir"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	if in.Dir != "" {
		res, err := a.Library.ImportFrom(web(r), in.Dir)
		respond(w, res, err)
		return
	}
	res, err := a.Library.Import(web(r))
	respond(w, res, err)
}

func (a *API) listLibrary(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	if !ok {
		return
	}
	items, err := a.Library.List(r.Context(), k)
	respond(w, items, err)
}

func (a *API) getItem(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	if !ok {
		return
	}
	it, err := a.Library.Get(r.Context(), k, r.PathValue("name"))
	respond(w, it, err)
}

type itemBody struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Extra       string `json:"extra"`
	Body        string `json:"body"`
	Version     int    `json:"version"`
}

func (a *API) createItem(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	var in itemBody
	if !ok || !decode(w, r, &in) {
		return
	}
	it, err := a.Library.Save(web(r), k, in.Name, library.Fields{Description: in.Description, Extra: in.Extra, Body: in.Body}, 0)
	if err == nil {
		writeJSON(w, http.StatusCreated, it)
		return
	}
	respond(w, nil, err)
}

func (a *API) updateItem(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	var in itemBody
	if !ok || !decode(w, r, &in) {
		return
	}
	if in.Version <= 0 {
		fail(w, http.StatusBadRequest, "version is required to update")
		return
	}
	name := r.PathValue("name")
	it, err := a.Library.Save(web(r), k, name, library.Fields{Description: in.Description, Extra: in.Extra, Body: in.Body}, in.Version)
	a.respondItem(w, r, k, name, it, err)
}

// respondItem answers a write; a version conflict carries the current item
// so the interface can show what changed.
func (a *API) respondItem(w http.ResponseWriter, r *http.Request, k library.Kind, name string, it *library.Item, err error) {
	if errors.Is(err, library.ErrConflict) {
		current, _ := a.Library.Get(r.Context(), k, name)
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "current": current})
		return
	}
	respond(w, it, err)
}

func (a *API) deleteItem(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	if !ok {
		return
	}
	err := a.Library.Delete(web(r), k, r.PathValue("name"), r.URL.Query().Get("force") == "1")
	if err == nil {
		a.Scopes.Forget(r.Context(), string(k), r.PathValue("name"))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	respond(w, nil, err)
}

func (a *API) renderedItem(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	if !ok {
		return
	}
	b, err := a.Library.Rendered(r.Context(), k, r.PathValue("name"), r.PathValue("target"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(b)
}

type fileView struct {
	library.FileInfo
	Content string `json:"content"` // empty for binary files
}

func (a *API) getFile(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	if !ok {
		return
	}
	f, err := a.Library.File(r.Context(), k, r.PathValue("name"), r.PathValue("path"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	v := fileView{FileInfo: f.FileInfo}
	if f.Text {
		v.Content = string(f.Content)
	}
	respond(w, v, nil)
}

type fileBody struct {
	Content string `json:"content"`
	Exec    bool   `json:"exec"`
	Version int    `json:"version"`
}

func (a *API) putFile(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	var in fileBody
	if !ok || !decode(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	it, err := a.Library.PutFile(web(r), k, name, r.PathValue("path"), []byte(in.Content), in.Exec, in.Version)
	a.respondItem(w, r, k, name, it, err)
}

func (a *API) deleteFile(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	it, err := a.Library.DeleteFile(web(r), k, name, r.PathValue("path"), intParam(r, "version", 0))
	a.respondItem(w, r, k, name, it, err)
}

type targetBody struct {
	Enabled bool `json:"enabled"`
	Force   bool `json:"force"` // replace or delete files edited on disk
}

func (a *API) setTarget(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	var in targetBody
	if !ok || !decode(w, r, &in) {
		return
	}
	it, err := a.Library.SetTarget(web(r), k, r.PathValue("name"), r.PathValue("target"), in.Enabled, in.Force)
	respond(w, it, err)
}

func (a *API) adoptTarget(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	if !ok {
		return
	}
	it, err := a.Library.Adopt(events.WithSource(r.Context(), "disk"), k, r.PathValue("name"), r.PathValue("target"))
	respond(w, it, err)
}

func (a *API) setServed(w http.ResponseWriter, r *http.Request) {
	k, ok := kind(w, r)
	var in struct {
		Served bool `json:"served"`
	}
	if !ok || !decode(w, r, &in) {
		return
	}
	it, err := a.Library.SetServed(web(r), k, r.PathValue("name"), in.Served)
	respond(w, it, err)
}
