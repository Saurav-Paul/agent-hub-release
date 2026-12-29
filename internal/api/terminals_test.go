package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agent-hub/internal/storage"
	"agent-hub/internal/termhost"
)

func TestTerminalRoutes(t *testing.T) {
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), termhost.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	host, err := termhost.New(db, nil, fmt.Sprintf("ah-apitest-%d-%d", os.Getpid(), time.Now().UnixNano()), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	host.ForTest(home)
	defer host.Kill()
	mux := http.NewServeMux()
	(&API{Terminals: host}).Register(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	if code, out := do(t, mux, "POST", "/api/terminals", `{"kind":"bash","cwd":"`+home+`"}`); code != 400 {
		t.Fatalf("a shell: %d %v", code, out)
	}
	code, out := do(t, mux, "POST", "/api/terminals", `{"kind":"claude","cwd":"`+home+`","title":"Try"}`)
	if code != 201 {
		t.Fatalf("open: %d %v", code, out)
	}
	id, _ := out["id"].(string)

	// Watch it: the size first, then what it shows.
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/terminals/" + id + "/view"
	if _, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://evil.example"}}}); err == nil {
		t.Fatal("another site opened the view")
	}
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	resize, _ := json.Marshal(map[string]any{"type": "resize", "cols": 100, "rows": 30})
	if err := conn.Write(ctx, websocket.MessageText, resize); err != nil {
		t.Fatal(err)
	}
	if code, out := do(t, mux, "POST", "/api/terminals/"+id+"/send", `{"text":"over the wire"}`); code != 204 {
		t.Fatalf("send: %d %v", code, out)
	}
	if code, _ := do(t, mux, "POST", "/api/terminals/"+id+"/input", `{"key":"enter"}`); code != 204 {
		t.Fatalf("key: %d", code)
	}
	if code, _ := do(t, mux, "POST", "/api/terminals/"+id+"/input", `{"key":"F12"}`); code != 400 {
		t.Fatalf("unknown key: %d", code)
	}
	var seen strings.Builder
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for !strings.Contains(seen.String(), "over the wire") {
		typ, b, err := conn.Read(readCtx)
		if err != nil {
			t.Fatalf("view: %v, saw %q", err, seen.String())
		}
		if typ != websocket.MessageBinary {
			t.Fatalf("frame type %v", typ)
		}
		seen.Write(b)
	}
	// One call typed it and pressed enter: cat echoed the line.
	eventually := func(what string, ok func() bool) {
		for i := 0; i < 50 && !ok(); i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if !ok() {
			t.Fatal(what)
		}
	}
	eventually("send did not press enter", func() bool {
		s, _ := host.Screen(ctx, id, 50)
		return strings.Count(s, "over the wire") == 2
	})
	// Typing in the view reaches the agent; a terminal's own reply does not.
	for _, frame := range []string{
		`{"type":"input","data":"\u001b[?1;2c"}`,
		`{"type":"input","data":"typed in the view é\r"}`,
	} {
		if err := conn.Write(ctx, websocket.MessageText, []byte(frame)); err != nil {
			t.Fatal(err)
		}
	}
	eventually("typing did not reach the agent", func() bool {
		s, _ := host.Screen(ctx, id, 50)
		return strings.Count(s, "typed in the view é") == 2
	})
	if s, _ := host.Screen(ctx, id, 50); strings.Contains(s, "[?1;2c") || strings.Contains(s, "1;2c") {
		t.Fatalf("a terminal reply was typed: %q", s)
	}
	// Any other message closes the view, and reaches nothing.
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"command","data":"kill-server"}`))
	for {
		if _, _, err := conn.Read(readCtx); err != nil {
			break
		}
	}
	if _, err := host.Get(ctx, id); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/terminals", nil))
	var list []termhost.Terminal
	if json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 1 || list[0].Title != "Try" || list[0].State != "live" {
		t.Fatalf("list: %s", rec.Body)
	}
	if code, _ := do(t, mux, "DELETE", "/api/terminals/"+id, ""); code != 204 {
		t.Fatalf("close: %d", code)
	}
	if code, _ := do(t, mux, "POST", "/api/terminals/"+id+"/input", `{"text":"x"}`); code != 409 {
		t.Fatalf("typed into an ended terminal: %d", code)
	}
	if code, _ := do(t, mux, "GET", "/api/terminals/ah-zzzz", ""); code != 404 {
		t.Fatalf("bad id: %d", code)
	}
}

// A viewer that sends nothing after its size stays connected: only the
// first size has a deadline.
func TestQuietViewerStays(t *testing.T) {
	if testing.Short() {
		t.Skip("waits past the first-size deadline")
	}
	ctx := t.Context()
	db, err := storage.Open(filepath.Join(t.TempDir(), "hub.db"), termhost.Schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	host, err := termhost.New(db, nil, fmt.Sprintf("ah-apiquiet-%d-%d", os.Getpid(), time.Now().UnixNano()), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	host.ForTest(home)
	defer host.Kill()
	mux := http.NewServeMux()
	(&API{Terminals: host}).Register(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	term, err := host.Open(ctx, termhost.OpenAgent{Kind: "codex", Cwd: home})
	if err != nil {
		t.Fatal(err)
	}
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/terminals/"+term.ID+"/view", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":80,"rows":24}`))
	type frame struct {
		data []byte
		err  error
	}
	frames := make(chan frame, 64)
	go func() {
		for {
			_, b, err := conn.Read(ctx)
			frames <- frame{b, err}
			if err != nil {
				return
			}
		}
	}()
	time.Sleep(32 * time.Second)
	if err := host.Send(ctx, term.ID, "still here"); err != nil {
		t.Fatal(err)
	}
	// The viewer itself must be sent it, not only the agent's screen.
	var seen strings.Builder
	deadline := time.After(5 * time.Second)
	for !strings.Contains(seen.String(), "still here") {
		select {
		case f := <-frames:
			if f.err != nil {
				t.Fatalf("the quiet viewer was dropped: %v", f.err)
			}
			seen.Write(f.data)
		case <-deadline:
			t.Fatalf("the viewer was not sent the new line: %q", seen.String())
		}
	}
}
