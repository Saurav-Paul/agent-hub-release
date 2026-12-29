package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"

	"agent-hub/internal/termhost"
)

// registerTerminals serves the terminals agent-hub hosts itself: list and
// start them, type and press keys, and watch one live over a WebSocket.
func (a *API) registerTerminals(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/terminals", func(w http.ResponseWriter, r *http.Request) {
		list, err := a.Terminals.List(r.Context())
		respond(w, list, err)
	})
	mux.HandleFunc("POST /api/terminals", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Kind, Cwd, Title string }
		if !decode(w, r, &in) {
			return
		}
		t, err := a.Terminals.Open(r.Context(), termhost.OpenAgent{Kind: in.Kind, Cwd: in.Cwd, Title: in.Title})
		if err != nil {
			respond(w, nil, err)
			return
		}
		writeJSON(w, http.StatusCreated, t)
	})
	mux.HandleFunc("GET /api/terminals/{id}", func(w http.ResponseWriter, r *http.Request) {
		t, err := a.Terminals.Get(r.Context(), r.PathValue("id"))
		respond(w, t, err)
	})
	mux.HandleFunc("POST /api/terminals/{id}/input", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text, Key string }
		if !decode(w, r, &in) {
			return
		}
		id := r.PathValue("id")
		var err error
		switch {
		case in.Text != "" && in.Key != "":
			err = termhost.ErrInvalid
		case in.Key != "":
			err = a.Terminals.Key(r.Context(), id, in.Key)
		default:
			err = a.Terminals.Input(r.Context(), id, in.Text)
		}
		noContent(w, err)
	})
	// send types a message and presses enter, in one call.
	mux.HandleFunc("POST /api/terminals/{id}/send", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text string }
		if !decode(w, r, &in) {
			return
		}
		noContent(w, a.Terminals.Send(r.Context(), r.PathValue("id"), in.Text))
	})
	mux.HandleFunc("POST /api/terminals/{id}/interrupt", func(w http.ResponseWriter, r *http.Request) {
		noContent(w, a.Terminals.Interrupt(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("POST /api/terminals/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Status string }
		if !decode(w, r, &in) {
			return
		}
		noContent(w, a.Terminals.SetStatus(r.Context(), r.PathValue("id"), in.Status))
	})
	mux.HandleFunc("DELETE /api/terminals/{id}", func(w http.ResponseWriter, r *http.Request) {
		noContent(w, a.Terminals.Close(r.Context(), r.PathValue("id")))
	})
	mux.HandleFunc("GET /api/terminals/{id}/view", a.viewTerminal)

	// Keep awake: the Mac stays awake with the lid closed. Start opens a
	// terminal where sudo asks for the password; stop turns sleep back on.
	mux.HandleFunc("GET /api/awake", func(w http.ResponseWriter, r *http.Request) {
		st, err := a.Terminals.Awake(r.Context())
		respond(w, st, err)
	})
	mux.HandleFunc("POST /api/awake", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Minutes      int  `json:"minutes"`
			ChargingOnly bool `json:"charging_only"`
		}
		if !decode(w, r, &in) {
			return
		}
		t, err := a.Terminals.StartAwake(r.Context(), in.Minutes, in.ChargingOnly)
		if err != nil {
			respond(w, nil, err)
			return
		}
		writeJSON(w, http.StatusCreated, t)
	})
	// stop returns the terminal to type the password in when sleep was
	// left off with nothing holding it; otherwise nothing.
	mux.HandleFunc("POST /api/awake/stop", func(w http.ResponseWriter, r *http.Request) {
		t, err := a.Terminals.StopAwake(r.Context())
		if err != nil || t == nil {
			noContent(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, t)
	})
}

// sameOrigin says whether a WebSocket may be opened from where the request
// came: browsers apply no cross-site rules to WebSockets, so without this
// any page open on this machine could watch an agent. Allowed are clients
// that are not browsers (no Origin), the desktop app, and pages served by
// agent-hub itself, under the host they reached it by.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || AppOrigins[origin] {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host == r.Host
}

// viewTerminal streams what a terminal shows, and takes what is typed in
// it. The client sends its size first, as {"type":"resize","cols":N,
// "rows":N}, and again whenever it changes, and what the user types as
// {"type":"input","data":"..."}; anything else closes the socket. The view
// itself is a read-only tmux client: typing goes to the agent through
// send-keys, never to that client.
func (a *API) viewTerminal(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		fail(w, http.StatusForbidden, "cross-site request refused")
		return
	}
	id := r.PathValue("id")
	if _, err := a.Terminals.Get(r.Context(), id); err != nil {
		respond(w, nil, err)
		return
	}
	// The origin is checked above, the desktop app's included.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, Subprotocols: []string{"agent-hub"}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(80 << 10) // a pasted 64 KiB, JSON-escaped

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// A read whose context ends closes the connection, so only the first
	// size has a deadline; after it, a quiet client may stay quiet.
	type message struct {
		Type       string
		Cols, Rows int
		Data       string
	}
	read := func(readCtx context.Context) (message, error) {
		var m message
		typ, b, err := conn.Read(readCtx)
		if err != nil {
			return m, err
		}
		if typ != websocket.MessageText || json.Unmarshal(b, &m) != nil || (m.Type != "resize" && m.Type != "input") {
			return m, errors.New("only resize and input messages are read")
		}
		return m, nil
	}
	first, done := context.WithTimeout(ctx, 30*time.Second)
	m, err := read(first)
	done()
	if err != nil || m.Type != "resize" {
		conn.Close(websocket.StatusPolicyViolation, "send your size first")
		return
	}
	cols, rows := m.Cols, m.Rows
	view, err := a.Terminals.View(ctx, id, cols, rows)
	if err != nil {
		conn.Close(websocket.StatusPolicyViolation, err.Error())
		return
	}
	defer view.Close()

	// Sizes and typing from the client, until it goes. Typing reaches only
	// the agent, byte for byte (Host.Type), never tmux itself.
	go func() {
		defer cancel()
		for {
			m, err := read(ctx)
			if err != nil {
				return
			}
			switch m.Type {
			case "resize":
				err = view.Resize(m.Cols, m.Rows)
			case "input":
				err = a.Terminals.Type(ctx, id, []byte(m.Data))
			}
			if err != nil {
				conn.Close(websocket.StatusPolicyViolation, err.Error())
				return
			}
		}
	}()
	// What tmux draws, to the client, until the view or the client ends.
	go func() {
		<-ctx.Done()
		view.Close() // unblocks Read
	}()
	buf := make([]byte, 32<<10)
	for {
		n, err := view.Read(buf)
		if n > 0 {
			if werr := conn.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			conn.Close(websocket.StatusNormalClosure, "the terminal ended")
			return
		}
	}
}
